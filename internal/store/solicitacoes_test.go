package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

// setupSolicitacao monta uma Federação UMP com duas UMPs locais e quatro
// Delegados no rol, nenhum credenciado. Devolve o store, o congresso e os ids
// por nome.
func setupSolicitacao(t *testing.T) (*Store, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cong, err := st.SetupCongress(ctx, AmbitoFederacao, "UMP", "PRNT", 2026, nil)
	if err != nil {
		t.Fatal(err)
	}
	central, _ := st.AddLocal(ctx, cong, "IP Central", 0)
	jardim, _ := st.AddLocal(ctx, cong, "IP do Jardim", 0)
	ids := map[string]int64{}
	for nome, loc := range map[string]int64{"Ana": central, "Bruno": central, "Caio": jardim, "Dora": jardim} {
		l := loc
		id, err := st.AddElector(ctx, cong, nome, &l, nil, false, "1999-01-01")
		if err != nil {
			t.Fatal(err)
		}
		ids[nome] = id
	}
	return st, cong, ids
}

func TestSolicitacao_AprovadaCredenciaEEntregaTokenUmaVez(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)

	resgate, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	if err != nil {
		t.Fatal(err)
	}

	// Antes da aprovação: pendente, sem Token, Ana não credenciada.
	r, err := st.ResgatarSolicitacao(ctx, resgate)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != SolicitacaoPendente || r.Token != "" {
		t.Fatalf("antes de aprovar: esperava pendente sem Token, veio %+v", r)
	}
	pend, err := st.SolicitacoesPendentes(ctx, cong)
	if err != nil {
		t.Fatal(err)
	}
	if len(pend) != 1 || pend[0].Nome != "Ana" || pend[0].LocalNome != "IP Central" {
		t.Fatalf("fila da Mesa: esperava Ana (IP Central), veio %+v", pend)
	}

	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}

	ana, _ := st.GetElector(ctx, ids["Ana"])
	if !ana.Credenciado || !ana.Presente {
		t.Fatalf("aprovar deveria credenciar Ana: %+v", ana)
	}
	q, _ := st.Quorum(ctx, cong)
	if q.Presentes != 1 || q.UnidadesRepr != 1 || q.TokensEntregues != 1 {
		t.Fatalf("quórum após aprovar: %+v", q)
	}

	// Resgate: Token entregue uma única vez e válido para votar.
	r, err = st.ResgatarSolicitacao(ctx, resgate)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != SolicitacaoAprovada || len(r.Token) != tokenLen {
		t.Fatalf("resgate após aprovar: %+v", r)
	}
	if ok, _ := st.TokenIssued(ctx, r.Token); !ok {
		t.Fatalf("Token resgatado %q não está entregue", r.Token)
	}
	r2, err := st.ResgatarSolicitacao(ctx, resgate)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Status != SolicitacaoAprovada || r2.Token != "" {
		t.Fatalf("2º resgate não pode devolver o Token de novo: %+v", r2)
	}

	if pend, _ := st.SolicitacoesPendentes(ctx, cong); len(pend) != 0 {
		t.Fatalf("fila deveria esvaziar após aprovar: %+v", pend)
	}
}

func TestSolicitacao_ResgateComCredencialDesconhecida(t *testing.T) {
	st, _, _ := setupSolicitacao(t)
	if _, err := st.ResgatarSolicitacao(context.Background(), "nao-existe"); err != ErrSolicitacaoNaoEncontrada {
		t.Fatalf("esperava ErrSolicitacaoNaoEncontrada, veio %v", err)
	}
}

func TestSolicitacao_UmaPorNomeDoRol(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)

	// Pendente bloqueia a segunda.
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != ErrSolicitacaoDuplicada {
		t.Fatalf("2ª Solicitação com a 1ª pendente: esperava ErrSolicitacaoDuplicada, veio %v", err)
	}

	// Aprovada continua bloqueando.
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != ErrSolicitacaoDuplicada {
		t.Fatalf("Solicitação após aprovada: esperava ErrSolicitacaoDuplicada, veio %v", err)
	}

	// Já credenciado pela Mesa (sem Solicitação) também bloqueia.
	if _, err := st.Credenciar(ctx, cong, ids["Bruno"]); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Bruno"]); err != ErrSolicitacaoDuplicada {
		t.Fatalf("Solicitação de já credenciado: esperava ErrSolicitacaoDuplicada, veio %v", err)
	}

	// Outro nome segue livre.
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Caio"]); err != nil {
		t.Fatalf("Caio deveria poder solicitar: %v", err)
	}
}

