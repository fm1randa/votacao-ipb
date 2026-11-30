package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"votacao-ipb/internal/store"
)

// cliente HTTP de teste sem seguir redirects, com cookies explícitos por
// requisição (cada "aparelho" leva os seus).
type aparelho struct {
	t       *testing.T
	base    string
	cookies map[string]*http.Cookie
}

func novoAparelho(t *testing.T, base string) *aparelho {
	return &aparelho{t: t, base: base, cookies: map[string]*http.Cookie{}}
}

type resposta struct {
	*http.Response
	corpo string
}

func (a *aparelho) req(method, path string, form url.Values, hx bool) resposta {
	a.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, a.base+path, body)
	if err != nil {
		a.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if hx {
		req.Header.Set("HX-Request", "true")
	}
	for _, c := range a.cookies {
		req.AddCookie(c)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	for _, c := range resp.Cookies() {
		if c.MaxAge < 0 {
			delete(a.cookies, c.Name)
		} else {
			a.cookies[c.Name] = c
		}
	}
	return resposta{resp, string(b)}
}

func (a *aparelho) get(path string) resposta { return a.req("GET", path, nil, false) }
func (a *aparelho) post(path string, form url.Values) resposta {
	return a.req("POST", path, form, false)
}

// plenariaComEscrutinio monta uma Plenária local com 6 sócios no rol, 5
// presentes, abertura declarada e o 1º escrutínio aberto. "Sócio 6" fica sem
// credencial — é quem vai pedir acesso. Devolve o congresso, o round e o id do
// Sócio 6.
func plenariaComEscrutinio(t *testing.T, st *store.Store) (cong, round, socio6 int64) {
	t.Helper()
	ctx := context.Background()
	cong, err := st.SetupCongress(ctx, store.AmbitoLocal, "UMP", "IP Teste", 2026, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		id, err := st.AddElector(ctx, cong, fmt.Sprintf("Sócio %d", i), nil, nil, false, "1999-01-01")
		if err != nil {
			t.Fatal(err)
		}
		if i == 6 {
			socio6 = id
			continue
		}
		if _, err := st.Credenciar(ctx, cong, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeclararAbertura(ctx, cong); err != nil {
		t.Fatal(err)
	}
	pos, _ := st.Positions(ctx, cong)
	r, err := st.AbrirCargo(ctx, cong, pos[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cong, r.ID, socio6
}

// mesaLogada devolve um aparelho com o cookie da Mesa (PIN 4729).
func mesaLogada(t *testing.T, st *store.Store, base string) *aparelho {
	t.Helper()
	if err := st.SetPIN(context.Background(), "4729"); err != nil {
		t.Fatal(err)
	}
	mesa := novoAparelho(t, base)
	if r := mesa.post("/board/login", url.Values{"pin": {"4729"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("login da Mesa: %d", r.StatusCode)
	}
	return mesa
}

func TestSolicitacaoPeloHTTP_PontaAPonta(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	cong, round, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	cel := novoAparelho(t, ts.URL)

	// Entrada: login do votante → "Não tenho Token".
	if r := cel.get("/delegado/login"); !strings.Contains(r.corpo, `href="/delegado/solicitar"`) {
		t.Fatal("login do votante deveria oferecer \"Não tenho Token\"")
	}

	// Busca no rol: só quem não foi credenciado.
	r := cel.get("/delegado/solicitar")
	if r.StatusCode != 200 || !strings.Contains(r.corpo, "Sócio 6") || strings.Contains(r.corpo, "Sócio 1") {
		t.Fatalf("busca no rol deveria listar só Sócio 6 (status %d)", r.StatusCode)
	}

	// Envia a Solicitação → espera, com cookie HttpOnly de resgate.
	r = cel.post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}})
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/delegado/aguardando" {
		t.Fatalf("solicitar: esperava 303 -> /delegado/aguardando, veio %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}
	if c := cel.cookies[solicitacaoCookie]; c == nil || !c.HttpOnly {
		t.Fatal("solicitar deveria gravar o cookie HttpOnly de resgate")
	}

	// Tela de espera sobrevive a recarregar.
	for i := 0; i < 2; i++ {
		if r := cel.get("/delegado/aguardando"); r.StatusCode != 200 || !strings.Contains(r.corpo, "Aguardando a Mesa") {
			t.Fatalf("espera (carga %d): %d", i+1, r.StatusCode)
		}
	}
	if r := cel.get("/delegado/aguardando/fragment"); r.Header.Get("HX-Redirect") != "" {
		t.Fatal("pendente: o fragmento não deveria redirecionar")
	}

	// A Mesa vê a fila na tela de Credenciamento (ao vivo) e aprova.
	if r := mesa.get("/board/credenciamento"); !strings.Contains(r.corpo, "/board/solicitacoes/fragment") {
		t.Fatal("Credenciamento deveria carregar a fila de Solicitações")
	}
	r = mesa.get("/board/solicitacoes/fragment")
	if !strings.Contains(r.corpo, "Sócio 6") {
		t.Fatalf("fila da Mesa deveria mostrar Sócio 6:\n%s", r.corpo)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	aprovacao := mesa.req("POST", "/board/solicitacoes/aprovar",
		url.Values{"id": {strconv.FormatInt(pend[0].ID, 10)}}, true)
	if aprovacao.StatusCode != 200 {
		t.Fatalf("aprovar: %d %s", aprovacao.StatusCode, aprovacao.corpo)
	}
	if q, _ := st.Quorum(ctx, cong); q.Presentes != 6 {
		t.Fatalf("aprovar deveria subir a Presença para 6, veio %d", q.Presentes)
	}
	if op, _, _ := st.LastOperation(ctx); op.Descricao != "Registrou na chamada: Sócio 6 (Solicitação de acesso)" {
		t.Fatalf("Operação da aprovação: %q", op.Descricao)
	}

	// O celular percebe a aprovação (fragmento redireciona) e entra sozinho.
	if r := cel.get("/delegado/aguardando/fragment"); r.Header.Get("HX-Redirect") != "/delegado/aguardando" {
		t.Fatalf("aprovada: fragmento deveria pedir HX-Redirect, veio %q", r.Header.Get("HX-Redirect"))
	}
	r = cel.get("/delegado/aguardando")
	tok := cel.cookies[delegadoCookie]
	if r.StatusCode != 200 || tok == nil || !strings.Contains(r.corpo, tok.Value) {
		t.Fatalf("aprovada: deveria entrar (cookie de delegado) e mostrar o Token uma vez (status %d)", r.StatusCode)
	}
	if strings.Contains(aprovacao.corpo, tok.Value) || strings.Contains(fmt.Sprint(aprovacao.Header), tok.Value) {
		t.Fatal("a resposta da aprovação para a Mesa não pode conter o Token")
	}
	if r := mesa.get("/board/credenciamento"); strings.Contains(r.corpo, ">"+tok.Value+"<") {
		t.Fatal("a tela da Mesa não pode mostrar o Token")
	}

	// Recarregar depois do resgate não mostra o Token de novo: vai à área do votante.
	if r := cel.get("/delegado/aguardando"); r.StatusCode != http.StatusSeeOther ||
		r.Header.Get("Location") != "/delegado" || strings.Contains(r.corpo, tok.Value) {
		t.Fatalf("2ª carga: esperava 303 -> /delegado sem Token, veio %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}

	// E vota sem digitar o Token.
	r = cel.post("/vote", url.Values{"round_id": {strconv.FormatInt(round, 10)}, "choice": {"branco"}})
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/delegado" {
		t.Fatalf("voto: %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}
	if ok, _ := st.HasVoted(ctx, round, tok.Value); !ok {
		t.Fatal("o voto de quem pediu acesso não foi gravado")
	}
}

func TestSolicitacaoPeloHTTP_RotasDaMesaExigemPIN(t *testing.T) {
	srv, st := newTestServer(t)
	plenariaComEscrutinio(t, st)
	if err := st.SetPIN(context.Background(), "4729"); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	anon := novoAparelho(t, ts.URL)
	for _, r := range []resposta{
		anon.get("/board/solicitacoes/fragment"),
		anon.post("/board/solicitacoes/aprovar", url.Values{"id": {"1"}}),
	} {
		if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/board/login" {
			t.Fatalf("sem PIN: esperava 303 -> /board/login, veio %d -> %q", r.StatusCode, r.Header.Get("Location"))
		}
	}
}

func TestSolicitacaoPeloHTTP_NomeDuplicadoAvisaParaProcurarAMesa(t *testing.T) {
	srv, st := newTestServer(t)
	_, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	form := url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}}

	if r := novoAparelho(t, ts.URL).post("/delegado/solicitar", form); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("1ª Solicitação: %d", r.StatusCode)
	}
	outro := novoAparelho(t, ts.URL)
	r := outro.post("/delegado/solicitar", form)
	if r.StatusCode != http.StatusConflict || !strings.Contains(r.corpo, "procure a Mesa") {
		t.Fatalf("2ª Solicitação: esperava 409 com \"procure a Mesa\", veio %d", r.StatusCode)
	}
	if outro.cookies[solicitacaoCookie] != nil {
		t.Fatal("Solicitação barrada não pode gravar cookie de resgate")
	}
	// Sem cookie, a espera manda de volta à busca.
	if r := outro.get("/delegado/aguardando"); r.Header.Get("Location") != "/delegado/solicitar" {
		t.Fatalf("espera sem Solicitação: esperava 303 -> /delegado/solicitar, veio %q", r.Header.Get("Location"))
	}
}

func TestSolicitacaoPeloHTTP_BuscaMostraUnidadeEOTelaoNaoMostraAFila(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	cong, err := st.SetupCongress(ctx, store.AmbitoFederacao, "UMP", "PRNT", 2026, nil)
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := st.AddLocal(ctx, cong, "IP Central", 0)
	id, err := st.AddElector(ctx, cong, "Ana Homônima", &loc, nil, false, "1999-01-01")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	cel := novoAparelho(t, ts.URL)
	if r := cel.get("/delegado/solicitar"); !strings.Contains(r.corpo, "IP Central") {
		t.Fatal("a busca no rol deveria mostrar a UMP Local ao lado do nome")
	}
	cel.post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(id, 10)}})
	for _, p := range []string{"/screen", "/screen/fragment"} {
		if r := novoAparelho(t, ts.URL).get(p); strings.Contains(r.corpo, "Ana Homônima") {
			t.Fatalf("o telão (%s) não pode mostrar a fila de Solicitações", p)
		}
	}
}

// Desfazer a aprovação depois do resgate devolve a Solicitação a pendente; o
// celular de quem pediu volta a "Aguardando a Mesa" e uma nova aprovação
// entrega o Token ao mesmo aparelho (ADR-0017).
func TestSolicitacaoPeloHTTP_DesfazerDepoisDoResgateVoltaAEspera(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	mesa := mesaLogada(t, st, ts.URL)
	cel := novoAparelho(t, ts.URL)

	cel.post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}})
	aprovar := func() {
		t.Helper()
		pend, _ := st.SolicitacoesPendentes(ctx, cong)
		if len(pend) != 1 {
			t.Fatalf("esperava 1 Solicitação pendente, veio %d", len(pend))
		}
		if r := mesa.req("POST", "/board/solicitacoes/aprovar",
			url.Values{"id": {strconv.FormatInt(pend[0].ID, 10)}}, true); r.StatusCode != 200 {
			t.Fatalf("aprovar: %d %s", r.StatusCode, r.corpo)
		}
	}
	aprovar()
	cel.get("/delegado/aguardando")
	tok1 := cel.cookies[delegadoCookie]
	if tok1 == nil {
		t.Fatal("1ª aprovação: o celular deveria entrar")
	}

	// A Mesa desfaz a aprovação.
	if r := mesa.req("POST", "/board/undo", nil, true); r.StatusCode >= 400 {
		t.Fatalf("desfazer: %d %s", r.StatusCode, r.corpo)
	}

	// O celular percebe que o Token deixou de valer e volta à espera.
	if r := cel.get("/delegado/fragment"); r.Header.Get("HX-Redirect") != "/delegado/aguardando" {
		t.Fatalf("Token invalidado: o hub deveria mandar à espera, veio %q", r.Header.Get("HX-Redirect"))
	}
	if r := cel.get("/delegado"); r.Header.Get("Location") != "/delegado/aguardando" {
		t.Fatalf("Token invalidado: /delegado deveria mandar à espera, veio %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}
	if r := cel.get("/delegado/aguardando"); r.StatusCode != 200 || !strings.Contains(r.corpo, "Aguardando a Mesa") {
		t.Fatalf("depois do Desfazer o celular deveria ver \"Aguardando a Mesa\" (status %d)", r.StatusCode)
	}

	// Nova aprovação: o mesmo aparelho recebe o Token e entra.
	aprovar()
	r := cel.get("/delegado/aguardando")
	tok2 := cel.cookies[delegadoCookie]
	// (O código pode até coincidir com o 1º: o Desfazer o devolveu à pilha.)
	if tok2 == nil || !strings.Contains(r.corpo, tok2.Value) {
		t.Fatalf("2ª aprovação: o celular deveria receber o Token de novo (status %d)", r.StatusCode)
	}
	if r := cel.get("/delegado"); r.StatusCode != 200 {
		t.Fatalf("2ª aprovação: o hub do votante deveria abrir, veio %d -> %q", r.StatusCode, r.Header.Get("Location"))
	}
}

// Credenciado à mão pela Mesa enquanto esperava: o celular não vê "Recusada",
// e sim que já foi credenciado e deve usar o Token que recebeu.
func TestSolicitacaoPeloHTTP_CredenciadoPelaMesaNaoApareceComoRecusada(t *testing.T) {
	ctx := context.Background()
	srv, st := newTestServer(t)
	cong, _, socio6 := plenariaComEscrutinio(t, st)
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()
	cel := novoAparelho(t, ts.URL)
	cel.post("/delegado/solicitar", url.Values{"elector_id": {strconv.FormatInt(socio6, 10)}})
	if _, err := st.Credenciar(ctx, cong, socio6); err != nil {
		t.Fatal(err)
	}
	r := cel.get("/delegado/aguardando")
	if strings.Contains(r.corpo, "Recusada") ||
		!strings.Contains(r.corpo, "Você já foi credenciado pela Mesa — use o Token que recebeu") {
		t.Fatalf("credenciado pela Mesa: mensagem errada (status %d):\n%s", r.StatusCode, r.corpo)
	}
	if strings.Contains(r.corpo, "/delegado/aguardando/fragment") {
		t.Fatal("tela terminal não deveria continuar consultando o status")
	}
	// Se a Mesa desfizer o Credenciamento manual, o aparelho volta à espera.
	if err := st.UndoLast(ctx); err != nil {
		t.Fatal(err)
	}
	if r := cel.get("/delegado/aguardando"); !strings.Contains(r.corpo, "Aguardando a Mesa") {
		t.Fatalf("depois do Desfazer o aparelho deveria voltar à espera (status %d)", r.StatusCode)
	}
}
