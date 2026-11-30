package blebridge

import (
	"strings"
	"testing"

	"votacao-ipb/internal/bleproto"
	"votacao-ipb/internal/store"
)

func TestFase3_EleicaoRealCompletaEPersistenciaChaves(t *testing.T) {
	dir := t.TempDir()
	mesa := NewSession()
	delegado := NewSession()
	defer mesa.Stop()
	defer delegado.Stop()

	// 1) Cria uma Eleição real de Plenária Local da UMP (sem unidades; usa Chamada / Sócio Ativo).
	created := mesa.CreateElection(dir, store.AmbitoLocal, "UMP", "UMP da IPB Central", 2026)
	if !created.OK || created.State.Board == nil {
		t.Fatalf("CreateElection falhou: %s", created.Error)
	}
	if created.State.Board.Termos.Evento != "Plenária" || created.State.Board.Termos.Credenciamento != "Chamada" {
		t.Fatalf("terminologia local incorreta: %+v", created.State.Board.Termos)
	}
	sasOriginal := created.State.SAS
	arquivo := created.State.Board.Congress.Arquivo

	// 2) Cadastra 6 sócios (suficientes para os 5 cargos do preset local) e faz Chamada em 5 (>50% quórum!).
	nomes := []string{"Ana", "Bruno", "Caio", "Dora", "Elias", "Fernanda"}
	for _, n := range nomes {
		if r := mesa.BoardAddElector(n, "", false, "1999-03-10"); !r.OK {
			t.Fatalf("BoardAddElector(%s) falhou: %s", n, r.Error)
		}
	}
	electors := mesa.State().Board.Electors
	if len(electors) != 6 {
		t.Fatalf("esperava 6 sócios no rol, veio %d", len(electors))
	}
	var tokens []string
	for i := 0; i < 5; i++ {
		r := mesa.BoardCredenciar(electors[i].ID)
		if !r.OK || len(r.IssuedToken) != 4 {
			t.Fatalf("BoardCredenciar(%s) falhou: ok=%v tok=%q err=%s", electors[i].Nome, r.OK, r.IssuedToken, r.Error)
		}
		tokens = append(tokens, r.IssuedToken)
	}

	// 3) Reabre a mesma Eleição (simulando reinício do celular da Mesa!) -> SAS e chaves preservados!
	reopened := mesa.OpenElection(dir, arquivo)
	if !reopened.OK {
		t.Fatalf("OpenElection falhou: %s", reopened.Error)
	}
	if reopened.State.SAS != sasOriginal {
		t.Fatalf("SAS mudou após reabrir eleição: antes=%s depois=%s", sasOriginal, reopened.State.SAS)
	}
	list := mesa.ListElections(dir)
	if !list.OK || len(list.Elections) != 1 || !list.Elections[0].Ativa {
		t.Fatalf("ListElections inesperado: %+v", list)
	}

	// 4) Declara Abertura (quórum 5/6 > 50% e 5 elegíveis >= 5 cargos).
	ab := mesa.BoardDeclararAbertura()
	if !ab.OK || !ab.State.Board.Congress.AberturaDeclarada {
		t.Fatalf("BoardDeclararAbertura falhou: %s", ab.Error)
	}

	// 5) Conecta Delegado e valida token ANTES mesmo do 1º escrutínio abrir (VALIDAR_TOKEN 74B E2EE)!
	delegado.StartVoter(mesa.State().PairingURI)
	nodes := map[string]*Session{"mesa": mesa, "delegado": delegado}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("delegado", 185).Send)...)
	q = append(q, toQueue("delegado", delegado.PeerConnected("mesa", 185).Send)...)
	entregaEmMalha(t, nodes, q)

	valOK := delegado.VoterValidateToken(tokens[0])
	if !valOK.OK {
		t.Fatalf("VoterValidateToken falhou: %s", valOK.Error)
	}
	entregaEmMalha(t, nodes, toQueue("delegado", valOK.Send))
	if tv := delegado.State().TokenValidation; tv == nil || !tv.Resolved || !tv.Valid {
		t.Fatalf("esperava token válido confirmado pela Mesa, veio %+v", tv)
	}

	// Token inexistente -> rejeitado!
	valBad := delegado.VoterValidateToken("ZZZZ")
	entregaEmMalha(t, nodes, toQueue("delegado", valBad.Send))
	if tv := delegado.State().TokenValidation; tv == nil || !tv.Resolved || tv.Valid {
		t.Fatalf("esperava token ZZZZ inválido, veio %+v", tv)
	}

	// 6) Abre 1º cargo (Presidente), consulta atribuições do GTSI pela referência da cédula e vota.
	posID := mesa.State().Board.Positions[0].ID
	openPos := mesa.BoardOpenPosition(posID, nil)
	if !openPos.OK {
		t.Fatalf("BoardOpenPosition falhou: %s", openPos.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", openPos.Send))

	ced := delegado.State().Cedula
	if ced == nil || ced.AtribuicaoRef == "" {
		t.Fatalf("esperava cédula com AtribuicaoRef do GTSI, veio %+v", ced)
	}
	atrib := delegado.AtribuicaoPorRef(ced.AtribuicaoRef)
	if !atrib.OK || atrib.Atribuicao == nil || len(atrib.Atribuicao.Itens) == 0 {
		t.Fatalf("AtribuicaoPorRef(%q) falhou: %+v", ced.AtribuicaoRef, atrib)
	}

	vRes := delegado.CastVote(tokens[0], bleproto.VoteCandidato, ced.Votaveis[0].ElectorID)
	entregaEmMalha(t, nodes, toQueue("delegado", vRes.Send))
	if tr := delegado.State().VoteTracker; tr == nil || tr.Pending || tr.StatusText != "ACEITO" {
		t.Fatalf("esperava voto ACEITO, veio %+v", tr)
	}

	// 7) Encerra escrutínio -> Delegado registra no histórico de resultados; gera Ata/Relatório.
	closeRes := mesa.BoardCloseRound()
	if !closeRes.OK {
		t.Fatalf("BoardCloseRound falhou: %s", closeRes.Error)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", closeRes.Send))
	if len(delegado.State().ResultadosHistorico) != 1 {
		t.Fatalf("esperava 1 resultado no histórico do delegado, veio %d", len(delegado.State().ResultadosHistorico))
	}

	rep := mesa.BoardExportReport()
	if !rep.OK || !strings.Contains(rep.ReportText, "UMP da IPB Central") || !strings.Contains(rep.ReportText, "[ELEITO]") {
		t.Fatalf("relatório inesperado: ok=%v err=%s text=%q", rep.OK, rep.Error, rep.ReportText)
	}

	// 8) Desfazer (ADR-0006) via Dispatch JSON reabre o escrutínio e incrementa state_ver!
	stateBeforeUndo := mesa.State().Anuncio.StateVer
	undoRes := mesa.Dispatch(`{"cmd":"board_undo_last"}`)
	if !undoRes.OK || undoRes.State.Anuncio.StateVer <= stateBeforeUndo {
		t.Fatalf("UndoLast falhou ou não incrementou state_ver: %+v", undoRes)
	}
}
