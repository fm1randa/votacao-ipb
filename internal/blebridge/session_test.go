package blebridge

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"

	"votacao-ipb/internal/bleproto"
)

type queuedFrame struct {
	from, to string
	data     []byte
}

// entregaEmMalha simula o rádio GATT entre múltiplos nós em memória até a fila
// esvaziar (testando fragmentação real, multi-hop e convergência).
func entregaEmMalha(t *testing.T, nodes map[string]*Session, inicial []queuedFrame) {
	t.Helper()
	q := append([]queuedFrame(nil), inicial...)
	for steps := 0; len(q) > 0; steps++ {
		if steps > 5000 {
			t.Fatalf("loop infinito na entrega simulada da malha")
		}
		item := q[0]
		q = q[1:]
		dst := nodes[item.to]
		res := dst.OnFrameReceived(item.from, item.data)
		if !res.OK {
			t.Fatalf("nó %s falhou ao receber frame de %s: %s", item.to, item.from, res.Error)
		}
		q = append(q, toQueue(item.to, res.Send)...)
	}
}

func toQueue(from string, sends []OutboundPeer) []queuedFrame {
	var out []queuedFrame
	for _, ob := range sends {
		for _, f64 := range ob.Frames {
			raw, err := base64.StdEncoding.DecodeString(f64)
			if err != nil {
				panic(err)
			}
			out = append(out, queuedFrame{from: from, to: ob.PeerID, data: raw})
		}
	}
	return out
}

