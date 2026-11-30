package blebridge

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"time"

	"votacao-ipb/internal/bleproto"
	"votacao-ipb/internal/store"
)

// Solicitação de acesso pelo BLE Mesh (ADR-0017). O votante escolhe o nome no
// rol difundido pela Mesa e pede; a Mesa aprova da fila única (BLE + Rede
// local) e o Token chega selado só para o aparelho que pediu.

// Intervalo de retransmissão do pedido depois que a Mesa confirmou "pendente"
// (antes disso vale retransmitInterval). A espera pela Mesa pode levar minutos.
const solicitacaoPendenteInterval = 15 * time.Second

// SolicitacaoSnapshot acompanha a Solicitação feita por este aparelho.
type SolicitacaoSnapshot struct {
	ElectorID uint32 `json:"elector_id"` // 0 no pedido fora do rol
	Nome      string `json:"nome"`
	ForaDoRol bool   `json:"fora_do_rol"`
	Status    string `json:"status"` // enviando | pendente | aprovada | recusada | duplicada | fechada | encerrada | invalida
	Token     string `json:"token,omitempty"`
	Attempts  int    `json:"attempts"`
	// Salva: pedido em andamento para o app guardar e restaurar ao reabrir
	// (voter_restaurar_solicitacao). Vazio quando o pedido já terminou.
	Salva string `json:"salva,omitempty"`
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
	foraDoRol  *bleproto.PedidoForaDoRol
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
		ForaDoRol: p.foraDoRol != nil,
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
	return s.novaSolicitacaoLocked(&pendingSolicitacao{electorID: electorID, nome: nome})
}

// VoterSolicitarAcessoForaDoRol pede acesso para quem não achou o nome no rol
// (tipo 2). As regras do Âmbito (unidade obrigatória salvo Nato nos federados;
// só o nome no local — ver anuncio.fora_do_rol_pede_unidade) são conferidas
// pela Mesa; pedido fora delas volta INVALIDA.
func (s *Session) VoterSolicitarAcessoForaDoRol(nome, unidade, nascimento string, nato bool) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleVoter || s.relay == nil {
		return s.errResultLocked("conecte-se primeiro a uma eleição")
	}
	if an, ok := s.relay.Anuncio(); ok && !an.SolicitacoesAbertas {
		return s.errResultLocked("a Mesa não está recebendo Solicitações — procure a Mesa")
	}
	f := &bleproto.PedidoForaDoRol{
		Nome:       strings.TrimSpace(nome),
		Unidade:    strings.TrimSpace(unidade),
		Nascimento: strings.TrimSpace(nascimento),
		Nato:       nato,
	}
	if f.Nome == "" {
		return s.errResultLocked("informe o nome")
	}
	if nato {
		f.Unidade = ""
	}
	return s.novaSolicitacaoLocked(&pendingSolicitacao{nome: f.Nome, foraDoRol: f})
}

// novaSolicitacaoLocked gera a chave X25519 de resposta e o nonce de um pedido
// novo (substitui o anterior — ex.: pedir de novo depois de uma recusa) e o
// difunde pela malha.
func (s *Session) novaSolicitacaoLocked(p *pendingSolicitacao) ActionResult {
	replyPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	p.replyPriv = replyPriv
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
		ForaDoRol:   s.sol.foraDoRol,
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

// BoardAprovarSolicitacaoEditada aprova uma Solicitação fora do rol com os
// dados conferidos (e talvez corrigidos) pela Mesa: inclui no rol — com a
// unidade existente ou criada — e credencia, numa só Operação desfazível.
func (s *Session) BoardAprovarSolicitacaoEditada(id int64, nome, localNome, nascimento string, nato bool) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	err := s.st.AprovarSolicitacaoForaDoRol(context.Background(), id, store.ElectorInput{
		Nome: nome, LocalNome: localNome, Nascimento: nascimento, Nato: nato,
	})
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Solicitação de acesso aprovada (dados conferidos pela Mesa)")
}

// BoardRecusarSolicitacao recusa (não é Operação do Histórico): quem pediu
// recebe RECUSADA e o nome fica livre para um pedido novo.
func (s *Session) BoardRecusarSolicitacao(id int64) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.RecusarSolicitacao(context.Background(), id); err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Solicitação de acesso recusada")
}

