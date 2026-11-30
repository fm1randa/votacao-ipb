package bleproto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"strings"
)

// ---------------------------------------------------------------------------
// 0x01 — ANUNCIO_MESA
// ---------------------------------------------------------------------------

// Bits do byte estado_flags do ANUNCIO_MESA.
const (
	anuncioAberturaDeclarada   uint8 = 0x01
	anuncioSolicitacoesAbertas uint8 = 0x02
	anuncioForaDoRolUnidade    uint8 = 0x04
)

// AnuncioMesa carrega o resumo assinado do estado da Eleição difundido pela
// Mesa (§4.3). Enquanto o escrutínio estiver aberto, carrega apenas progresso
// (VotaramCount/PresentesCount), nunca placar por candidato (ADR-0001).
type AnuncioMesa struct {
	StateVer          uint32
	ElectionStatus    uint8
	AberturaDeclarada bool
	// SolicitacoesAbertas: a Mesa está recebendo Solicitações de acesso
	// (ADR-0017). Vai no bit 1 do byte `estado_flags` (antigo
	// `abertura_declarada`, que segue no bit 0 — layout e vetores intactos).
	SolicitacoesAbertas bool
	// ForaDoRolPedeUnidade: nos Âmbitos federados o pedido fora do rol traz a
	// unidade (ou Nato); no local, só o nome (bit 2 do `estado_flags`, #30).
	ForaDoRolPedeUnidade bool
	RoundID              uint32
	EscrutinioNum        uint8
	VotaramCount         uint16
	PresentesCount       uint16
	BallotHash           [32]byte
	ReceiptsVer          uint32
	ResultVer            uint32
	EntidadeNome         string
	CargoNome            string
	SignPub              [32]byte
	EncPub               [32]byte
}

func (a AnuncioMesa) marshalUnsigned() ([]byte, error) {
	buf := make([]byte, 0, 180)
	buf = appendU32(buf, a.StateVer)
	buf = append(buf, a.ElectionStatus)
	var estado uint8
	if a.AberturaDeclarada {
		estado |= anuncioAberturaDeclarada
	}
	if a.SolicitacoesAbertas {
		estado |= anuncioSolicitacoesAbertas
	}
	if a.ForaDoRolPedeUnidade {
		estado |= anuncioForaDoRolUnidade
	}
	buf = append(buf, estado)
	buf = appendU32(buf, a.RoundID)
	buf = append(buf, a.EscrutinioNum)
	buf = appendU16(buf, a.VotaramCount)
	buf = appendU16(buf, a.PresentesCount)
	buf = append(buf, a.BallotHash[:]...)
	buf = appendU32(buf, a.ReceiptsVer)
	buf = appendU32(buf, a.ResultVer)
	var err error
	if buf, err = appendStrU8(buf, a.EntidadeNome); err != nil {
		return nil, err
	}
	if buf, err = appendStrU8(buf, a.CargoNome); err != nil {
		return nil, err
	}
	buf = append(buf, a.SignPub[:]...)
	buf = append(buf, a.EncPub[:]...)
	return buf, nil
}

// MarshalSigned assina e empacota ANUNCIO_MESA num Packet pronto para Encode().
func (a AnuncioMesa) MarshalSigned(keys *BoardKeys) (Packet, error) {
	a.SignPub = keys.SignPub
	a.EncPub = keys.EncPub
	unsigned, err := a.marshalUnsigned()
	if err != nil {
		return Packet{}, err
	}
	sig := signWithDomain(keys.SignPriv, DomainAnuncio, unsigned)
	payload := append(unsigned, sig[:]...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeAnuncioMesa,
			TTL:        DefaultTTL,
			ElectionID: keys.ElectionID,
			PacketID:   ComputePacketID(TypeAnuncioMesa, payload),
		},
		Payload: payload,
	}, nil
}

