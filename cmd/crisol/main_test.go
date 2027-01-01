/*
 * @file main_test.go
 * @brief Tests of the summary printed on the terminal.
 * @author Santiago Caicedo
 */

package main

import (
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/pipeline"
)

// TestSummaryOfFunctionsThatReadState: they have their own line, in singular
// and plural, and the summary does not say that every function was tested.
func TestSummaryOfFunctionsThatReadState(t *testing.T) {
	cases := []struct {
		count int
		want  string
	}{
		{1, "1 función depende del estado del programa y no se ejecutó.\n"},
		{2, "2 funciones dependen del estado del programa y no se ejecutaron.\n"},
	}
	for _, c := range cases {
		result := pipeline.Result{}
		for range c.count {
			result.Outcomes = append(result.Outcomes, pipeline.Outcome{Status: pipeline.StatusNeedsState})
		}
		var out strings.Builder
		if broken := printSummary(&out, result, "project", "informe.md"); broken != 0 {
			t.Errorf("broken = %d, want 0", broken)
		}
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("the summary lacks %q:\n%s", c.want, out.String())
		}
		if strings.Contains(out.String(), "Todas las funciones se pudieron probar") {
			t.Errorf("the summary says that every function was tested:\n%s", out.String())
		}
	}
}

// TestDefenceLine checks the line that counts the defences.
func TestDefenceLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   pipeline.Summary
		want string
	}{
		{pipeline.Summary{DefensasProbadas: 3, Cumplen: 1, Parciales: 1, Fallan: 1, Reparadas: 2, SinCambios: 1},
			"Defensas puestas a prueba: 3 (cumplen 1, a medias 1, no cumplen 1); con arreglo comprobado: 2 (1 sin cambiar ningún texto normal)."},
		{pipeline.Summary{DefensasProbadas: 2, Cumplen: 1, OtroProposito: 1},
			"Defensas puestas a prueba: 2 (cumplen 1, a medias 0, no cumplen 0, escritas para otra cosa 1); con arreglo comprobado: 0."},
	}
	for _, tt := range tests {
		if got := defenceLine(tt.in); got != tt.want {
			t.Errorf("got  %s\nwant %s", got, tt.want)
		}
	}
}
