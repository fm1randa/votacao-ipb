// Package bleproto implementa o protocolo BLE Mesh v1 do votacao-ipb
// (docs/protocolo-ble.md, ADR-0016): codec binário, compressão raw deflate,
// fragmentação GATT, criptografia E2EE (X25519 + ChaCha20-Poly1305) e
// assinaturas da Mesa (Ed25519), malha com deduplicação/TTL e máquina de
// estados integrada ao *store.Store.
package bleproto

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// UUIDs GATT do serviço votacao-ipb (docs/protocolo-ble.md §3.1).
const (
	ServiceUUID = "1B0B0001-766F-7461-6361-6F2D69706231"
	CharTXUUID  = "1B0B0002-766F-7461-6361-6F2D69706231"
	CharRXUUID  = "1B0B0003-766F-7461-6361-6F2D69706231"
)

// Constantes do protocolo e limites de segurança.
const (
	ProtocolVersion uint8 = 0x01
	DefaultTTL      uint8 = 5
	MaxTTL          uint8 = 7

	HeaderSize           = 14
	MaxPacketSize        = 32 * 1024 // 32 KiB — limite contra exaustão de memória
	FlagCompressed uint8 = 0x01
)

// Tipos de pacote (§4.2).
const (
	TypeAnuncioMesa  uint8 = 0x01
	TypeCedula       uint8 = 0x02
	TypeVotoEnvelope uint8 = 0x03
	TypeRecibos      uint8 = 0x04
	TypeResultado    uint8 = 0x05
	TypePedidoSync   uint8 = 0x06
	TypeValidarToken uint8 = 0x07

	// Solicitação de acesso (ADR-0017).
	TypeSolicitacaoAcesso   uint8 = 0x08
	TypeRespostaSolicitacao uint8 = 0x09
	TypeRol                 uint8 = 0x0A
)

// Estados da Eleição no ANUNCIO_MESA (§4.3).
const (
	StatusAguardando          uint8 = 0
	StatusEscrutinioAberto    uint8 = 1
	StatusEscrutinioEncerrado uint8 = 2
	StatusEleicaoEncerrada    uint8 = 3
)

// Tipos de escolha no VOTO_ENVELOPE (§4.3).
const (
	VoteCandidato uint8 = 1
	VoteBranco    uint8 = 2
	VoteNulo      uint8 = 3
)

// Códigos de status nos RECIBOS (§4.3).
const (
	ReceiptAceito            uint8 = 0
	ReceiptTokenInvalido     uint8 = 1
	ReceiptJaVotou           uint8 = 2
	ReceiptEscrutinioFechado uint8 = 3
	ReceiptVotadoInvalido    uint8 = 4
)

// Separadores de domínio criptográfico (assinaturas Ed25519, HKDF, AAD e hashes).
const (
	DomainSAS          = "votacao-ipb-sas"
	DomainAnuncio      = "votacao-ipb-v1-anuncio"
	DomainCedula       = "votacao-ipb-v1-cedula"
	DomainRecibos      = "votacao-ipb-v1-recibos"
	DomainResultado    = "votacao-ipb-v1-resultado"
	DomainVoto         = "votacao-ipb-v1-voto"
	DomainValidarToken = "votacao-ipb-v1-token"
	DomainReciboHash   = "votacao-ipb-v1-recibo"

	DomainSolicitacao = "votacao-ipb-v1-solicitacao"
	DomainResposta    = "votacao-ipb-v1-resposta"
	DomainRol         = "votacao-ipb-v1-rol"
	DomainPedidoHash  = "votacao-ipb-v1-pedido"
)

// Erros do protocolo.
var (
	ErrPacoteInvalido     = errors.New("pacote BLE inválido ou truncado")
	ErrVersaoInvalida     = errors.New("versão de protocolo não suportada")
	ErrPacoteGrandeDemais = errors.New("pacote excede o limite de 32 KiB")
	ErrAssinaturaInvalida = errors.New("assinatura Ed25519 da Mesa inválida")
	ErrCriptografia       = errors.New("falha ao decriptar envelope E2EE")
	ErrEleicaoDiferente   = errors.New("election_id não corresponde à Eleição ativa")
	ErrChavesDivergentes  = errors.New("chaves públicas divergem das chaves fixadas no pareamento")
	ErrURIPareamento      = errors.New("URI de pareamento BLE inválida")
	ErrQRVotoInvalido     = errors.New("QR code de voto inválido")
)

