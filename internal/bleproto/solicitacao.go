package bleproto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"

	"golang.org/x/crypto/chacha20poly1305"
)

// Solicitação de acesso pelo BLE Mesh (ADR-0017, docs/protocolo-ble.md §4.3):
//   - 0x08 SOLICITACAO_ACESSO (Delegado → Mesa), E2EE como VALIDAR_TOKEN;
//   - 0x09 RESPOSTA_SOLICITACAO (Mesa → difusão), assinada, indexada pelo
//     pedido_id (hash truncado do nonce do pedido) e, se aprovada, com o Token
//     selado para a chave de resposta de quem pediu;
//   - 0x0A ROL (Mesa → difusão), assinado, com os nomes que ainda podem ser
//     escolhidos numa Solicitação.

// Tipo do pedido dentro do plaintext de SOLICITACAO_ACESSO.
const (
	PedidoPeloRol uint8 = 1 // nome escolhido no rol (elector_id)
)

const ed25519SigSize = ed25519.SignatureSize

// Tamanhos fixos de SOLICITACAO_ACESSO.
const (
	SolicitacaoPlaintextSize = 1 + 4 + 32 + 8 // tipo + elector_id + reply_pk + pedido_nonce
	SolicitacaoPayloadSize   = 32 + SolicitacaoPlaintextSize + chacha20poly1305.Overhead
	SolicitacaoPacketSize    = HeaderSize + SolicitacaoPayloadSize // 107B
)

// SolicitacaoAcessoPayload é o conteúdo secreto do pedido: quem (no rol), para
// qual chave X25519 a Mesa deve selar o Token e o nonce que identifica o pedido
// (retransmissões levam o mesmo nonce — idempotência na Mesa).
type SolicitacaoAcessoPayload struct {
	ElectorID   uint32
	ReplyPub    [32]byte
	PedidoNonce [8]byte
}

// PedidoID deriva os 8 bytes públicos que indexam a RESPOSTA_SOLICITACAO.
func PedidoID(nonce [8]byte) [8]byte {
	h := sha256.New()
	h.Write([]byte(DomainPedidoHash))
	h.Write(nonce[:])
	var out [8]byte
	copy(out[:], h.Sum(nil)[:8])
	return out
}

// SealSolicitacaoAcesso cifra o pedido para a Mesa com chave efêmera aleatória.
func SealSolicitacaoAcesso(electionID [4]byte, encPub [32]byte, req SolicitacaoAcessoPayload) (Packet, error) {
	return sealSolicitacaoWithKey(electionID, encPub, req, nil)
}

// SealSolicitacaoAcessoDeterministic cifra com semente efêmera explícita
// (exclusivo para vetores de teste cruzados).
func SealSolicitacaoAcessoDeterministic(electionID [4]byte, encPub [32]byte, ephSeed [32]byte, req SolicitacaoAcessoPayload) (Packet, error) {
	ephPriv, err := ecdh.X25519().NewPrivateKey(ephSeed[:])
	if err != nil {
		return Packet{}, err
	}
	return sealSolicitacaoWithKey(electionID, encPub, req, ephPriv)
}

func sealSolicitacaoWithKey(electionID [4]byte, encPub [32]byte, req SolicitacaoAcessoPayload, ephPriv *ecdh.PrivateKey) (Packet, error) {
	pt := make([]byte, 0, SolicitacaoPlaintextSize)
	pt = append(pt, PedidoPeloRol)
	pt = appendU32(pt, req.ElectorID)
	pt = append(pt, req.ReplyPub[:]...)
	pt = append(pt, req.PedidoNonce[:]...)

	ephPub, ct, err := sealAEAD(encPub, electionID, 0, DomainSolicitacao, pt, ephPriv)
	if err != nil {
		return Packet{}, err
	}
	payload := make([]byte, 0, SolicitacaoPayloadSize)
	payload = append(payload, ephPub[:]...)
	payload = append(payload, ct...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeSolicitacaoAcesso,
			TTL:        DefaultTTL,
			ElectionID: electionID,
			PacketID:   ComputePacketID(TypeSolicitacaoAcesso, payload),
		},
		Payload: payload,
	}, nil
}

