package bleproto

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var updateVectors = flag.Bool("update-vectors", false, "regera testdata/vectors_v1.json")

// VectorSuiteV1 é o contrato determinístico compartilhado entre Go, Kotlin
// (Android) e Swift (iOS) para validar paridade bit-a-bit do protocolo BLE v1.
type VectorSuiteV1 struct {
	ProtocolVersion uint8 `json:"protocol_version"`
	UUIDs           struct {
		Service string `json:"service"`
		CharTX  string `json:"char_tx"`
		CharRX  string `json:"char_rx"`
	} `json:"uuids"`
	Board struct {
		SignSeedHex   string `json:"sign_seed_hex"`
		SignPubHex    string `json:"sign_pub_hex"`
		EncSeedHex    string `json:"enc_seed_hex"`
		EncPubHex     string `json:"enc_pub_hex"`
		ElectionIDHex string `json:"election_id_hex"`
		SAS           string `json:"sas"`
		LocalName     string `json:"local_name"`
		PairingURI    string `json:"pairing_uri"`
	} `json:"board"`
	AnuncioMesa struct {
		PacketHex string `json:"packet_hex"`
	} `json:"anuncio_mesa"`
	Cedula struct {
		BallotHashHex string   `json:"ballot_hash_hex"`
		PacketHex     string   `json:"packet_hex"`
		FramesMTU23   []string `json:"frames_mtu23_hex"`
		FramesMTU185  []string `json:"frames_mtu185_hex"`
	} `json:"cedula"`
	VotoEnvelope struct {
		RoundID         uint32 `json:"round_id"`
		Token           string `json:"token"`
		Kind            uint8  `json:"kind"`
		VoteeID         uint32 `json:"votee_id"`
		ReceiptNonceHex string `json:"receipt_nonce_hex"`
		ReceiptIDHex    string `json:"receipt_id_hex"`
		EphSeedHex      string `json:"ephemeral_seed_hex"`
		PacketHex       string `json:"packet_hex"`
		QRString        string `json:"qr_string"`
	} `json:"voto_envelope"`
	ValidarToken struct {
		Token           string `json:"token"`
		ReceiptNonceHex string `json:"receipt_nonce_hex"`
		ReceiptIDHex    string `json:"receipt_id_hex"`
		EphSeedHex      string `json:"ephemeral_seed_hex"`
		PacketHex       string `json:"packet_hex"`
	} `json:"validar_token"`
	Recibos struct {
		PacketHex string `json:"packet_hex"`
	} `json:"recibos"`
	Resultado struct {
		PacketHex string `json:"packet_hex"`
	} `json:"resultado"`
	PedidoSync struct {
		PacketHex string `json:"packet_hex"`
	} `json:"pedido_sync"`
	SolicitacaoAcesso struct {
		ElectorID      uint32 `json:"elector_id"`
		ReplySeedHex   string `json:"reply_seed_hex"`
		ReplyPubHex    string `json:"reply_pub_hex"`
		PedidoNonceHex string `json:"pedido_nonce_hex"`
		PedidoIDHex    string `json:"pedido_id_hex"`
		EphSeedHex     string `json:"ephemeral_seed_hex"`
		PacketHex      string `json:"packet_hex"`
	} `json:"solicitacao_acesso"`
	RespostaSolicitacao struct {
		Seq        uint32 `json:"seq"`
		Token      string `json:"token"`
		EphSeedHex string `json:"ephemeral_seed_hex"`
		PacketHex  string `json:"packet_hex"`
	} `json:"resposta_solicitacao"`
	Rol struct {
		PacketHex string `json:"packet_hex"`
	} `json:"rol"`
	SolicitacaoForaDoRol struct {
		Nome           string `json:"nome"`
		Unidade        string `json:"unidade"`
		Nascimento     string `json:"nascimento"`
		Nato           bool   `json:"nato"`
		PedidoNonceHex string `json:"pedido_nonce_hex"`
		EphSeedHex     string `json:"ephemeral_seed_hex"`
		PacketHex      string `json:"packet_hex"`
	} `json:"solicitacao_fora_do_rol"`
}

