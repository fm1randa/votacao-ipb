package blebridge

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"votacao-ipb/internal/bleproto"
)

// mesaComNovosNoRol inicia a Mesa do spike (20 credenciados, escrutínio aberto)
// e cadastra pessoas ainda não credenciadas, que podem pedir acesso.
func mesaComNovosNoRol(t *testing.T, nomes ...string) *Session {
	t.Helper()
	mesa := NewSession()
	if r := mesa.StartBoard(t.TempDir()); !r.OK {
		t.Fatalf("StartBoard falhou: %s", r.Error)
	}
	for _, n := range nomes {
		if r := mesa.BoardAddElector(n, "IPB Central", false, "2000-01-01"); !r.OK {
			t.Fatalf("BoardAddElector(%s) falhou: %s", n, r.Error)
		}
	}
	return mesa
}

func idNoRol(t *testing.T, s *Session, nome string) uint32 {
	t.Helper()
	for _, n := range s.State().Rol {
		if n.Nome == nome {
			return n.ElectorID
		}
	}
	t.Fatalf("%q não está no rol recebido pelo votante: %+v", nome, s.State().Rol)
	return 0
}

func TestSolicitacaoPeloRolViaRelayMTU23_AprovaAbreTokenEVota(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Zeca Novo")
	relay := NewSession()
	delegado := NewSession()
	defer mesa.Stop()
	defer relay.Stop()
	defer delegado.Stop()

	agora := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	delegado.now = func() time.Time { return agora }

	uri := mesa.State().PairingURI
	relay.StartVoter(uri)
	delegado.StartVoter(uri)
	nodes := map[string]*Session{"mesa": mesa, "relay": relay, "delegado": delegado}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("relay", 185).Send)...)
	q = append(q, toQueue("relay", relay.PeerConnected("mesa", 185).Send)...)
	q = append(q, toQueue("relay", relay.PeerConnected("delegado", 23).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("relay", 23).Send)...)
	entregaEmMalha(t, nodes, q)

	st := delegado.State()
	if st.Anuncio == nil || !st.Anuncio.SolicitacoesAbertas {
		t.Fatalf("ANUNCIO_MESA deveria informar recebimento aberto: %+v", st.Anuncio)
	}
	eid := idNoRol(t, delegado, "Zeca Novo")
	for _, n := range st.Rol {
		if n.Nome == "Zeca Novo" && n.Unidade != "IPB Central" {
			t.Fatalf("rol deveria trazer a unidade ao lado do nome: %+v", n)
		}
		if n.Nome == "Ana Clara Silva" {
			t.Fatal("rol não deve oferecer quem já foi credenciado")
		}
	}

	// 1) Pede acesso: atravessa o relay (MTU 23) e a Mesa responde "pendente".
	sol := delegado.VoterSolicitarAcesso(eid)
	if !sol.OK {
		t.Fatalf("VoterSolicitarAcesso falhou: %s", sol.Error)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))
	if s := delegado.State().Solicitacao; s == nil || s.Status != "pendente" {
		t.Fatalf("esperava Solicitação pendente confirmada pela Mesa, veio %+v", s)
	}
	fila := mesa.State().Board.Solicitacoes
	if len(fila) != 1 || fila[0].Nome != "Zeca Novo" || !fila[0].NoRol {
		t.Fatalf("fila da Mesa inesperada: %+v", fila)
	}

	// 2) Retransmissão (mesmo nonce, novo envelope) não duplica a Solicitação.
	agora = agora.Add(20 * time.Second)
	retry := delegado.TickRetransmit()
	if len(retry.Send) == 0 {
		t.Fatalf("esperava retransmissão da Solicitação pendente: %+v", retry.State.Solicitacao)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", retry.Send))
	if n := len(mesa.State().Board.Solicitacoes); n != 1 {
		t.Fatalf("retransmissão criou Solicitação duplicada: %d na fila", n)
	}

	// 3) A Mesa aprova sem ver o Token; a resposta selada chega pelo relay.
	ap := mesa.BoardAprovarSolicitacao(fila[0].ID)
	if !ap.OK {
		t.Fatalf("BoardAprovarSolicitacao falhou: %s", ap.Error)
	}
	if ap.IssuedToken != "" {
		t.Fatal("aprovar não pode devolver o Token à Mesa")
	}
	entregaEmMalha(t, nodes, toQueue("mesa", ap.Send))

	s := delegado.State().Solicitacao
	if s == nil || s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("delegado deveria abrir o Token aprovado, veio %+v", s)
	}
	if strings.Contains(mesa.State().JSON(), `"`+s.Token+`"`) {
		t.Fatal("o snapshot da Mesa não pode conter o Token entregue por Solicitação")
	}
	// Quem não pediu (o relay) repassou a resposta, mas não tem o Token.
	if rs := relay.State(); rs.Solicitacao != nil || strings.Contains(rs.JSON(), `"`+s.Token+`"`) {
		t.Fatal("o relay não pode ter acesso ao Token de outra pessoa")
	}
	if len(mesa.State().Board.Solicitacoes) != 0 {
		t.Fatal("Solicitação aprovada deveria sair da fila de pendentes")
	}
	for _, n := range delegado.State().Rol {
		if n.Nome == "Zeca Novo" {
			t.Fatal("rol difundido deveria deixar de oferecer quem foi credenciado")
		}
	}

	// 4) Com o Token aberto, vota no escrutínio aberto.
	v := delegado.CastVote(s.Token, bleproto.VoteBranco, 0)
	entregaEmMalha(t, nodes, toQueue("delegado", v.Send))
	if tr := delegado.State().VoteTracker; tr == nil || tr.Pending || tr.StatusText != "ACEITO" {
		t.Fatalf("voto com Token da Solicitação deveria ser ACEITO, veio %+v", tr)
	}
}

