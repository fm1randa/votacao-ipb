package blebridge

import (
	"strings"
	"testing"
	"time"

	"votacao-ipb/internal/store"
)

// Solicitação de acesso completa pelo BLE (#30): fora do rol, todos os status
// chegando ao votante, ações da Mesa e reinício do app da Mesa.

// conectaDireto pareia os votantes direto com a Mesa e entrega o sync inicial.
func conectaDireto(t *testing.T, mesa *Session, votantes map[string]*Session) map[string]*Session {
	t.Helper()
	nodes := map[string]*Session{"mesa": mesa}
	var q []queuedFrame
	for nome, v := range votantes {
		if r := v.StartVoter(mesa.State().PairingURI); !r.OK {
			t.Fatalf("StartVoter(%s): %s", nome, r.Error)
		}
		nodes[nome] = v
		q = append(q, toQueue("mesa", mesa.PeerConnected(nome, 185).Send)...)
		q = append(q, toQueue(nome, v.PeerConnected("mesa", 185).Send)...)
	}
	entregaEmMalha(t, nodes, q)
	return nodes
}

func statusSol(s *Session) string {
	if sol := s.State().Solicitacao; sol != nil {
		return sol.Status
	}
	return "<nenhuma>"
}

func TestSolicitacaoForaDoRolBLE_MesaEditaAntesDeAprovarECredencia(t *testing.T) {
	mesa := mesaComNovosNoRol(t)
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"delegado": delegado})

	if an := delegado.State().Anuncio; an == nil || !an.ForaDoRolPedeUnidade {
		t.Fatalf("no Âmbito federado o anúncio avisa que fora do rol pede a unidade: %+v", an)
	}
	if r := delegado.VoterSolicitarAcessoForaDoRol("", "IPB Nova", "", false); r.OK {
		t.Fatal("sem nome o app não deveria enviar")
	}
	sol := delegado.VoterSolicitarAcessoForaDoRol("Joao Sem Rol", "IPB Nova", "2003-02-01", false)
	if !sol.OK {
		t.Fatalf("VoterSolicitarAcessoForaDoRol: %s", sol.Error)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))
	if st := statusSol(delegado); st != "pendente" {
		t.Fatalf("esperava pendente, veio %s", st)
	}
	if s := delegado.State().Solicitacao; s.Nome != "Joao Sem Rol" || !s.ForaDoRol {
		t.Fatalf("snapshot do votante deveria mostrar o pedido fora do rol: %+v", s)
	}
	fila := mesa.State().Board.Solicitacoes
	if len(fila) != 1 || fila[0].NoRol || fila[0].LocalNome != "IPB Nova" || fila[0].Nascimento != "2003-02-01" {
		t.Fatalf("fila da Mesa inesperada: %+v", fila)
	}

	// A Mesa corrige o nome e aprova: entra no rol já credenciado.
	ap := mesa.BoardAprovarSolicitacaoEditada(fila[0].ID, "João Sem Rol", "IPB Nova", "2003-02-01", false)
	if !ap.OK {
		t.Fatalf("BoardAprovarSolicitacaoEditada: %s", ap.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", ap.Send))
	if s := delegado.State().Solicitacao; s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("esperava Token aberto, veio %+v", s)
	}
	achou := false
	for _, e := range mesa.State().Board.Electors {
		if e.Nome == "João Sem Rol" {
			achou = e.Credenciado && e.Presente && e.LocalNome == "IPB Nova" && e.CredenciadoPorSolicitacaoEm != ""
		}
	}
	if !achou {
		t.Fatalf("o nome corrigido deveria estar no rol credenciado por Solicitação: %+v", mesa.State().Board.Electors)
	}
}

