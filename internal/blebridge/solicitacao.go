package blebridge

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"fmt"
	"io"
	"time"

	"votacao-ipb/internal/bleproto"
)

// Solicitação de acesso pelo BLE Mesh (ADR-0017). O votante escolhe o nome no
// rol difundido pela Mesa e pede; a Mesa aprova da fila única (BLE + Rede
// local) e o Token chega selado só para o aparelho que pediu.

// Intervalo de retransmissão do pedido depois que a Mesa confirmou "pendente"
// (antes disso vale retransmitInterval). A espera pela Mesa pode levar minutos.
const solicitacaoPendenteInterval = 15 * time.Second

// SolicitacaoSnapshot acompanha a Solicitação feita por este aparelho.
type SolicitacaoSnapshot struct {
	ElectorID uint32 `json:"elector_id"`
	Nome      string `json:"nome"`
	Status    string `json:"status"` // enviando | pendente | aprovada | recusada | duplicada | fechada | encerrada | invalida
	Token     string `json:"token,omitempty"`
	Attempts  int    `json:"attempts"`
}

// SolicitacaoFilaSnapshot é uma linha da fila de Solicitações na Mesa.
type SolicitacaoFilaSnapshot struct {
	ID         int64  `json:"id"`
	ElectorID  int64  `json:"elector_id"`
	Nome       string `json:"nome"`
	LocalNome  string `json:"local_nome"`
	Nascimento string `json:"nascimento"`
	Nato       bool   `json:"nato"`
	NoRol      bool   `json:"no_rol"`
	CriadoEm   string `json:"criado_em"`
}

type pendingSolicitacao struct {
	electorID  uint32
	nome       string
	nonce      [8]byte
	replyPriv  *ecdh.PrivateKey
	lastSentAt time.Time
	attempts   int
	respondida bool
	status     uint8
	lastSeq    uint32
	token      string
}

func (p *pendingSolicitacao) final() bool {
	if !p.respondida {
		return false
	}
	switch p.status {
	case bleproto.SolicitacaoStatusPendente:
		return false
	case bleproto.SolicitacaoStatusAprovada:
		return p.token != ""
	}
	return true
}

func (p *pendingSolicitacao) snapshot() *SolicitacaoSnapshot {
	st := "enviando"
	if p.respondida {
		st = solicitacaoStatusLabel(p.status)
	}
	return &SolicitacaoSnapshot{
		ElectorID: p.electorID,
		Nome:      p.nome,
		Status:    st,
		Token:     p.token,
		Attempts:  p.attempts,
	}
}

// VoterSolicitarAcesso pede acesso para um nome do rol recebido da Mesa:
// gera a chave X25519 de resposta e o nonce do pedido e difunde
// SOLICITACAO_ACESSO (E2EE) pela malha.
func (s *Session) VoterSolicitarAcesso(electorID uint32) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleVoter || s.relay == nil {
		return s.errResultLocked("conecte-se primeiro a uma eleição")
	}
	if an, ok := s.relay.Anuncio(); ok && !an.SolicitacoesAbertas {
		return s.errResultLocked("a Mesa não está recebendo Solicitações — procure a Mesa")
	}
	nome := ""
	if rol, ok := s.relay.RolAtual(); ok {
		for _, n := range rol.Nomes {
			if n.ElectorID == electorID {
				nome = n.Nome
			}
		}
	}
	if nome == "" {
		return s.errResultLocked("nome não encontrado no rol recebido da Mesa")
	}
	replyPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	p := &pendingSolicitacao{electorID: electorID, nome: nome, replyPriv: replyPriv}
	if _, err := io.ReadFull(rand.Reader, p.nonce[:]); err != nil {
		return s.errResultLocked(err.Error())
	}
	s.sol = p
	out, err := s.enviarSolicitacaoLocked()
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	s.logLocked("SOLICITACAO_ACESSO cifrada enviada para %d par(es)", len(out))
	return s.okResultLocked(out)
}

// VoterConsultarSolicitacao reenvia o pedido agora (mesmo nonce): a Mesa
// responde com o status atual sem criar outra Solicitação.
func (s *Session) VoterConsultarSolicitacao() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleVoter || s.relay == nil || s.sol == nil {
		return s.errResultLocked("nenhuma Solicitação de acesso feita neste aparelho")
	}
	if s.sol.final() {
		return s.okResultLocked(nil)
	}
	out, err := s.enviarSolicitacaoLocked()
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.okResultLocked(out)
}