func TestSolicitacaoBLEeRedeLocalNaMesmaFila_UmaPorNome(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Lia Web", "Davi Bluetooth")
	delegado := NewSession()
	outro := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	defer outro.Stop()

	lan := mesa.StartLAN("127.0.0.1:0", "127.0.0.1")
	if !lan.OK {
		t.Fatalf("StartLAN falhou: %s", lan.Error)
	}
	base := lan.State.Lan.URL

	uri := mesa.State().PairingURI
	delegado.StartVoter(uri)
	outro.StartVoter(uri)
	nodes := map[string]*Session{"mesa": mesa, "delegado": delegado, "outro": outro}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("delegado", 185).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("mesa", 185).Send)...)
	q = append(q, toQueue("mesa", mesa.PeerConnected("outro", 185).Send)...)
	q = append(q, toQueue("outro", outro.PeerConnected("mesa", 185).Send)...)
	entregaEmMalha(t, nodes, q)

	idWeb := idNoRol(t, delegado, "Lia Web")
	idBLE := idNoRol(t, delegado, "Davi Bluetooth")

	// Pela Rede local (navegador) e pelo Bluetooth: uma fila só na Mesa.
	cli := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cli.PostForm(base+"/delegado/solicitar", url.Values{"elector_id": {strconv.Itoa(int(idWeb))}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("Solicitação pela Rede local falhou: %d", resp.StatusCode)
	}
	sol := delegado.VoterSolicitarAcesso(idBLE)
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))

	fila := mesa.State().Board.Solicitacoes
	if len(fila) != 2 {
		t.Fatalf("esperava as Solicitações da Rede local e do BLE na mesma fila, veio %+v", fila)
	}

	// Outro aparelho pede o nome que já foi pedido pela Rede local: barrado.
	dup := outro.VoterSolicitarAcesso(idWeb)
	entregaEmMalha(t, nodes, toQueue("outro", dup.Send))
	if s := outro.State().Solicitacao; s == nil || s.Status != "duplicada" {
		t.Fatalf("esperava Solicitação duplicada para nome já pedido, veio %+v", s)
	}
	if n := len(mesa.State().Board.Solicitacoes); n != 2 {
		t.Fatalf("Solicitação duplicada não pode entrar na fila: %d", n)
	}

	// A Mesa aprova o pedido BLE pela tela web (PIN): o Token vai pela malha.
	login, err := cli.PostForm(base+"/board/login", url.Values{"pin": {lan.State.Lan.PIN}})
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	var idSolBLE int64
	for _, f := range fila {
		if f.Nome == "Davi Bluetooth" {
			idSolBLE = f.ID
		}
	}
	req, _ := http.NewRequest("POST", base+"/board/solicitacoes/aprovar",
		strings.NewReader(url.Values{"id": {strconv.FormatInt(idSolBLE, 10)}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range login.Cookies() {
		req.AddCookie(c)
	}
	ap, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	ap.Body.Close()
	if ap.StatusCode != http.StatusSeeOther || ap.Header.Get("Location") != "/board/credenciamento" {
		t.Fatalf("aprovar pela Rede local falhou: %d (%s)", ap.StatusCode, ap.Header.Get("Location"))
	}

	tick := mesa.TickRetransmit()
	entregaEmMalha(t, nodes, toQueue("mesa", tick.Send))
	if s := delegado.State().Solicitacao; s == nil || s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("aprovação pela Rede local deveria entregar o Token pelo BLE, veio %+v", s)
	}
}

func TestSolicitacaoBLE_DesfazerAprovacaoVoltaAPendenteENovaAprovacaoEntregaOutroToken(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Rui Desfeito")
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	delegado.StartVoter(mesa.State().PairingURI)
	nodes := map[string]*Session{"mesa": mesa, "delegado": delegado}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("delegado", 23).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("mesa", 23).Send)...)
	entregaEmMalha(t, nodes, q)

	sol := delegado.VoterSolicitarAcesso(idNoRol(t, delegado, "Rui Desfeito"))
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))
	id := mesa.State().Board.Solicitacoes[0].ID
	entregaEmMalha(t, nodes, toQueue("mesa", mesa.BoardAprovarSolicitacao(id).Send))
	primeiro := delegado.State().Solicitacao.Token
	if len(primeiro) != 4 {
		t.Fatalf("esperava Token após aprovar, veio %+v", delegado.State().Solicitacao)
	}

	undo := mesa.BoardUndoLast()
	if !undo.OK {
		t.Fatalf("BoardUndoLast falhou: %s", undo.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", undo.Send))
	if s := delegado.State().Solicitacao; s.Status != "pendente" || s.Token != "" {
		t.Fatalf("Desfazer deveria voltar a Solicitação a pendente sem Token, veio %+v", s)
	}

	entregaEmMalha(t, nodes, toQueue("mesa", mesa.BoardAprovarSolicitacao(id).Send))
	if s := delegado.State().Solicitacao; s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("nova aprovação deveria entregar Token, veio %+v", s)
	}
}

