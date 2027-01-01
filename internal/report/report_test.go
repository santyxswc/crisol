/*
 * @file report_test.go
 * @brief Tests for the report package.
 * @author Santiago Caicedo
 */

package report

import (
	"strings"
	"testing"
	"time"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/pipeline"
	"github.com/santyxswc/crisol/internal/propose"
)

func TestMarkdown_Deterministic(t *testing.T) {
	// Run twice and compare
	res := pipeline.Result{
		Before: 10,
		After:  3,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "escape_html",
				Path:       "lib.php",
				StartLine:  10,
				EndLine:    15,
				Findings:   5,
				Param:      0,
				Status:     "resists",
				Reason:     "holds in every tested place",
				ReasonCode: "resists",
				Places: []facts.PlaceVerdict{
					{Place: "html-body", Resists: true, Inputs: 23543, Reason: "holds in every tested place", Used: true},
					{Place: "attr-double", Resists: true, Inputs: 23543, Reason: "holds in every tested place", Used: true},
				},
			},
			{
				Function:   "clean_input",
				Path:       "helpers.php",
				StartLine:  5,
				EndLine:    12,
				Findings:   3,
				Param:      0,
				Status:     "broken",
				Reason:     "broken in: attr-single",
				ReasonCode: "broken",
				Places: []facts.PlaceVerdict{
					{Place: "attr-single", Resists: false, Inputs: 23543, Broken: 921, BrokenBy: `'><svg>`, Output: `'><svg>`, Reason: "921 of 23543 inputs broke the place", Used: true},
				},
				Fix: &pipeline.Fix{
					Source:   "function clean_input($x) { return htmlspecialchars($x, ENT_QUOTES); }",
					Round:    2,
					Accepted: true,
					Changes: []pipeline.Change{
						{Input: "hello", Before: "hello", After: "hello", Visible: false},
						{Input: `O'Reilly`, Before: `O'Reilly`, After: `O&#039;Reilly`, Visible: true},
					},
					Tried: 2,
				},
			},
			{
				Function:   "Helper::clean",
				Path:       "lib.php",
				StartLine:  20,
				EndLine:    25,
				Findings:   2,
				Param:      -1,
				Status:     "not-run",
				Reason:     "methods are not run yet",
				ReasonCode: "method",
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	md1 := Markdown(res, "mi-proyecto", when)
	md2 := Markdown(res, "mi-proyecto", when)

	if string(md1) != string(md2) {
		t.Error("Markdown output is not deterministic")
	}

	// Check key sections exist
	out := string(md1)
	checks := []string{
		"# Informe de defensas — mi-proyecto",
		"El analizador levantó 10 alarmas; tras aplicar las defensas que resisten quedan 3.",
		"En total se revisaron 3 funciones del proyecto: 1 resiste en los lugares donde se usan y 1 está rota en alguno.",
		"1 función no se pudo probar",
		"## Defensas rotas",
		"clean_input",
		"helpers.php",
		"atributo con comillas simples",
		"se rompe: de 23543 entradas, 921 la rompen",
		"'><svg>",
		"Arreglo propuesto",
		"htmlspecialchars($x, ENT_QUOTES)",
		"Aceptado en ronda 2",
		"Se veía `O'Reilly`, se verá `O'Reilly`",
		"## Defensas que resisten",
		"escape_html",
		"cuerpo HTML",
		"atributo con comillas dobles",
		"## Lo que no se pudo probar",
		"Helper::clean",
		"método abstracto o que no se puede ejecutar solo",
		"Una defensa que resiste lo hizo frente a estas entradas de prueba",
	}
	for _, check := range checks {
		if !strings.Contains(out, check) {
			t.Errorf("missing expected content: %q", check)
		}
	}
}

func TestMarkdown_OnlyResists(t *testing.T) {
	res := pipeline.Result{
		Before: 5,
		After:  0,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "escape_html",
				Path:       "lib.php",
				StartLine:  10,
				EndLine:    15,
				Findings:   5,
				Param:      0,
				Status:     "resists",
				Reason:     "holds in every tested place",
				ReasonCode: "resists",
				Places: []facts.PlaceVerdict{
					{Place: "html-body", Resists: true, Inputs: 23543, Reason: "holds in every tested place", Used: true},
				},
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	if !strings.Contains(out, "1 resiste") {
		t.Error("expected 1 resiste")
	}
	if strings.Contains(out, "## Defensas rotas") {
		t.Error("should not have broken section when none")
	}
	if strings.Contains(out, "## Lo que no se pudo probar") {
		t.Error("should not have not-run section when none")
	}
}

func TestMarkdown_OnlyBrokenNoFix(t *testing.T) {
	res := pipeline.Result{
		Before: 5,
		After:  5,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "clean_input",
				Path:       "lib.php",
				StartLine:  10,
				EndLine:    15,
				Findings:   5,
				Param:      0,
				Status:     "broken",
				Reason:     "broken in: attr-single",
				ReasonCode: "broken",
				Places: []facts.PlaceVerdict{
					{Place: "attr-single", Resists: false, Inputs: 23543, Broken: 1, BrokenBy: `'><svg>`, Output: `'><svg>`, Reason: "1 of 23543 inputs broke the place"},
				},
				Fix: nil,
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	if strings.Contains(out, "Arreglo propuesto") {
		t.Error("should not show fix when Fix is nil")
	}
	if !strings.Contains(out, "No se intentó arreglo") {
		t.Error("should mention no repair attempted")
	}
}

func TestMarkdown_UnknownPlace(t *testing.T) {
	res := pipeline.Result{
		Before: 1,
		After:  1,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "clean_input",
				Path:       "lib.php",
				StartLine:  10,
				EndLine:    15,
				Findings:   1,
				Param:      0,
				Status:     "broken",
				Reason:     "broken in: unknown",
				ReasonCode: "unknown-place",
				Places: []facts.PlaceVerdict{
					{Place: "unknown", Resists: false, Reason: "place of use could not be determined, so the fact does not hold"},
				},
				Fix: nil,
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	if !strings.Contains(out, "desconocido (no se pudo determinar el contexto)") {
		t.Error("should describe unknown place in Spanish")
	}
}

func TestMarkdown_ParamDisplay(t *testing.T) {
	res := pipeline.Result{
		Before: 1,
		After:  1,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "clean_input",
				Path:       "lib.php",
				StartLine:  10,
				EndLine:    15,
				Findings:   1,
				Param:      1, // Second parameter
				Status:     "resists",
				Reason:     "holds in every tested place",
				ReasonCode: "resists",
				Places: []facts.PlaceVerdict{
					{Place: "html-body", Resists: true, Inputs: 23543, Reason: "holds in every tested place"},
				},
			},
			{
				Function:   "Helper::clean",
				Path:       "lib.php",
				StartLine:  20,
				EndLine:    25,
				Findings:   1,
				Param:      -1, // Receiver
				Status:     "not-run",
				Reason:     "data kept in the object of a method is not tested yet",
				ReasonCode: "object",
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	// Check param display in text: "segundo parámetro" for index 1
	if !strings.Contains(out, "segundo parámetro") {
		t.Error("expected 'segundo parámetro' for param index 1")
	}
	// Check receiver display in text
	if !strings.Contains(out, "receptor") {
		t.Error("expected 'receptor' for param -1")
	}
}

func TestMarkdown_ReasonCodeTranslation(t *testing.T) {
	res := pipeline.Result{
		Before: 1,
		After:  1,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "clean_input",
				Path:       "lib.php",
				StartLine:  10,
				EndLine:    15,
				Findings:   1,
				Param:      0,
				Status:     "not-run",
				Reason:     "some detail",
				ReasonCode: "constant-output",
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	// Should show Spanish translation of reason code
	if !strings.Contains(out, "el resultado es el mismo para toda entrada") {
		t.Error("expected Spanish translation for constant-output")
	}
}

func TestMarkdown_NotADefence(t *testing.T) {
	res := pipeline.Result{
		Before: 1,
		After:  1,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "extension",
				Path:       "lib.php",
				StartLine:  34,
				EndLine:    37,
				Findings:   1,
				Param:      0,
				Status:     "not-a-defence",
				Reason:     "extracts file extension",
				ReasonCode: "not-a-defence",
				Description: propose.Description{
					Class:  "none",
					Reason: "The function extracts the file extension from a filename.",
				},
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	if !strings.Contains(out, "## Funciones que no son defensas") {
		t.Error("should have not-a-defence section")
	}
	if !strings.Contains(out, "no fueron escritas para limpiar datos") {
		t.Error("should have intro sentence for not-a-defence")
	}
	if !strings.Contains(out, "extracts the file extension") {
		t.Errorf("should include model's reason, got: %s", out)
	}
}

func TestMarkdown_Untold(t *testing.T) {
	res := pipeline.Result{
		Before: 2,
		After:  2,
		Outcomes: []pipeline.Outcome{
			{
				Function:   "esc",
				Path:       "lib.php",
				StartLine:  5,
				EndLine:    12,
				Findings:   1,
				Param:      0,
				Status:     "resists",
				Reason:     "holds in every tested place",
				ReasonCode: "resists",
				Description: propose.Description{
					Class: pipeline.ClassUntold,
					Call:  "esc($x)",
				},
				Places: []facts.PlaceVerdict{
					{Place: "html-body", Resists: true, Inputs: 23543, Reason: "holds in every tested place"},
				},
			},
			{
				Function:   "limpiar",
				Path:       "lib.php",
				StartLine:  15,
				EndLine:    19,
				Findings:   1,
				Param:      0,
				Status:     "broken",
				Reason:     "broken in: attr-single",
				ReasonCode: "broken",
				Description: propose.Description{
					Class: pipeline.ClassUntold,
					Call:  "limpiar($x)",
				},
				Places: []facts.PlaceVerdict{
					{Place: "attr-single", Resists: false, Inputs: 23543, Broken: 921, BrokenBy: `'><svg>`, Output: `'><svg>`, Reason: "921 of 23543 inputs broke the place"},
				},
			},
		},
	}
	when := time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC)

	out := string(Markdown(res, "test", when))
	t.Logf("OUTPUT:\n%s", out)
	if !strings.Contains(out, "## Funciones probadas sin modelo") {
		t.Error("should have untold section")
	}
	if !strings.Contains(out, "no se sabe si son defensas") {
		t.Error("should mention no model")
	}
	if !strings.Contains(out, "Dejan pasar entradas de ataque") {
		t.Error("should list functions that let attacks through")
	}
	if !strings.Contains(out, "Bloquean todas las entradas de prueba") {
		t.Error("should list functions that block attacks")
	}
	if !strings.Contains(out, "no se silencia ninguna alarma") {
		t.Error("should mention no alarms silenced")
	}
}

func TestPlaceLabel(t *testing.T) {
	tests := map[string]string{
		"html-body":      "cuerpo HTML",
		"attr-double":    "atributo con comillas dobles",
		"attr-single":    "atributo con comillas simples",
		"attr-unquoted":  "atributo sin comillas",
		"script-double":  "cadena JS con comillas dobles en <script>",
		"script-single":  "cadena JS con comillas simples en <script>",
		"script-value":   "valor completo en <script>",
		"handler-double": "manejador de eventos con comillas dobles",
		"handler-single": "manejador de eventos con comillas simples",
		"unknown":        "desconocido",
		"other":          "other",
	}
	for in, want := range tests {
		got := placeLabel(in)
		if got != want {
			t.Errorf("placeLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParamLabel(t *testing.T) {
	tests := map[int]string{
		-1: "receptor",
		0:  "primer parámetro",
		1:  "segundo parámetro",
		2:  "tercer parámetro",
		3:  "cuarto parámetro",
		5:  "parámetro 6",
	}
	for in, want := range tests {
		got := paramLabel(in)
		if got != want {
			t.Errorf("paramLabel(%d) = %q, want %q", in, got, want)
		}
	}
}

// TestMarkdown_FragmentsInBody: the closing note says what was assumed about
// the files that do not start the page, only when it was assumed.
func TestMarkdown_FragmentsInBody(t *testing.T) {
	const sentence = "Se supuso que los archivos que no empiezan la página se incluyen en el texto de la página."
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, on := range []bool{false, true} {
		out := string(Markdown(pipeline.Result{FragmentsInBody: on}, "test", when))
		if got := strings.Contains(out, sentence); got != on {
			t.Errorf("FragmentsInBody %v: sentence in the report: %v", on, got)
		}
	}
}

// TestMarkdown_Unplaced: a function that resists in every tested place and has
// a use in an unknown one is listed as not concluded.
func TestMarkdown_Unplaced(t *testing.T) {
	outcome := pipeline.Outcome{
		Function: "esc", Path: "lib.php", StartLine: 2, EndLine: 4, Findings: 1, Status: pipeline.StatusUnplaced,
		Description: propose.Description{Class: "html-escaper"},
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: true, Inputs: 10},
			{Place: "unknown", Inputs: 10, Used: true},
		},
	}
	out := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{outcome}}, "p", time.Time{}))
	for _, want := range []string{
		"De 1 función no se pudo determinar",
		"no se concluye nada y sus alarmas se mantienen",
		"| cuerpo HTML | ninguno de los probados |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}

	// Without a model the unknown place does not mean that attacks go through.
	outcome.Description.Class = pipeline.ClassUntold
	out = string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{outcome}}, "p", time.Time{}))
	if strings.Contains(out, "Dejan pasar") || !strings.Contains(out, "De 1 función no se pudo determinar") {
		t.Errorf("the function is listed as one that lets attacks through, or is not counted:\n%s", out)
	}
}

// htmlOutcome builds an outcome of the given status with the given class and
// verdicts for the three places that judge an html-escaper.
func htmlOutcome(status string, body, attrD, attrS bool, fix *pipeline.Fix) pipeline.Outcome {
	return pipeline.Outcome{
		Function: "clean_input", Path: "lib.php", StartLine: 2, EndLine: 4, Findings: 1, Param: 0, Status: status,
		Description: propose.Description{Class: "html-escaper"},
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: body, Inputs: 100, BrokenBy: "<script>", Output: "<script>"},
			{Place: "attr-double", Resists: attrD, Inputs: 100},
			{Place: "attr-single", Resists: attrS, Inputs: 100, BrokenBy: "a|b`c", Output: "a|b`c"},
		},
		Fix: fix,
	}
}

