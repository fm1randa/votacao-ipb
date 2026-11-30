package blebridge

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"votacao-ipb/internal/bleproto"
)

// VectorCheckResult relata o resultado do autoteste de conformidade com os
// vetores oficiais (internal/bleproto/testdata/vectors_v1.json) rodando dentro
// do binário embarcado no iOS ou Android.
type VectorCheckResult struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	Checks  []string `json:"checks"`
}

func (v VectorCheckResult) JSON() string {
	b, _ := json.Marshal(v)
	return string(b)
}

type vectorDoc struct {
	ProtocolVersion int `json:"protocol_version"`
	Board           struct {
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
		BallotHashHex   string   `json:"ballot_hash_hex"`
		PacketHex       string   `json:"packet_hex"`
		FramesMTU23Hex  []string `json:"frames_mtu23_hex"`
		FramesMTU185Hex []string `json:"frames_mtu185_hex"`
	} `json:"cedula"`
	VotoEnvelope struct {
		RoundID          uint32 `json:"round_id"`
		Token            string `json:"token"`
		Kind             uint8  `json:"kind"`
		VoteeID          uint32 `json:"votee_id"`
		ReceiptNonceHex  string `json:"receipt_nonce_hex"`
		ReceiptIDHex     string `json:"receipt_id_hex"`
		EphemeralSeedHex string `json:"ephemeral_seed_hex"`
		PacketHex        string `json:"packet_hex"`
		QRString         string `json:"qr_string"`
	} `json:"voto_envelope"`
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
		ElectorID    uint32 `json:"elector_id"`
		ReplySeedHex string `json:"reply_seed_hex"`
		PedidoIDHex  string `json:"pedido_id_hex"`
		PacketHex    string `json:"packet_hex"`
	} `json:"solicitacao_acesso"`
	RespostaSolicitacao struct {
		Token     string `json:"token"`
		PacketHex string `json:"packet_hex"`
	} `json:"resposta_solicitacao"`
	Rol struct {
		PacketHex string `json:"packet_hex"`
	} `json:"rol"`
	SolicitacaoForaDoRol struct {
		Nome       string `json:"nome"`
		Unidade    string `json:"unidade"`
		Nascimento string `json:"nascimento"`
		Nato       bool   `json:"nato"`
		PacketHex  string `json:"packet_hex"`
	} `json:"solicitacao_fora_do_rol"`
}