func TestSolicitacaoBLE_ForaDoRolSemUnidadeVoltaInvalida(t *testing.T) {
	mesa := mesaComNovosNoRol(t)
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"delegado": delegado})
	sol := delegado.VoterSolicitarAcessoForaDoRol("Sem Unidade", "", "", false)
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))
	if st := statusSol(delegado); st != "invalida" {
		t.Fatalf("sem unidade nem Nato no Âmbito federado: esperava invalida, veio %s", st)
	}
	if n := len(mesa.State().Board.Solicitacoes); n != 0 {
		t.Fatalf("pedido inválido não entra na fila: %d", n)
	}
}

func TestSolicitacaoBLE_RecusadaChegaEPodePedirDeNovo(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Rita Recusada")
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"delegado": delegado})
	eid := idNoRol(t, delegado, "Rita Recusada")

	entregaEmMalha(t, nodes, toQueue("delegado", delegado.VoterSolicitarAcesso(eid).Send))
	id := mesa.State().Board.Solicitacoes[0].ID
	rec := mesa.BoardRecusarSolicitacao(id)
	if !rec.OK {
		t.Fatalf("BoardRecusarSolicitacao: %s", rec.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", rec.Send))
	if st := statusSol(delegado); st != "recusada" {
		t.Fatalf("esperava recusada, veio %s", st)
	}
	if n := len(mesa.State().Board.Solicitacoes); n != 0 {
		t.Fatalf("recusada sai da fila: %d", n)
	}
	// Status final: o app para de retransmitir.
	delegado.now = func() time.Time { return time.Now().Add(time.Hour) }
	if r := delegado.TickRetransmit(); len(r.Send) != 0 {
		t.Fatal("depois da recusa o app não retransmite o pedido antigo")
	}

	// Pede de novo (pedido novo): volta à fila.
	de := delegado.VoterSolicitarAcesso(eid)
	if !de.OK {
		t.Fatalf("depois da recusa deveria poder pedir de novo: %s", de.Error)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", de.Send))
	if st := statusSol(delegado); st != "pendente" {
		t.Fatalf("novo pedido deveria ficar pendente, veio %s", st)
	}
	if n := len(mesa.State().Board.Solicitacoes); n != 1 {
		t.Fatalf("novo pedido deveria entrar na fila: %d", n)
	}
}

func TestSolicitacaoBLE_DuplicadaViraAlertaDispensavel(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Ivo Disputado")
	um, dois := NewSession(), NewSession()
	defer mesa.Stop()
	defer um.Stop()
	defer dois.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"um": um, "dois": dois})
	eid := idNoRol(t, um, "Ivo Disputado")

	entregaEmMalha(t, nodes, toQueue("um", um.VoterSolicitarAcesso(eid).Send))
	entregaEmMalha(t, nodes, toQueue("dois", dois.VoterSolicitarAcesso(eid).Send))
	if st := statusSol(dois); st != "duplicada" {
		t.Fatalf("esperava duplicada, veio %s", st)
	}
	al := mesa.State().Board.AlertasSolicitacao
	if len(al) != 1 || al[0].Nome != "Ivo Disputado" {
		t.Fatalf("a tentativa duplicada deveria virar alerta para a Mesa: %+v", al)
	}
	if r := mesa.BoardDispensarAlertaSolicitacao(al[0].ID); !r.OK {
		t.Fatalf("BoardDispensarAlertaSolicitacao: %s", r.Error)
	}
	if al := mesa.State().Board.AlertasSolicitacao; len(al) != 0 {
		t.Fatalf("alerta dispensado sai da tela: %+v", al)
	}
}

