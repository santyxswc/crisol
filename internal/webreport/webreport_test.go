/*
 * @file webreport_test.go
 * @brief Tests that the HTML report escapes attack strings and renders every case.
 * @author Santiago Caicedo
 */

package webreport

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/pipeline"
	"github.com/santyxswc/crisol/internal/propose"
)

// fixedWhen makes the generated timestamp deterministic in tests.
var fixedWhen = time.Date(2026, 12, 31, 17, 17, 39, 0, time.UTC)

// mustParse renders a report and parses it as HTML, failing the test on error.
func mustParse(t *testing.T, res pipeline.Result) *html.Node {
	t.Helper()
	out, err := HTML(res, "tienda", fixedWhen)
	if err != nil {
		t.Fatalf("HTML() error: %v", err)
	}
	doc, err := html.Parse(strings.NewReader(string(out)))
	if err != nil {
		t.Fatalf("parsing report: %v", err)
	}
	return doc
}

// countTag counts the elements with the given tag name in the parsed page.
func countTag(n *html.Node, tag string) int {
	count := 0
	if n.Type == html.ElementNode && n.Data == tag {
		count++
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		count += countTag(c, tag)
	}
	return count
}

// containsText reports whether any text node in the page contains s.
func containsText(n *html.Node, s string) bool {
	if n.Type == html.TextNode && strings.Contains(n.Data, s) {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if containsText(c, s) {
			return true
		}
	}
	return false
}

// brokenOutcome returns an outcome broken in attr-single, with a hostile fix.
func brokenOutcome() pipeline.Outcome {
	return pipeline.Outcome{
		Function:   "'><svg onload=alert(1)>",
		Path:       "</code><script>alert(1)</script>.php",
		StartLine:  15,
		EndLine:    19,
		Status:     "broken",
		Reason:     "rota en al menos un lugar",
		ReasonCode: "broken",
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: true, Inputs: 23543, Used: true},
			{
				Place: "attr-single", Resists: false, Inputs: 23543, Broken: 921,
				BrokenBy: "'><svg onload=alert(1)>",
				Output:   "'><svg onload=alert(1)>",
				Used:     true,
			},
		},
		Fix: &pipeline.Fix{
			Source:   "</code><script>alert(1)</script>",
			Accepted: true,
			Round:    1,
			Changes: []pipeline.Change{
				{Input: "5 < 6", Before: "5  6", After: "5 &lt; 6", Visible: true},
				{Input: "x", Before: "x", After: "x", Visible: false},
			},
		},
	}
}

func TestAttackStringsCreateNoElements(t *testing.T) {
	t.Parallel()
	res := pipeline.Result{
		Before: 8, After: 4,
		Outcomes: []pipeline.Outcome{
			brokenOutcome(),
			{
				Function:   "esc",
				Path:       "lib.php",
				Status:     "resists",
				Reason:     "'><svg onload=alert(1)>",
				ReasonCode: "resists",
				Places: []facts.PlaceVerdict{
					{Place: "html-body", Resists: true, Inputs: 23543, Used: true},
				},
			},
			{
				Function:   "misterio",
				Path:       "otro.php",
				Status:     "not-run",
				Reason:     "</code><script>alert(1)</script>",
				ReasonCode: "errors",
			},
		},
	}
	doc := mustParse(t, res)
	if n := countTag(doc, "svg"); n != 0 {
		t.Errorf("found %d svg elements in report, want 0", n)
	}
	if n := countTag(doc, "script"); n != 0 {
		t.Errorf("found %d script elements in report, want 0", n)
	}
	// The hostile function name, path, attack, output and fix source must
	// still appear somewhere, but only as escaped text.
	page := string(mustRender(t, res))
	for _, want := range []string{
		"&#39;&gt;&lt;svg onload=alert(1)&gt;",
		"&lt;/code&gt;&lt;script&gt;alert(1)&lt;/script&gt;",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report does not contain escaped %q", want)
		}
	}
}

func TestNoExternalURLs(t *testing.T) {
	t.Parallel()
	res := pipeline.Result{Outcomes: []pipeline.Outcome{brokenOutcome()}}
	out := string(mustRender(t, res))
	for _, bad := range []string{"http://", "https://"} {
		if strings.Contains(out, bad) {
			t.Errorf("report contains %q; links to other hosts are not allowed", bad)
		}
	}
}

