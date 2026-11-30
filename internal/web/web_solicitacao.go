package web

// Solicitação de acesso na Rede local (ADR-0017). O votante, sem Token, escolhe
// o próprio nome no rol e espera; a Mesa aprova da fila na tela de
// Credenciamento. Na aprovação o celular de quem pediu resgata o Token pela
// credencial de resgate (cookie HttpOnly), entra sozinho na área do votante e
// vê o Token uma vez. A Mesa nunca vê o Token; o telão não mostra nada novo.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"votacao-ipb/internal/store"
)

const solicitacaoCookie = "solicitacao"

func (s *Server) solicitarForm(w http.ResponseWriter, r *http.Request) {
	s.renderSolicitar(w, r, http.StatusOK, "")
}

func (s *Server) renderSolicitar(w http.ResponseWriter, r *http.Request, status int, erro string) {
	ctx := r.Context()
	cong, err := s.db().FirstCongress(ctx)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	rol, err := s.db().RolParaSolicitacao(ctx, cong.ID)
	if err != nil {
		fail(w, err)
		return
	}
	abertas, _ := s.db().SolicitacoesAbertas(ctx)
	locals, _ := s.db().Locals(ctx, cong.ID)
	w.WriteHeader(status)
	s.render(w, "solicitar.html", map[string]any{
		"Rol": rol, "Erro": erro, "Abertas": abertas, "Encerrada": cong.Encerrada, "Locals": locals,
		"Form": r.PostForm,
	})
}

func (s *Server) solicitarSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cong, err := s.db().FirstCongress(ctx)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	var resgate string
	if r.FormValue("fora_do_rol") == "1" {
		resgate, err = s.db().SolicitarAcessoForaDoRol(ctx, cong.ID, store.ForaDoRol{
			Nome: r.FormValue("nome"), LocalNome: r.FormValue("igreja"),
			Nascimento: r.FormValue("nascimento"), Nato: r.FormValue("nato") == "1",
		})
	} else {
		electorID, _ := strconv.ParseInt(r.FormValue("elector_id"), 10, 64)
		resgate, err = s.db().SolicitarAcessoPeloRol(ctx, cong.ID, electorID)
	}
	switch {
	case errors.Is(err, store.ErrSolicitacoesFechadas):
		s.renderSolicitar(w, r, http.StatusConflict,
			"A Mesa fechou as solicitações de acesso — procure a Mesa.")
		return
	case errors.Is(err, store.ErrNomeObrigatorio), errors.Is(err, store.ErrUnidadeObrigatoria):
		s.renderSolicitar(w, r, http.StatusBadRequest, "Fora do rol: "+err.Error()+".")
		return
	case errors.Is(err, store.ErrSolicitacaoDuplicada):
		s.renderSolicitar(w, r, http.StatusConflict,
			"Já existe uma solicitação ou credenciamento para este nome — procure a Mesa.")
		return
	case errors.Is(err, store.ErrEleicaoEncerrada):
		s.renderSolicitar(w, r, http.StatusConflict, "A eleição está encerrada — procure a Mesa.")
		return
	case err != nil:
		s.renderSolicitar(w, r, http.StatusBadRequest, "Não foi possível enviar a solicitação — procure a Mesa.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: solicitacaoCookie, Value: resgate, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: int(12 * time.Hour / time.Second),
	})
	http.Redirect(w, r, "/delegado/aguardando", http.StatusSeeOther)
}

func solicitacaoResgate(r *http.Request) string {
	if c, err := r.Cookie(solicitacaoCookie); err == nil {
		return c.Value
	}
	return ""
}

// semSessaoDeVotante diz para onde vai o aparelho sem Token válido: quem pediu
// acesso por aqui volta à espera (ex.: a Mesa desfez a aprovação e o Token
// deixou de valer); os demais vão ao login do votante.
func semSessaoDeVotante(r *http.Request) string {
	if solicitacaoResgate(r) != "" {
		return "/delegado/aguardando"
	}
	return "/delegado/login"
}

func limparCookieSolicitacao(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: solicitacaoCookie, Value: "", Path: "/", MaxAge: -1})
}