func buildCanonicalVectors(t *testing.T) VectorSuiteV1 {
	t.Helper()
	var signSeed, encSeed, voteEphSeed, tokEphSeed, solEphSeed, replySeed, respEphSeed [32]byte
	for i := 0; i < 32; i++ {
		signSeed[i] = byte(0x10 + i)
		encSeed[i] = byte(0x40 + i)
		voteEphSeed[i] = byte(0x70 + i)
		tokEphSeed[i] = byte(0xA0 + i)
		solEphSeed[i] = byte(0xC0 + i)
		replySeed[i] = byte(0xD0 + i)
		respEphSeed[i] = byte(0x20 + i)
	}
	keys, err := BoardKeysFromSeeds(signSeed, encSeed)
	if err != nil {
		t.Fatal(err)
	}

	var v VectorSuiteV1
	v.ProtocolVersion = ProtocolVersion
	v.UUIDs.Service = ServiceUUID
	v.UUIDs.CharTX = CharTXUUID
	v.UUIDs.CharRX = CharRXUUID

	v.Board.SignSeedHex = hex.EncodeToString(signSeed[:])
	v.Board.SignPubHex = hex.EncodeToString(keys.SignPub[:])
	v.Board.EncSeedHex = hex.EncodeToString(encSeed[:])
	v.Board.EncPubHex = hex.EncodeToString(keys.EncPub[:])
	v.Board.ElectionIDHex = hex.EncodeToString(keys.ElectionID[:])
	v.Board.SAS = FormatSAS(keys.SAS)
	v.Board.LocalName = keys.LocalName()
	v.Board.PairingURI = keys.PairingURI()

	// CEDULA
	ced := Cedula{
		RoundID:       1,
		CargoNome:     "Presidente",
		AtribuicaoRef: "Específica UMP, Art. 28",
		Restrito:      false,
		Votaveis: []VotavelBLE{
			{ElectorID: 1, Nome: "Ana Clara", Unidade: "IPB Central"},
			{ElectorID: 2, Nome: "Bruno Souza", Unidade: "IPB Jardins"},
		},
	}
	ballotHash, err := ced.CanonicalHash()
	if err != nil {
		t.Fatal(err)
	}
	cedPkt, err := ced.MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	cedRaw, err := cedPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.Cedula.BallotHashHex = hex.EncodeToString(ballotHash[:])
	v.Cedula.PacketHex = hex.EncodeToString(cedRaw)

	f23, err := SplitFrames(1, cedRaw, MinMTU)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range f23 {
		v.Cedula.FramesMTU23 = append(v.Cedula.FramesMTU23, hex.EncodeToString(f))
	}
	f185, err := SplitFrames(2, cedRaw, DefaultMTU)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range f185 {
		v.Cedula.FramesMTU185 = append(v.Cedula.FramesMTU185, hex.EncodeToString(f))
	}

	// ANUNCIO_MESA
	anPkt, err := (AnuncioMesa{
		StateVer:          4,
		ElectionStatus:    StatusEscrutinioAberto,
		AberturaDeclarada: true,
		RoundID:           1,
		EscrutinioNum:     1,
		VotaramCount:      12,
		PresentesCount:    30,
		BallotHash:        ballotHash,
		ReceiptsVer:       3,
		ResultVer:         0,
		EntidadeNome:      "Federação de UMPs do PRNT",
		CargoNome:         "Presidente",
	}).MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	anRaw, err := anPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.AnuncioMesa.PacketHex = hex.EncodeToString(anRaw)

	// VOTO_ENVELOPE
	voteNonce := [8]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	voteRID := ReceiptID(voteNonce)
	votePkt, err := SealVoteEnvelopeDeterministic(keys.ElectionID, keys.EncPub, voteEphSeed, VotoPayload{
		RoundID:      1,
		Token:        "K7M9",
		Kind:         VoteCandidato,
		VoteeID:      2,
		ReceiptNonce: voteNonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	voteRaw, err := votePkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	qr, err := EncodeVoteQR(voteRaw)
	if err != nil {
		t.Fatal(err)
	}
	v.VotoEnvelope.RoundID = 1
	v.VotoEnvelope.Token = "K7M9"
	v.VotoEnvelope.Kind = VoteCandidato
	v.VotoEnvelope.VoteeID = 2
	v.VotoEnvelope.ReceiptNonceHex = hex.EncodeToString(voteNonce[:])
	v.VotoEnvelope.ReceiptIDHex = hex.EncodeToString(voteRID[:])
	v.VotoEnvelope.EphSeedHex = hex.EncodeToString(voteEphSeed[:])
	v.VotoEnvelope.PacketHex = hex.EncodeToString(voteRaw)
	v.VotoEnvelope.QRString = qr

	// VALIDAR_TOKEN
	tokNonce := [8]byte{0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18}
	tokRID := ReceiptID(tokNonce)
	tokPkt, err := SealValidarTokenDeterministic(keys.ElectionID, keys.EncPub, tokEphSeed, ValidarTokenPayload{
		Token:        "K7M9",
		ReceiptNonce: tokNonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokRaw, err := tokPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.ValidarToken.Token = "K7M9"
	v.ValidarToken.ReceiptNonceHex = hex.EncodeToString(tokNonce[:])
	v.ValidarToken.ReceiptIDHex = hex.EncodeToString(tokRID[:])
	v.ValidarToken.EphSeedHex = hex.EncodeToString(tokEphSeed[:])
	v.ValidarToken.PacketHex = hex.EncodeToString(tokRaw)

	// RECIBOS
	recPkt, err := (Recibos{
		RoundID:     1,
		ReceiptsVer: 3,
		Entries: []ReciboEntry{
			{ReceiptID: voteRID, Status: ReceiptAceito},
		},
	}).MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	recRaw, err := recPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.Recibos.PacketHex = hex.EncodeToString(recRaw)

	// RESULTADO
	resPkt, err := (Resultado{
		RoundID:        1,
		ResultVer:      1,
		CargoNome:      "Presidente",
		EscrutinioNum:  1,
		Presentes:      30,
		Depositados:    28,
		Limiar:         15,
		Brancos:        1,
		Nulos:          0,
		Abstencoes:     2,
		EleitoID:       2,
		DesempateIdade: false,
		Linhas: []ResultadoLinha{
			{ElectorID: 2, Nome: "Bruno Souza", Unidade: "IPB Jardins", Votos: 18},
			{ElectorID: 1, Nome: "Ana Clara", Unidade: "IPB Central", Votos: 9},
		},
	}).MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	resRaw, err := resPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.Resultado.PacketHex = hex.EncodeToString(resRaw)

	// PEDIDO_SYNC
	var prefix [4]byte
	copy(prefix[:], ballotHash[:4])
	psRaw, err := (PedidoSync{
		NodeEphemeralID:  [8]byte{0xAA, 0xBB, 0xCC, 0xDD, 0x01, 0x02, 0x03, 0x04},
		StateVer:         4,
		BallotHashPrefix: prefix,
		ReceiptsVer:      3,
		ResultVer:        1,
	}).MarshalPacket(keys.ElectionID).Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.PedidoSync.PacketHex = hex.EncodeToString(psRaw)

	// SOLICITACAO_ACESSO
	replyPriv, err := ecdh.X25519().NewPrivateKey(replySeed[:])
	if err != nil {
		t.Fatal(err)
	}
	var replyPub [32]byte
	copy(replyPub[:], replyPriv.PublicKey().Bytes())
	pedNonce := [8]byte{0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28}
	pid := PedidoID(pedNonce)
	solPkt, err := SealSolicitacaoAcessoDeterministic(keys.ElectionID, keys.EncPub, solEphSeed, SolicitacaoAcessoPayload{
		ElectorID:   3,
		ReplyPub:    replyPub,
		PedidoNonce: pedNonce,
	})
	if err != nil {
		t.Fatal(err)
	}
	solRaw, err := solPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.SolicitacaoAcesso.ElectorID = 3
	v.SolicitacaoAcesso.ReplySeedHex = hex.EncodeToString(replySeed[:])
	v.SolicitacaoAcesso.ReplyPubHex = hex.EncodeToString(replyPub[:])
	v.SolicitacaoAcesso.PedidoNonceHex = hex.EncodeToString(pedNonce[:])
	v.SolicitacaoAcesso.PedidoIDHex = hex.EncodeToString(pid[:])
	v.SolicitacaoAcesso.EphSeedHex = hex.EncodeToString(solEphSeed[:])
	v.SolicitacaoAcesso.PacketHex = hex.EncodeToString(solRaw)

	// RESPOSTA_SOLICITACAO (aprovada, Token selado para reply_pub)
	resp, err := RespostaAprovadaDeterministic(keys.ElectionID, pid, 2, replyPub, "K7M9", respEphSeed)
	if err != nil {
		t.Fatal(err)
	}
	respPkt, err := resp.MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	respRaw, err := respPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.RespostaSolicitacao.Seq = 2
	v.RespostaSolicitacao.Token = "K7M9"
	v.RespostaSolicitacao.EphSeedHex = hex.EncodeToString(respEphSeed[:])
	v.RespostaSolicitacao.PacketHex = hex.EncodeToString(respRaw)

	// ROL
	rolPkt, err := (Rol{RolVer: 1, Nomes: []VotavelBLE{
		{ElectorID: 3, Nome: "Caio Pereira", Unidade: "IPB Central"},
		{ElectorID: 4, Nome: "Dora Mendes", Unidade: "IPB Jardins"},
	}}).MarshalSigned(keys)
	if err != nil {
		t.Fatal(err)
	}
	rolRaw, err := rolPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.Rol.PacketHex = hex.EncodeToString(rolRaw)

	// SOLICITACAO_ACESSO tipo 2 (fora do rol), mesma reply_pub e semente efêmera.
	foraNonce := [8]byte{0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38}
	fora := PedidoForaDoRol{Nome: "Júlia Araújo", Unidade: "UMP Água Viva", Nascimento: "2002-03-04"}
	foraPkt, err := SealSolicitacaoAcessoDeterministic(keys.ElectionID, keys.EncPub, solEphSeed, SolicitacaoAcessoPayload{
		ReplyPub:    replyPub,
		PedidoNonce: foraNonce,
		ForaDoRol:   &fora,
	})
	if err != nil {
		t.Fatal(err)
	}
	foraRaw, err := foraPkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	v.SolicitacaoForaDoRol.Nome = fora.Nome
	v.SolicitacaoForaDoRol.Unidade = fora.Unidade
	v.SolicitacaoForaDoRol.Nascimento = fora.Nascimento
	v.SolicitacaoForaDoRol.Nato = fora.Nato
	v.SolicitacaoForaDoRol.PedidoNonceHex = hex.EncodeToString(foraNonce[:])
	v.SolicitacaoForaDoRol.EphSeedHex = hex.EncodeToString(solEphSeed[:])
	v.SolicitacaoForaDoRol.PacketHex = hex.EncodeToString(foraRaw)

	return v
}

func TestVetoresCruzadosV1(t *testing.T) {
	want := buildCanonicalVectors(t)
	path := filepath.Join("testdata", "vectors_v1.json")

	if *updateVectors {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := json.MarshalIndent(want, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, '\n')
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("atualizou %s (%d bytes)", path, len(b))
		return
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("leia %s (rode `go test ./internal/bleproto -update-vectors` se precisar gerar): %v", path, err)
	}
	var got VectorSuiteV1
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}

	// Compara geração determinística bit-a-bit contra o arquivo versionado.
	// Obs.: `RESULTADO` usa raw deflate (RFC 1951), cujo bloco final pode variar
	// entre versões de Go (ex.: Go 1.26 vs Go 1.27) preservando o mesmo payload
	// descomprimido e assinatura Ed25519 — por isso validamos seu cabeçalho e
	// payload canônico descomprimido separadamente logo abaixo.
	wantCmp, gotCmp := want, got
	wantCmp.Resultado.PacketHex = ""
	gotCmp.Resultado.PacketHex = ""
	wantCmp.Rol.PacketHex = "" // ROL também usa raw deflate (ver acima)
	gotCmp.Rol.PacketHex = ""
	wantJSON, _ := json.Marshal(wantCmp)
	gotJSON, _ := json.Marshal(gotCmp)
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Fatalf("regressão nos vetores cruzados de %s — quebrou compatibilidade binária com Kotlin/Swift!", path)
	}

	wantResRaw, err := hex.DecodeString(want.Resultado.PacketHex)
	if err != nil {
		t.Fatal(err)
	}
	gotResRaw, err := hex.DecodeString(got.Resultado.PacketHex)
	if err != nil {
		t.Fatal(err)
	}
	wantResPkt, err := DecodePacket(wantResRaw)
	if err != nil {
		t.Fatal(err)
	}
	gotResPkt, err := DecodePacket(gotResRaw)
	if err != nil {
		t.Fatalf("DecodePacket(RESULTADO do vetor) falhou: %v", err)
	}
	if wantResPkt.Header != gotResPkt.Header || !bytes.Equal(wantResPkt.Payload, gotResPkt.Payload) {
		t.Fatalf("regressão no payload canônico descomprimido de RESULTADO em %s!", path)
	}
	for _, par := range [][2]string{{want.Rol.PacketHex, got.Rol.PacketHex}} {
		wr, _ := hex.DecodeString(par[0])
		gr, _ := hex.DecodeString(par[1])
		wp, err1 := DecodePacket(wr)
		gp, err2 := DecodePacket(gr)
		if err1 != nil || err2 != nil || wp.Header != gp.Header || !bytes.Equal(wp.Payload, gp.Payload) {
			t.Fatalf("regressão no payload canônico descomprimido de ROL em %s!", path)
		}
	}

	// Re-decodifica e verifica assinaturas/cifras carregadas do JSON.
	signSeed, _ := hex.DecodeString(got.Board.SignSeedHex)
	encSeed, _ := hex.DecodeString(got.Board.EncSeedHex)
	var ss, es [32]byte
	copy(ss[:], signSeed)
	copy(es[:], encSeed)
	keys, err := BoardKeysFromSeeds(ss, es)
	if err != nil {
		t.Fatal(err)
	}

	// Remonta CEDULA pelos frames MTU=23 e valida assinatura + ballot_hash.
	reasm := NewReassembler()
	var cedBytes []byte
	for _, fh := range got.Cedula.FramesMTU23 {
		fb, _ := hex.DecodeString(fh)
		out, done, err := reasm.Push(fb)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			cedBytes = out
		}
	}
	cedPkt, err := DecodePacket(cedBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, hash, err := UnmarshalCedula(cedPkt.Payload, keys.SignPub); err != nil || hex.EncodeToString(hash[:]) != got.Cedula.BallotHashHex {
		t.Fatalf("CEDULA remontada inválida: err=%v", err)
	}

	// Decripta VOTO_ENVELOPE vindo do QR string.
	qrRaw, err := DecodeVoteQR(got.VotoEnvelope.QRString)
	if err != nil {
		t.Fatal(err)
	}
	vPkt, err := DecodePacket(qrRaw)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := OpenVoteEnvelope(keys, vPkt)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Token != got.VotoEnvelope.Token || opened.VoteeID != got.VotoEnvelope.VoteeID {
		t.Fatalf("voto do vetor diverge: %+v", opened)
	}

	// Mesa abre a SOLICITACAO_ACESSO; quem pediu abre o Token da resposta.
	solRaw, _ := hex.DecodeString(got.SolicitacaoAcesso.PacketHex)
	solPkt, err := DecodePacket(solRaw)
	if err != nil {
		t.Fatal(err)
	}
	ped, err := OpenSolicitacaoAcesso(keys, solPkt)
	pedID := PedidoID(ped.PedidoNonce)
	if err != nil || ped.ElectorID != got.SolicitacaoAcesso.ElectorID ||
		hex.EncodeToString(pedID[:]) != got.SolicitacaoAcesso.PedidoIDHex {
		t.Fatalf("SOLICITACAO_ACESSO do vetor diverge: %+v err=%v", ped, err)
	}
	foraRaw, _ := hex.DecodeString(got.SolicitacaoForaDoRol.PacketHex)
	foraPkt, err := DecodePacket(foraRaw)
	if err != nil {
		t.Fatal(err)
	}
	fora, err := OpenSolicitacaoAcesso(keys, foraPkt)
	if err != nil || fora.ForaDoRol == nil || fora.ForaDoRol.Nome != got.SolicitacaoForaDoRol.Nome ||
		fora.ForaDoRol.Unidade != got.SolicitacaoForaDoRol.Unidade ||
		fora.ForaDoRol.Nascimento != got.SolicitacaoForaDoRol.Nascimento ||
		fora.ForaDoRol.Nato != got.SolicitacaoForaDoRol.Nato {
		t.Fatalf("SOLICITACAO_ACESSO fora do rol do vetor diverge: %+v err=%v", fora, err)
	}
	respRaw, _ := hex.DecodeString(got.RespostaSolicitacao.PacketHex)
	respPkt, err := DecodePacket(respRaw)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := UnmarshalRespostaSolicitacao(respPkt.Payload, keys.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := hex.DecodeString(got.SolicitacaoAcesso.ReplySeedHex)
	replyPriv, err := ecdh.X25519().NewPrivateKey(rs)
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := resp.AbrirToken(replyPriv, keys.ElectionID); err != nil || tok != got.RespostaSolicitacao.Token {
		t.Fatalf("Token selado do vetor não abriu: tok=%q err=%v", tok, err)
	}
}