func TestSolicitacaoBLE_InterruptorDaMesaFechaEAbre(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Teo Tardio")
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"delegado": delegado})
	eid := idNoRol(t, delegado, "Teo Tardio")

	// Pedido em trânsito quando a Mesa fecha: responde fechada.
	sol := delegado.VoterSolicitarAcesso(eid)
	fecha := mesa.BoardDefinirRecebimentoSolicitacoes(false)
	if !fecha.OK || fecha.State.Board.SolicitacoesAbertas {
		t.Fatalf("BoardDefinirRecebimentoSolicitacoes(false): %+v", fecha.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", fecha.Send))
	entregaEmMalha(t, nodes, toQueue("delegado", sol.Send))
	if st := statusSol(delegado); st != "fechada" {
		t.Fatalf("esperava fechada, veio %s", st)
	}
	if an := delegado.State().Anuncio; an.SolicitacoesAbertas {
		t.Fatal("o anúncio deveria mostrar o recebimento fechado")
	}

	abre := mesa.BoardDefinirRecebimentoSolicitacoes(true)
	entregaEmMalha(t, nodes, toQueue("mesa", abre.Send))
	if !abre.State.Board.SolicitacoesAbertas || !delegado.State().Anuncio.SolicitacoesAbertas {
		t.Fatal("reabrir o recebimento deveria chegar ao votante")
	}
	entregaEmMalha(t, nodes, toQueue("delegado", delegado.VoterSolicitarAcesso(eid).Send))
	if st := statusSol(delegado); st != "pendente" {
		t.Fatalf("com o recebimento reaberto, esperava pendente, veio %s", st)
	}
}

func TestSolicitacaoBLE_EleicaoEncerradaChegaAoVotante(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Ugo Pendente", "Vera Atrasada")
	um, dois := NewSession(), NewSession()
	defer mesa.Stop()
	defer um.Stop()
	defer dois.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"um": um, "dois": dois})

	entregaEmMalha(t, nodes, toQueue("um", um.VoterSolicitarAcesso(idNoRol(t, um, "Ugo Pendente")).Send))
	emTransito := dois.VoterSolicitarAcesso(idNoRol(t, dois, "Vera Atrasada"))

	if r := mesa.BoardCloseRound(); !r.OK {
		t.Fatalf("BoardCloseRound: %s", r.Error)
	}
	enc := mesa.BoardSetEleicaoEncerrada(true)
	if !enc.OK {
		t.Fatalf("encerrar: %s", enc.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", enc.Send))
	if st := statusSol(um); st != "encerrada" {
		t.Fatalf("pendente com a Eleição encerrada: esperava encerrada, veio %s", st)
	}
	entregaEmMalha(t, nodes, toQueue("dois", emTransito.Send))
	if st := statusSol(dois); st != "encerrada" {
		t.Fatalf("pedido após o encerramento: esperava encerrada, veio %s", st)
	}

	// Reabrir a Eleição devolve o pedido à espera.
	re := mesa.BoardSetEleicaoEncerrada(false)
	entregaEmMalha(t, nodes, toQueue("mesa", re.Send))
	if st := statusSol(um); st != "pendente" {
		t.Fatalf("reaberta, o pedido volta a pendente, veio %s", st)
	}
}

func TestSolicitacaoBLE_ConflitoComCredenciamentoEReemissao(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Lia Real")
	impostor := NewSession()
	defer mesa.Stop()
	defer impostor.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"impostor": impostor})
	eid := idNoRol(t, impostor, "Lia Real")
	entregaEmMalha(t, nodes, toQueue("impostor", impostor.VoterSolicitarAcesso(eid).Send))
	entregaEmMalha(t, nodes, toQueue("mesa", mesa.BoardAprovarSolicitacao(mesa.State().Board.Solicitacoes[0].ID).Send))

	// A pessoa real chega à Mesa: credenciar acusa o conflito.
	cr := mesa.BoardCredenciar(int64(eid))
	if cr.OK || cr.Conflito == nil {
		t.Fatalf("credenciar quem entrou por Solicitação deveria devolver o conflito: %+v", cr)
	}
	if cr.Conflito.ElectorID != int64(eid) || cr.Conflito.Nome != "Lia Real" || cr.Conflito.CredenciadoPorSolicitacaoEm == "" {
		t.Fatalf("conflito incompleto: %+v", cr.Conflito)
	}
	presentes := mesa.State().Board.Quorum.Presentes
	re := mesa.BoardReemitirToken()
	if !re.OK || len(re.IssuedToken) != 4 {
		t.Fatalf("reemitir: %+v", re)
	}
	if p := mesa.State().Board.Quorum.Presentes; p != presentes {
		t.Fatalf("a reemissão não sobe a Presença: %d → %d", presentes, p)
	}
}