// OpenSolicitacaoAcesso decripta SOLICITACAO_ACESSO na Mesa.
func OpenSolicitacaoAcesso(keys *BoardKeys, p Packet) (SolicitacaoAcessoPayload, error) {
	if p.Header.Type != TypeSolicitacaoAcesso {
		return SolicitacaoAcessoPayload{}, ErrPacoteInvalido
	}
	if p.Header.ElectionID != keys.ElectionID {
		return SolicitacaoAcessoPayload{}, ErrEleicaoDiferente
	}
	if len(p.Payload) != SolicitacaoPayloadSize {
		return SolicitacaoAcessoPayload{}, ErrPacoteInvalido
	}
	var ephPub [32]byte
	copy(ephPub[:], p.Payload[:32])
	pt, err := openAEAD(keys.EncPriv, keys.ElectionID, 0, DomainSolicitacao, ephPub, p.Payload[32:])
	if err != nil {
		return SolicitacaoAcessoPayload{}, err
	}
	if len(pt) != SolicitacaoPlaintextSize || pt[0] != PedidoPeloRol {
		return SolicitacaoAcessoPayload{}, ErrPacoteInvalido
	}
	var out SolicitacaoAcessoPayload
	out.ElectorID = binary.BigEndian.Uint32(pt[1:5])
	copy(out.ReplyPub[:], pt[5:37])
	copy(out.PedidoNonce[:], pt[37:45])
	return out, nil
}

// ---------------------------------------------------------------------------
// 0x09 — RESPOSTA_SOLICITACAO
// ---------------------------------------------------------------------------

// Status da Solicitação na RESPOSTA_SOLICITACAO. Recusada/duplicada/fechada/
// encerrada já estão no protocolo; a fiação completa é do ticket #30.
const (
	SolicitacaoStatusPendente  uint8 = 0
	SolicitacaoStatusAprovada  uint8 = 1
	SolicitacaoStatusRecusada  uint8 = 2
	SolicitacaoStatusDuplicada uint8 = 3
	SolicitacaoStatusFechada   uint8 = 4
	SolicitacaoStatusEncerrada uint8 = 5
	SolicitacaoStatusInvalida  uint8 = 6 // nome fora do rol / pedido malformado
)

// Token selado para a chave de resposta: eph_pk(32) + AEAD(pedido_id(8)+token(4)).
const (
	tokenSeladoPlainSize = 8 + 4
	TokenSeladoSize      = 32 + tokenSeladoPlainSize + chacha20poly1305.Overhead // 60B
)

// RespostaSolicitacao é a resposta assinada da Mesa a um pedido. Seq cresce a
// cada emissão para que a mesma resposta, reenviada, atravesse o cache de
// deduplicação dos relays (novo packet_id).
type RespostaSolicitacao struct {
	PedidoID    [8]byte
	Seq         uint32
	Status      uint8
	TokenSelado []byte // só quando Status == aprovada
}

// RespostaAprovada sela o Token para a chave de resposta de quem pediu. Só o
// dono de reply_sk abre; relays e outros votantes veem só bytes opacos.
func RespostaAprovada(electionID [4]byte, pedidoID [8]byte, seq uint32, replyPub [32]byte, token string) (RespostaSolicitacao, error) {
	return respostaAprovadaWithKey(electionID, pedidoID, seq, replyPub, token, nil)
}