func TestEmptyResult(t *testing.T) {
	t.Parallel()
	doc := mustParse(t, pipeline.Result{})
	if n := countTag(doc, "h1"); n != 1 {
		t.Errorf("got %d h1 elements, want exactly 1", n)
	}
	page := string(mustRender(t, pipeline.Result{}))
	if !strings.Contains(page, "No se puso a prueba ninguna defensa") {
		t.Error("empty result should say that no defence was tested")
	}
	if strings.Contains(page, "Defensas rotas") && !strings.Contains(page, "0") {
		t.Error("empty result should show zero figures, not invented data")
	}
}

func TestSummarySentenceSingularPlural(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		s            pipeline.Summary
		wantContains string
		notContains  string
	}{
		{
			name:         "one of each, singular and plural mixed",
			s:            pipeline.Summary{DefensasProbadas: 3, Cumplen: 1, Parciales: 1, Fallan: 1, Reparadas: 1},
			wantContains: "Se pusieron a prueba 3 defensas propias del proyecto: 1 cumple, 1 cumple a medias y 1 no cumple. 1 tiene un arreglo que pasó los mismos ataques.",
		},
		{
			name:         "many",
			s:            pipeline.Summary{DefensasProbadas: 50, Cumplen: 40, Parciales: 6, Fallan: 4, Reparadas: 2},
			wantContains: "Se pusieron a prueba 50 defensas propias del proyecto: 40 cumplen, 6 cumplen a medias y 4 no cumplen. 2 tienen un arreglo que pasó los mismos ataques.",
		},
		{
			name:         "one defence holds, zero parts dropped but the holds number stays",
			s:            pipeline.Summary{DefensasProbadas: 1, Cumplen: 1},
			wantContains: "Se puso a prueba 1 defensa propia del proyecto: 1 cumple.",
			notContains:  "cumple a medias",
		},
		{
			name:         "none holds still shows its zero",
			s:            pipeline.Summary{DefensasProbadas: 2, Fallan: 2},
			wantContains: "0 cumplen y 2 no cumplen",
		},
		{
			name:        "no fixes means no fix sentence",
			s:           pipeline.Summary{DefensasProbadas: 2, Fallan: 1, Parciales: 1},
			notContains: "arreglo que pasó",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := summarySentence(tc.s)
			if !strings.Contains(got, tc.wantContains) {
				t.Errorf("summarySentence() = %q, want it to contain %q", got, tc.wantContains)
			}
			if tc.notContains != "" && strings.Contains(got, tc.notContains) {
				t.Errorf("summarySentence() = %q, want it without %q", got, tc.notContains)
			}
		})
	}
}

// holdsOutcome returns an html-escaper outcome that holds its purpose and
// resists where the project uses it.
func holdsOutcome() pipeline.Outcome {
	o := pipeline.Outcome{
		Function: "limpiar", Path: "lib.php", StartLine: 1, EndLine: 2,
		Status: "resists",
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: true, Inputs: 23543, Used: true},
			{Place: "attr-double", Resists: true, Inputs: 23543, Used: true},
			{Place: "attr-single", Resists: true, Inputs: 23543, Used: true},
		},
	}
	o.Description.Class = "html-escaper"
	return o
}

// setClass returns the outcome with its model class replaced.
func setClass(o pipeline.Outcome, class string) pipeline.Outcome {
	o.Description.Class = class
	return o
}

func TestDangerSentencesForAllPlaces(t *testing.T) {
	t.Parallel()
	places := []string{
		"html-body", "attr-double", "attr-single", "attr-unquoted",
		"script-double", "script-single", "script-value", "handler-double", "handler-single",
	}
	for _, place := range places {
		o := pipeline.Outcome{
			Function: "limpiar", Path: "lib.php", StartLine: 1, EndLine: 2, Status: "broken",
			Places: []facts.PlaceVerdict{
				{Place: place, Resists: false, Inputs: 10, Broken: 1,
					BrokenBy: "'><svg onload=alert(1)>", Output: "'><svg onload=alert(1)>", Used: true},
			},
		}
		out := string(mustRender(t, pipeline.Result{Outcomes: []pipeline.Outcome{o}}))
		if !strings.Contains(out, "podría") {
			t.Errorf("place %s: report lacks a plain sentence about what the attack does", place)
		}
	}
}

