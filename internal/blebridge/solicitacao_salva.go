package blebridge

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"votacao-ipb/internal/bleproto"
)

// Solicitação salva (#31): a chave de resposta e o nonce do pedido vivem só na
// memória da Session. Para que o Delegado continue "Aguardando a Mesa" depois
// de fechar e reabrir o app, o snapshot traz o pedido em andamento num texto
// opaco (`solicitacao.salva`) que o app guarda no aparelho e devolve com
// `voter_restaurar_solicitacao` depois de parear de novo. Restaurar NÃO cria
// pedido novo: reenvia o mesmo nonce, e a Mesa responde o status atual.

type solicitacaoSalva struct {
	ElectionID string                    `json:"election_id"`
	ElectorID  uint32                    `json:"elector_id"`
	Nome       string                    `json:"nome"`
	ForaDoRol  *bleproto.PedidoForaDoRol `json:"fora_do_rol,omitempty"`
	Nonce      string                    `json:"nonce"`
	ReplyPriv  string                    `json:"reply_priv"`
}

func (p *pendingSolicitacao) salvar(electionID [4]byte) string {
	raw, err := json.Marshal(solicitacaoSalva{
		ElectionID: hex.EncodeToString(electionID[:]),
		ElectorID:  p.electorID,
		Nome:       p.nome,
		ForaDoRol:  p.foraDoRol,
		Nonce:      hex.EncodeToString(p.nonce[:]),
		ReplyPriv:  hex.EncodeToString(p.replyPriv.Bytes()),
	})
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// VoterRestaurarSolicitacao retoma um pedido salvo pelo app (mesma eleição) e
// consulta a Mesa na hora.
func (s *Session) VoterRestaurarSolicitacao(salva string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleVoter || s.relay == nil {
		return s.errResultLocked("conecte-se primeiro a uma eleição")
	}
	raw, err := base64.StdEncoding.DecodeString(salva)
	if err != nil {
		return s.errResultLocked("Solicitação salva inválida")
	}
	var sv solicitacaoSalva
	if err := json.Unmarshal(raw, &sv); err != nil {
		return s.errResultLocked("Solicitação salva inválida")
	}
	if sv.ElectionID != hex.EncodeToString(s.relay.ElectionID[:]) {
		return s.errResultLocked("a Solicitação salva é de outra eleição")
	}
	nonce, err := hex.DecodeString(sv.Nonce)
	if err != nil || len(nonce) != 8 {
		return s.errResultLocked("Solicitação salva inválida")
	}
	privRaw, err := hex.DecodeString(sv.ReplyPriv)
	if err != nil {
		return s.errResultLocked("Solicitação salva inválida")
	}
	priv, err := ecdh.X25519().NewPrivateKey(privRaw)
	if err != nil {
		return s.errResultLocked("Solicitação salva inválida")
	}
	p := &pendingSolicitacao{electorID: sv.ElectorID, nome: sv.Nome, foraDoRol: sv.ForaDoRol, replyPriv: priv}
	copy(p.nonce[:], nonce)
	s.sol = p
	out, err := s.enviarSolicitacaoLocked()
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	s.logLocked("Solicitação de acesso restaurada e reenviada")
	return s.okResultLocked(out)
}