// BoardDefinirRecebimentoSolicitacoes abre ou fecha o recebimento. Fechado,
// o ANUNCIO_MESA avisa os aparelhos e pedidos novos recebem FECHADA; as
// pendentes continuam decidíveis.
func (s *Session) BoardDefinirRecebimentoSolicitacoes(aberto bool) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.DefinirSolicitacoesAbertas(context.Background(), aberto); err != nil {
		return s.errResultLocked(err.Error())
	}
	msg := "Recebimento de Solicitações fechado"
	if aberto {
		msg = "Recebimento de Solicitações aberto"
	}
	return s.syncBoardAndBroadcastLocked(msg)
}

// BoardDispensarAlertaSolicitacao tira um alerta de tentativa duplicada da tela.
func (s *Session) BoardDispensarAlertaSolicitacao(alertaID int64) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.DispensarAlertaSolicitacao(context.Background(), alertaID); err != nil {
		return s.errResultLocked(err.Error())
	}
	s.broadcastWebIfRunningLocked()
	return s.okResultLocked(nil)
}

// ConflitoSolicitacaoSnapshot: a pessoa real chegou à Mesa e o nome já entrou
// por Solicitação. O remédio é reemitir o Token (a Presença não sobe e a
// Reconciliação pega o voto do impostor).
type ConflitoSolicitacaoSnapshot struct {
	ElectorID                   int64  `json:"elector_id"`
	Nome                        string `json:"nome"`
	LocalNome                   string `json:"local_nome"`
	CredenciadoPorSolicitacaoEm string `json:"credenciado_por_solicitacao_em"`
	Mensagem                    string `json:"mensagem"`
}

func (s *Session) conflitoSolicitacaoLocked(electorID int64, cause error) ActionResult {
	res := s.errResultLocked(cause.Error())
	c := &ConflitoSolicitacaoSnapshot{ElectorID: electorID, Mensagem: cause.Error()}
	if el, err := s.st.GetElector(context.Background(), electorID); err == nil {
		c.Nome, c.LocalNome, c.CredenciadoPorSolicitacaoEm = el.Nome, el.LocalNome, el.CredenciadoPorSolicitacaoEm
	}
	res.Conflito = c
	return res
}

// AlertaSolicitacaoSnapshot é uma tentativa barrada por já existir Solicitação
// ou credenciamento para o mesmo nome do rol.
type AlertaSolicitacaoSnapshot struct {
	ID        int64  `json:"id"`
	ElectorID int64  `json:"elector_id"`
	Nome      string `json:"nome"`
	LocalNome string `json:"local_nome"`
	CriadoEm  string `json:"criado_em"` // HH:MM
}

// ResumoSolicitacoesSnapshot alimenta o relatório/ata.
type ResumoSolicitacoesSnapshot struct {
	Credenciados int `json:"credenciados"`
	Recusadas    int `json:"recusadas"`
	Pendentes    int `json:"pendentes"`
}

func (s *Session) solicitacoesAbertasLocked() bool {
	ab, err := s.st.SolicitacoesAbertas(context.Background())
	return err == nil && ab
}

func (s *Session) alertasSolicitacaoLocked(congID int64) []AlertaSolicitacaoSnapshot {
	als, err := s.st.AlertasSolicitacao(context.Background(), congID)
	if err != nil {
		return nil
	}
	out := make([]AlertaSolicitacaoSnapshot, 0, len(als))
	for _, a := range als {
		out = append(out, AlertaSolicitacaoSnapshot{
			ID: a.ID, ElectorID: a.ElectorID.Int64, Nome: a.Nome, LocalNome: a.LocalNome, CriadoEm: a.CriadoEm,
		})
	}
	return out
}

func (s *Session) resumoSolicitacoesLocked(congID int64) ResumoSolicitacoesSnapshot {
	r, _ := s.st.ResumoSolicitacoes(context.Background(), congID)
	return ResumoSolicitacoesSnapshot{Credenciados: r.Credenciados, Recusadas: r.Recusadas, Pendentes: r.Pendentes}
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