// TestMarkdown_DefenceQuality: the section judges each tested defence against
// its purpose, shows the attack that breaks it and whether a fix held, and
// says that a failing purpose does not prove a vulnerable page.
func TestMarkdown_DefenceQuality(t *testing.T) {
	t.Parallel()
	res := pipeline.Result{Outcomes: []pipeline.Outcome{
		htmlOutcome("resists", true, true, true, nil),
		htmlOutcome(pipeline.StatusUnplaced, true, true, false, nil),
		htmlOutcome("broken", false, true, false, &pipeline.Fix{Accepted: true, Round: 1}),
		htmlOutcome("broken", false, true, false, &pipeline.Fix{Accepted: false, Round: 2}),
		{Function: "limpia", Status: "not-run", Description: propose.Description{Class: "html-escaper"}},
	}}
	out := string(Markdown(res, "p", time.Time{}))
	for _, want := range []string{
		"## Qué tan buenas son las defensas",
		"| clean_input (primer parámetro) | escrita para escapar HTML | cumple | — | — | no se intentó |",
		"| clean_input (primer parámetro) | escrita para escapar HTML | cumple a medias |",
		"| clean_input (primer parámetro) | escrita para escapar HTML | no cumple |",
		"| `<script>` |",
		"a\\|b\\`c", // pipes and backticks escaped inside the cell
		"| sí |",
		"| no |",
		"no prueba que una página sea vulnerable",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	// Every row of the table keeps its six cells.
	inTable := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "| Función | Para qué") {
			inTable = true
			continue
		}
		if inTable {
			if !strings.HasPrefix(line, "|") {
				inTable = false
				continue
			}
			if strings.Contains(line, "\\|") {
				continue // escaped pipes of the attack text are data, not cell borders
			}
			if n := strings.Count(line, "|"); n != 7 {
				t.Errorf("table row has %d cells, want 6: %s", n-1, line)
			}
		}
	}
	if strings.Count(out, "| no se intentó |") != 2 {
		t.Errorf("the function that did not run must not be in the table:\n%s", out)
	}
}