// PacketHeader é o cabeçalho comum de 14 bytes em big-endian (§4.1).
type PacketHeader struct {
	Version    uint8
	Type       uint8
	TTL        uint8
	Flags      uint8
	ElectionID [4]byte
	PacketID   [6]byte
}

// Packet representa um pacote lógico do protocolo BLE (cabeçalho + payload já
// descomprimido em memória; a flag FlagCompressed é aplicada no Encode/Decode).
type Packet struct {
	Header  PacketHeader
	Payload []byte
}

// ComputePacketID deriva os 6 bytes determinísticos de deduplicação a partir
// dos bytes canônicos do payload (usado em envelopes e pacotes da Mesa).
func ComputePacketID(typeCode uint8, payload []byte) [6]byte {
	h := sha256.New()
	h.Write([]byte{typeCode})
	h.Write(payload)
	var out [6]byte
	copy(out[:], h.Sum(nil)[:6])
	return out
}

// Encode serializa cabeçalho + payload. Se Header.Flags tiver FlagCompressed,
// comprime o payload com raw deflate; se a compressão não economizar bytes,
// limpa FlagCompressed automaticamente.
func (p Packet) Encode() ([]byte, error) {
	if p.Header.Version == 0 {
		p.Header.Version = ProtocolVersion
	}
	if p.Header.Version != ProtocolVersion {
		return nil, ErrVersaoInvalida
	}
	if p.Header.TTL > MaxTTL {
		p.Header.TTL = MaxTTL
	}
	body := p.Payload
	flags := p.Header.Flags
	if flags&FlagCompressed != 0 {
		comp, err := compressDeflate(body)
		if err != nil {
			return nil, err
		}
		if len(comp) < len(body) {
			body = comp
		} else {
			flags &^= FlagCompressed
		}
	}
	if HeaderSize+len(body) > MaxPacketSize {
		return nil, ErrPacoteGrandeDemais
	}
	out := make([]byte, HeaderSize+len(body))
	out[0] = p.Header.Version
	out[1] = p.Header.Type
	out[2] = p.Header.TTL
	out[3] = flags
	copy(out[4:8], p.Header.ElectionID[:])
	copy(out[8:14], p.Header.PacketID[:])
	copy(out[14:], body)
	return out, nil
}

// DecodePacket analisa um pacote completo (cabeçalho + payload, descomprimindo
// se FlagCompressed estiver ativa).
func DecodePacket(raw []byte) (Packet, error) {
	if len(raw) < HeaderSize {
		return Packet{}, ErrPacoteInvalido
	}
	if len(raw) > MaxPacketSize {
		return Packet{}, ErrPacoteGrandeDemais
	}
	var p Packet
	p.Header.Version = raw[0]
	if p.Header.Version != ProtocolVersion {
		return Packet{}, ErrVersaoInvalida
	}
	p.Header.Type = raw[1]
	p.Header.TTL = raw[2]
	p.Header.Flags = raw[3]
	copy(p.Header.ElectionID[:], raw[4:8])
	copy(p.Header.PacketID[:], raw[8:14])

	body := raw[HeaderSize:]
	if p.Header.Flags&FlagCompressed != 0 {
		dec, err := decompressDeflate(body, MaxPacketSize)
		if err != nil {
			return Packet{}, fmt.Errorf("%w: %v", ErrPacoteInvalido, err)
		}
		p.Payload = dec
	} else {
		p.Payload = append([]byte(nil), body...)
	}
	return p, nil
}

