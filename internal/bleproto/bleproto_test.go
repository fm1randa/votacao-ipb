package bleproto

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"votacao-ipb/internal/store"
)

func setupEleicaoTeste(t *testing.T) (*store.Store, string, int64, map[string]string, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "eleicao.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	cong, err := st.CreateCongress(ctx, store.AmbitoFederacao, "UMP", "Federação Teste", 2026)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := st.AddLocal(ctx, cong, "IPB Central", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.GenerateTokens(ctx, cong, 20); err != nil {
		t.Fatal(err)
	}
	if err := st.AddPosition(ctx, cong, "Presidente", store.RolePresidente, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddPosition(ctx, cong, "Tesoureiro", store.RoleTesoureiro, 2); err != nil {
		t.Fatal(err)
	}

	nomes := []string{"Ana", "Bruno", "Caio", "Dora", "Elias"}
	ids := map[string]int64{}
	toks := map[string]string{}
	for _, n := range nomes {
		id, err := st.AddElector(ctx, cong, n, &loc, nil, false, "1998-05-10")
		if err != nil {
			t.Fatal(err)
		}
		ids[n] = id
		code, err := st.Credenciar(ctx, cong, id)
		if err != nil {
			t.Fatal(err)
		}
		toks[n] = code
	}
	if err := st.DeclararAbertura(ctx, cong); err != nil {
		t.Fatal(err)
	}
	return st, dbPath, cong, toks, ids
}