func TestSolicitacao_AprovarDuasVezesFalha(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != nil {
		t.Fatal(err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != ErrSolicitacaoNaoPendente {
		t.Fatalf("2ª aprovação: esperava ErrSolicitacaoNaoPendente, veio %v", err)
	}
	if q, _ := st.Quorum(ctx, cong); q.TokensEntregues != 1 {
		t.Fatalf("2ª aprovação não pode entregar outro Token: %d entregues", q.TokensEntregues)
	}
}

func TestSolicitacao_EleicaoEncerradaBarraEAberturaNao(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)

	// Depois da Declaração de Abertura continua permitido (credenciais atrasadas).
	for _, n := range []string{"Ana", "Caio"} {
		if _, err := st.Credenciar(ctx, cong, ids[n]); err != nil {
			t.Fatal(err)
		}
	}
	ana, _ := st.GetElector(ctx, ids["Ana"])
	presentesExtra(t, st, cong, &ana.LocalID.Int64, 8) // elegíveis ≥ cargos
	if err := st.DeclararAbertura(ctx, cong); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Bruno"]); err != nil {
		t.Fatalf("após a Declaração de Abertura deveria aceitar: %v", err)
	}

	if err := st.EncerrarEleicao(ctx, cong); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Dora"]); err != ErrEleicaoEncerrada {
		t.Fatalf("Eleição encerrada: esperava ErrEleicaoEncerrada, veio %v", err)
	}
}

func TestSolicitacao_AprovarEOperacaoEDesfazerVoltaAPendente(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	antes, _ := st.Operations(ctx)
	resgate, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	if err != nil {
		t.Fatal(err)
	}
	if depois, _ := st.Operations(ctx); len(depois) != len(antes) {
		t.Fatal("criar Solicitação não deveria ser Operação do Histórico")
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	op, _, _ := st.LastOperation(ctx)
	if op.Descricao != "Credenciou Ana (Solicitação de acesso)" {
		t.Fatalf("Operação da aprovação: %q", op.Descricao)
	}

	if err := st.UndoLast(ctx); err != nil {
		t.Fatal(err)
	}
	ana, _ := st.GetElector(ctx, ids["Ana"])
	if ana.Credenciado || ana.Presente {
		t.Fatalf("Desfazer deveria tirar o credenciamento de Ana: %+v", ana)
	}
	if q, _ := st.Quorum(ctx, cong); q.Presentes != 0 || q.TokensEntregues != 0 {
		t.Fatalf("Desfazer deveria zerar Presença e Token: %+v", q)
	}
	pend, _ = st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 || pend[0].Nome != "Ana" {
		t.Fatalf("Desfazer deveria devolver a Solicitação à fila: %+v", pend)
	}
	if r, _ := st.ResgatarSolicitacao(ctx, resgate); r.Status != SolicitacaoPendente || r.Token != "" {
		t.Fatalf("quem pediu volta a ver pendente: %+v", r)
	}

	// Reaprovar funciona e entrega um Token resgatável.
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.ResgatarSolicitacao(ctx, resgate); r.Token == "" {
		t.Fatal("reaprovada deveria entregar o Token")
	}
}

func TestSolicitacao_DesfazerOutraOperacaoNaoRessuscitaToken(t *testing.T) {
	// O Token guardado até o resgate não entra nos retratos do Histórico:
	// depois de resgatado, nenhum Restaurar o devolve à linha.
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	resgate, _ := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Credenciar(ctx, cong, ids["Bruno"]); err != nil { // retrato com Ana aprovada
		t.Fatal(err)
	}
	if r, _ := st.ResgatarSolicitacao(ctx, resgate); r.Token == "" {
		t.Fatal("deveria resgatar o Token")
	}
	if err := st.UndoLast(ctx); err != nil { // desfaz o Credenciar de Bruno
		t.Fatal(err)
	}
	if r, _ := st.ResgatarSolicitacao(ctx, resgate); r.Status != SolicitacaoAprovada || r.Token != "" {
		t.Fatalf("Restaurar não pode devolver o Token já resgatado: %+v", r)
	}
}

func TestSolicitacao_ReiniciarEResetarLimpam(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	resgate, _ := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	if err := st.ReiniciarEleicao(ctx, cong); err != nil {
		t.Fatal(err)
	}
	if pend, _ := st.SolicitacoesPendentes(ctx, cong); len(pend) != 0 {
		t.Fatalf("Reiniciar deveria limpar Solicitações: %+v", pend)
	}
	if _, err := st.ResgatarSolicitacao(ctx, resgate); err != ErrSolicitacaoNaoEncontrada {
		t.Fatalf("Solicitação apagada: esperava ErrSolicitacaoNaoEncontrada, veio %v", err)
	}
	// O nome fica livre de novo.
	if _, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]); err != nil {
		t.Fatal(err)
	}
	if err := st.ResetEleicao(ctx); err != nil {
		t.Fatal(err)
	}
	if pend, _ := st.SolicitacoesPendentes(ctx, cong); len(pend) != 0 {
		t.Fatalf("Resetar deveria limpar Solicitações: %+v", pend)
	}
}

