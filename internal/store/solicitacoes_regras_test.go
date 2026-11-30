package store

import (
	"context"
	"errors"
	"testing"
)

// Regras da Solicitação de acesso além do tracer bullet (#28): recusa, fora do
// rol, interruptor, conflito e relatório.

func TestSolicitacao_RecusaAvisaQuemPediuELiberaONome(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	resgate, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	if err != nil {
		t.Fatal(err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	antes, _ := st.Operations(ctx)
	if err := st.RecusarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if depois, _ := st.Operations(ctx); len(depois) != len(antes) {
		t.Fatal("recusar não é Operação do Histórico")
	}
	if r, _ := st.ResgatarSolicitacao(ctx, resgate); r.Status != SolicitacaoRecusada || r.Token != "" {
		t.Fatalf("quem pediu deveria ver recusada, sem Token: %+v", r)
	}
	if ana, _ := st.GetElector(ctx, ids["Ana"]); ana.Credenciado || ana.Presente {
		t.Fatalf("recusar não credencia: %+v", ana)
	}
	if pend, _ := st.SolicitacoesPendentes(ctx, cong); len(pend) != 0 {
		t.Fatalf("recusada sai da fila: %+v", pend)
	}
	if err := st.RecusarSolicitacao(ctx, pend[0].ID); err != ErrSolicitacaoNaoPendente {
		t.Fatalf("recusar de novo: esperava ErrSolicitacaoNaoPendente, veio %v", err)
	}
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != ErrSolicitacaoNaoPendente {
		t.Fatalf("aprovar recusada: esperava ErrSolicitacaoNaoPendente, veio %v", err)
	}
	// O nome fica livre para uma nova Solicitação.
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != nil {
		t.Fatalf("depois da recusa, Ana deveria poder pedir de novo: %v", err)
	}
}

func TestSolicitacao_DuplicadaViraAlertaParaAMesa(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != nil {
		t.Fatal(err)
	}
	if al, _ := st.AlertasSolicitacao(ctx, cong); len(al) != 0 {
		t.Fatalf("sem tentativa duplicada não há alerta: %+v", al)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != ErrSolicitacaoDuplicada {
		t.Fatalf("esperava ErrSolicitacaoDuplicada, veio %v", err)
	}
	al, err := st.AlertasSolicitacao(ctx, cong)
	if err != nil {
		t.Fatal(err)
	}
	if len(al) != 1 || al[0].Nome != "Ana" || al[0].LocalNome != "IP Central" {
		t.Fatalf("alerta da Mesa: esperava Ana (IP Central), veio %+v", al)
	}
	if pend, _ := st.SolicitacoesPendentes(ctx, cong); len(pend) != 1 {
		t.Fatalf("a tentativa duplicada não entra na fila: %+v", pend)
	}
	if err := st.DispensarAlertaSolicitacao(ctx, al[0].ID); err != nil {
		t.Fatal(err)
	}
	if al, _ := st.AlertasSolicitacao(ctx, cong); len(al) != 0 {
		t.Fatalf("alerta dispensado some: %+v", al)
	}
}

func TestSolicitacao_CredenciarManualResolveAPendenteSemSegundoToken(t *testing.T) {
	// A Mesa credencia a pessoa à mão enquanto a Solicitação dela está na fila:
	// a Solicitação é resolvida (recusada) e uma aprovação posterior não entrega
	// um segundo Token.
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	resgate, _ := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if _, err := st.Credenciar(ctx, cong, ids["Ana"]); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.SolicitacoesPendentes(ctx, cong); len(p) != 0 {
		t.Fatalf("credenciar à mão tira a Solicitação da fila: %+v", p)
	}
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != ErrSolicitacaoNaoPendente {
		t.Fatalf("aprovar depois do Credenciamento manual: esperava ErrSolicitacaoNaoPendente, veio %v", err)
	}
	if q, _ := st.Quorum(ctx, cong); q.TokensEntregues != 1 {
		t.Fatalf("só um Token pode ter sido entregue, vieram %d", q.TokensEntregues)
	}
	r, _ := st.ResgatarSolicitacao(ctx, resgate)
	if r.Status != SolicitacaoRecusada || r.Motivo != MotivoCredenciadoPelaMesa || r.Token != "" {
		t.Fatalf("quem pediu vê que já foi credenciado pela Mesa (sem Token): %+v", r)
	}
	if res, _ := st.ResumoSolicitacoes(ctx, cong); res.Recusadas != 0 {
		t.Fatalf("Credenciamento manual não é recusa no relatório/ata: %+v", res)
	}
	// Desfazer o Credenciamento manual devolve a Solicitação à fila.
	must(t, st.UndoLast(ctx))
	if p, _ := st.SolicitacoesPendentes(ctx, cong); len(p) != 1 {
		t.Fatalf("Desfazer devolve a Solicitação à fila: %+v", p)
	}
}

func TestSolicitacao_InterruptorLigadoPorPadraoEFechadoBarraNovas(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	if aberto, err := st.SolicitacoesAbertas(ctx); err != nil || !aberto {
		t.Fatalf("recebimento deveria vir ligado: %v %v", aberto, err)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != nil {
		t.Fatal(err)
	}
	must(t, st.DefinirSolicitacoesAbertas(ctx, false))
	if aberto, _ := st.SolicitacoesAbertas(ctx); aberto {
		t.Fatal("deveria estar fechado")
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Bruno"]); err != ErrSolicitacoesFechadas {
		t.Fatalf("fechado: esperava ErrSolicitacoesFechadas, veio %v", err)
	}
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{Nome: "Zeca", LocalNome: "IP Central"}); err != ErrSolicitacoesFechadas {
		t.Fatalf("fechado (fora do rol): esperava ErrSolicitacoesFechadas, veio %v", err)
	}
	// As pendentes continuam visíveis e decidíveis.
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 {
		t.Fatalf("fechar mantém as pendentes: %+v", pend)
	}
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	must(t, st.DefinirSolicitacoesAbertas(ctx, true))
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Bruno"]); err != nil {
		t.Fatalf("reaberto deveria aceitar: %v", err)
	}
}

func TestSolicitacao_ForaDoRolAprovadaIncluiNoRolECredencia(t *testing.T) {
	ctx := context.Background()
	st, cong, _ := setupSolicitacao(t)
	resgate, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{
		Nome: "Zeca Novo", LocalNome: "ip central", Nascimento: "2000-05-05"})
	if err != nil {
		t.Fatal(err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 || pend[0].NoRol() || pend[0].Nome != "Zeca Novo" || pend[0].LocalNome != "IP Central" {
		t.Fatalf("fila: esperava Zeca Novo fora do rol com a UMP Local existente, veio %+v", pend)
	}
	// A Mesa corrige a grafia e aprova: inclui no rol e credencia num passo.
	must(t, st.AprovarSolicitacaoForaDoRol(ctx, pend[0].ID, ElectorInput{
		Nome: "José Novo", LocalNome: "IP Central", Nascimento: "2000-05-05"}))
	op, _, _ := st.LastOperation(ctx)
	if op.Descricao != "Credenciou José Novo (Solicitação de acesso)" {
		t.Fatalf("Operação: %q", op.Descricao)
	}
	els, _ := st.Electors(ctx, cong)
	var ze *Elector
	for i := range els {
		if els[i].Nome == "José Novo" {
			ze = &els[i]
		}
	}
	if ze == nil || !ze.Credenciado || !ze.Presente || ze.LocalNome != "IP Central" ||
		ze.Nascimento.String != "2000-05-05" {
		t.Fatalf("José deveria entrar no rol credenciado na IP Central: %+v", ze)
	}
	if locs, _ := st.Locals(ctx, cong); len(locs) != 2 {
		t.Fatalf("não pode duplicar a UMP Local existente: %+v", locs)
	}
	r, _ := st.ResgatarSolicitacao(ctx, resgate)
	if r.Status != SolicitacaoAprovada || len(r.Token) != tokenLen {
		t.Fatalf("resgate: %+v", r)
	}
	// Desfazer tira José do rol e devolve a Solicitação à fila.
	must(t, st.UndoLast(ctx))
	if els, _ := st.Electors(ctx, cong); len(els) != 4 {
		t.Fatalf("Desfazer tira José do rol: %d no rol", len(els))
	}
	if p, _ := st.SolicitacoesPendentes(ctx, cong); len(p) != 1 || p[0].NoRol() {
		t.Fatalf("Desfazer devolve a Solicitação fora do rol à fila: %+v", p)
	}
}

func TestSolicitacao_ForaDoRolComUMPLocalNovaCriaAUnidade(t *testing.T) {
	ctx := context.Background()
	st, cong, _ := setupSolicitacao(t)
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{
		Nome: "Lia", LocalNome: "IP da Serra", Nascimento: "2001-01-01"}); err != nil {
		t.Fatal(err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	// Sem edição: aprova com os dados enviados.
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	locs, _ := st.Locals(ctx, cong)
	if len(locs) != 3 {
		t.Fatalf("a UMP Local nova deveria ser criada: %+v", locs)
	}
	q, _ := st.Quorum(ctx, cong)
	if q.Presentes != 1 || q.UnidadesRepr != 1 || q.UnidadesTotal != 3 {
		t.Fatalf("quórum: %+v", q)
	}
}

func TestSolicitacao_ForaDoRolNatoSoNosFederadosEDispensaUMPLocal(t *testing.T) {
	ctx := context.Background()
	st, cong, _ := setupSolicitacao(t) // Federação
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{Nome: "Sem Unidade", Nascimento: "2000-01-01"}); err == nil {
		t.Fatal("federado sem UMP Local e sem Nato deveria ser barrado")
	}
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{Nome: "Pres. Diretoria", Nato: true, Nascimento: "1990-01-01"}); err != nil {
		t.Fatalf("Nato dispensa UMP Local: %v", err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 || !pend[0].Nato {
		t.Fatalf("fila deveria marcar Nato: %+v", pend)
	}
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	els, _ := st.Electors(ctx, cong)
	for _, e := range els {
		if e.Nome == "Pres. Diretoria" && (!e.Nato || e.LocalID.Valid || !e.Credenciado) {
			t.Fatalf("Nato aprovado: %+v", e)
		}
	}
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{Nome: "  "}); err == nil {
		t.Fatal("nome vazio deveria ser barrado")
	}
}

func TestSolicitacao_ForaDoRolNoAmbitoLocalSoONome(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cong, err := st.SetupCongress(ctx, AmbitoLocal, "UMP", "IP Teste", 2026, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Nato e UMP Local não existem no Âmbito local: são ignorados.
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{Nome: "Sócio Novo", Nato: true, LocalNome: "X"}); err != nil {
		t.Fatal(err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 || pend[0].Nato || pend[0].LocalNome != "" {
		t.Fatalf("Âmbito local: só o nome, veio %+v", pend)
	}
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	if op, _, _ := st.LastOperation(ctx); op.Descricao != "Registrou na chamada: Sócio Novo (Solicitação de acesso)" {
		t.Fatalf("Operação: %q", op.Descricao)
	}
	if locs, _ := st.Locals(ctx, cong); len(locs) != 0 {
		t.Fatalf("Âmbito local não cria unidade: %+v", locs)
	}
}

func TestSolicitacao_ForaDoRolEleicaoEncerradaBarra(t *testing.T) {
	ctx := context.Background()
	st, cong, _ := setupSolicitacao(t)
	must(t, st.EncerrarEleicao(ctx, cong))
	if _, err := st.SolicitarAcessoForaDoRol(ctx, cong, ForaDoRol{Nome: "Zeca", LocalNome: "IP Central"}); err != ErrEleicaoEncerrada {
		t.Fatalf("esperava ErrEleicaoEncerrada, veio %v", err)
	}
}

func TestSolicitacao_ReiniciarEResetarLimpamAlertas(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]) // duplicada → alerta
	must(t, st.ReiniciarEleicao(ctx, cong))
	if al, _ := st.AlertasSolicitacao(ctx, cong); len(al) != 0 {
		t.Fatalf("Reiniciar limpa os alertas: %+v", al)
	}
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	must(t, st.ResetEleicao(ctx))
	if al, _ := st.AlertasSolicitacao(ctx, cong); len(al) != 0 {
		t.Fatalf("Resetar limpa os alertas: %+v", al)
	}
}

func TestSolicitacao_ConflitoMarcaORolEBloqueiaCredenciarDeNovo(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))

	ana, _ := st.GetElector(ctx, ids["Ana"])
	if len(ana.CredenciadoPorSolicitacaoEm) != len("15:04") {
		t.Fatalf("o rol deveria marcar a hora do credenciamento por Solicitação: %+v", ana)
	}
	if bruno, _ := st.GetElector(ctx, ids["Bruno"]); bruno.CredenciadoPorSolicitacaoEm != "" {
		t.Fatalf("Bruno não entrou por Solicitação: %+v", bruno)
	}
	// A pessoa real chega e a Mesa tenta credenciar: barrado com o alerta.
	_, err := st.Credenciar(ctx, cong, ids["Ana"])
	if !errors.Is(err, ErrCredenciadoPorSolicitacao) {
		t.Fatalf("esperava ErrCredenciadoPorSolicitacao, veio %v", err)
	}
	if q, _ := st.Quorum(ctx, cong); q.TokensEntregues != 1 {
		t.Fatalf("o Credenciar barrado não entrega Token: %d", q.TokensEntregues)
	}
}

func TestSolicitacao_ReemissaoAposConflitoDisparaAReconciliacao(t *testing.T) {
	// Um impostor pediu no nome de Ana e foi aprovado; a Ana real chega, a Mesa
	// vê o alerta e reemite. A Presença não sobe, então se os dois votam,
	// depositados > presentes (ADR-0002/0017).
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	for _, n := range []string{"Bruno", "Caio"} {
		if _, err := st.Credenciar(ctx, cong, ids[n]); err != nil {
			t.Fatal(err)
		}
	}
	bruno, _ := st.GetElector(ctx, ids["Bruno"])
	presentesExtra(t, st, cong, &bruno.LocalID.Int64, 8)
	must(t, st.DeclararAbertura(ctx, cong))

	resgate, _ := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]) // impostor
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	impostor, _ := st.ResgatarSolicitacao(ctx, resgate)

	qAntes, _ := st.Quorum(ctx, cong)
	real, err := st.IssueToken(ctx, cong) // reemissão para a Ana real
	if err != nil {
		t.Fatal(err)
	}
	qDepois, _ := st.Quorum(ctx, cong)
	if qDepois.Presentes != qAntes.Presentes {
		t.Fatalf("a reemissão não sobe a Presença: %d → %d", qAntes.Presentes, qDepois.Presentes)
	}

	pos, _ := st.Positions(ctx, cong)
	rd, err := st.AbrirCargo(ctx, cong, pos[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Todos os presentes votam, mais o impostor.
	presentes, _ := st.PresentElectors(ctx, cong)
	votos := 0
	for _, tok := range append(tokensEntreguesExceto(t, st, cong, impostor.Token, real), impostor.Token, real) {
		if err := st.CastVote(ctx, rd.ID, tok, "branco", 0); err == nil {
			votos++
		}
	}
	res, err := st.Tally(ctx, rd.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Presentes != len(presentes) || res.Depositados <= res.Presentes {
		t.Fatalf("Reconciliação deveria detectar o voto do impostor: depositados %d, presentes %d (votos %d)",
			res.Depositados, res.Presentes, votos)
	}
}

// tokensEntreguesExceto lista os Tokens entregues da Eleição, sem os excluídos.
func tokensEntreguesExceto(t *testing.T, st *Store, cong int64, excluir ...string) []string {
	t.Helper()
	rows, err := st.db.Query(`SELECT token FROM token WHERE congress_id = ? AND entregue = 1`, cong)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	fora := map[string]bool{}
	for _, e := range excluir {
		fora[e] = true
	}
	var out []string
	for rows.Next() {
		var tok string
		rows.Scan(&tok)
		if !fora[tok] {
			out = append(out, tok)
		}
	}
	return out
}

func TestSolicitacao_ResumoParaORelatorio(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	for _, n := range []string{"Ana", "Bruno", "Caio"} {
		st.SolicitarAcessoPeloRol(ctx, cong, ids[n])
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	must(t, st.AprovarSolicitacao(ctx, pend[1].ID))
	must(t, st.RecusarSolicitacao(ctx, pend[2].ID))
	// Credenciado à mão enquanto pedia: resolve a Solicitação, mas não é recusa.
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Dora"])
	if _, err := st.Credenciar(ctx, cong, ids["Dora"]); err != nil {
		t.Fatal(err)
	}
	r, err := st.ResumoSolicitacoes(ctx, cong)
	if err != nil {
		t.Fatal(err)
	}
	if r.Credenciados != 2 || r.Recusadas != 1 || r.Pendentes != 0 {
		t.Fatalf("resumo: esperava 2 credenciados e 1 recusada, veio %+v", r)
	}
}