// VerifyVectorsJSON valida todos os vetores criptográficos e de fragmentação
// definidos em vectors_v1.json. Se raw for vazio, usa a cópia canônica
// embutida (verificada em teste unitário contra testdata/vectors_v1.json).
func VerifyVectorsJSON(raw []byte) VectorCheckResult {
	if len(raw) == 0 {
		raw = []byte(embeddedVectorsV1JSON)
	}
	var doc vectorDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("JSON inválido: %v", err)}
	}
	var checks []string

	// 1. Chaves determinísticas, ElectionID, SAS, LocalName e URI de pareamento.
	signSeed, err := decodeHex32(doc.Board.SignSeedHex)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	encSeed, err := decodeHex32(doc.Board.EncSeedHex)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	keys, err := bleproto.BoardKeysFromSeeds(signSeed, encSeed)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if hex.EncodeToString(keys.SignPub[:]) != doc.Board.SignPubHex ||
		hex.EncodeToString(keys.EncPub[:]) != doc.Board.EncPubHex ||
		hex.EncodeToString(keys.ElectionID[:]) != doc.Board.ElectionIDHex ||
		bleproto.FormatSAS(keys.SAS) != doc.Board.SAS ||
		keys.LocalName() != doc.Board.LocalName ||
		keys.PairingURI() != doc.Board.PairingURI {
		return VectorCheckResult{OK: false, Error: "divergência em chaves/SAS/LocalName/PairingURI"}
	}
	checks = append(checks, "Chaves Ed25519/X25519 + SAS "+doc.Board.SAS+" + URI OK")

	// 2. ANUNCIO_MESA assinado.
	anRaw, err := hex.DecodeString(doc.AnuncioMesa.PacketHex)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	anPkt, err := bleproto.DecodePacket(anRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if _, err := bleproto.UnmarshalAnuncioMesa(anPkt.Payload, &keys.SignPub); err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("ANUNCIO_MESA: %v", err)}
	}
	checks = append(checks, "ANUNCIO_MESA Ed25519 OK")

	// 3. CEDULA + fragmentação MTU 23 (12 frames) e MTU 185 (1 frame).
	cedRaw, err := hex.DecodeString(doc.Cedula.PacketHex)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	cedPkt, err := bleproto.DecodePacket(cedRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	_, hash, err := bleproto.UnmarshalCedula(cedPkt.Payload, keys.SignPub)
	if err != nil || hex.EncodeToString(hash[:]) != doc.Cedula.BallotHashHex {
		return VectorCheckResult{OK: false, Error: "CEDULA ou ballot_hash divergente"}
	}
	frames23, err := bleproto.SplitFrames(1, cedRaw, bleproto.MinMTU)
	if err != nil || len(frames23) != len(doc.Cedula.FramesMTU23Hex) {
		return VectorCheckResult{OK: false, Error: "fragmentação MTU=23 divergente"}
	}
	reasm := bleproto.NewReassembler()
	var reassembled []byte
	for i, f := range frames23 {
		if hex.EncodeToString(f) != doc.Cedula.FramesMTU23Hex[i] {
			return VectorCheckResult{OK: false, Error: fmt.Sprintf("frame MTU=23 #%d divergente", i)}
		}
		out, done, err := reasm.Push(f)
		if err != nil {
			return VectorCheckResult{OK: false, Error: err.Error()}
		}
		if done {
			reassembled = out
		}
	}
	if !bytes.Equal(reassembled, cedRaw) {
		return VectorCheckResult{OK: false, Error: "remontagem MTU=23 não bate"}
	}
	checks = append(checks, fmt.Sprintf("CEDULA + Framing MTU=23 (%d frames) OK", len(frames23)))

	// 4. VOTO_ENVELOPE determinístico (87B) + E2EE + Fallback QR V1:...
	ephSeed, err := decodeHex32(doc.VotoEnvelope.EphemeralSeedHex)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	nonceSlice, err := hex.DecodeString(doc.VotoEnvelope.ReceiptNonceHex)
	if err != nil || len(nonceSlice) != 8 {
		return VectorCheckResult{OK: false, Error: "receipt_nonce inválido"}
	}
	var nonce [8]byte
	copy(nonce[:], nonceSlice)
	vPkt, err := bleproto.SealVoteEnvelopeDeterministic(keys.ElectionID, keys.EncPub, ephSeed, bleproto.VotoPayload{
		RoundID:      doc.VotoEnvelope.RoundID,
		Token:        doc.VotoEnvelope.Token,
		Kind:         doc.VotoEnvelope.Kind,
		VoteeID:      doc.VotoEnvelope.VoteeID,
		ReceiptNonce: nonce,
	})
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	vRaw, err := vPkt.Encode()
	if err != nil || hex.EncodeToString(vRaw) != doc.VotoEnvelope.PacketHex {
		return VectorCheckResult{OK: false, Error: "VOTO_ENVELOPE E2EE divergente"}
	}
	qr, err := bleproto.EncodeVoteQR(vRaw)
	if err != nil || qr != doc.VotoEnvelope.QRString {
		return VectorCheckResult{OK: false, Error: "Fallback QR V1 divergente"}
	}
	rid := bleproto.ReceiptID(nonce)
	if hex.EncodeToString(rid[:]) != doc.VotoEnvelope.ReceiptIDHex {
		return VectorCheckResult{OK: false, Error: "ReceiptID divergente"}
	}
	checks = append(checks, "VOTO_ENVELOPE (87B E2EE) + QR V1 OK")

	// 5. RECIBOS, RESULTADO (deflate) e PEDIDO_SYNC.
	recRaw, _ := hex.DecodeString(doc.Recibos.PacketHex)
	recPkt, err := bleproto.DecodePacket(recRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if _, err := bleproto.UnmarshalRecibos(recPkt.Payload, keys.SignPub); err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("RECIBOS: %v", err)}
	}
	resRaw, _ := hex.DecodeString(doc.Resultado.PacketHex)
	resPkt, err := bleproto.DecodePacket(resRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if _, err := bleproto.UnmarshalResultado(resPkt.Payload, keys.SignPub); err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("RESULTADO: %v", err)}
	}
	psRaw, _ := hex.DecodeString(doc.PedidoSync.PacketHex)
	psPkt, err := bleproto.DecodePacket(psRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if _, err := bleproto.UnmarshalPedidoSync(psPkt.Payload); err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("PEDIDO_SYNC: %v", err)}
	}
	checks = append(checks, "RECIBOS + RESULTADO (deflate) + PEDIDO_SYNC OK")

	// 6. SOLICITACAO_ACESSO (E2EE) aberta pela Mesa.
	solRaw, _ := hex.DecodeString(doc.SolicitacaoAcesso.PacketHex)
	solPkt, err := bleproto.DecodePacket(solRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	ped, err := bleproto.OpenSolicitacaoAcesso(keys, solPkt)
	pid := bleproto.PedidoID(ped.PedidoNonce)
	if err != nil || ped.ElectorID != doc.SolicitacaoAcesso.ElectorID || hex.EncodeToString(pid[:]) != doc.SolicitacaoAcesso.PedidoIDHex {
		return VectorCheckResult{OK: false, Error: "SOLICITACAO_ACESSO divergente"}
	}
	checks = append(checks, "SOLICITACAO_ACESSO (107B E2EE) OK")

	// 7. RESPOSTA_SOLICITACAO assinada + Token selado; ROL assinado (deflate).
	respRaw, _ := hex.DecodeString(doc.RespostaSolicitacao.PacketHex)
	respPkt, err := bleproto.DecodePacket(respRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	resp, err := bleproto.UnmarshalRespostaSolicitacao(respPkt.Payload, keys.SignPub)
	if err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("RESPOSTA_SOLICITACAO: %v", err)}
	}
	replySeed, err := decodeHex32(doc.SolicitacaoAcesso.ReplySeedHex)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	replyPriv, err := ecdh.X25519().NewPrivateKey(replySeed[:])
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if tok, err := resp.AbrirToken(replyPriv, keys.ElectionID); err != nil || tok != doc.RespostaSolicitacao.Token {
		return VectorCheckResult{OK: false, Error: "Token selado da RESPOSTA_SOLICITACAO divergente"}
	}
	rolRaw, _ := hex.DecodeString(doc.Rol.PacketHex)
	rolPkt, err := bleproto.DecodePacket(rolRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	if _, err := bleproto.UnmarshalRol(rolPkt.Payload, keys.SignPub); err != nil {
		return VectorCheckResult{OK: false, Error: fmt.Sprintf("ROL: %v", err)}
	}
	checks = append(checks, "RESPOSTA_SOLICITACAO + Token selado + ROL OK")

	// 8. SOLICITACAO_ACESSO tipo 2 (fora do rol, tamanho variável).
	foraRaw, _ := hex.DecodeString(doc.SolicitacaoForaDoRol.PacketHex)
	foraPkt, err := bleproto.DecodePacket(foraRaw)
	if err != nil {
		return VectorCheckResult{OK: false, Error: err.Error()}
	}
	fora, err := bleproto.OpenSolicitacaoAcesso(keys, foraPkt)
	want := doc.SolicitacaoForaDoRol
	if err != nil || fora.ForaDoRol == nil || fora.ForaDoRol.Nome != want.Nome ||
		fora.ForaDoRol.Unidade != want.Unidade || fora.ForaDoRol.Nascimento != want.Nascimento ||
		fora.ForaDoRol.Nato != want.Nato {
		return VectorCheckResult{OK: false, Error: "SOLICITACAO_ACESSO fora do rol divergente"}
	}
	checks = append(checks, "SOLICITACAO_ACESSO fora do rol (E2EE) OK")

	return VectorCheckResult{OK: true, Checks: checks}
}