func TestSolicitacaoBLE_ReinicioDaMesaNaoPerdePendenteNemTokenAprovado(t *testing.T) {
	dir := t.TempDir()
	mesa := NewSession()
	cr := mesa.CreateElection(dir, store.AmbitoFederacao, "UMP", "Federação Teste", 2026)
	if !cr.OK {
		t.Fatalf("CreateElection: %s", cr.Error)
	}
	arquivo := cr.State.Board.Congress.Arquivo
	for _, n := range []string{"Ana Antes", "Beto Depois"} {
		if r := mesa.BoardAddElector(n, "IPB Central", false, "2000-01-01"); !r.OK {
			t.Fatal(r.Error)
		}
	}
	um, dois := NewSession(), NewSession()
	defer um.Stop()
	defer dois.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"um": um, "dois": dois})
	entregaEmMalha(t, nodes, toQueue("um", um.VoterSolicitarAcesso(idNoRol(t, um, "Ana Antes")).Send))
	entregaEmMalha(t, nodes, toQueue("dois", dois.VoterSolicitarAcesso(idNoRol(t, dois, "Beto Depois")).Send))

	// A Mesa aprova Ana e o app cai antes de a resposta chegar a alguém.
	var idAna int64
	for _, f := range mesa.State().Board.Solicitacoes {
		if f.Nome == "Ana Antes" {
			idAna = f.ID
		}
	}
	if r := mesa.BoardAprovarSolicitacao(idAna); !r.OK {
		t.Fatal(r.Error)
	}
	mesa.Stop()

	// Reinício: mesma Eleição, mesmas chaves.
	mesa2 := NewSession()
	defer mesa2.Stop()
	if r := mesa2.OpenElection(dir, arquivo); !r.OK {
		t.Fatalf("OpenElection: %s", r.Error)
	}
	nodes["mesa"] = mesa2
	var q []queuedFrame
	for _, nome := range []string{"um", "dois"} {
		q = append(q, toQueue("mesa", mesa2.PeerConnected(nome, 185).Send)...)
		q = append(q, toQueue(nome, nodes[nome].PeerConnected("mesa", 185).Send)...)
	}
	entregaEmMalha(t, nodes, q)
	// Ana ainda espera (pendente): a retransmissão periódica alcança a Mesa nova.
	entregaEmMalha(t, nodes, toQueue("um", um.VoterConsultarSolicitacao().Send))
	if s := um.State().Solicitacao; s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("o Token aprovado antes do reinício deveria chegar a quem pediu: %+v", s)
	}
	if strings.Contains(mesa2.State().JSON(), `"`+um.State().Solicitacao.Token+`"`) {
		t.Fatal("o Token não pode aparecer no snapshot da Mesa")
	}

	// O pendente segue na fila; a retransmissão não vira duplicada.
	consulta := dois.VoterConsultarSolicitacao()
	entregaEmMalha(t, nodes, toQueue("dois", consulta.Send))
	if st := statusSol(dois); st != "pendente" {
		t.Fatalf("retransmissão após o reinício deveria seguir pendente, veio %s", st)
	}
	if al := mesa2.State().Board.AlertasSolicitacao; len(al) != 0 {
		t.Fatalf("retransmissão do mesmo pedido não é tentativa duplicada: %+v", al)
	}
	fila := mesa2.State().Board.Solicitacoes
	if len(fila) != 1 || fila[0].Nome != "Beto Depois" {
		t.Fatalf("fila após reinício: %+v", fila)
	}
	ap := mesa2.BoardAprovarSolicitacao(fila[0].ID)
	entregaEmMalha(t, nodes, toQueue("mesa", ap.Send))
	if s := dois.State().Solicitacao; s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("aprovação após o reinício deveria entregar o Token: %+v", s)
	}
}
