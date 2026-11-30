package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// fusoDeTeste põe o relógio local num fuso fixo bem longe do UTC, para que um
// horário em UTC nunca passe por hora local.
func fusoDeTeste(t *testing.T) *time.Location {
	t.Helper()
	antes := time.Local
	loc := time.FixedZone("teste", -3*3600-30*60) // UTC-03:30
	time.Local = loc
	t.Cleanup(func() { time.Local = antes })
	return loc
}

// horaEsperada aceita o minuto de antes ou de depois da ação (virada de minuto).
func horaEsperada(t *testing.T, loc *time.Location, antes, depois time.Time, got, onde string) {
	t.Helper()
	if got != antes.In(loc).Format("15:04") && got != depois.In(loc).Format("15:04") {
		t.Fatalf("%s: esperava hora local %s, veio %q", onde, antes.In(loc).Format("15:04"), got)
	}
}

func TestSolicitacao_HorariosSaemEmHoraLocal(t *testing.T) {
	ctx := context.Background()
	loc := fusoDeTeste(t)
	st, cong, ids := setupSolicitacao(t)

	antes := time.Now()
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"])
	st.SolicitarAcessoPeloRol(ctx, cong, ids["Ana"]) // repetida → alerta
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	must(t, st.AprovarSolicitacao(ctx, pend[0].ID))
	depois := time.Now()

	horaEsperada(t, loc, antes, depois, pend[0].CriadoEm, "fila da Mesa")
	als, _ := st.AlertasSolicitacao(ctx, cong)
	if len(als) != 1 {
		t.Fatalf("esperava 1 alerta, veio %d", len(als))
	}
	horaEsperada(t, loc, antes, depois, als[0].CriadoEm, "alerta de tentativa repetida")
	e, _ := st.GetElector(ctx, ids["Ana"])
	horaEsperada(t, loc, antes, depois, e.CredenciadoPorSolicitacaoEm, "rol (credenciado por Solicitação)")
	_, err := st.Credenciar(ctx, cong, ids["Ana"])
	if err == nil {
		t.Fatal("credenciar de novo deveria falhar")
	}
	hhmm := err.Error()[strings.LastIndex(err.Error(), "às ")+len("às "):]
	hhmm = strings.TrimSuffix(hhmm, ")")
	horaEsperada(t, loc, antes, depois, hhmm, "erro do Credenciamento repetido")
}
