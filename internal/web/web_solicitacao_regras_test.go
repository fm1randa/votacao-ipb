package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"votacao-ipb/internal/store"
)

// Regras da Solicitação de acesso na Rede local (#28): recusa, duplicada,
// fora do rol, interruptor, conflito e relatório.

func idPendente(t *testing.T, st *store.Store, cong int64) string {
	t.Helper()
	pend, err := st.SolicitacoesPendentes(context.Background(), cong)
	if err != nil || len(pend) == 0 {
		t.Fatalf("esperava uma Solicitação pendente: %+v %v", pend, err)
	}
	return strconv.FormatInt(pend[0].ID, 10)
}

func TestSolicitacaoPeloHTTP_RecusaAvisaELiberaONome(t *testing.T) {
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	cel := novoAparelho(t, ts.URL)
	form := url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}}

	cel.post("/delegado/solicitar", form)
	r := mesa.req("POST", "/board/solicitacoes/recusar", url.Values{"id": {idPendente(t, st, cong)}}, true)
	if r.StatusCode != 200 || strings.Contains(r.corpo, "Sócio 6") {
		t.Fatalf("recusar: %d, a fila deveria esvaziar:\n%s", r.StatusCode, r.corpo)
	}
	if r := cel.get("/delegado/aguardando/fragment"); r.Header.Get("HX-Redirect") != "/delegado/aguardando" {
		t.Fatal("recusada: o fragmento deveria mandar recarregar")
	}
	r = cel.get("/delegado/aguardando")
	if r.StatusCode != 200 || !strings.Contains(r.corpo, "Recusada") || !strings.Contains(r.corpo, "procure a Mesa") {
		t.Fatalf("recusada: esperava \"Recusada — procure a Mesa\", veio %d:\n%s", r.StatusCode, r.corpo)
	}
	if cel.cookies[delegadoCookie] != nil {
		t.Fatal("recusada não pode entrar na área do votante")
	}
	// O nome fica livre: o mesmo celular pede de novo.
	if r := cel.post("/delegado/solicitar", form); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("pedir de novo após a recusa: %d", r.StatusCode)
	}
}

func TestSolicitacaoPeloHTTP_DuplicadaAlertaAMesa(t *testing.T) {
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	form := url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}}
	novoAparelho(t, ts.URL).post("/delegado/solicitar", form)
	if r := novoAparelho(t, ts.URL).post("/delegado/solicitar", form); r.StatusCode != http.StatusConflict {
		t.Fatalf("duplicada: %d", r.StatusCode)
	}
	r := mesa.get("/board/solicitacoes/fragment")
	if !strings.Contains(r.corpo, "Tentativa repetida") || !strings.Contains(r.corpo, "Sócio 6") {
		t.Fatalf("a Mesa deveria ver o alerta de tentativa repetida para Sócio 6:\n%s", r.corpo)
	}
	al, _ := st.AlertasSolicitacao(context.Background(), cong)
	r = mesa.req("POST", "/board/solicitacoes/alertas/dispensar",
		url.Values{"id": {strconv.FormatInt(al[0].ID, 10)}}, true)
	if r.StatusCode != 200 || strings.Contains(r.corpo, "Tentativa repetida") {
		t.Fatalf("dispensar alerta: %d\n%s", r.StatusCode, r.corpo)
	}
}

func federacaoHTTP(t *testing.T, st *store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	cong, err := st.SetupCongress(ctx, store.AmbitoFederacao, "UMP", "PRNT", 2026, nil)
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := st.AddLocal(ctx, cong, "IP Central", 0)
	if _, err := st.AddElector(ctx, cong, "Ana", &loc, nil, false, "1999-01-01"); err != nil {
		t.Fatal(err)
	}
	return cong
}