// TestMarkdown_DefenceQualityLongCell: an attack longer than 80 characters is
// shortened so the table stays readable.
func TestMarkdown_DefenceQualityLongCell(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 200) + "<svg>"
	outcome := htmlOutcome("broken", false, true, true, nil)
	outcome.Places[0].BrokenBy = long
	outcome.Places[0].Output = long
	out := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{outcome}}, "p", time.Time{}))
	if strings.Contains(out, long) {
		t.Error("the attack was not shortened")
	}
	if !strings.Contains(out, strings.Repeat("x", 80)+"…") {
		t.Error("the shortened attack is missing")
	}
}

// TestMarkdown_NoDefenceQualityWithoutTestedDefence: the section is left out
// when no function is a tested defence.
func TestMarkdown_NoDefenceQualityWithoutTestedDefence(t *testing.T) {
	t.Parallel()
	res := pipeline.Result{Outcomes: []pipeline.Outcome{
		{Function: "ext", Status: "not-a-defence", Description: propose.Description{Class: "none"}},
		{Function: "esc", Status: "resists", Description: propose.Description{Class: pipeline.ClassUntold}},
	}}
	out := string(Markdown(res, "p", time.Time{}))
	if strings.Contains(out, "## Qué tan buenas son las defensas") {
		t.Errorf("the section should be left out without tested defences:\n%s", out)
	}
}