// UnmarshalAnuncioMesa decodifica e valida a assinatura Ed25519 de ANUNCIO_MESA.
// Se expectedSignPub != nil, exige correspondência exata com a chave fixada no
// pareamento (evitando MITM).
func UnmarshalAnuncioMesa(payload []byte, expectedSignPub *[32]byte) (AnuncioMesa, error) {
	if len(payload) < ed25519.SignatureSize+1 {
		return AnuncioMesa{}, ErrPacoteInvalido
	}
	unsigned := payload[:len(payload)-ed25519.SignatureSize]
	sig := payload[len(payload)-ed25519.SignatureSize:]

	r := binReader{b: unsigned}
	var a AnuncioMesa
	var err error
	if a.StateVer, err = r.u32(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.ElectionStatus, err = r.u8(); err != nil {
		return AnuncioMesa{}, err
	}
	ab, err := r.u8()
	if err != nil {
		return AnuncioMesa{}, err
	}
	a.AberturaDeclarada = ab&anuncioAberturaDeclarada != 0
	a.SolicitacoesAbertas = ab&anuncioSolicitacoesAbertas != 0
	a.ForaDoRolPedeUnidade = ab&anuncioForaDoRolUnidade != 0
	if a.RoundID, err = r.u32(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.EscrutinioNum, err = r.u8(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.VotaramCount, err = r.u16(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.PresentesCount, err = r.u16(); err != nil {
		return AnuncioMesa{}, err
	}
	bh, err := r.bytesN(32)
	if err != nil {
		return AnuncioMesa{}, err
	}
	copy(a.BallotHash[:], bh)
	if a.ReceiptsVer, err = r.u32(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.ResultVer, err = r.u32(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.EntidadeNome, err = r.strU8(); err != nil {
		return AnuncioMesa{}, err
	}
	if a.CargoNome, err = r.strU8(); err != nil {
		return AnuncioMesa{}, err
	}
	sp, err := r.bytesN(32)
	if err != nil {
		return AnuncioMesa{}, err
	}
	copy(a.SignPub[:], sp)
	ep, err := r.bytesN(32)
	if err != nil {
		return AnuncioMesa{}, err
	}
	copy(a.EncPub[:], ep)
	if r.rem() != 0 {
		return AnuncioMesa{}, ErrPacoteInvalido
	}

	if expectedSignPub != nil && a.SignPub != *expectedSignPub {
		return AnuncioMesa{}, ErrChavesDivergentes
	}
	if !verifyWithDomain(a.SignPub, DomainAnuncio, unsigned, sig) {
		return AnuncioMesa{}, ErrAssinaturaInvalida
	}
	return a, nil
}

// ---------------------------------------------------------------------------
// 0x02 — CEDULA
// ---------------------------------------------------------------------------

// VotavelBLE representa uma opção de candidato na cédula enviada pela malha.
type VotavelBLE struct {
	ElectorID uint32
	Nome      string
	Unidade   string
}

// Cedula é a cédula assinada de um escrutínio aberto (§4.3).
type Cedula struct {
	RoundID       uint32
	CargoNome     string
	AtribuicaoRef string
	Restrito      bool
	Votaveis      []VotavelBLE
}

func (c Cedula) marshalUnsigned() ([]byte, error) {
	if len(c.Votaveis) > 0xFFFF {
		return nil, ErrPacoteGrandeDemais
	}
	buf := make([]byte, 0, 64+len(c.Votaveis)*32)
	buf = appendU32(buf, c.RoundID)
	var err error
	if buf, err = appendStrU8(buf, c.CargoNome); err != nil {
		return nil, err
	}
	if buf, err = appendStrU8(buf, c.AtribuicaoRef); err != nil {
		return nil, err
	}
	if c.Restrito {
		buf = append(buf, 1)
	} else {
		buf = append(buf, 0)
	}
	buf = appendU16(buf, uint16(len(c.Votaveis)))
	for _, v := range c.Votaveis {
		buf = appendU32(buf, v.ElectorID)
		if buf, err = appendStrU8(buf, v.Nome); err != nil {
			return nil, err
		}
		if buf, err = appendStrU8(buf, v.Unidade); err != nil {
			return nil, err
		}
	}
	return buf, nil
}

// CanonicalHash devolve o SHA-256 do payload canônico descomprimido (sem
// assinatura) — é o `ballot_hash` anunciado em ANUNCIO_MESA.
func (c Cedula) CanonicalHash() ([32]byte, error) {
	unsigned, err := c.marshalUnsigned()
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(unsigned), nil
}

// MarshalSigned assina e empacota CEDULA com compressão raw deflate ativada.
func (c Cedula) MarshalSigned(keys *BoardKeys) (Packet, error) {
	unsigned, err := c.marshalUnsigned()
	if err != nil {
		return Packet{}, err
	}
	sig := signWithDomain(keys.SignPriv, DomainCedula, unsigned)
	payload := append(unsigned, sig[:]...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeCedula,
			TTL:        DefaultTTL,
			Flags:      FlagCompressed,
			ElectionID: keys.ElectionID,
			PacketID:   ComputePacketID(TypeCedula, payload),
		},
		Payload: payload,
	}, nil
}

// UnmarshalCedula decodifica e verifica a assinatura Ed25519 de CEDULA.
func UnmarshalCedula(payload []byte, signPub [32]byte) (Cedula, [32]byte, error) {
	if len(payload) < ed25519.SignatureSize+1 {
		return Cedula{}, [32]byte{}, ErrPacoteInvalido
	}
	unsigned := payload[:len(payload)-ed25519.SignatureSize]
	sig := payload[len(payload)-ed25519.SignatureSize:]
	if !verifyWithDomain(signPub, DomainCedula, unsigned, sig) {
		return Cedula{}, [32]byte{}, ErrAssinaturaInvalida
	}

	r := binReader{b: unsigned}
	var c Cedula
	var err error
	if c.RoundID, err = r.u32(); err != nil {
		return Cedula{}, [32]byte{}, err
	}
	if c.CargoNome, err = r.strU8(); err != nil {
		return Cedula{}, [32]byte{}, err
	}
	if c.AtribuicaoRef, err = r.strU8(); err != nil {
		return Cedula{}, [32]byte{}, err
	}
	rest, err := r.u8()
	if err != nil {
		return Cedula{}, [32]byte{}, err
	}
	c.Restrito = rest == 1
	n, err := r.u16()
	if err != nil {
		return Cedula{}, [32]byte{}, err
	}
	c.Votaveis = make([]VotavelBLE, 0, n)
	for i := 0; i < int(n); i++ {
		var v VotavelBLE
		if v.ElectorID, err = r.u32(); err != nil {
			return Cedula{}, [32]byte{}, err
		}
		if v.Nome, err = r.strU8(); err != nil {
			return Cedula{}, [32]byte{}, err
		}
		if v.Unidade, err = r.strU8(); err != nil {
			return Cedula{}, [32]byte{}, err
		}
		c.Votaveis = append(c.Votaveis, v)
	}
	if r.rem() != 0 {
		return Cedula{}, [32]byte{}, ErrPacoteInvalido
	}
	return c, sha256.Sum256(unsigned), nil
}

// ---------------------------------------------------------------------------
// 0x03 — VOTO_ENVELOPE (E2EE, 87 bytes totais)
// ---------------------------------------------------------------------------

// VotoPayload é o conteúdo secreto de um voto antes da cifragem E2EE.
type VotoPayload struct {
	RoundID      uint32
	Token        string // 4 caracteres ASCII (normalizado em maiúsculas)
	Kind         uint8  // VoteCandidato | VoteBranco | VoteNulo
	VoteeID      uint32 // 0 para branco/nulo
	ReceiptNonce [8]byte
}

// KindString converte o código binário para a string esperada por Store.CastVote.
func (v VotoPayload) KindString() (string, error) {
	switch v.Kind {
	case VoteCandidato:
		return "candidato", nil
	case VoteBranco:
		return "branco", nil
	case VoteNulo:
		return "nulo", nil
	default:
		return "", ErrPacoteInvalido
	}
}

func (v VotoPayload) marshalPlaintext() ([]byte, error) {
	tok := strings.ToUpper(strings.TrimSpace(v.Token))
	if len(tok) != 4 {
		return nil, errors.New("token deve ter exatamente 4 caracteres ASCII")
	}
	if _, err := v.KindString(); err != nil {
		return nil, err
	}
	pt := make([]byte, VotePlaintextSize)
	copy(pt[0:4], tok)
	pt[4] = v.Kind
	votee := v.VoteeID
	if v.Kind != VoteCandidato {
		votee = 0
	}
	binary.BigEndian.PutUint32(pt[5:9], votee)
	copy(pt[9:17], v.ReceiptNonce[:])
	// pt[17:21] = reserved zeros
	return pt, nil
}

// SealVoteEnvelope cifra um voto para a chave pública da Mesa usando uma chave
// efêmera X25519 gerada aleatoriamente. O pacote serializado tem sempre 87 bytes.
func SealVoteEnvelope(electionID [4]byte, encPub [32]byte, v VotoPayload) (Packet, error) {
	return sealVoteEnvelopeWithKey(electionID, encPub, v, nil)
}

// SealVoteEnvelopeDeterministic cifra um voto com semente efêmera explícita
// (exclusivo para vetores de teste cruzados).
func SealVoteEnvelopeDeterministic(electionID [4]byte, encPub [32]byte, ephSeed [32]byte, v VotoPayload) (Packet, error) {
	ephPriv, err := ecdh.X25519().NewPrivateKey(ephSeed[:])
	if err != nil {
		return Packet{}, err
	}
	return sealVoteEnvelopeWithKey(electionID, encPub, v, ephPriv)
}

func sealVoteEnvelopeWithKey(electionID [4]byte, encPub [32]byte, v VotoPayload, ephPriv *ecdh.PrivateKey) (Packet, error) {
	pt, err := v.marshalPlaintext()
	if err != nil {
		return Packet{}, err
	}
	ephPub, ct, err := sealAEAD(encPub, electionID, v.RoundID, DomainVoto, pt, ephPriv)
	if err != nil {
		return Packet{}, err
	}
	payload := make([]byte, 0, VotePayloadSize)
	payload = appendU32(payload, v.RoundID)
	payload = append(payload, ephPub[:]...)
	payload = append(payload, ct...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeVotoEnvelope,
			TTL:        DefaultTTL,
			ElectionID: electionID,
			PacketID:   ComputePacketID(TypeVotoEnvelope, payload),
		},
		Payload: payload,
	}, nil
}

// OpenVoteEnvelope decripta um pacote VOTO_ENVELOPE usando a chave privada da Mesa.
func OpenVoteEnvelope(keys *BoardKeys, p Packet) (VotoPayload, error) {
	if p.Header.Type != TypeVotoEnvelope {
		return VotoPayload{}, ErrPacoteInvalido
	}
	if p.Header.ElectionID != keys.ElectionID {
		return VotoPayload{}, ErrEleicaoDiferente
	}
	if len(p.Payload) != VotePayloadSize {
		return VotoPayload{}, ErrPacoteInvalido
	}
	roundID := binary.BigEndian.Uint32(p.Payload[0:4])
	var ephPub [32]byte
	copy(ephPub[:], p.Payload[4:36])
	ct := p.Payload[36:]

	pt, err := openAEAD(keys.EncPriv, keys.ElectionID, roundID, DomainVoto, ephPub, ct)
	if err != nil {
		return VotoPayload{}, err
	}
	if len(pt) != VotePlaintextSize {
		return VotoPayload{}, ErrPacoteInvalido
	}
	var out VotoPayload
	out.RoundID = roundID
	out.Token = string(pt[0:4])
	out.Kind = pt[4]
	out.VoteeID = binary.BigEndian.Uint32(pt[5:9])
	copy(out.ReceiptNonce[:], pt[9:17])
	if _, err := out.KindString(); err != nil {
		return VotoPayload{}, err
	}
	return out, nil
}

// VoteEnvelopeRoundID lê o round_id em claro do cabeçalho externo de um
// VOTO_ENVELOPE (usado por relays para indexar o buffer de store-and-forward).
func VoteEnvelopeRoundID(p Packet) (uint32, error) {
	if p.Header.Type != TypeVotoEnvelope || len(p.Payload) != VotePayloadSize {
		return 0, ErrPacoteInvalido
	}
	return binary.BigEndian.Uint32(p.Payload[0:4]), nil
}

// ---------------------------------------------------------------------------
// 0x07 — VALIDAR_TOKEN (E2EE, 74 bytes totais)
// ---------------------------------------------------------------------------

// ValidarTokenPayload solicita à Mesa a verificação antecipada de um Token no
// Credenciamento antes do 1º escrutínio abrir (§4.3).
type ValidarTokenPayload struct {
	Token        string
	ReceiptNonce [8]byte
}

// SealValidarToken cifra VALIDAR_TOKEN com chave efêmera X25519 aleatória.
func SealValidarToken(electionID [4]byte, encPub [32]byte, req ValidarTokenPayload) (Packet, error) {
	return sealValidarTokenWithKey(electionID, encPub, req, nil)
}

// SealValidarTokenDeterministic cifra VALIDAR_TOKEN com semente efêmera explícita.
func SealValidarTokenDeterministic(electionID [4]byte, encPub [32]byte, ephSeed [32]byte, req ValidarTokenPayload) (Packet, error) {
	ephPriv, err := ecdh.X25519().NewPrivateKey(ephSeed[:])
	if err != nil {
		return Packet{}, err
	}
	return sealValidarTokenWithKey(electionID, encPub, req, ephPriv)
}

func sealValidarTokenWithKey(electionID [4]byte, encPub [32]byte, req ValidarTokenPayload, ephPriv *ecdh.PrivateKey) (Packet, error) {
	tok := strings.ToUpper(strings.TrimSpace(req.Token))
	if len(tok) != 4 {
		return Packet{}, errors.New("token deve ter exatamente 4 caracteres ASCII")
	}
	pt := make([]byte, TokenPlaintextSize)
	copy(pt[0:4], tok)
	copy(pt[4:12], req.ReceiptNonce[:])

	ephPub, ct, err := sealAEAD(encPub, electionID, 0, DomainValidarToken, pt, ephPriv)
	if err != nil {
		return Packet{}, err
	}
	payload := make([]byte, 0, TokenPayloadSize)
	payload = append(payload, ephPub[:]...)
	payload = append(payload, ct...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeValidarToken,
			TTL:        DefaultTTL,
			ElectionID: electionID,
			PacketID:   ComputePacketID(TypeValidarToken, payload),
		},
		Payload: payload,
	}, nil
}

// OpenValidarToken decripta VALIDAR_TOKEN na Mesa.
func OpenValidarToken(keys *BoardKeys, p Packet) (ValidarTokenPayload, error) {
	if p.Header.Type != TypeValidarToken {
		return ValidarTokenPayload{}, ErrPacoteInvalido
	}
	if p.Header.ElectionID != keys.ElectionID {
		return ValidarTokenPayload{}, ErrEleicaoDiferente
	}
	if len(p.Payload) != TokenPayloadSize {
		return ValidarTokenPayload{}, ErrPacoteInvalido
	}
	var ephPub [32]byte
	copy(ephPub[:], p.Payload[0:32])
	ct := p.Payload[32:]
	pt, err := openAEAD(keys.EncPriv, keys.ElectionID, 0, DomainValidarToken, ephPub, ct)
	if err != nil {
		return ValidarTokenPayload{}, err
	}
	if len(pt) != TokenPlaintextSize {
		return ValidarTokenPayload{}, ErrPacoteInvalido
	}
	var out ValidarTokenPayload
	out.Token = string(pt[0:4])
	copy(out.ReceiptNonce[:], pt[4:12])
	return out, nil
}

// ---------------------------------------------------------------------------
// 0x04 — RECIBOS
// ---------------------------------------------------------------------------

// ReciboEntry é um recibo anônimo de 9 bytes difundido em broadcast pela Mesa.
type ReciboEntry struct {
	ReceiptID [8]byte
	Status    uint8
}

// Recibos agrupa os recibos assinados do escrutínio aberto (ou roundID=0 para
// validação de tokens).
type Recibos struct {
	RoundID     uint32
	ReceiptsVer uint32
	Entries     []ReciboEntry
}

func (rec Recibos) marshalUnsigned() ([]byte, error) {
	if len(rec.Entries) > 0xFFFF {
		return nil, ErrPacoteGrandeDemais
	}
	buf := make([]byte, 0, 10+len(rec.Entries)*9)
	buf = appendU32(buf, rec.RoundID)
	buf = appendU32(buf, rec.ReceiptsVer)
	buf = appendU16(buf, uint16(len(rec.Entries)))
	for _, e := range rec.Entries {
		buf = append(buf, e.ReceiptID[:]...)
		buf = append(buf, e.Status)
	}
	return buf, nil
}

// MarshalSigned assina e empacota RECIBOS.
func (rec Recibos) MarshalSigned(keys *BoardKeys) (Packet, error) {
	unsigned, err := rec.marshalUnsigned()
	if err != nil {
		return Packet{}, err
	}
	sig := signWithDomain(keys.SignPriv, DomainRecibos, unsigned)
	payload := append(unsigned, sig[:]...)
	var flags uint8
	if len(rec.Entries) >= 16 {
		flags = FlagCompressed
	}
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeRecibos,
			TTL:        DefaultTTL,
			Flags:      flags,
			ElectionID: keys.ElectionID,
			PacketID:   ComputePacketID(TypeRecibos, payload),
		},
		Payload: payload,
	}, nil
}

// UnmarshalRecibos decodifica e valida a assinatura Ed25519 de RECIBOS.
func UnmarshalRecibos(payload []byte, signPub [32]byte) (Recibos, error) {
	if len(payload) < ed25519.SignatureSize+10 {
		return Recibos{}, ErrPacoteInvalido
	}
	unsigned := payload[:len(payload)-ed25519.SignatureSize]
	sig := payload[len(payload)-ed25519.SignatureSize:]
	if !verifyWithDomain(signPub, DomainRecibos, unsigned, sig) {
		return Recibos{}, ErrAssinaturaInvalida
	}
	r := binReader{b: unsigned}
	var rec Recibos
	var err error
	if rec.RoundID, err = r.u32(); err != nil {
		return Recibos{}, err
	}
	if rec.ReceiptsVer, err = r.u32(); err != nil {
		return Recibos{}, err
	}
	n, err := r.u16()
	if err != nil {
		return Recibos{}, err
	}
	rec.Entries = make([]ReciboEntry, 0, n)
	for i := 0; i < int(n); i++ {
		idBytes, err := r.bytesN(8)
		if err != nil {
			return Recibos{}, err
		}
		st, err := r.u8()
		if err != nil {
			return Recibos{}, err
		}
		var e ReciboEntry
		copy(e.ReceiptID[:], idBytes)
		e.Status = st
		rec.Entries = append(rec.Entries, e)
	}
	if r.rem() != 0 {
		return Recibos{}, ErrPacoteInvalido
	}
	return rec, nil
}

// Lookup procura um receipt_id específico na lista de recibos.
func (rec Recibos) Lookup(receiptID [8]byte) (status uint8, found bool) {
	for _, e := range rec.Entries {
		if e.ReceiptID == receiptID {
			return e.Status, true
		}
	}
	return 0, false
}

// ---------------------------------------------------------------------------
// 0x05 — RESULTADO (somente após encerramento do escrutínio — ADR-0001)
// ---------------------------------------------------------------------------

// ResultadoLinha é a contagem final de um candidato num escrutínio encerrado.
type ResultadoLinha struct {
	ElectorID uint32
	Nome      string
	Unidade   string
	Votos     uint16
}

// Resultado carrega a apuração e reconciliação de um escrutínio encerrado (§4.3).
type Resultado struct {
	RoundID        uint32
	ResultVer      uint32
	CargoNome      string
	EscrutinioNum  uint8
	Presentes      uint16
	Depositados    uint16
	Limiar         uint16
	Brancos        uint16
	Nulos          uint16
	Abstencoes     uint16
	EleitoID       uint32
	DesempateIdade bool
	Linhas         []ResultadoLinha
}

func (res Resultado) marshalUnsigned() ([]byte, error) {
	if len(res.Linhas) > 0xFFFF {
		return nil, ErrPacoteGrandeDemais
	}
	buf := make([]byte, 0, 64+len(res.Linhas)*32)
	buf = appendU32(buf, res.RoundID)
	buf = appendU32(buf, res.ResultVer)
	var err error
	if buf, err = appendStrU8(buf, res.CargoNome); err != nil {
		return nil, err
	}
	buf = append(buf, res.EscrutinioNum)
	buf = appendU16(buf, res.Presentes)
	buf = appendU16(buf, res.Depositados)
	buf = appendU16(buf, res.Limiar)
	buf = appendU16(buf, res.Brancos)
	buf = appendU16(buf, res.Nulos)
	buf = appendU16(buf, res.Abstencoes)
	buf = appendU32(buf, res.EleitoID)
	if res.DesempateIdade {
		buf = append(buf, 1)
	} else {
		buf = append(buf, 0)
	}
	buf = appendU16(buf, uint16(len(res.Linhas)))
	for _, l := range res.Linhas {
		buf = appendU32(buf, l.ElectorID)
		if buf, err = appendStrU8(buf, l.Nome); err != nil {
			return nil, err
		}
		if buf, err = appendStrU8(buf, l.Unidade); err != nil {
			return nil, err
		}
		buf = appendU16(buf, l.Votos)
	}
	return buf, nil
}

// MarshalSigned assina e empacota RESULTADO com compressão raw deflate.
func (res Resultado) MarshalSigned(keys *BoardKeys) (Packet, error) {
	unsigned, err := res.marshalUnsigned()
	if err != nil {
		return Packet{}, err
	}
	sig := signWithDomain(keys.SignPriv, DomainResultado, unsigned)
	payload := append(unsigned, sig[:]...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeResultado,
			TTL:        DefaultTTL,
			Flags:      FlagCompressed,
			ElectionID: keys.ElectionID,
			PacketID:   ComputePacketID(TypeResultado, payload),
		},
		Payload: payload,
	}, nil
}