func TestSolicitacaoPeloHTTP_ForaDoRolMesaEditaEAprova(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	cong := federacaoHTTP(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	cel := novoAparelho(t, ts.URL)

	r := cel.get("/delegado/solicitar")
	for _, want := range []string{"Não estou na lista", `name="nato"`, `<option value="IP Central">`} {
		if !strings.Contains(r.corpo, want) {
			t.Fatalf("formulário fora do rol (federado) deveria ter %q", want)
		}
	}
	// Federado sem UMP Local e sem Nato: barrado.
	if r := cel.post("/delegado/solicitar", url.Values{"fora_do_rol": {"1"}, "nome": {"Zeca"}}); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("sem UMP Local: esperava 400, veio %d", r.StatusCode)
	}
	r = cel.post("/delegado/solicitar", url.Values{"fora_do_rol": {"1"}, "nome": {"Zeca Nvo"},
		"igreja": {"IP da Serra"}, "nascimento": {"2000-05-05"}})
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/delegado/aguardando" {
		t.Fatalf("fora do rol: %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}

	// A Mesa vê os dados editáveis e aprova com a grafia corrigida.
	r = mesa.get("/board/solicitacoes/fragment")
	if !strings.Contains(r.corpo, `value="Zeca Nvo"`) || !strings.Contains(r.corpo, "fora do rol") {
		t.Fatalf("fila: Solicitação fora do rol com campos editáveis:\n%s", r.corpo)
	}
	aprov := mesa.req("POST", "/board/solicitacoes/aprovar", url.Values{"id": {idPendente(t, st, cong)},
		"nome": {"Zeca Novo"}, "igreja": {"IP da Serra"}, "nascimento": {"2000-05-05"}}, true)
	if aprov.StatusCode != 200 {
		t.Fatalf("aprovar fora do rol: %d %s", aprov.StatusCode, aprov.corpo)
	}
	els, _ := st.Electors(ctx, cong)
	var achou bool
	for _, e := range els {
		if e.Nome == "Zeca Novo" && e.Credenciado && e.LocalNome == "IP da Serra" {
			achou = true
		}
	}
	if !achou {
		t.Fatalf("Zeca Novo deveria entrar no rol credenciado: %+v", els)
	}
	r = cel.get("/delegado/aguardando")
	tok := cel.cookies[delegadoCookie]
	if tok == nil || !strings.Contains(r.corpo, tok.Value) || strings.Contains(aprov.corpo, tok.Value) {
		t.Fatal("quem pediu entra e vê o Token; a resposta da Mesa não o contém")
	}
}

func TestSolicitacaoPeloHTTP_ForaDoRolNoAmbitoLocalSoONome(t *testing.T) {
	srv, st := newTestServer(t)
	plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	cel := novoAparelho(t, ts.URL)
	r := cel.get("/delegado/solicitar")
	if !strings.Contains(r.corpo, "Não estou na lista") || strings.Contains(r.corpo, `name="nato"`) ||
		strings.Contains(r.corpo, `name="igreja"`) {
		t.Fatal("Âmbito local: o formulário fora do rol pede só o nome")
	}
	if r := cel.post("/delegado/solicitar", url.Values{"fora_do_rol": {"1"}, "nome": {"Sócio Novo"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("fora do rol no Âmbito local: %d", r.StatusCode)
	}
}

func TestSolicitacaoPeloHTTP_InterruptorFechaERecebimento(t *testing.T) {
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	novoAparelho(t, ts.URL).post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}})

	// Sem PIN não mexe no interruptor.
	if r := novoAparelho(t, ts.URL).post("/board/solicitacoes/recebimento", url.Values{"aberto": {"0"}}); r.Header.Get("Location") != "/board/login" {
		t.Fatalf("interruptor sem PIN: %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}
	r := mesa.req("POST", "/board/solicitacoes/recebimento", url.Values{"aberto": {"0"}}, true)
	if r.StatusCode != 200 || !strings.Contains(r.corpo, "Sócio 6") || !strings.Contains(r.corpo, "fechadas") {
		t.Fatalf("fechar: mantém a pendente e mostra o estado:\n%s", r.corpo)
	}
	cel := novoAparelho(t, ts.URL)
	if r := cel.get("/delegado/solicitar"); !strings.Contains(r.corpo, "fechou") {
		t.Fatal("fechado: o votante deveria ser avisado ao abrir a tela")
	}
	r = cel.post("/delegado/solicitar", url.Values{"fora_do_rol": {"1"}, "nome": {"Novo"}})
	if r.StatusCode != http.StatusConflict || !strings.Contains(r.corpo, "fechou") {
		t.Fatalf("fechado: esperava 409 com aviso, veio %d", r.StatusCode)
	}
	// A pendente continua decidível.
	if r := mesa.req("POST", "/board/solicitacoes/aprovar", url.Values{"id": {idPendente(t, st, cong)}}, true); r.StatusCode != 200 {
		t.Fatalf("aprovar com o recebimento fechado: %d", r.StatusCode)
	}
	mesa.req("POST", "/board/solicitacoes/recebimento", url.Values{"aberto": {"1"}}, true)
	if aberto, _ := st.SolicitacoesAbertas(context.Background()); !aberto {
		t.Fatal("reabrir deveria religar o recebimento")
	}
}

func TestSolicitacaoPeloHTTP_ConflitoAlertaEReemite(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	novoAparelho(t, ts.URL).post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}})
	mesa.req("POST", "/board/solicitacoes/aprovar", url.Values{"id": {idPendente(t, st, cong)}}, true)

	if r := mesa.get("/board/credenciamento"); !strings.Contains(r.corpo, "credenciado por Solicitação às") {
		t.Fatal("o rol deveria marcar \"credenciado por Solicitação às HH:MM\"")
	}
	// A pessoa real chega: credenciar de novo mostra o alerta com a reemissão.
	r := mesa.req("POST", "/board/credenciar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}}, true)
	if r.StatusCode != 200 || !strings.Contains(r.corpo, "credenciado por Solicitação às") ||
		!strings.Contains(r.corpo, `hx-post="/board/reissue"`) {
		t.Fatalf("conflito: esperava alerta com reemissão, veio %d:\n%s", r.StatusCode, r.corpo)
	}
	antes, _ := st.Quorum(ctx, cong)
	if r := mesa.req("POST", "/board/reissue", nil, true); r.StatusCode != 200 {
		t.Fatalf("reemitir: %d", r.StatusCode)
	}
	depois, _ := st.Quorum(ctx, cong)
	if depois.Presentes != antes.Presentes || depois.TokensEntregues != antes.TokensEntregues+1 {
		t.Fatalf("reemissão: Presença não sobe, Token sim (%+v → %+v)", antes, depois)
	}
}

func TestSolicitacaoPeloHTTP_RelatorioContaSolicitacoes(t *testing.T) {
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	novoAparelho(t, ts.URL).post("/delegado/solicitar", url.Values{"fora_do_rol": {"1"}, "nome": {"Intruso"}})
	mesa.req("POST", "/board/solicitacoes/recusar", url.Values{"id": {idPendente(t, st, cong)}}, true)
	novoAparelho(t, ts.URL).post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}})
	mesa.req("POST", "/board/solicitacoes/aprovar", url.Values{"id": {idPendente(t, st, cong)}}, true)

	r := mesa.get("/report")
	if !strings.Contains(r.corpo, "por Solicitação de acesso</td><td>1</td>") ||
		!strings.Contains(r.corpo, "Solicitações recusadas</td><td>1</td>") {
		t.Fatalf("relatório deveria contar 1 credenciado por Solicitação e 1 recusada:\n%s", r.corpo)
	}
}