func TestFluxoCompleto_DescobertaAuto_MultiHop_MTU23(t *testing.T) {
	mesa := NewSession()
	relay := NewSession()
	delegado := NewSession()
	defer mesa.Stop()
	defer relay.Stop()
	defer delegado.Stop()

	resMesa := mesa.StartBoard(t.TempDir())
	if !resMesa.OK {
		t.Fatalf("StartBoard falhou: %s", resMesa.Error)
	}
	if len(resMesa.State.SpikeTokens) < 4 {
		t.Fatalf("esperava ao menos 4 tokens de spike, veio %d", len(resMesa.State.SpikeTokens))
	}
	if resMesa.State.Cedula == nil || len(resMesa.State.Cedula.Votaveis) != 20 {
		t.Fatalf("esperava cédula com 20 delegados para forçar fragmentação GATT")
	}

	// Relay pareado direto via URI; Delegado em descoberta automática (SAS visual).
	if r := relay.StartVoter(resMesa.State.PairingURI); !r.OK {
		t.Fatalf("StartVoter(relay) falhou: %s", r.Error)
	}
	if r := delegado.StartVoter(""); !r.OK {
		t.Fatalf("StartVoter(delegado auto) falhou: %s", r.Error)
	}

	nodes := map[string]*Session{"mesa": mesa, "relay": relay, "delegado": delegado}

	// Topologia em cadeia: mesa <-> relay (MTU=185 iOS) <-> delegado (MTU=23 pior caso).
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("relay", 185).Send)...)
	q = append(q, toQueue("relay", relay.PeerConnected("mesa", 185).Send)...)
	q = append(q, toQueue("relay", relay.PeerConnected("delegado", 23).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("relay", 23).Send)...)
	entregaEmMalha(t, nodes, q)

	// Delegado deve ter descoberto a Mesa via Relay com SAS idêntico.
	stDel := delegado.State()
	if stDel.Paired || stDel.PendingPairing == nil {
		t.Fatalf("esperava Mesa pendente de confirmação visual no delegado: %+v", stDel)
	}
	if stDel.PendingPairing.SAS != resMesa.State.SAS {
		t.Fatalf("SAS divergente: mesa=%s delegado=%s", resMesa.State.SAS, stDel.PendingPairing.SAS)
	}

	// Usuário confirma o SAS visualmente -> sincroniza cédula completa via Relay!
	conf := delegado.ConfirmPairing()
	if !conf.OK {
		t.Fatalf("ConfirmPairing falhou: %s", conf.Error)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", conf.Send))

	stDel = delegado.State()
	if !stDel.Paired || stDel.Cedula == nil || len(stDel.Cedula.Votaveis) != 20 {
		t.Fatalf("delegado não recebeu cédula fragmentada após confirmar SAS: paired=%v cedula=%+v",
			stDel.Paired, stDel.Cedula)
	}

	// Delegado vota no 2º candidato com token real da Mesa -> atravessa Relay (MTU=23 -> 185) -> Mesa -> recibo volta!
	tok := resMesa.State.SpikeTokens[0].Token
	voteeID := stDel.Cedula.Votaveis[1].ElectorID
	voteRes := delegado.CastVote(tok, bleproto.VoteCandidato, voteeID)
	if !voteRes.OK || voteRes.QRVote == "" {
		t.Fatalf("CastVote falhou: err=%s qr=%q", voteRes.Error, voteRes.QRVote)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", voteRes.Send))

	stDel = delegado.State()
	if stDel.VoteTracker == nil || stDel.VoteTracker.Pending || stDel.VoteTracker.StatusText != "ACEITO" {
		t.Fatalf("delegado esperava recibo ACEITO via multi-hop, veio %+v", stDel.VoteTracker)
	}
	if stDel.VoteTracker.LatencyMS < 0 {
		t.Fatalf("esperava latência medida >= 0, veio %d", stDel.VoteTracker.LatencyMS)
	}
	if mesa.State().Anuncio.VotaramCount != 1 {
		t.Fatalf("Mesa deveria contabilizar 1 voto, contou %d", mesa.State().Anuncio.VotaramCount)
	}
	if relay.State().Stats.PacketsRelayed == 0 {
		t.Fatalf("esperava PacketsRelayed > 0 no nó relay")
	}

	// Fallback óptico QR: outro eleitor entrega voto direto via QR na Mesa.
	tok2 := resMesa.State.SpikeTokens[1].Token
	qrVoteRes := delegado.CastVote(tok2, bleproto.VoteCandidato, voteeID)
	if !qrVoteRes.OK {
		t.Fatalf("CastVote(2) falhou: %s", qrVoteRes.Error)
	}
	ingQR := mesa.BoardIngestVoteQR(qrVoteRes.QRVote)
	if !ingQR.OK {
		t.Fatalf("BoardIngestVoteQR falhou: %s", ingQR.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", ingQR.Send))
	if mesa.State().Anuncio.VotaramCount != 2 {
		t.Fatalf("Mesa deveria contabilizar 2 votos após QR, contou %d", mesa.State().Anuncio.VotaramCount)
	}

	// Encerramento do escrutínio: zera segredos em RAM (ADR-0013) e entrega RESULTADO até o delegado!
	closeRes := mesa.BoardCloseRound()
	if !closeRes.OK {
		t.Fatalf("BoardCloseRound falhou: %s", closeRes.Error)
	}
	if closeRes.State.Stats.HasRoundSecrets {
		t.Fatal("ADR-0013 violado: segredos de escrutínio não foram zerados após encerrar")
	}
	entregaEmMalha(t, nodes, toQueue("mesa", closeRes.Send))

	stDel = delegado.State()
	if stDel.Resultado == nil || stDel.Resultado.Depositados != 2 {
		t.Fatalf("delegado deveria receber RESULTADO assinado com 2 votos, veio %+v", stDel.Resultado)
	}
}

func TestRetransmissaoIdempotente(t *testing.T) {
	mesa := NewSession()
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()

	fakeNow := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	delegado.now = func() time.Time { return fakeNow }

	resMesa := mesa.StartBoard(t.TempDir())
	delegado.StartVoter(resMesa.State.PairingURI)

	nodes := map[string]*Session{"mesa": mesa, "delegado": delegado}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("delegado", 185).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("mesa", 185).Send)...)
	entregaEmMalha(t, nodes, q)

	// Voto enviado, mas "perdido no ar" (não entregamos os frames da 1ª tentativa).
	vRes := delegado.CastVote(resMesa.State.SpikeTokens[0].Token, bleproto.VoteBranco, 0)
	if !vRes.OK || len(vRes.Send) == 0 {
		t.Fatalf("CastVote falhou: %+v", vRes)
	}

	// Avança 5 segundos -> TickRetransmit gera novo envelope com mesmo receipt_nonce.
	fakeNow = fakeNow.Add(5 * time.Second)
	retry := delegado.TickRetransmit()
	if !retry.OK || len(retry.Send) == 0 || retry.State.VoteTracker.Attempts != 2 {
		t.Fatalf("esperava retransmissão #2, veio %+v", retry)
	}

	// Entrega agora -> Mesa aceita e confirma!
	entregaEmMalha(t, nodes, toQueue("delegado", retry.Send))
	if st := delegado.State().VoteTracker; st == nil || st.Pending || st.StatusText != "ACEITO" {
		t.Fatalf("esperava recibo ACEITO após retry, veio %+v", st)
	}
}

func TestMultiHop_DelegadoTardioDescobreViaRelay(t *testing.T) {
	mesa := NewSession()
	relay := NewSession()
	delegado := NewSession()
	defer mesa.Stop()
	defer relay.Stop()
	defer delegado.Stop()

	resMesa := mesa.StartBoard(t.TempDir())
	if !resMesa.OK {
		t.Fatalf("StartBoard falhou: %s", resMesa.Error)
	}
	// Primeiro apenas Mesa A <-> Relay B se conectam e sincronizam.
	relay.StartVoter("")
	nodesAB := map[string]*Session{"mesa": mesa, "relay": relay}
	var qAB []queuedFrame
	qAB = append(qAB, toQueue("mesa", mesa.PeerConnected("relay", 185).Send)...)
	qAB = append(qAB, toQueue("relay", relay.PeerConnected("mesa", 185).Send)...)
	entregaEmMalha(t, nodesAB, qAB)

	if confB := relay.ConfirmPairing(); !confB.OK {
		t.Fatalf("ConfirmPairing(B) falhou: %s", confB.Error)
	} else {
		entregaEmMalha(t, nodesAB, toQueue("relay", confB.Send))
	}

	// Só DEPOIS o Delegado C entra, conectado EXCLUSIVAMENTE ao Relay B (nunca vê A!).
	delegado.StartVoter("")
	nodesABC := map[string]*Session{"mesa": mesa, "relay": relay, "delegado": delegado}
	var qBC []queuedFrame
	qBC = append(qBC, toQueue("relay", relay.PeerConnected("delegado", 185).Send)...)
	qBC = append(qBC, toQueue("delegado", delegado.PeerConnected("relay", 185).Send)...)
	entregaEmMalha(t, nodesABC, qBC)

	if stC := delegado.State(); stC.PendingPairing == nil || stC.PendingPairing.SAS != resMesa.State.SAS {
		t.Fatalf("delegado tardio C deveria descobrir Mesa via Relay B: %+v", stC.PendingPairing)
	}
	confC := delegado.ConfirmPairing()
	if !confC.OK {
		t.Fatalf("ConfirmPairing(C) falhou: %s", confC.Error)
	}
	entregaEmMalha(t, nodesABC, toQueue("delegado", confC.Send))

	stC := delegado.State()
	if stC.Cedula == nil || len(stC.Cedula.Votaveis) != 20 {
		t.Fatalf("delegado C não recebeu cédula via B: %+v", stC.Cedula)
	}

	vRes := delegado.CastVote(resMesa.State.SpikeTokens[0].Token, bleproto.VoteCandidato, stC.Cedula.Votaveis[0].ElectorID)
	entregaEmMalha(t, nodesABC, toQueue("delegado", vRes.Send))

	if tr := delegado.State().VoteTracker; tr == nil || tr.Pending || tr.StatusText != "ACEITO" {
		t.Fatalf("delegado C esperava ACEITO via Relay B, veio %+v", tr)
	}
	if relay.State().Stats.PacketsRelayed == 0 {
		t.Fatal("esperava PacketsRelayed > 0 no Relay B")
	}
}

func TestVetoresEmbutidosBatemComTestdata(t *testing.T) {
	disk, err := os.ReadFile(filepath.Join("..", "bleproto", "testdata", "vectors_v1.json"))
	if err != nil {
		t.Fatalf("não foi possível ler testdata/vectors_v1.json: %v", err)
	}
	if !bytes.Equal(bytes.TrimSpace(disk), bytes.TrimSpace([]byte(embeddedVectorsV1JSON))) {
		t.Fatal("embeddedVectorsV1JSON divergiu de internal/bleproto/testdata/vectors_v1.json")
	}
	res := VerifyVectorsJSON(nil)
	if !res.OK {
		t.Fatalf("VerifyVectorsJSON falhou: %s", res.Error)
	}
	if len(res.Checks) != 7 {
		t.Fatalf("esperava 7 checks nos vetores, veio %d: %v", len(res.Checks), res.Checks)
	}
}
