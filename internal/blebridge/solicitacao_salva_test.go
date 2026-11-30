package blebridge

import (
	"encoding/json"
	"testing"
)

// Solicitação salva (#31): o app guarda o pedido em andamento e, reaberto,
// continua esperando a mesma Solicitação — sem pedir de novo (o que viraria
// tentativa duplicada) e ainda capaz de abrir o Token selado.

func TestSolicitacaoSalva_ReabrirOAppContinuaEsperandoERecebeOToken(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Paula Paciente")
	antes := NewSession()
	defer mesa.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"antes": antes})
	eid := idNoRol(t, antes, "Paula Paciente")

	entregaEmMalha(t, nodes, toQueue("antes", antes.VoterSolicitarAcesso(eid).Send))
	sol := antes.State().Solicitacao
	if sol == nil || sol.Status != "pendente" || sol.Salva == "" {
		t.Fatalf("pedido pendente deveria trazer a versão salva: %+v", sol)
	}
	salva := sol.Salva
	antes.Stop() // o app foi fechado
	mesa.PeerDisconnected("antes")

	depois := NewSession()
	defer depois.Stop()
	nodes = conectaDireto(t, mesa, map[string]*Session{"depois": depois})
	cmd, _ := json.Marshal(map[string]string{"cmd": "voter_restaurar_solicitacao", "solicitacao_salva": salva})
	r := depois.Dispatch(string(cmd))
	if !r.OK {
		t.Fatalf("voter_restaurar_solicitacao: %s", r.Error)
	}
	if s := depois.State().Solicitacao; s == nil || s.Nome != "Paula Paciente" {
		t.Fatalf("o pedido restaurado deveria aparecer no snapshot: %+v", s)
	}
	entregaEmMalha(t, nodes, toQueue("depois", r.Send))
	if st := statusSol(depois); st != "pendente" {
		t.Fatalf("depois de reabrir, a consulta deveria voltar pendente: %s", st)
	}
	if al := mesa.State().Board.AlertasSolicitacao; len(al) != 0 {
		t.Fatalf("reabrir o app não pode virar tentativa duplicada: %+v", al)
	}
	if n := len(mesa.State().Board.Solicitacoes); n != 1 {
		t.Fatalf("a fila continua com uma Solicitação: %d", n)
	}

	ap := mesa.BoardAprovarSolicitacao(mesa.State().Board.Solicitacoes[0].ID)
	if !ap.OK {
		t.Fatalf("BoardAprovarSolicitacao: %s", ap.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", ap.Send))
	if s := depois.State().Solicitacao; s.Status != "aprovada" || len(s.Token) != 4 {
		t.Fatalf("o aparelho reaberto deveria abrir o Token: %+v", s)
	}
	if s := depois.State().Solicitacao; s.Salva != "" {
		t.Fatal("com o Token entregue não há mais pedido a guardar")
	}
}

func TestSolicitacaoSalva_OutraEleicaoNaoRestaura(t *testing.T) {
	mesa := mesaComNovosNoRol(t, "Paula Paciente")
	outra := mesaComNovosNoRol(t)
	antes := NewSession()
	defer mesa.Stop()
	defer outra.Stop()
	nodes := conectaDireto(t, mesa, map[string]*Session{"antes": antes})
	entregaEmMalha(t, nodes, toQueue("antes", antes.VoterSolicitarAcesso(idNoRol(t, antes, "Paula Paciente")).Send))
	salva := antes.State().Solicitacao.Salva
	antes.Stop()

	depois := NewSession()
	defer depois.Stop()
	conectaDireto(t, outra, map[string]*Session{"depois": depois})
	cmd, _ := json.Marshal(map[string]string{"cmd": "voter_restaurar_solicitacao", "solicitacao_salva": salva})
	if r := depois.Dispatch(string(cmd)); r.OK {
		t.Fatal("pedido salvo de outra eleição não deveria ser restaurado")
	}
	if depois.State().Solicitacao != nil {
		t.Fatal("nada deveria ser restaurado")
	}
}
