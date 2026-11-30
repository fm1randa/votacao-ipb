package web

// Regras da Solicitação de acesso na Rede local (#28): recusa, alertas de
// tentativa repetida, interruptor do recebimento e a fila com os dados fora do
// rol editáveis. Tudo atrás do PIN da Mesa.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"votacao-ipb/internal/store"
)

// filaData monta o fragmento da fila: pendentes, alertas e o interruptor.
func (s *Server) filaData(ctx context.Context, congressID int64) (map[string]any, error) {
	pend, err := s.db().SolicitacoesPendentes(ctx, congressID)
	if err != nil {
		return nil, err
	}
	alertas, err := s.db().AlertasSolicitacao(ctx, congressID)
	if err != nil {
		return nil, err
	}
	abertas, err := s.db().SolicitacoesAbertas(ctx)
	if err != nil {
		return nil, err
	}
	locals, _ := s.db().Locals(ctx, congressID)
	return map[string]any{"Pendentes": pend, "Alertas": alertas, "Abertas": abertas, "Locals": locals}, nil
}

// renderFila responde uma ação da fila com o fragmento atualizado (htmx) ou
// volta à tela de Credenciamento (sem JS).
func (s *Server) renderFila(w http.ResponseWriter, r *http.Request, toast string) {
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, "/board/credenciamento", http.StatusSeeOther)
		return
	}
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
	if toast != "" {
		w.Header().Set("HX-Trigger", hxToast(toast, false))
	}
	s.render(w, "solicitacoesFila", data)
}

func (s *Server) solicitacaoRecusar(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err := s.db().RecusarSolicitacao(r.Context(), id); err != nil {
		status := http.StatusConflict
		if errors.Is(err, store.ErrSolicitacaoNaoEncontrada) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	s.renderFila(w, r, "Solicitação recusada.")
}

func (s *Server) solicitacaoRecebimento(w http.ResponseWriter, r *http.Request) {
	aberto := r.FormValue("aberto") == "1"
	if err := s.db().DefinirSolicitacoesAbertas(r.Context(), aberto); err != nil {
		fail(w, err)
		return
	}
	toast := "Solicitações de acesso fechadas."
	if aberto {
		toast = "Solicitações de acesso abertas."
	}
	s.renderFila(w, r, toast)
}

func (s *Server) solicitacaoAlertaDispensar(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err := s.db().DispensarAlertaSolicitacao(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	s.renderFila(w, r, "")
}