func TestSolicitacao_DesfazerOutraOperacaoPreservaEstadoDeQuemPediu(t *testing.T) {
	// Desfazer algo que não tem a ver com a Solicitação não pode apagar o pedido
	// de quem chegou depois do retrato, nem o Token ainda não resgatado.
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)

	resgateAna, _ := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Credenciar(ctx, cong, ids["Bruno"]); err != nil {
		t.Fatal(err)
	}
	resgateCaio, err := st.SolicitarAcessoPeloRol(ctx, cong, ids["Caio"]) // depois do retrato
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UndoLast(ctx); err != nil { // desfaz o Credenciar de Bruno
		t.Fatal(err)
	}

	if r, _ := st.ResgatarSolicitacao(ctx, resgateAna); r.Status != SolicitacaoAprovada || r.Token == "" {
		t.Fatalf("Ana ainda não tinha resgatado: deveria receber o Token, veio %+v", r)
	}
	if r, err := st.ResgatarSolicitacao(ctx, resgateCaio); err != nil || r.Status != SolicitacaoPendente {
		t.Fatalf("pedido de Caio deveria continuar pendente: %+v, %v", r, err)
	}
}

func TestSolicitacao_BuscaNoRolSoNaoCredenciadosComUnidade(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	if _, err := st.Credenciar(ctx, cong, ids["Bruno"]); err != nil {
		t.Fatal(err)
	}
	rol, err := st.RolParaSolicitacao(ctx, cong)
	if err != nil {
		t.Fatal(err)
	}
	var nomes []string
	for _, e := range rol {
		nomes = append(nomes, e.Nome+"/"+e.LocalNome)
	}
	want := "[Ana/IP Central Caio/IP do Jardim Dora/IP do Jardim]"
	if got := fmt.Sprint(nomes); got != want {
		t.Fatalf("rol para Solicitação: esperava %s, veio %s", want, got)
	}
}

func TestSolicitacao_ConsultarNaoConsomeOToken(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	resgate, _ := st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	if status, err := st.ConsultarSolicitacao(ctx, resgate); err != nil || status != SolicitacaoPendente {
		t.Fatalf("consulta antes de aprovar: %q %v", status, err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	if status, _ := st.ConsultarSolicitacao(ctx, resgate); status != SolicitacaoAprovada {
		t.Fatalf("consulta após aprovar: %q", status)
	}
	if r, _ := st.ResgatarSolicitacao(ctx, resgate); r.Token == "" {
		t.Fatal("consultar não pode consumir o Token")
	}
	if _, err := st.ConsultarSolicitacao(ctx, "x"); err != ErrSolicitacaoNaoEncontrada {
		t.Fatalf("credencial desconhecida: %v", err)
	}
}