// UnmarshalResultado decodifica e valida a assinatura Ed25519 de RESULTADO.
func UnmarshalResultado(payload []byte, signPub [32]byte) (Resultado, error) {
	if len(payload) < ed25519.SignatureSize+24 {
		return Resultado{}, ErrPacoteInvalido
	}
	unsigned := payload[:len(payload)-ed25519.SignatureSize]
	sig := payload[len(payload)-ed25519.SignatureSize:]
	if !verifyWithDomain(signPub, DomainResultado, unsigned, sig) {
		return Resultado{}, ErrAssinaturaInvalida
	}
	r := binReader{b: unsigned}
	var res Resultado
	var err error
	if res.RoundID, err = r.u32(); err != nil {
		return Resultado{}, err
	}
	if res.ResultVer, err = r.u32(); err != nil {
		return Resultado{}, err
	}
	if res.CargoNome, err = r.strU8(); err != nil {
		return Resultado{}, err
	}
	if res.EscrutinioNum, err = r.u8(); err != nil {
		return Resultado{}, err
	}
	if res.Presentes, err = r.u16(); err != nil {
		return Resultado{}, err
	}
	if res.Depositados, err = r.u16(); err != nil {
		return Resultado{}, err
	}
	if res.Limiar, err = r.u16(); err != nil {
		return Resultado{}, err
	}
	if res.Brancos, err = r.u16(); err != nil {
		return Resultado{}, err
	}
	if res.Nulos, err = r.u16(); err != nil {
		return Resultado{}, err
	}
	if res.Abstencoes, err = r.u16(); err != nil {
		return Resultado{}, err
	}
	if res.EleitoID, err = r.u32(); err != nil {
		return Resultado{}, err
	}
	di, err := r.u8()
	if err != nil {
		return Resultado{}, err
	}
	res.DesempateIdade = di == 1
	n, err := r.u16()
	if err != nil {
		return Resultado{}, err
	}
	res.Linhas = make([]ResultadoLinha, 0, n)
	for i := 0; i < int(n); i++ {
		var l ResultadoLinha
		if l.ElectorID, err = r.u32(); err != nil {
			return Resultado{}, err
		}
		if l.Nome, err = r.strU8(); err != nil {
			return Resultado{}, err
		}
		if l.Unidade, err = r.strU8(); err != nil {
			return Resultado{}, err
		}
		if l.Votos, err = r.u16(); err != nil {
			return Resultado{}, err
		}
		res.Linhas = append(res.Linhas, l)
	}
	if r.rem() != 0 {
		return Resultado{}, ErrPacoteInvalido
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// 0x06 — PEDIDO_SYNC (ttl=1, payload fixo de 24 bytes)
// ---------------------------------------------------------------------------

const PedidoSyncPayloadSize = 24

// PedidoSync é trocado entre vizinhos diretos ao abrir conexão GATT (§4.3).
type PedidoSync struct {
	NodeEphemeralID  [8]byte
	StateVer         uint32
	BallotHashPrefix [4]byte
	ReceiptsVer      uint32
	ResultVer        uint32
}

// MarshalPacket serializa PEDIDO_SYNC com ttl=1 (não atravessa saltos).
func (ps PedidoSync) MarshalPacket(electionID [4]byte) Packet {
	buf := make([]byte, 0, PedidoSyncPayloadSize)
	buf = append(buf, ps.NodeEphemeralID[:]...)
	buf = appendU32(buf, ps.StateVer)
	buf = append(buf, ps.BallotHashPrefix[:]...)
	buf = appendU32(buf, ps.ReceiptsVer)
	buf = appendU32(buf, ps.ResultVer)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypePedidoSync,
			TTL:        1,
			ElectionID: electionID,
			PacketID:   ComputePacketID(TypePedidoSync, buf),
		},
		Payload: buf,
	}
}

// UnmarshalPedidoSync decodifica os 24 bytes de PEDIDO_SYNC.
func UnmarshalPedidoSync(payload []byte) (PedidoSync, error) {
	if len(payload) != PedidoSyncPayloadSize {
		return PedidoSync{}, ErrPacoteInvalido
	}
	var ps PedidoSync
	copy(ps.NodeEphemeralID[:], payload[0:8])
	ps.StateVer = binary.BigEndian.Uint32(payload[8:12])
	copy(ps.BallotHashPrefix[:], payload[12:16])
	ps.ReceiptsVer = binary.BigEndian.Uint32(payload[16:20])
	ps.ResultVer = binary.BigEndian.Uint32(payload[20:24])
	return ps, nil
}