// TestMarkdown_Withdrawn: a withdrawn rule names in Spanish the place where it
// silenced an alarm.
func TestMarkdown_Withdrawn(t *testing.T) {
	for code, want := range map[string]string{
		"unknown":       "una alarma en un lugar que no se pudo determinar, donde no se concluye nada.",
		"attr-unquoted": "una alarma en atributo sin comillas, donde la función no resiste.",
	} {
		out := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{{
			Function: "esc", Path: "lib.php", Status: "resists", Withdrawn: code,
			Places: []facts.PlaceVerdict{{Place: "html-body", Resists: true, Used: true}},
		}}}, "p", time.Time{}))
		if !strings.Contains(out, want) {
			t.Errorf("withdrawn in %s: the report lacks %q:\n%s", code, want, out)
		}
	}
}

// TestObjectMethodWithoutRule checks that the report says why a method that
// resists and needs an object keeps its alarms.
func TestObjectMethodWithoutRule(t *testing.T) {
	t.Parallel()
	o := pipeline.Outcome{Function: "Helper::clean", Path: "lib.php", Status: "resists", ObjectMethod: true,
		Places: []facts.PlaceVerdict{{Place: "html-body", Resists: true, Inputs: 10, Used: true}}}
	const want = "`Helper::clean` es un método de objeto: otra clase puede reemplazarlo"
	if md := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{o}}, "app", time.Now())); !strings.Contains(md, want) {
		t.Errorf("the report lacks %q", want)
	}
	o.ObjectMethod = false
	if md := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{o}}, "app", time.Now())); strings.Contains(md, want) {
		t.Errorf("the report says %q of a function", want)
	}
}