// aguardando é a tela de espera; sobrevive a recarregar porque o estado vive no
// store, achado pela credencial de resgate do cookie. Aprovada, resgata o Token
// (uma vez), grava a sessão de votante e mostra o Token. O cookie de resgate
// continua depois do resgate: se a Mesa desfizer a aprovação, o aparelho volta
// a acompanhar a Solicitação e recebe o Token de uma nova aprovação.
func (s *Server) aguardando(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resgate := solicitacaoResgate(r)
	if resgate == "" {
		if s.requireDelegado(ctx, r) != "" {
			http.Redirect(w, r, "/delegado", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/delegado/solicitar", http.StatusSeeOther)
		return
	}
	res, err := s.db().ResgatarSolicitacao(ctx, resgate)
	if errors.Is(err, store.ErrSolicitacaoNaoEncontrada) {
		limparCookieSolicitacao(w)
		http.Redirect(w, r, "/delegado/solicitar", http.StatusSeeOther)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	switch {
	case res.Status == store.SolicitacaoAprovada && res.Token != "":
		http.SetCookie(w, &http.Cookie{
			Name: delegadoCookie, Value: res.Token, Path: "/", HttpOnly: true,
			MaxAge: int(12 * time.Hour / time.Second),
		})
		s.render(w, "acesso_aprovado.html", map[string]any{"Token": res.Token})
	case res.Status == store.SolicitacaoRecusada:
		// Recusada: avisa e libera o celular para uma nova Solicitação.
		if res.Motivo == store.MotivoCredenciadoPelaMesa {
			// Credenciado à mão pela Mesa: não é recusa. O cookie fica — se a
			// Mesa desfizer o Credenciamento, a Solicitação volta a pendente.
			s.render(w, "aguardando.html", map[string]any{"Status": store.MotivoCredenciadoPelaMesa})
			return
		}
		limparCookieSolicitacao(w)
		s.render(w, "aguardando.html", map[string]any{"Status": res.Status})
	case res.Status == store.SolicitacaoAprovada:
		// Já resgatado: a sessão de votante já existe (ou procure a Mesa).
		if s.requireDelegado(ctx, r) != "" {
			http.Redirect(w, r, "/delegado", http.StatusSeeOther)
			return
		}
		s.render(w, "aguardando.html", map[string]any{"Status": "resgatada"})
	default:
		s.render(w, "aguardando.html", map[string]any{"Status": res.Status})
	}
}

// aguardandoFragment é consultado a cada tick do SSE; não consome o Token — ao
// sair de pendente, manda a página inteira recarregar (onde ocorre o resgate).
func (s *Server) aguardandoFragment(w http.ResponseWriter, r *http.Request) {
	status, err := s.db().ConsultarSolicitacao(r.Context(), solicitacaoResgate(r))
	if err != nil && !errors.Is(err, store.ErrSolicitacaoNaoEncontrada) {
		fail(w, err)
		return
	}
	if status != store.SolicitacaoPendente {
		w.Header().Set("HX-Redirect", "/delegado/aguardando")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.render(w, "aguardandoLive", map[string]any{"Status": status})
}

// ---------------------------------------------------------------------------
// Mesa
// ---------------------------------------------------------------------------

func (s *Server) solicitacoesFragment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cong, err := s.db().FirstCongress(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	data, err := s.filaData(ctx, cong.ID)
	if err != nil {
		fail(w, err)
		return
	}
	s.render(w, "solicitacoesFila", data)
}

// solicitacaoAprovar credencia quem pediu. A resposta nunca leva o Token: só a
// fila, a linha do rol e os contadores atualizados, e um toast com Desfazer.
func (s *Server) solicitacaoAprovar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cong, err := s.db().FirstCongress(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	var nome string
	var electorID int64
	noRol := true
	if pend, err := s.db().SolicitacoesPendentes(ctx, cong.ID); err == nil {
		for _, p := range pend {
			if p.ID == id {
				nome, electorID, noRol = p.Nome, p.ElectorID.Int64, p.NoRol()
			}
		}
	}
	if !noRol && r.Form.Has("nome") {
		// Fora do rol com os dados conferidos/corrigidos pela Mesa.
		dados := store.ElectorInput{
			Nome: r.FormValue("nome"), LocalNome: r.FormValue("igreja"),
			Nascimento: r.FormValue("nascimento"), Nato: r.FormValue("nato") == "1",
		}
		err = s.db().AprovarSolicitacaoForaDoRol(ctx, id, dados)
		nome = dados.Nome
	} else {
		err = s.db().AprovarSolicitacao(ctx, id)
	}
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, store.ErrNomeObrigatorio) || errors.Is(err, store.ErrUnidadeObrigatoria) {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/board/credenciamento", http.StatusSeeOther)
		return
	}
	data, err := s.filaData(ctx, cong.ID)
	if err != nil {
		fail(w, err)
		return
	}
	data["Quorum"], _ = s.db().Quorum(ctx, cong.ID)
	if noRol {
		data["Row"], _ = s.db().GetElector(ctx, electorID)
	} else {
		// Pessoa nova no rol: a lista inteira volta (via OOB).
		data["Electors"], _ = s.db().Electors(ctx, cong.ID)
	}
	w.Header().Set("HX-Trigger", hxToast("Solicitação aprovada: "+strings.TrimSpace(nome), true))
	s.render(w, "solicitacaoAprovada", data)
}