// RespostaAprovadaDeterministic sela com semente efêmera explícita (vetores).
func RespostaAprovadaDeterministic(electionID [4]byte, pedidoID [8]byte, seq uint32, replyPub [32]byte, token string, ephSeed [32]byte) (RespostaSolicitacao, error) {
	ephPriv, err := ecdh.X25519().NewPrivateKey(ephSeed[:])
	if err != nil {
		return RespostaSolicitacao{}, err
	}
	return respostaAprovadaWithKey(electionID, pedidoID, seq, replyPub, token, ephPriv)
}

func respostaAprovadaWithKey(electionID [4]byte, pedidoID [8]byte, seq uint32, replyPub [32]byte, token string, ephPriv *ecdh.PrivateKey) (RespostaSolicitacao, error) {
	if len(token) != 4 {
		return RespostaSolicitacao{}, ErrPacoteInvalido
	}
	pt := make([]byte, 0, tokenSeladoPlainSize)
	pt = append(pt, pedidoID[:]...)
	pt = append(pt, token...)
	ephPub, ct, err := sealAEAD(replyPub, electionID, 0, DomainResposta, pt, ephPriv)
	if err != nil {
		return RespostaSolicitacao{}, err
	}
	sealed := append(append(make([]byte, 0, TokenSeladoSize), ephPub[:]...), ct...)
	return RespostaSolicitacao{
		PedidoID:    pedidoID,
		Seq:         seq,
		Status:      SolicitacaoStatusAprovada,
		TokenSelado: sealed,
	}, nil
}

// AbrirToken decripta o Token com a chave de resposta de quem pediu.
func (r RespostaSolicitacao) AbrirToken(replyPriv *ecdh.PrivateKey, electionID [4]byte) (string, error) {
	if r.Status != SolicitacaoStatusAprovada || len(r.TokenSelado) != TokenSeladoSize || replyPriv == nil {
		return "", ErrPacoteInvalido
	}
	var ephPub [32]byte
	copy(ephPub[:], r.TokenSelado[:32])
	pt, err := openAEAD(replyPriv, electionID, 0, DomainResposta, ephPub, r.TokenSelado[32:])
	if err != nil {
		return "", err
	}
	if len(pt) != tokenSeladoPlainSize || [8]byte(pt[:8]) != r.PedidoID {
		return "", ErrCriptografia
	}
	return string(pt[8:]), nil
}

func (r RespostaSolicitacao) marshalUnsigned() ([]byte, error) {
	aprovada := r.Status == SolicitacaoStatusAprovada
	if aprovada != (len(r.TokenSelado) == TokenSeladoSize) || (!aprovada && len(r.TokenSelado) != 0) {
		return nil, ErrPacoteInvalido
	}
	buf := make([]byte, 0, 13+len(r.TokenSelado))
	buf = append(buf, r.PedidoID[:]...)
	buf = appendU32(buf, r.Seq)
	buf = append(buf, r.Status)
	buf = append(buf, r.TokenSelado...)
	return buf, nil
}

// MarshalSigned assina e empacota RESPOSTA_SOLICITACAO.
func (r RespostaSolicitacao) MarshalSigned(keys *BoardKeys) (Packet, error) {
	unsigned, err := r.marshalUnsigned()
	if err != nil {
		return Packet{}, err
	}
	sig := signWithDomain(keys.SignPriv, DomainResposta, unsigned)
	payload := append(unsigned, sig[:]...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeRespostaSolicitacao,
			TTL:        DefaultTTL,
			ElectionID: keys.ElectionID,
			PacketID:   ComputePacketID(TypeRespostaSolicitacao, payload),
		},
		Payload: payload,
	}, nil
}