// enviarSolicitacaoLocked sela um envelope novo (chave efêmera nova, logo novo
// packet_id) com o MESMO nonce e chave de resposta — retransmissão idempotente.
func (s *Session) enviarSolicitacaoLocked() ([]OutboundPeer, error) {
	var replyPub [32]byte
	copy(replyPub[:], s.sol.replyPriv.PublicKey().Bytes())
	pkt, err := bleproto.SealSolicitacaoAcesso(s.relay.ElectionID, s.relay.EncPub, bleproto.SolicitacaoAcessoPayload{
		ElectorID:   s.sol.electorID,
		ReplyPub:    replyPub,
		PedidoNonce: s.sol.nonce,
	})
	if err != nil {
		return nil, err
	}
	raw, err := pkt.Encode()
	if err != nil {
		return nil, err
	}
	s.relay.Dedupe.SeenOrAdd(pkt.Header.PacketID)
	s.sol.attempts++
	s.sol.lastSentAt = s.now()
	return s.broadcastLocked([][]byte{raw}, ""), nil
}

// retransmitirSolicitacaoLocked é chamado pelo TickRetransmit do votante.
func (s *Session) retransmitirSolicitacaoLocked() []OutboundPeer {
	if s.sol == nil || s.relay == nil || s.sol.final() || len(s.peers) == 0 {
		return nil
	}
	intervalo := retransmitInterval
	if s.sol.respondida {
		intervalo = solicitacaoPendenteInterval
	}
	if s.now().Sub(s.sol.lastSentAt) < intervalo {
		return nil
	}
	out, err := s.enviarSolicitacaoLocked()
	if err != nil {
		s.logLocked("Falha ao retransmitir Solicitação: %v", err)
		return nil
	}
	return out
}

// checkSolicitacaoLocked aplica a última RESPOSTA_SOLICITACAO da Mesa ao pedido
// deste aparelho; aprovada, abre o Token com a chave de resposta.
func (s *Session) checkSolicitacaoLocked() {
	if s.sol == nil || s.relay == nil {
		return
	}
	resp, ok := s.relay.LookupResposta(s.sol.nonce)
	if !ok || (s.sol.respondida && resp.Seq <= s.sol.lastSeq) {
		return
	}
	s.sol.respondida = true
	s.sol.lastSeq = resp.Seq
	s.sol.status = resp.Status
	s.sol.token = ""
	if resp.Status == bleproto.SolicitacaoStatusAprovada {
		tok, err := resp.AbrirToken(s.sol.replyPriv, s.relay.ElectionID)
		if err != nil {
			s.stats.Errors++
			s.logLocked("Token da Solicitação não abriu: %v", err)
			return
		}
		s.sol.token = tok
	}
	s.logLocked("Solicitação de acesso: %s", solicitacaoStatusLabel(resp.Status))
}

// BoardAprovarSolicitacao credencia quem pediu (Operação no Histórico). A Mesa
// nunca recebe o Token: para pedidos BLE ele segue selado pela malha.
func (s *Session) BoardAprovarSolicitacao(id int64) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	if err := s.st.EnsureTokens(ctx, s.congID); err != nil {
		return s.errResultLocked(err.Error())
	}
	if err := s.st.AprovarSolicitacao(ctx, id); err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Solicitação de acesso aprovada")
}

func (s *Session) solicitacoesFilaLocked(congID int64) []SolicitacaoFilaSnapshot {
	pend, err := s.st.SolicitacoesPendentes(context.Background(), congID)
	if err != nil {
		return nil
	}
	out := make([]SolicitacaoFilaSnapshot, 0, len(pend))
	for _, p := range pend {
		out = append(out, SolicitacaoFilaSnapshot{
			ID:         p.ID,
			ElectorID:  p.ElectorID.Int64,
			Nome:       p.Nome,
			LocalNome:  p.LocalNome,
			Nascimento: p.Nascimento.String,
			Nato:       p.Nato,
			NoRol:      p.NoRol(),
			CriadoEm:   p.CriadoEm,
		})
	}
	return out
}

func solicitacaoStatusLabel(code uint8) string {
	switch code {
	case bleproto.SolicitacaoStatusPendente:
		return "pendente"
	case bleproto.SolicitacaoStatusAprovada:
		return "aprovada"
	case bleproto.SolicitacaoStatusRecusada:
		return "recusada"
	case bleproto.SolicitacaoStatusDuplicada:
		return "duplicada"
	case bleproto.SolicitacaoStatusFechada:
		return "fechada"
	case bleproto.SolicitacaoStatusEncerrada:
		return "encerrada"
	case bleproto.SolicitacaoStatusInvalida:
		return "invalida"
	}
	return fmt.Sprintf("status_%d", code)
}