func compressDeflate(in []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(in); err != nil {
		w.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressDeflate(in []byte, maxBytes int) ([]byte, error) {
	r := flate.NewReader(bytes.NewReader(in))
	defer r.Close()
	lr := io.LimitReader(r, int64(maxBytes)+1)
	out, err := io.ReadAll(lr)
	if err != nil {
		return nil, err
	}
	if len(out) > maxBytes {
		return nil, ErrPacoteGrandeDemais
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Identificação da Eleição, pareamento e QR de fallback
// ---------------------------------------------------------------------------

// ComputeElectionID deriva os 4 bytes de isolamento da Eleição (§2.1).
func ComputeElectionID(signPub, encPub [32]byte) [4]byte {
	h := sha256.New()
	h.Write(signPub[:])
	h.Write(encPub[:])
	var out [4]byte
	copy(out[:], h.Sum(nil)[:4])
	return out
}

// ComputeSAS deriva o código visual de conferência (0000..9999) exibido na
// Mesa e no Telão (§2.1).
func ComputeSAS(signPub, encPub [32]byte) uint16 {
	h := sha256.New()
	h.Write([]byte(DomainSAS))
	h.Write(signPub[:])
	h.Write(encPub[:])
	sum := h.Sum(nil)
	return uint16(binary.BigEndian.Uint32(sum[:4]) % 10000)
}

// FormatSAS formata o código de conferência sempre com 4 dígitos (ex.: "0427").
func FormatSAS(sas uint16) string {
	return fmt.Sprintf("%04d", sas%10000)
}

// LocalName devolve o Local Name curto usado no Advertising BLE (≤ 12 bytes,
// compatível com iOS — §3.2): "VP1-<election_id_hex>".
func LocalName(electionID [4]byte) string {
	return "VP1-" + hex.EncodeToString(electionID[:])
}

// EncodePairingURI gera a URI do QR Code de pareamento da Eleição (§2.2).
func EncodePairingURI(signPub, encPub [32]byte) string {
	var raw [64]byte
	copy(raw[:32], signPub[:])
	copy(raw[32:], encPub[:])
	return "votacao://ble/v1?p=" + base64.RawURLEncoding.EncodeToString(raw[:])
}

// DecodePairingURI extrai (signPub, encPub) da URI do QR Code de pareamento.
func DecodePairingURI(uri string) (signPub, encPub [32]byte, err error) {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil || u.Scheme != "votacao" || u.Host != "ble" || u.Path != "/v1" {
		return signPub, encPub, ErrURIPareamento
	}
	p := u.Query().Get("p")
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || len(raw) != 64 {
		return signPub, encPub, ErrURIPareamento
	}
	copy(signPub[:], raw[:32])
	copy(encPub[:], raw[32:])
	return signPub, encPub, nil
}

// EncodeVoteQR codifica um pacote VOTO_ENVELOPE bruto (87B) para exibição no
// fallback óptico via QR Code (§4.3).
func EncodeVoteQR(rawVotePacket []byte) (string, error) {
	if len(rawVotePacket) != VotePacketSize {
		return "", ErrQRVotoInvalido
	}
	return "V1:" + base64.RawURLEncoding.EncodeToString(rawVotePacket), nil
}

// DecodeVoteQR decodifica a string lida da câmera no fallback óptico.
func DecodeVoteQR(qr string) ([]byte, error) {
	qr = strings.TrimSpace(qr)
	if !strings.HasPrefix(qr, "V1:") {
		return nil, ErrQRVotoInvalido
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(qr, "V1:"))
	if err != nil || len(raw) != VotePacketSize {
		return nil, ErrQRVotoInvalido
	}
	return raw, nil
}

// ---------------------------------------------------------------------------
// Auxiliares binários (big-endian)
// ---------------------------------------------------------------------------

type binReader struct {
	b   []byte
	pos int
}

func (r *binReader) rem() int { return len(r.b) - r.pos }

func (r *binReader) u8() (uint8, error) {
	if r.rem() < 1 {
		return 0, ErrPacoteInvalido
	}
	v := r.b[r.pos]
	r.pos++
	return v, nil
}

func (r *binReader) u16() (uint16, error) {
	if r.rem() < 2 {
		return 0, ErrPacoteInvalido
	}
	v := binary.BigEndian.Uint16(r.b[r.pos : r.pos+2])
	r.pos += 2
	return v, nil
}

func (r *binReader) u32() (uint32, error) {
	if r.rem() < 4 {
		return 0, ErrPacoteInvalido
	}
	v := binary.BigEndian.Uint32(r.b[r.pos : r.pos+4])
	r.pos += 4
	return v, nil
}

func (r *binReader) bytesN(n int) ([]byte, error) {
	if n < 0 || r.rem() < n {
		return nil, ErrPacoteInvalido
	}
	out := r.b[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *binReader) strU8() (string, error) {
	n, err := r.u8()
	if err != nil {
		return "", err
	}
	b, err := r.bytesN(int(n))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func appendU16(dst []byte, v uint16) []byte {
	return binary.BigEndian.AppendUint16(dst, v)
}

func appendU32(dst []byte, v uint32) []byte {
	return binary.BigEndian.AppendUint32(dst, v)
}

func appendStrU8(dst []byte, s string) ([]byte, error) {
	if len(s) > 255 {
		// Trunca em fronteira UTF-8 válida se passar de 255 bytes (não ocorre em
		// nomes reais de cargos/delegados, mas impede erro em tempo de execução).
		b := []byte(s)
		cut := 255
		for cut > 0 && (b[cut]&0xC0) == 0x80 {
			cut--
		}
		s = string(b[:cut])
	}
	dst = append(dst, uint8(len(s)))
	return append(dst, s...), nil
}