// UnmarshalRespostaSolicitacao decodifica e valida a assinatura da Mesa.
func UnmarshalRespostaSolicitacao(payload []byte, signPub [32]byte) (RespostaSolicitacao, error) {
	n := len(payload) - ed25519SigSize
	if n != 13 && n != 13+TokenSeladoSize {
		return RespostaSolicitacao{}, ErrPacoteInvalido
	}
	unsigned, sig := payload[:n], payload[n:]
	if !verifyWithDomain(signPub, DomainResposta, unsigned, sig) {
		return RespostaSolicitacao{}, ErrAssinaturaInvalida
	}
	var r RespostaSolicitacao
	copy(r.PedidoID[:], unsigned[:8])
	r.Seq = binary.BigEndian.Uint32(unsigned[8:12])
	r.Status = unsigned[12]
	if n > 13 {
		r.TokenSelado = append([]byte(nil), unsigned[13:]...)
	}
	if (r.Status == SolicitacaoStatusAprovada) != (len(r.TokenSelado) == TokenSeladoSize) {
		return RespostaSolicitacao{}, ErrPacoteInvalido
	}
	return r, nil
}

// ---------------------------------------------------------------------------
// 0x0A — ROL (nomes que ainda podem ser escolhidos numa Solicitação)
// ---------------------------------------------------------------------------

// Rol é a difusão assinada da Mesa com os nomes ainda não credenciados e a
// unidade ao lado (homônimos). RolVer cresce a cada mudança, como state_ver.
type Rol struct {
	RolVer uint32
	Nomes  []VotavelBLE
}

func (r Rol) marshalUnsigned() ([]byte, error) {
	if len(r.Nomes) > 0xFFFF {
		return nil, ErrPacoteGrandeDemais
	}
	buf := make([]byte, 0, 6+len(r.Nomes)*40)
	buf = appendU32(buf, r.RolVer)
	buf = appendU16(buf, uint16(len(r.Nomes)))
	var err error
	for _, n := range r.Nomes {
		buf = appendU32(buf, n.ElectorID)
		if buf, err = appendStrU8(buf, n.Nome); err != nil {
			return nil, err
		}
		if buf, err = appendStrU8(buf, n.Unidade); err != nil {
			return nil, err
		}
	}
	return buf, nil
}

// MarshalSigned assina e empacota ROL com raw deflate (como CEDULA).
func (r Rol) MarshalSigned(keys *BoardKeys) (Packet, error) {
	unsigned, err := r.marshalUnsigned()
	if err != nil {
		return Packet{}, err
	}
	sig := signWithDomain(keys.SignPriv, DomainRol, unsigned)
	payload := append(unsigned, sig[:]...)
	return Packet{
		Header: PacketHeader{
			Version:    ProtocolVersion,
			Type:       TypeRol,
			TTL:        DefaultTTL,
			Flags:      FlagCompressed,
			ElectionID: keys.ElectionID,
			PacketID:   ComputePacketID(TypeRol, payload),
		},
		Payload: payload,
	}, nil
}

// UnmarshalRol decodifica e valida a assinatura Ed25519 do ROL.
func UnmarshalRol(payload []byte, signPub [32]byte) (Rol, error) {
	if len(payload) < ed25519SigSize+6 {
		return Rol{}, ErrPacoteInvalido
	}
	n := len(payload) - ed25519SigSize
	unsigned, sig := payload[:n], payload[n:]
	if !verifyWithDomain(signPub, DomainRol, unsigned, sig) {
		return Rol{}, ErrAssinaturaInvalida
	}
	rd := binReader{b: unsigned}
	var r Rol
	var err error
	if r.RolVer, err = rd.u32(); err != nil {
		return Rol{}, err
	}
	count, err := rd.u16()
	if err != nil {
		return Rol{}, err
	}
	r.Nomes = make([]VotavelBLE, 0, count)
	for i := 0; i < int(count); i++ {
		var v VotavelBLE
		if v.ElectorID, err = rd.u32(); err != nil {
			return Rol{}, err
		}
		if v.Nome, err = rd.strU8(); err != nil {
			return Rol{}, err
		}
		if v.Unidade, err = rd.strU8(); err != nil {
			return Rol{}, err
		}
		r.Nomes = append(r.Nomes, v)
	}
	if rd.rem() != 0 {
		return Rol{}, ErrPacoteInvalido
	}
	return r, nil
}