func randNonce(t *testing.T) [8]byte {
	t.Helper()
	var n [8]byte
	if _, err := io.ReadFull(rand.Reader, n[:]); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPareamentoESAS(t *testing.T) {
	keys, err := GenerateBoardKeys()
	if err != nil {
		t.Fatal(err)
	}
	uri := keys.PairingURI()
	sp, ep, err := DecodePairingURI(uri)
	if err != nil {
		t.Fatalf("DecodePairingURI falhou: %v", err)
	}
	if sp != keys.SignPub || ep != keys.EncPub {
		t.Fatal("chaves decodificadas não batem com as originais")
	}
	if len(FormatSAS(keys.SAS)) != 4 {
		t.Fatalf("SAS deve ter 4 dígitos: %q", FormatSAS(keys.SAS))
	}
	if len(keys.LocalName()) != 12 { // "VP1-" + 8 hex
		t.Fatalf("LocalName inesperado: %q", keys.LocalName())
	}
	if _, _, err := DecodePairingURI("votacao://ble/v1?p=invalido"); !errors.Is(err, ErrURIPareamento) {
		t.Fatalf("esperava ErrURIPareamento, veio %v", err)
	}
}

func TestFragmentacaoGATT_VariosMTUs(t *testing.T) {
	payload := bytes.Repeat([]byte("VOTACAO-IPB-CEDULA-"), 120) // ~2.2 KB
	for _, mtu := range []int{MinMTU, 64, DefaultMTU, MaxMTU} {
		frames, err := SplitFrames(7, payload, mtu)
		if err != nil {
			t.Fatalf("SplitFrames(mtu=%d) falhou: %v", mtu, err)
		}
		reasm := NewReassembler()
		var got []byte
		var done bool
		for i, f := range frames {
			if len(f) > mtu-ATTHeaderSize {
				t.Fatalf("mtu=%d frame %d excedeu limite ATT: %d", mtu, i, len(f))
			}
			got, done, err = reasm.Push(f)
			if err != nil {
				t.Fatalf("mtu=%d Push(%d) falhou: %v", mtu, i, err)
			}
			if i < len(frames)-1 && done {
				t.Fatalf("mtu=%d completou cedo no frame %d", mtu, i)
			}
		}
		if !done || !bytes.Equal(got, payload) {
			t.Fatalf("mtu=%d payload remontado diverge (done=%v, len=%d)", mtu, done, len(got))
		}
		if reasm.ActiveCount() != 0 {
			t.Fatalf("esperava 0 transferências ativas após completar, veio %d", reasm.ActiveCount())
		}
	}

	// Pacote fora de ordem é rejeitado.
	frames, _ := SplitFrames(9, bytes.Repeat([]byte("X"), 80), MinMTU)
	reasm := NewReassembler()
	if _, _, err := reasm.Push(frames[0]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reasm.Push(frames[2]); !errors.Is(err, ErrFrameInvalido) {
		t.Fatalf("esperava ErrFrameInvalido para fragmento fora de ordem, veio %v", err)
	}

	// Expiração de transferência incompleta após timeout.
	now := time.Now()
	reasmExp := NewReassembler()
	reasmExp.now = func() time.Time { return now }
	if _, _, err := reasmExp.Push(frames[0]); err != nil {
		t.Fatal(err)
	}
	if reasmExp.ActiveCount() != 1 {
		t.Fatal("esperava 1 transferência ativa")
	}
	now = now.Add(DefaultReassemblyTimeout + time.Second)
	if reasmExp.ActiveCount() != 0 {
		t.Fatal("transferência expirada deveria ter sido limpa")
	}

	// Rejeição de pacote > 32 KiB.
	if _, err := SplitFrames(1, make([]byte, MaxPacketSize+1), DefaultMTU); !errors.Is(err, ErrPacoteGrandeDemais) {
		t.Fatalf("esperava ErrPacoteGrandeDemais, veio %v", err)
	}
}

func TestCodecAssinaturaECriptografia(t *testing.T) {
	keys, err := GenerateBoardKeys()
	if err != nil {
		t.Fatal(err)
	}
	otherKeys, err := GenerateBoardKeys()
	if err != nil {
		t.Fatal(err)
	}

	// 1) VOTO_ENVELOPE: exatamente 87 bytes e E2EE íntegro.
	nonce := randNonce(t)
	vPkt, err := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID:      3,
		Token:        "ab3k", // normaliza para maiúsculas
		Kind:         VoteCandidato,
		VoteeID:      42,
		ReceiptNonce: nonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	vRaw, err := vPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(vRaw) != VotePacketSize {
		t.Fatalf("VOTO_ENVELOPE deve ter %d bytes, teve %d", VotePacketSize, len(vRaw))
	}
	vDec, err := DecodePacket(vRaw)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := OpenVoteEnvelope(keys, vDec)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Token != "AB3K" || opened.Kind != VoteCandidato || opened.VoteeID != 42 || opened.ReceiptNonce != nonce {
		t.Fatalf("voto decriptado inesperado: %+v", opened)
	}
	// Adulteração de 1 bit no ciphertext falha na autenticação Poly1305.
	tampered := append([]byte(nil), vRaw...)
	tampered[len(tampered)-1] ^= 0x01
	tPkt, _ := DecodePacket(tampered)
	if _, err := OpenVoteEnvelope(keys, tPkt); !errors.Is(err, ErrCriptografia) {
		t.Fatalf("esperava ErrCriptografia para envelope adulterado, veio %v", err)
	}
	// Outra Mesa não consegue abrir.
	if _, err := OpenVoteEnvelope(otherKeys, vDec); !errors.Is(err, ErrEleicaoDiferente) {
		t.Fatalf("esperava ErrEleicaoDiferente, veio %v", err)
	}

	// 2) VALIDAR_TOKEN: exatamente 74 bytes.
	tokNonce := randNonce(t)
	tokPkt, err := SealValidarToken(keys.ElectionID, keys.EncPub, ValidarTokenPayload{
		Token:        "PQ7M",
		ReceiptNonce: tokNonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokRaw, err := tokPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(tokRaw) != TokenPacketSize {
		t.Fatalf("VALIDAR_TOKEN deve ter %d bytes, teve %d", TokenPacketSize, len(tokRaw))
	}
	tokDec, err := DecodePacket(tokRaw)
	if err != nil {
		t.Fatal(err)
	}
	tokOpened, err := OpenValidarToken(keys, tokDec)
	if err != nil {
		t.Fatal(err)
	}
	if tokOpened.Token != "PQ7M" || tokOpened.ReceiptNonce != tokNonce {
		t.Fatalf("VALIDAR_TOKEN inesperado: %+v", tokOpened)
	}

	// 3) CEDULA comprimida + assinatura verificada + rejeição com chave errada.
	ced := Cedula{
		RoundID:       3,
		CargoNome:     "Presidente",
		AtribuicaoRef: "Específica UMP, Art. 28",
		Restrito:      false,
		Votaveis: []VotavelBLE{
			{ElectorID: 1, Nome: "Ana Clara Silva", Unidade: "IPB Central"},
			{ElectorID: 2, Nome: "Bruno Souza", Unidade: "IPB Central"},
			{ElectorID: 3, Nome: "Caio Pereira", Unidade: "IPB Jardins"},
		},
	}
	cedPkt, err := ced.MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	cedRaw, err := cedPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	cedDec, err := DecodePacket(cedRaw)
	if err != nil {
		t.Fatal(err)
	}
	cedOut, hash, err := UnmarshalCedula(cedDec.Payload, keys.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	wantHash, _ := ced.CanonicalHash()
	if hash != wantHash || len(cedOut.Votaveis) != 3 {
		t.Fatalf("cédula/hash não batem")
	}
	if _, _, err := UnmarshalCedula(cedDec.Payload, otherKeys.SignPub); !errors.Is(err, ErrAssinaturaInvalida) {
		t.Fatalf("esperava ErrAssinaturaInvalida com chave errada, veio %v", err)
	}

	// 4) ANUNCIO_MESA rejeita chave divergente da fixada no pareamento.
	anPkt, err := (AnuncioMesa{
		StateVer:       1,
		ElectionStatus: StatusEscrutinioAberto,
		EntidadeNome:   "UMP Teste",
		CargoNome:      "Presidente",
		BallotHash:     wantHash,
	}).MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnmarshalAnuncioMesa(anPkt.Payload, &otherKeys.SignPub); !errors.Is(err, ErrChavesDivergentes) {
		t.Fatalf("esperava ErrChavesDivergentes, veio %v", err)
	}

	// 5) PEDIDO_SYNC: 14 + 24 = 38 bytes.
	psRaw, err := (PedidoSync{StateVer: 5, ReceiptsVer: 2, ResultVer: 1}).MarshalPacket(keys.ElectionID).Encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(psRaw) != HeaderSize+PedidoSyncPayloadSize {
		t.Fatalf("PEDIDO_SYNC deve ter %d bytes, teve %d", HeaderSize+PedidoSyncPayloadSize, len(psRaw))
	}
}

func TestMalhaMultiHop_TresNos(t *testing.T) {
	ctx := context.Background()
	st, _, cong, toks, ids := setupEleicaoTeste(t)
	pos, _ := st.Positions(ctx, cong)
	r, err := st.AbrirCargo(ctx, cong, pos[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}

	keys, err := GenerateBoardKeys()
	if err != nil {
		t.Fatal(err)
	}
	broadcasts := 0
	mesa, err := NewBoardEngineForStore(st, keys, func() { broadcasts++ })
	if err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}

	// Topologia: Mesa (A) <-> Relay (B) <-> Delegado (C), usando MTU mínimo (23B)!
	relayB, err := NewRelayNode(keys.SignPub, keys.EncPub)
	if err != nil {
		t.Fatal(err)
	}
	delegadoC, err := NewRelayNode(keys.SignPub, keys.EncPub)
	if err != nil {
		t.Fatal(err)
	}

	// Helper que simula transferência fragmentada por um link GATT com MTU=23.
	sendOverLink := func(raw []byte) []byte {
		frames, err := SplitFrames(1, raw, MinMTU)
		if err != nil {
			t.Fatal(err)
		}
		reasm := NewReassembler()
		var out []byte
		var done bool
		for _, f := range frames {
			out, done, err = reasm.Push(f)
			if err != nil {
				t.Fatal(err)
			}
		}
		if !done {
			t.Fatal("transferência GATT não completou")
		}
		return out
	}

	// 1) A -> B -> C: ANUNCIO_MESA e CEDULA.
	for _, pkt := range [][]byte{mesa.AnuncioPacket(), mesa.CedulaPacket()} {
		relayOut, err := relayB.HandleIncoming(sendOverLink(pkt))
		if err != nil || relayOut == nil {
			t.Fatalf("relay B deveria validar e retransmitir pacote da Mesa: err=%v", err)
		}
		if _, err := delegadoC.HandleIncoming(sendOverLink(relayOut)); err != nil {
			t.Fatalf("delegado C rejeitou pacote retransmitido por B: %v", err)
		}
	}

	// Um atacante injeta CEDULA forjada em B -> B rejeita e não retransmite.
	fakeKeys, _ := GenerateBoardKeys()
	fakeCed, _ := (Cedula{RoundID: uint32(r.ID), CargoNome: "Falso"}).MarshalSigned(fakeKeys)
	fakeCed.Header.ElectionID = keys.ElectionID // tenta disfarçar com o mesmo election_id
	fakeRaw, _ := fakeCed.Encode()
	if relayOut, err := relayB.HandleIncoming(fakeRaw); err == nil || relayOut != nil {
		t.Fatalf("relay B deveria rejeitar cédula forjada, mas retornou err=%v relay=%dB", err, len(relayOut))
	}

	// 2) C cifra seu voto e envia C -> B -> A.
	nonce := randNonce(t)
	votePkt, err := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID:      uint32(r.ID),
		Token:        toks["Ana"],
		Kind:         VoteCandidato,
		VoteeID:      uint32(ids["Bruno"]),
		ReceiptNonce: nonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	voteRaw, _ := votePkt.Encode()

	relayVote, err := relayB.HandleIncoming(sendOverLink(voteRaw))
	if err != nil || relayVote == nil {
		t.Fatalf("relay B deveria repassar VOTO_ENVELOPE: err=%v", err)
	}
	if relayB.VoteBuf.Len() != 1 {
		t.Fatalf("relay B deveria guardar o voto no store-and-forward, len=%d", relayB.VoteBuf.Len())
	}
	// Reenvio duplicado com mesmo packet_id é ignorado pelo DedupeCache de B.
	if dupOut, err := relayB.HandleIncoming(voteRaw); err != nil || dupOut != nil {
		t.Fatalf("duplicata deveria ser descartada em B: err=%v out=%v", err, dupOut)
	}

	// A (Mesa) ingere o voto retransmitido por B.
	ing, err := mesa.IngestPacket(ctx, sendOverLink(relayVote))
	if err != nil {
		t.Fatalf("Mesa falhou ao ingerir voto: %v", err)
	}
	if ing.Status != ReceiptAceito || !ing.NewVote {
		t.Fatalf("esperava ACEITO+NewVote, veio %+v", ing)
	}
	if broadcasts != 1 {
		t.Fatalf("esperava 1 broadcast para o Telão web, veio %d", broadcasts)
	}

	// 3) A -> B -> C: RECIBOS assinado confirma o voto de C.
	recRaw := mesa.RecibosPacket(uint32(r.ID))
	relayRec, err := relayB.HandleIncoming(sendOverLink(recRaw))
	if err != nil || relayRec == nil {
		t.Fatalf("relay B deveria repassar RECIBOS: err=%v", err)
	}
	if _, err := delegadoC.HandleIncoming(sendOverLink(relayRec)); err != nil {
		t.Fatal(err)
	}
	stRec, found := delegadoC.LookupRecibo(uint32(r.ID), nonce)
	if !found || stRec != ReceiptAceito {
		t.Fatalf("delegado C esperava recibo ACEITO, veio found=%v status=%d", found, stRec)
	}

	// 4) Nó D entra tarde e sincroniza via PEDIDO_SYNC diretamente com relay B.
	delegadoD, _ := NewRelayNode(keys.SignPub, keys.EncPub)
	syncRaw, _ := delegadoD.MakeSyncPacket()
	syncPkt, _ := DecodePacket(syncRaw)
	ps, _ := UnmarshalPedidoSync(syncPkt.Payload)
	missing := relayB.RespondToSync(ps)
	if len(missing) < 3 {
		t.Fatalf("esperava ao menos ANUNCIO+CEDULA+RECIBOS no sync via B, veio %d pacotes", len(missing))
	}
	for _, m := range missing {
		if _, err := delegadoD.HandleIncoming(m); err != nil {
			t.Fatalf("delegado D rejeitou pacote do sync: %v", err)
		}
	}
	if an, ok := delegadoD.Anuncio(); !ok || an.RoundID != uint32(r.ID) {
		t.Fatalf("delegado D não convergiu estado via B: ok=%v an=%+v", ok, an)
	}
}

func TestBoardEngine_FluxoCompletoECoexistenciaWeb(t *testing.T) {
	ctx := context.Background()
	st, _, cong, toks, ids := setupEleicaoTeste(t)
	keys, _ := GenerateBoardKeys()

	broadcasts := 0
	mesa, err := NewBoardEngineForStore(st, keys, func() { broadcasts++ })
	if err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}

	// Antes de abrir escrutínio: VALIDAR_TOKEN funciona (válido e inválido).
	tokOkNonce := randNonce(t)
	tokOkPkt, _ := SealValidarToken(keys.ElectionID, keys.EncPub, ValidarTokenPayload{
		Token: toks["Ana"], ReceiptNonce: tokOkNonce,
	})
	tokOkRaw, _ := tokOkPkt.Encode()
	resTok, err := mesa.IngestPacket(ctx, tokOkRaw)
	if err != nil || resTok.Status != ReceiptAceito {
		t.Fatalf("VALIDAR_TOKEN válido deveria retornar ACEITO, veio err=%v res=%+v", err, resTok)
	}

	tokBadNonce := randNonce(t)
	tokBadPkt, _ := SealValidarToken(keys.ElectionID, keys.EncPub, ValidarTokenPayload{
		Token: "ZZZZ", ReceiptNonce: tokBadNonce,
	})
	tokBadRaw, _ := tokBadPkt.Encode()
	resBad, err := mesa.IngestPacket(ctx, tokBadRaw)
	if err != nil || resBad.Status != ReceiptTokenInvalido {
		t.Fatalf("VALIDAR_TOKEN inválido deveria retornar TOKEN_INVALIDO, veio err=%v res=%+v", err, resBad)
	}

	// Abre 1º escrutínio de Presidente.
	pos, _ := st.Positions(ctx, cong)
	r, err := st.AbrirCargo(ctx, cong, pos[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}
	// ADR-0001: sem RESULTADO enquanto aberto.
	if mesa.ResultadoPacket() != nil {
		t.Fatal("ADR-0001 violado: RESULTADO não pode existir com escrutínio aberto")
	}

	// 1) Ana vota pelo Web/LAN diretamente no Store.
	if err := st.CastVote(ctx, r.ID, toks["Ana"], "candidato", ids["Bruno"]); err != nil {
		t.Fatal(err)
	}
	// Se Ana tentar votar novamente via BLE → JA_VOTOU.
	anaBLE, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Ana"], Kind: VoteBranco, ReceiptNonce: randNonce(t),
	})
	anaBLERaw, _ := anaBLE.Encode()
	ingAna, err := mesa.IngestPacket(ctx, anaBLERaw)
	if err != nil || ingAna.Status != ReceiptJaVotou || ingAna.NewVote {
		t.Fatalf("voto duplo Web->BLE deveria dar JA_VOTOU, veio err=%v ing=%+v", err, ingAna)
	}

	// 2) Caio vota pelo BLE (para Bruno) e retransmite com nova chave efêmera e MESMO receipt_nonce.
	caioNonce := randNonce(t)
	caioV1, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Caio"], Kind: VoteCandidato, VoteeID: uint32(ids["Bruno"]), ReceiptNonce: caioNonce,
	})
	caioV1Raw, _ := caioV1.Encode()
	ing1, err := mesa.IngestPacket(ctx, caioV1Raw)
	if err != nil || ing1.Status != ReceiptAceito || !ing1.NewVote {
		t.Fatalf("voto de Caio falhou: err=%v ing=%+v", err, ing1)
	}
	// Retransmissão idempotente (nova chave efêmera -> novo packet_id, mesmo receipt_nonce).
	caioRetry, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Caio"], Kind: VoteCandidato, VoteeID: uint32(ids["Bruno"]), ReceiptNonce: caioNonce,
	})
	caioRetryRaw, _ := caioRetry.Encode()
	ingRetry, err := mesa.IngestPacket(ctx, caioRetryRaw)
	if err != nil || ingRetry.Status != ReceiptAceito || ingRetry.NewVote {
		t.Fatalf("retry idempotente deveria retornar ACEITO sem NewVote, veio err=%v ing=%+v", err, ingRetry)
	}
	// Tentativa de voto duplo de Caio (mesmo token, OUTRO receipt_nonce) -> JA_VOTOU.
	caioDup, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Caio"], Kind: VoteNulo, ReceiptNonce: randNonce(t),
	})
	caioDupRaw, _ := caioDup.Encode()
	ingDup, err := mesa.IngestPacket(ctx, caioDupRaw)
	if err != nil || ingDup.Status != ReceiptJaVotou {
		t.Fatalf("voto duplo BLE->BLE deveria dar JA_VOTOU, veio err=%v ing=%+v", err, ingDup)
	}
	// Se Caio tentar votar pelo Web/LAN -> ErrAlreadyVoted.
	if err := st.CastVote(ctx, r.ID, toks["Caio"], "nulo", 0); !errors.Is(err, store.ErrAlreadyVoted) {
		t.Fatalf("voto duplo BLE->Web deveria dar ErrAlreadyVoted, veio %v", err)
	}

	// 3) Dora vota via Fallback QR Code (para Bruno → 3 votos de 3 → eleito!).
	doraPkt, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Dora"], Kind: VoteCandidato, VoteeID: uint32(ids["Bruno"]), ReceiptNonce: randNonce(t),
	})
	doraRaw, _ := doraPkt.Encode()
	qr, err := EncodeVoteQR(doraRaw)
	if err != nil {
		t.Fatal(err)
	}
	ingQR, err := mesa.IngestVoteQR(ctx, qr)
	if err != nil || ingQR.Status != ReceiptAceito || !ingQR.NewVote {
		t.Fatalf("fallback QR falhou: err=%v ing=%+v", err, ingQR)
	}

	// 4) Elias vota em candidato inexistente -> VOTADO_INVALIDO.
	eliasBad, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Elias"], Kind: VoteCandidato, VoteeID: 999999, ReceiptNonce: randNonce(t),
	})
	eliasBadRaw, _ := eliasBad.Encode()
	ingBadVotee, err := mesa.IngestPacket(ctx, eliasBadRaw)
	if err != nil || ingBadVotee.Status != ReceiptVotadoInvalido {
		t.Fatalf("esperava VOTADO_INVALIDO, veio err=%v ing=%+v", err, ingBadVotee)
	}

	if broadcasts != 2 { // Caio + Dora (Ana foi direto no Store)
		t.Fatalf("esperava 2 broadcasts via BLE, veio %d", broadcasts)
	}

	// 5) Encerra escrutínio -> RESULTADO publicado com Bruno eleito (3/3 votos).
	if _, err := st.EncerrarEscrutinio(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}
	resRaw := mesa.ResultadoPacket()
	if resRaw == nil {
		t.Fatal("esperava RESULTADO publicado após encerrar escrutínio")
	}
	resPkt, err := DecodePacket(resRaw)
	if err != nil {
		t.Fatal(err)
	}
	resDec, err := UnmarshalResultado(resPkt.Payload, keys.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	if resDec.Depositados != 3 || resDec.EleitoID != uint32(ids["Bruno"]) || resDec.Limiar != 2 {
		t.Fatalf("resultado BLE inesperado: %+v", resDec)
	}

	// 6) Desfazer pelo Histórico (ADR-0006): state_ver NUNCA recua!
	anBeforeUndoPkt, _ := DecodePacket(mesa.AnuncioPacket())
	anBeforeUndo, _ := UnmarshalAnuncioMesa(anBeforeUndoPkt.Payload, &keys.SignPub)
	if err := st.UndoLast(ctx); err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}
	anAfterUndoPkt, _ := DecodePacket(mesa.AnuncioPacket())
	anAfterUndo, _ := UnmarshalAnuncioMesa(anAfterUndoPkt.Payload, &keys.SignPub)
	if anAfterUndo.StateVer <= anBeforeUndo.StateVer {
		t.Fatalf("state_ver deveria sempre crescer após Desfazer: antes=%d depois=%d",
			anBeforeUndo.StateVer, anAfterUndo.StateVer)
	}
	if anAfterUndo.ElectionStatus != StatusEscrutinioAberto {
		t.Fatalf("após desfazer encerramento, escrutínio deveria reabrir: status=%d", anAfterUndo.ElectionStatus)
	}
}