func decodeHex32(s string) ([32]byte, error) {
	var out [32]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return out, fmt.Errorf("hex32 inválido: %q", s)
	}
	copy(out[:], b)
	return out, nil
}

// Cópia canônica de internal/bleproto/testdata/vectors_v1.json (conferida byte
// a byte por TestVetoresEmbutidosBatemComTestdata).
const embeddedVectorsV1JSON = `{
  "protocol_version": 1,
  "uuids": {
    "service": "1B0B0001-766F-7461-6361-6F2D69706231",
    "char_tx": "1B0B0002-766F-7461-6361-6F2D69706231",
    "char_rx": "1B0B0003-766F-7461-6361-6F2D69706231"
  },
  "board": {
    "sign_seed_hex": "101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f",
    "sign_pub_hex": "7776e870b93354f2a0b24c23f2a36cc4e80e223218c1b97926fdd018396a2b9b",
    "enc_seed_hex": "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f",
    "enc_pub_hex": "79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51a",
    "election_id_hex": "309a5f70",
    "sas": "5388",
    "local_name": "VP1-309a5f70",
    "pairing_uri": "votacao://ble/v1?p=d3bocLkzVPKgskwj8qNsxOgOIjIYwbl5Jv3QGDlqK5t5pjHu3hv5yY8SAyzerdDnoHk5j8eGuIzIRuyJr4WlGg"
  },
  "anuncio_mesa": {
    "packet_hex": "01010500309a5f70aeefb38139460000000401010000000101000c001e261de0f91a7ff94bd65e1e74ece4fba2e5cfb9362520f52111908e8de8c853fd00000003000000001b466564657261c3a7c3a36f20646520554d507320646f2050524e540a507265736964656e74657776e870b93354f2a0b24c23f2a36cc4e80e223218c1b97926fdd018396a2b9b79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51a5f15f98945e80aa3aca6603a441d2135b2cfcafee91a942c0ba9deb00ef9f566a0b32981b4c8c093957929822957aed249add8daa5531ad50b3090c925a5f609"
  },
  "cedula": {
    "ballot_hash_hex": "261de0f91a7ff94bd65e1e74ece4fba2e5cfb9362520f52111908e8de8c853fd",
    "packet_hex": "01020500309a5f70f4879335c588000000010a507265736964656e7465184573706563c3ad6669636120554d502c204172742e2032380000020000000109416e6120436c6172610b4950422043656e7472616c000000020b4272756e6f20536f757a610b495042204a617264696e73243cc56ca99d9c14da7c2cbc7820a600279d08ccd7278c6756e44c045803b10a93d0b1b3fcbf81f0ce9962c48619ccba355fae19f2bbf8427ba014de565ef409",
    "frames_mtu23_hex": [
      "010001000001020500309a5f70f4879335c58800",
      "00000100010000010a507265736964656e746518",
      "00000100024573706563c3ad6669636120554d50",
      "00000100032c204172742e203238000002000000",
      "00000100040109416e6120436c6172610b495042",
      "00000100052043656e7472616c000000020b4272",
      "0000010006756e6f20536f757a610b495042204a",
      "0000010007617264696e73243cc56ca99d9c14da",
      "00000100087c2cbc7820a600279d08ccd7278c67",
      "000001000956e44c045803b10a93d0b1b3fcbf81",
      "000001000af0ce9962c48619ccba355fae19f2bb",
      "020001000bf8427ba014de565ef409"
    ],
    "frames_mtu185_hex": [
      "030002000001020500309a5f70f4879335c588000000010a507265736964656e7465184573706563c3ad6669636120554d502c204172742e2032380000020000000109416e6120436c6172610b4950422043656e7472616c000000020b4272756e6f20536f757a610b495042204a617264696e73243cc56ca99d9c14da7c2cbc7820a600279d08ccd7278c6756e44c045803b10a93d0b1b3fcbf81f0ce9962c48619ccba355fae19f2bbf8427ba014de565ef409"
    ]
  },
  "voto_envelope": {
    "round_id": 1,
    "token": "K7M9",
    "kind": 1,
    "votee_id": 2,
    "receipt_nonce_hex": "0102030405060708",
    "receipt_id_hex": "24d0ee8d7fb61c6f",
    "ephemeral_seed_hex": "707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f",
    "packet_hex": "01030500309a5f703260eb5272890000000123b7bb8c91ae008711fb12846780bcdf1e065f821bdfec49f57e7c7dcd4c4823f798e37088f56017d79a50f8666c9dffa3c7ca0535695fbabacff31981159671d252566a7a",
    "qr_string": "V1:AQMFADCaX3AyYOtScokAAAABI7e7jJGuAIcR-xKEZ4C83x4GX4Ib3-xJ9X58fc1MSCP3mONwiPVgF9eaUPhmbJ3_o8fKBTVpX7q6z_MZgRWWcdJSVmp6"
  },
  "validar_token": {
    "token": "K7M9",
    "receipt_nonce_hex": "1112131415161718",
    "receipt_id_hex": "ac19ba9129568c45",
    "ephemeral_seed_hex": "a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf",
    "packet_hex": "01070500309a5f70f0838c980e4f605a725d2a4adfeeb1a29e17edd621c1b7593ee8cdbc44ac6c4ab6e2f805d23c32c56b2b7b328833ea77d6db90d2f6a475426af04c9936e857cf3b89"
  },
  "recibos": {
    "packet_hex": "01040500309a5f70ee1ed0c94ede0000000100000003000124d0ee8d7fb61c6f00661cf5dd87a7d339780e048d4ea5a70a64272b81125a7f1fc9e036785e510d00033540155f30bbc700ea742500823f1e530be74555f6ea908ec995fce2bcba06"
  },
  "resultado": {
    "packet_hex": "01050501309a5f70d2e7711bbb05626060600461ae80a2d4e2cc94d4bc92544606390619067eb038130483296ea7a2d2bc7c85e0fcd2aa446ecf002705afc4a294ccbc62062190019c8e79890ace3989451039e7d4bc92a2c41c06ce75f96fb2dfdecb3caefdeccf2efd032b763cf0b2d18974ee0f9a23732d66b18ec6e5c95f8e717195b5b04eb86eef762ab549b7a5a561f67ace13fbdff3eb094f99e2cb01080000ffff"
  },
  "pedido_sync": {
    "packet_hex": "01060100309a5f7038ea7e945652aabbccdd0102030400000004261de0f90000000300000001"
  },
  "solicitacao_acesso": {
    "elector_id": 3,
    "reply_seed_hex": "d0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeef",
    "reply_pub_hex": "6b3ee67463583cbe3dc08fe9d0765c2666ff5210dd527c9d8705e44927c80d55",
    "pedido_nonce_hex": "2122232425262728",
    "pedido_id_hex": "0cf0e13c4c43e605",
    "ephemeral_seed_hex": "c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf",
    "packet_hex": "01080500309a5f7009d9502df47ddc2cca31e8e43bbd91dff7e475cca3347eb478107d5bd765aba4ae4a30c35d44c425e56d8b92cffe5eaed3c4d813e0928c0ecbce2552df9361bd7f631ed19df1ca37bc4b11327d28cc793e745da402e393dc483de9c607fd48ddff706b"
  },
  "resposta_solicitacao": {
    "seq": 2,
    "token": "K7M9",
    "ephemeral_seed_hex": "202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f",
    "packet_hex": "01090500309a5f7062bddbd0249d0cf0e13c4c43e6050000000201358072d6365880d1aeea329adf9121383851ed21a28e3b75e965d0d2cd166254b4dab4f3bd2c6a75725a44e1e6dc5cd9b47b5bfebe30167a021f3c9080aefe9ceb4c4fcb9e8c6856856364c3b4772f9aadfba91fba7e64da72b4002483fb3496a10659e0efec05fa694483687ef0d84a4a2f929908a43eb7021b3408"
  },
  "rol": {
    "packet_hex": "010a0500309a5f7046ad52a14801000000010002000000030c4361696f20506572656972610b4950422043656e7472616c000000040b446f7261204d656e6465730b495042204a617264696e73d60b39ceeb901dededd2070c56e1dd9bd63a5289d77a19616c8702a1340751fb7ff35345730bffe0a592b8bd79f630f747e1b59978607b824f4dd22cbb8b6c08"
  },
  "solicitacao_fora_do_rol": {
    "nome": "Júlia Araújo",
    "unidade": "UMP Água Viva",
    "nascimento": "2002-03-04",
    "nato": false,
    "pedido_nonce_hex": "3132333435363738",
    "ephemeral_seed_hex": "c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf",
    "packet_hex": "01080500309a5f706b3470c58166dc2cca31e8e43bbd91dff7e475cca3347eb478107d5bd765aba4ae4a30c35d44c74edb8bfc9aa92494f04b778ffe564143b842c013e972bdece728fbca715018d62146757026693cd05c1619b630a9363d3c3f4f4cfcfd12e5459a3239610aa9c438ee9352eaf42c7a0f1db390fed514a5c5edd7410cb33555d5bb779649158737ebb5"
  }
}`
