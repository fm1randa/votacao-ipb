package blebridge

import (
	"testing"
	"time"
)

// O app informa o fuso do aparelho ao motor: sem isso o Go no Android fica em
// UTC e a fila, os alertas e o "credenciado por Solicitação às HH:MM" saem em
// UTC na tela da Mesa.
func TestDispatch_DefinirFusoHorarioMudaAHoraLocal(t *testing.T) {
	antes := time.Local
	t.Cleanup(func() { time.Local = antes })
	s := NewSession()
	if r := s.Dispatch(`{"cmd":"definir_fuso_horario","offset_segundos":-10800}`); !r.OK {
		t.Fatalf("definir_fuso_horario: %s", r.Error)
	}
	if _, off := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local).Zone(); off != -10800 {
		t.Fatalf("hora local deveria ficar em UTC-3, veio offset %d", off)
	}
}