func TestFiftyFunctionsRender(t *testing.T) {
	t.Parallel()
	var outcomes []pipeline.Outcome
	for i := 0; i < 50; i++ {
		o := holdsOutcome()
		o.Function = "func" + strings.Repeat("x", i%7)
		outcomes = append(outcomes, o)
	}
	doc := mustParse(t, pipeline.Result{Outcomes: outcomes})
	page := string(mustRender(t, pipeline.Result{Outcomes: outcomes}))
	if !strings.Contains(page, "Se pusieron a prueba 50 defensas") {
		t.Error("50 functions should be counted in the summary")
	}
	if n := countTag(doc, "svg"); n != 0 || countTag(doc, "script") != 0 {
		t.Error("a large result must still create no svg or script elements")
	}
}

func TestFixChangesSentence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		fix  *pipeline.Fix
		want string
	}{
		{
			name: "visible and invisible changes",
			fix: &pipeline.Fix{Accepted: true, Changes: []pipeline.Change{
				{Visible: true}, {Visible: true}, {Visible: false},
			}},
			want: "2 textos normales se verían distintos con el arreglo, y 1 texto normal se escribiría distinto pero se vería igual",
		},
		{
			name: "no changes",
			fix:  &pipeline.Fix{Accepted: true},
			want: "Ninguno de los textos normales probados cambia con el arreglo",
		},
		{
			name: "nothing invented when no data",
			fix:  nil,
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := HTML(pipeline.Result{
				Outcomes: []pipeline.Outcome{{
					Function: "limpiar", Path: "lib.php", Status: "broken",
					Places: []facts.PlaceVerdict{
						{Place: "attr-single", Resists: false, Inputs: 10, Broken: 1,
							BrokenBy: "x", Output: "x", Used: true},
					},
					Fix: tc.fix,
				}},
			}, "tienda", fixedWhen)
			if err != nil {
				t.Fatalf("HTML() error: %v", err)
			}
			page := string(out)
			if tc.want == "" {
				if strings.Contains(page, "textos normales") {
					t.Error("no fix should mean no invented sentence about normal texts")
				}
				return
			}
			if !strings.Contains(page, tc.want) {
				t.Errorf("report = %q, want it to contain %q", page, tc.want)
			}
		})
	}
}

func TestSecurityPolicyPresent(t *testing.T) {
	t.Parallel()
	page := string(mustRender(t, pipeline.Result{}))
	if !strings.Contains(page, `content="default-src 'none'; style-src 'unsafe-inline'"`) {
		t.Error("report must carry the strict Content-Security-Policy meta tag")
	}
	if !strings.Contains(page, `lang="es"`) {
		t.Error("report must declare lang=\"es\"")
	}
}

// mustRender renders a report and fails the test on error.
func mustRender(t *testing.T, res pipeline.Result) []byte {
	t.Helper()
	out, err := HTML(res, "tienda", fixedWhen)
	if err != nil {
		t.Fatalf("HTML() error: %v", err)
	}
	return out
}

// TestWrongUse checks that a defence that does what it was written for, used
// where it is no help, is shown with what to write there and without a fix.
func TestWrongUse(t *testing.T) {
	t.Parallel()
	o := pipeline.Outcome{
		Function: "escapar", Path: "lib.php", StartLine: 1, EndLine: 2, Status: "broken",
		Description: propose.Description{Class: "html-escaper"},
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: true, Inputs: 10},
			{Place: "attr-double", Resists: true, Inputs: 10},
			{Place: "attr-single", Resists: true, Inputs: 10},
			{Place: "handler-single", Inputs: 10, Broken: 1, BrokenBy: "');alert(1);//", Output: "&#039;);alert(1);//", Used: true},
		},
		Misplaced: []pipeline.PlacedUse{{Path: "a.php", Line: 7, Place: "handler-single", BrokenBy: "');alert(1);//", Output: "&#039;);alert(1);//"}},
	}
	page, err := HTML(pipeline.Result{Outcomes: []pipeline.Outcome{o}}, "tienda", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"se usa donde no sirve", "Lo que hay que cambiar es el uso", "json_encode($dato)",
		"Defensas usadas donde no sirven", "<td>a.php:7</td>", "&amp;#039;);alert(1);//",
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}