func TestRecebimentoFechadoApareceNoAnuncioERespondeFechada(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Bia Atrasada")
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	delegado.StartVoter(mesa.State().PairingURI)
	nodes := map[string]*Session{"mesa": mesa, "delegado": delegado}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("delegado", 185).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("mesa", 185).Send)...)
	entregaEmMalha(t, nodes, q)
	eid := idNoRol(t, delegado, "Bia Atrasada")

	// Pedido já em trânsito quando a Mesa fecha o recebimento.
	sol := delegado.VoterSolicitarAcesso(eid)
	if err := mesa.st.DefinirSolicitacoesAbertas(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))
	if s := delegado.State().Solicitacao; s == nil || s.Status != "fechada" {
		t.Fatalf("esperava resposta FECHADA, veio %+v", s)
	}

	mesa.mu.Lock()
	sync := mesa.syncBoardAndBroadcastLocked("recebimento fechado")
	mesa.mu.Unlock()
	entregaEmMalha(t, nodes, toQueue("mesa", sync.Send))
	if an := delegado.State().Anuncio; an == nil || an.SolicitacoesAbertas {
		t.Fatalf("ANUNCIO_MESA deveria informar recebimento fechado: %+v", an)
	}
	if r := delegado.VoterSolicitarAcesso(eid); r.OK {
		t.Fatal("com o recebimento fechado o app deveria barrar antes de enviar")
	}
}
