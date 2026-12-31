/*
 * @file state_test.go
 * @brief Tests of the section of the functions that read values of the program.
 * @author Santiago Caicedo
 */

package report

import (
	"strings"
	"testing"
	"time"

	"github.com/santyxswc/crisol/internal/pipeline"
)

// TestMarkdownNeedsState: the functions that read state have their section,
// with what each reads, and are not listed as not run.
func TestMarkdownNeedsState(t *testing.T) {
	outcome := pipeline.Outcome{
		Function: "label", Path: "lib.php", StartLine: 2, EndLine: 5, Findings: 3,
		Status: pipeline.StatusNeedsState, ReasonCode: pipeline.StatusNeedsState,
		State: []pipeline.StateRead{{What: "global"}, {What: "$_SERVER", In: "helper"}},
	}
	got := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{outcome}}, "p", time.Time{}))
	for _, want := range []string{
		"## Funciones que dependen del estado del programa",
		"sus alarmas se mantienen",
		"| label | lib.php:2-5 | primer parámetro | 3 | `global`, `$_SERVER` (en `helper`) |",
		"1 función depende del estado del programa",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Lo que no se pudo probar") {
		t.Error("a function that reads state is also listed as not run")
	}

	outcomes := []pipeline.Outcome{outcome, outcome}
	got = string(Markdown(pipeline.Result{Outcomes: outcomes}, "p", time.Time{}))
	if !strings.Contains(got, "2 funciones dependen del estado del programa") {
		t.Errorf("the plural is missing:\n%s", got)
	}
}