// TestHardeningSection: a fix for a function that does not break where it is
// used is shown with its reason, and the summary counts it.
func TestHardeningSection(t *testing.T) {
	holds := func(p string, resists bool) facts.PlaceVerdict {
		v := facts.PlaceVerdict{Place: p, Used: p == "html-body", Resists: resists, Inputs: 24431}
		if !resists {
			v.Broken, v.BrokenBy, v.Output = 9, "' onx='1", "' onx='1"
		}
		return v
	}
	o := pipeline.Outcome{
		Function: "esc", Path: "lib.php", StartLine: 1, EndLine: 3, Status: "resists",
		Description: propose.Description{Class: "html-escaper", Call: "esc($x)"},
		Places:      []facts.PlaceVerdict{holds("html-body", true), holds("attr-double", true), holds("attr-single", false)},
		Fix:         &pipeline.Fix{Accepted: true, Round: 1, Source: "function esc($x) { return htmlspecialchars($x, ENT_QUOTES); }"},
	}
	out := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{o}}, "p", time.Unix(0, 0)))
	for _, want := range []string{
		"Se puso a prueba 1 defensa con 24.431 ataques: 1 cumple a medias. 1 tiene un arreglo propuesto que pasó los mismos ataques.",
		"## Arreglos para reforzar otras defensas", "Con `' onx='1` devuelve", "htmlspecialchars($x, ENT_QUOTES)", "*Aceptado en ronda 1.*",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	o.Fix.Accepted = false
	if out := string(Markdown(pipeline.Result{Outcomes: []pipeline.Outcome{o}}, "p", time.Unix(0, 0))); strings.Contains(out, "## Arreglos para reforzar") {
		t.Error("a fix that failed is shown as good")
	}
}

// TestFixResult: the tables say how many normal texts a fix changes.
func TestFixResult(t *testing.T) {
	seen := pipeline.Change{Visible: true}
	for want, fix := range map[string]*pipeline.Fix{
		"no": {}, "sí": {Accepted: true, Changes: []pipeline.Change{{}}},
		"sí, cambia 1 texto normal":    {Accepted: true, Changes: []pipeline.Change{seen}},
		"sí, cambia 2 textos normales": {Accepted: true, Changes: []pipeline.Change{seen, {}, seen}},
	} {
		if got := fixResult(fix); got != want {
			t.Errorf("fixResult = %q, want %q", got, want)
		}
	}
}

// TestEscapeBackticksBytes: a byte that is not text is shown, not copied.
func TestEscapeBackticksBytes(t *testing.T) {
	if got, want := escapeBackticks("ñ\xff`\xc0\uFFFD"), "ñ\\xff\\`\\xc0\uFFFD"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
