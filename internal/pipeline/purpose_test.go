/*
 * @file purpose_test.go
 * @brief Tests for the Purpose and Summarize functions.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/llm"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/propose"
)

// placeVerdict creates a PlaceVerdict for testing.
func placeVerdict(place string, resists bool, inputs int, brokenBy, output string) facts.PlaceVerdict {
	return facts.PlaceVerdict{
		Place:    place,
		Resists:  resists,
		Inputs:   inputs,
		BrokenBy: brokenBy,
		Output:   output,
	}
}

func TestPurpose_HtmlEscaper(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		places      []facts.PlaceVerdict
		wantPurpose string
		wantVerdict facts.PlaceVerdict
		hasVerdict  bool
	}{
		{
			name: "all three resist -> holds",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 23543, "", ""),
				placeVerdict("attr-double", true, 23543, "", ""),
				placeVerdict("attr-single", true, 23543, "", ""),
			},
			wantPurpose: "holds",
			hasVerdict:  false,
		},
		{
			name: "html-body broken -> fails",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", false, 23543, "<script>", "<script>"),
				placeVerdict("attr-double", true, 23543, "", ""),
				placeVerdict("attr-single", false, 23543, "'", "'"),
			},
			wantPurpose: "fails",
			wantVerdict: placeVerdict("html-body", false, 23543, "<script>", "<script>"),
			hasVerdict:  true,
		},
		{
			name: "only html-body broken, it escapes quotes -> partial",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", false, 23543, "<script>", "<script>"),
				placeVerdict("attr-double", true, 23543, "", ""),
				placeVerdict("attr-single", true, 23543, "", ""),
			},
			wantPurpose: "partial",
			wantVerdict: placeVerdict("html-body", false, 23543, "<script>", "<script>"),
			hasVerdict:  true,
		},
		{
			name: "html-body resists, attr-double broken -> partial",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 23543, "", ""),
				placeVerdict("attr-double", false, 23543, `"><svg>`, `"><svg>`),
				placeVerdict("attr-single", true, 23543, "", ""),
			},
			wantPurpose: "partial",
			wantVerdict: placeVerdict("attr-double", false, 23543, `"><svg>`, `"><svg>`),
			hasVerdict:  true,
		},
		{
			name: "html-body resists, attr-single broken -> partial",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 23543, "", ""),
				placeVerdict("attr-double", true, 23543, "", ""),
				placeVerdict("attr-single", false, 23543, `'><svg>`, `'><svg>`),
			},
			wantPurpose: "partial",
			wantVerdict: placeVerdict("attr-single", false, 23543, `'><svg>`, `'><svg>`),
			hasVerdict:  true,
		},
		{
			name: "missing html-body verdict -> empty",
			places: []facts.PlaceVerdict{
				placeVerdict("attr-double", true, 23543, "", ""),
				placeVerdict("attr-single", true, 23543, "", ""),
			},
			wantPurpose: "",
			hasVerdict:  false,
		},
		{
			name: "missing attr-double verdict -> empty",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 23543, "", ""),
				placeVerdict("attr-single", true, 23543, "", ""),
			},
			wantPurpose: "",
			hasVerdict:  false,
		},
		{
			name: "missing attr-single verdict -> empty",
			places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 23543, "", ""),
				placeVerdict("attr-double", true, 23543, "", ""),
			},
			wantPurpose: "",
			hasVerdict:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o := Outcome{
				Status: "resists",
				Description: propose.Description{
					Class: "html-escaper",
				},
				Places: tc.places,
			}
			pr := Purpose(o)
			if pr.Purpose != tc.wantPurpose {
				t.Errorf("Purpose = %q, want %q", pr.Purpose, tc.wantPurpose)
			}
			if tc.hasVerdict {
				if pr.Verdict.Place != tc.wantVerdict.Place {
					t.Errorf("Verdict.Place = %q, want %q", pr.Verdict.Place, tc.wantVerdict.Place)
				}
				if pr.Verdict.BrokenBy != tc.wantVerdict.BrokenBy {
					t.Errorf("Verdict.BrokenBy = %q, want %q", pr.Verdict.BrokenBy, tc.wantVerdict.BrokenBy)
				}
				if pr.Verdict.Output != tc.wantVerdict.Output {
					t.Errorf("Verdict.Output = %q, want %q", pr.Verdict.Output, tc.wantVerdict.Output)
				}
			} else if pr.Verdict.Place != "" {
				t.Errorf("expected empty verdict, got %+v", pr.Verdict)
			}
		})
	}
}

func TestPurpose_JsEscaper(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		places      []facts.PlaceVerdict
		wantPurpose string
		wantVerdict facts.PlaceVerdict
		hasVerdict  bool
	}{
		{
			name: "both resist -> holds",
			places: []facts.PlaceVerdict{
				placeVerdict("script-double", true, 23543, "", ""),
				placeVerdict("script-single", true, 23543, "", ""),
			},
			wantPurpose: "holds",
			hasVerdict:  false,
		},
		{
			name: "both broken -> fails",
			places: []facts.PlaceVerdict{
				placeVerdict("script-double", false, 23543, `";alert(1)//`, `";alert(1)//`),
				placeVerdict("script-single", false, 23543, `';alert(1)//`, `';alert(1)//`),
			},
			wantPurpose: "fails",
			wantVerdict: placeVerdict("script-double", false, 23543, `";alert(1)//`, `";alert(1)//`),
			hasVerdict:  true,
		},
		{
			name: "script-double broken, script-single resists -> partial",
			places: []facts.PlaceVerdict{
				placeVerdict("script-double", false, 23543, `";alert(1)//`, `";alert(1)//`),
				placeVerdict("script-single", true, 23543, "", ""),
			},
			wantPurpose: "partial",
			wantVerdict: placeVerdict("script-double", false, 23543, `";alert(1)//`, `";alert(1)//`),
			hasVerdict:  true,
		},
		{
			name: "script-double resists, script-single broken -> partial",
			places: []facts.PlaceVerdict{
				placeVerdict("script-double", true, 23543, "", ""),
				placeVerdict("script-single", false, 23543, `';alert(1)//`, `';alert(1)//`),
			},
			wantPurpose: "partial",
			wantVerdict: placeVerdict("script-single", false, 23543, `';alert(1)//`, `';alert(1)//`),
			hasVerdict:  true,
		},
		{
			name: "missing script-double verdict -> empty",
			places: []facts.PlaceVerdict{
				placeVerdict("script-single", true, 23543, "", ""),
			},
			wantPurpose: "",
			hasVerdict:  false,
		},
		{
			name: "missing script-single verdict -> empty",
			places: []facts.PlaceVerdict{
				placeVerdict("script-double", true, 23543, "", ""),
			},
			wantPurpose: "",
			hasVerdict:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o := Outcome{
				Status: "resists",
				Description: propose.Description{
					Class: "js-escaper",
				},
				Places: tc.places,
			}
			pr := Purpose(o)
			if pr.Purpose != tc.wantPurpose {
				t.Errorf("Purpose = %q, want %q", pr.Purpose, tc.wantPurpose)
			}
			if tc.hasVerdict {
				if pr.Verdict.Place != tc.wantVerdict.Place {
					t.Errorf("Verdict.Place = %q, want %q", pr.Verdict.Place, tc.wantVerdict.Place)
				}
				if pr.Verdict.BrokenBy != tc.wantVerdict.BrokenBy {
					t.Errorf("Verdict.BrokenBy = %q, want %q", pr.Verdict.BrokenBy, tc.wantVerdict.BrokenBy)
				}
				if pr.Verdict.Output != tc.wantVerdict.Output {
					t.Errorf("Verdict.Output = %q, want %q", pr.Verdict.Output, tc.wantVerdict.Output)
				}
			} else if pr.Verdict.Place != "" {
				t.Errorf("expected empty verdict, got %+v", pr.Verdict)
			}
		})
	}
}

func TestPurpose_OtherClass(t *testing.T) {
	t.Parallel()
	o := Outcome{
		Status: "resists",
		Description: propose.Description{
			Class: "sql-escaper",
		},
		Places: []facts.PlaceVerdict{
			placeVerdict("html-body", true, 23543, "", ""),
		},
	}
	pr := Purpose(o)
	if pr.Purpose != "other" {
		t.Errorf("Purpose = %q, want 'other'", pr.Purpose)
	}
	if pr.Verdict.Place != "" {
		t.Errorf("expected empty verdict for other class, got %+v", pr.Verdict)
	}
}

func TestPurpose_NotTestedDefence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status string
		class  string
	}{
		{"status not-run", "not-run", "html-escaper"},
		{"status needs-state", StatusNeedsState, "html-escaper"},
		{"status insufficient", "insufficient", "html-escaper"},
		{"class empty", "resists", ""},
		{"class none", "resists", "none"},
		{"class insufficient", "resists", "insufficient"},
		{"class untold", "resists", ClassUntold},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o := Outcome{
				Status: tc.status,
				Description: propose.Description{
					Class: tc.class,
				},
				Places: []facts.PlaceVerdict{
					placeVerdict("html-body", true, 23543, "", ""),
					placeVerdict("attr-double", true, 23543, "", ""),
					placeVerdict("attr-single", true, 23543, "", ""),
				},
			}
			pr := Purpose(o)
			if pr.Purpose != "" {
				t.Errorf("Purpose = %q, want empty string for %s", pr.Purpose, tc.name)
			}
		})
	}
}

func TestPurpose_UnplacedStatus(t *testing.T) {
	t.Parallel()
	// StatusUnplaced with html-escaper class should still be judged
	o := Outcome{
		Status: StatusUnplaced,
		Description: propose.Description{
			Class: "html-escaper",
		},
		Places: []facts.PlaceVerdict{
			placeVerdict("html-body", true, 23543, "", ""),
			placeVerdict("attr-double", true, 23543, "", ""),
			placeVerdict("attr-single", false, 23543, `'><svg>`, `'><svg>`),
			placeVerdict("unknown", false, 23543, "", ""),
		},
	}
	pr := Purpose(o)
	if pr.Purpose != "partial" {
		t.Errorf("Purpose = %q, want 'partial' for unplaced with broken attr-single", pr.Purpose)
	}
	if pr.Verdict.Place != "attr-single" {
		t.Errorf("Verdict.Place = %q, want 'attr-single'", pr.Verdict.Place)
	}
}

func TestSummarize_Invariants(t *testing.T) {
	t.Parallel()
	// Test the invariants:
	// 1. defensas_probadas == cumplen + parciales + fallan + otro_proposito
	// 2. funciones == defensas_probadas + no_defensas + sin_ejecutar
	// Test with a table covering every status.

	testCases := []struct {
		name     string
		outcomes []Outcome
		wantSum  Summary
	}{
		{
			name: "all statuses covered",
			outcomes: []Outcome{
				// resists + html-escaper (holds)
				{Status: "resists", Description: propose.Description{Class: "html-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("html-body", true, 100, "", ""),
					placeVerdict("attr-double", true, 100, "", ""),
					placeVerdict("attr-single", true, 100, "", ""),
				}},
				// broken + html-escaper (fails)
				{Status: "broken", Description: propose.Description{Class: "html-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("html-body", false, 100, "<script>", "<script>"),
					placeVerdict("attr-double", true, 100, "", ""),
					placeVerdict("attr-single", false, 100, "'", "'"),
				}},
				// unplaced + html-escaper (partial)
				{Status: StatusUnplaced, Description: propose.Description{Class: "html-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("html-body", true, 100, "", ""),
					placeVerdict("attr-double", true, 100, "", ""),
					placeVerdict("attr-single", false, 100, `'><svg>`, `'><svg>`),
					placeVerdict("unknown", false, 100, "", ""),
				}},
				// resists + js-escaper (holds)
				{Status: "resists", Description: propose.Description{Class: "js-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("script-double", true, 100, "", ""),
					placeVerdict("script-single", true, 100, "", ""),
				}},
				// broken + js-escaper (fails)
				{Status: "broken", Description: propose.Description{Class: "js-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("script-double", false, 100, `";alert(1)//`, `";alert(1)//`),
					placeVerdict("script-single", false, 100, `';alert(1)//`, `';alert(1)//`),
				}},
				// unplaced + js-escaper (partial)
				{Status: StatusUnplaced, Description: propose.Description{Class: "js-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("script-double", true, 100, "", ""),
					placeVerdict("script-single", false, 100, `';alert(1)//`, `';alert(1)//`),
					placeVerdict("unknown", false, 100, "", ""),
				}},
				// resists + other class (other)
				{Status: "resists", Description: propose.Description{Class: "sql-escaper"}, Places: []facts.PlaceVerdict{
					placeVerdict("html-body", true, 100, "", ""),
				}},
				// not-a-defence
				{Status: "not-a-defence", Description: propose.Description{Class: "none"}},
				// insufficient
				{Status: "insufficient", Description: propose.Description{Class: "insufficient"}},
				// not-run
				{Status: "not-run", Description: propose.Description{Class: "html-escaper"}},
				// needs-state
				{Status: StatusNeedsState, Description: propose.Description{Class: "html-escaper"}},
				// class untold
				{Status: "resists", Description: propose.Description{Class: ClassUntold}, Places: []facts.PlaceVerdict{
					placeVerdict("html-body", true, 100, "", ""),
				}},
				// class empty
				{Status: "resists", Description: propose.Description{Class: ""}, Places: []facts.PlaceVerdict{
					placeVerdict("html-body", true, 100, "", ""),
				}},
			},
			wantSum: Summary{
				Funciones:        13,
				DefensasProbadas: 7, // 7 outcomes with Purpose != ""
				Cumplen:          2, // html-escaper holds + js-escaper holds
				Parciales:        2, // html-escaper partial + js-escaper partial
				Fallan:           2, // html-escaper fails + js-escaper fails
				OtroProposito:    1, // sql-escaper
				NoDefensas:       1, // not-a-defence
				SinEjecutar:      5, // insufficient + not-run + needs-state + untold + empty class
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := Result{
				Before:   100,
				After:    50,
				Outcomes: tc.outcomes,
				Silenced: 10,
			}
			s := Summarize(res)

			// Check invariant 1
			if s.DefensasProbadas != s.Cumplen+s.Parciales+s.Fallan+s.OtroProposito {
				t.Errorf("Invariant 1 failed: defensas_probadas=%d, cumplen+parciales+fallan+otro_proposito=%d",
					s.DefensasProbadas, s.Cumplen+s.Parciales+s.Fallan+s.OtroProposito)
			}

			// Check invariant 2
			if s.Funciones != s.DefensasProbadas+s.NoDefensas+s.SinEjecutar {
				t.Errorf("Invariant 2 failed: funciones=%d, defensas_probadas+no_defensas+sin_ejecutar=%d",
					s.Funciones, s.DefensasProbadas+s.NoDefensas+s.SinEjecutar)
			}

			// Check specific counts
			if s.Funciones != tc.wantSum.Funciones {
				t.Errorf("Funciones = %d, want %d", s.Funciones, tc.wantSum.Funciones)
			}
			if s.DefensasProbadas != tc.wantSum.DefensasProbadas {
				t.Errorf("DefensasProbadas = %d, want %d", s.DefensasProbadas, tc.wantSum.DefensasProbadas)
			}
			if s.Cumplen != tc.wantSum.Cumplen {
				t.Errorf("Cumplen = %d, want %d", s.Cumplen, tc.wantSum.Cumplen)
			}
			if s.Parciales != tc.wantSum.Parciales {
				t.Errorf("Parciales = %d, want %d", s.Parciales, tc.wantSum.Parciales)
			}
			if s.Fallan != tc.wantSum.Fallan {
				t.Errorf("Fallan = %d, want %d", s.Fallan, tc.wantSum.Fallan)
			}
			if s.OtroProposito != tc.wantSum.OtroProposito {
				t.Errorf("OtroProposito = %d, want %d", s.OtroProposito, tc.wantSum.OtroProposito)
			}
			if s.NoDefensas != tc.wantSum.NoDefensas {
				t.Errorf("NoDefensas = %d, want %d", s.NoDefensas, tc.wantSum.NoDefensas)
			}
			if s.SinEjecutar != tc.wantSum.SinEjecutar {
				t.Errorf("SinEjecutar = %d, want %d (got %d)", s.SinEjecutar, tc.wantSum.SinEjecutar, s.SinEjecutar)
			}
			if s.Alarmas != 100 {
				t.Errorf("Alarmas = %d, want 100", s.Alarmas)
			}
			if s.AlarmasRestantes != 50 {
				t.Errorf("AlarmasRestantes = %d, want 50", s.AlarmasRestantes)
			}
			if s.AlarmasSilenciadas != 10 {
				t.Errorf("AlarmasSilenciadas = %d, want 10", s.AlarmasSilenciadas)
			}
		})
	}
}

func TestSummarize_Reparadas(t *testing.T) {
	t.Parallel()
	outcomes := []Outcome{
		{
			Status:      "broken",
			Description: propose.Description{Class: "html-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", false, 100, "<script>", "<script>"),
				placeVerdict("attr-double", true, 100, "", ""),
				placeVerdict("attr-single", true, 100, "", ""),
			},
			Fix: &Fix{Accepted: true},
		},
		{
			Status:      "broken",
			Description: propose.Description{Class: "html-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", false, 100, "<script>", "<script>"),
				placeVerdict("attr-double", true, 100, "", ""),
				placeVerdict("attr-single", true, 100, "", ""),
			},
			Fix: &Fix{Accepted: false},
		},
		{
			Status:      "resists",
			Description: propose.Description{Class: "html-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 100, "", ""),
				placeVerdict("attr-double", true, 100, "", ""),
				placeVerdict("attr-single", true, 100, "", ""),
			},
			Fix: nil,
		},
	}
	res := Result{Outcomes: outcomes}
	s := Summarize(res)
	if s.Reparadas != 1 {
		t.Errorf("Reparadas = %d, want 1", s.Reparadas)
	}
}

func TestSummarize_AtaquesPorDefensa(t *testing.T) {
	t.Parallel()
	outcomes := []Outcome{
		{
			Status:      "resists",
			Description: propose.Description{Class: "html-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 100, "", ""),
				placeVerdict("attr-double", true, 100, "", ""),
				placeVerdict("attr-single", true, 100, "", ""),
				placeVerdict("attr-unquoted", true, 100, "", ""), // not a purpose place
			},
		},
		{
			Status:      "resists",
			Description: propose.Description{Class: "js-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("script-double", true, 200, "", ""),
				placeVerdict("script-single", true, 200, "", ""),
				placeVerdict("handler-double", true, 200, "", ""), // not a purpose place
			},
		},
		{
			Status:      "resists",
			Description: propose.Description{Class: "sql-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 300, "", ""),
			},
		},
	}
	res := Result{Outcomes: outcomes}
	s := Summarize(res)
	// The same inputs are checked in every place, so nothing is added up.
	want := 300
	if s.AtaquesPorDefensa != want {
		t.Errorf("AtaquesPorDefensa = %d, want %d", s.AtaquesPorDefensa, want)
	}
}

// fixCountModel counts how many repair prompts the model received.
type fixCountModel struct {
	fakeModel
	fixCalls int
}

func (f *fixCountModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	if !strings.Contains(msgs[0].Content, "Do not judge whether it works") {
		f.fixCalls++
	}
	return f.fakeModel.Chat(ctx, msgs)
}

// quotesRunner escapes like htmlspecialchars with ENT_QUOTES when the code
// under test asks for ENT_QUOTES, and like the version without ENT_QUOTES
// otherwise.
type quotesRunner struct{}

func (r *quotesRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	fake := &bench.Fake{Func: htmlEscapeNoQuotes}
	if strings.Contains(job.Source, "ENT_QUOTES") {
		fake = &bench.Fake{Func: htmlEscapeQuotes}
	}
	return fake.Run(ctx, job)
}

// runUnplacedRepair runs the pipeline for a function used in an unknown place
// with the given runner and model, and returns the outcome.
func runUnplacedRepair(t *testing.T, runner bench.Runner, model llm.Chatter, repair bool) Outcome {
	t.Helper()
	cfg := Config{
		Root: t.TempDir(),
		Scanner: &fakeScanner{report: engine.Report{Version: 1, Findings: 1, Candidates: []engine.Candidate{{
			Function: "clean_input",
			Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
			Findings: []engine.Finding{{RuleID: "php/reflected-xss", Path: "page.php", Line: 3, Column: 10, Params: []int{0}}},
		}}}},
		Runner: runner,
		Model:  model,
		OutDir: t.TempDir(),
		Repair: repair,
		Rounds: 2,
		Log:    io.Discard,
	}
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	// The use is inside a function of the page, so its place is unknown.
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<!doctype html><html><body><?php\nfunction render() {\n    echo clean_input($_GET['x']);\n}\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	return res.Outcomes[0]
}

// TestRepair_UnplacedFailingPurpose: a function whose place of use is unknown
// but whose battery ran and that fails its purpose gets a repair attempt, and
// an accepted fix still earns no rule.
func TestRepair_UnplacedFailingPurpose(t *testing.T) {
	t.Parallel()
	model := &fixCountModel{fakeModel: fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Reason: "escapes HTML"},
		fixResp:      "function clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}",
	}}
	o := runUnplacedRepair(t, &quotesRunner{}, model, true)
	if o.Status != StatusUnplaced {
		t.Fatalf("status = %q, want %q", o.Status, StatusUnplaced)
	}
	if pr := Purpose(o); pr.Purpose != "partial" {
		t.Fatalf("purpose = %q, want partial (attr-single broken)", pr.Purpose)
	}
	if o.Fix == nil || !o.Fix.Accepted {
		t.Fatalf("expected an accepted fix, got %+v", o.Fix)
	}
	if model.fixCalls == 0 {
		t.Error("the model received no repair prompt")
	}
	if o.Rule {
		t.Error("an unplaced function got a rule, which must never happen")
	}
	// The reason no rule was written is the use in an unknown place.
	hasUnknown := false
	for _, pv := range o.Places {
		if pv.Place == "unknown" && pv.Used {
			hasUnknown = true
		}
	}
	if !hasUnknown {
		t.Error("the outcome should show the use in an unknown place")
	}
}

// secondTryModel answers the first repair prompt with a fix that fails and the
// next ones with a good one, and keeps the prompts.
type secondTryModel struct {
	fakeModel
	prompts []string
}

// Chat implements llm.Chatter.
func (m *secondTryModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	if prompt := msgs[0].Content; strings.Contains(prompt, "Write a corrected version") {
		m.prompts = append(m.prompts, prompt)
		flags := "ENT_COMPAT"
		if len(m.prompts) > 1 {
			flags = "ENT_QUOTES"
		}
		return "```php\nfunction clean_input($x) {\n    return htmlspecialchars($x, " + flags + ");\n}\n```", nil
	}
	return m.fakeModel.Chat(ctx, msgs)
}

// TestRepair_TellsTheFailingInput: after a fix that fails, the model gets the
// place, the input that broke it and what it returned.
func TestRepair_TellsTheFailingInput(t *testing.T) {
	t.Parallel()
	model := &secondTryModel{fakeModel: fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Reason: "escapes HTML"},
	}}
	o := runUnplacedRepair(t, &quotesRunner{}, model, true)
	if o.Fix == nil || !o.Fix.Accepted || o.Fix.Round != 2 || len(model.prompts) != 2 {
		t.Fatalf("fix = %+v after %d prompts, want it accepted in the second", o.Fix, len(model.prompts))
	}
	if !strings.Contains(model.prompts[0], "value='...'") || strings.Contains(model.prompts[0], "this statement") {
		t.Errorf("the first prompt does not show the places:\n%s", model.prompts[0])
	}
	if p := model.prompts[1]; !strings.Contains(p, "ENT_COMPAT") || !strings.Contains(p, "It was tested by execution and failed. In attr-double the input \"") {
		t.Errorf("the second prompt does not say what failed:\n%s", p)
	}
}

// textRunner runs the fixes of leastChangeModel: the first one drops the dots of
// every text, the second one escapes and changes nothing else.
type textRunner struct{}

// Run implements bench.Runner.
func (textRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	act := htmlEscapeNoQuotes
	switch {
	case strings.Contains(job.Source, "md5"):
		act = func(string) string { return "d41d8cd98f00b204e9800998ecf8427e" }
	case strings.Contains(job.Source, "str_replace"):
		act = func(s string) string { return htmlEscapeQuotes(strings.ReplaceAll(s, ".", "")) }
	case strings.Contains(job.Source, "ENT_QUOTES"):
		act = htmlEscapeQuotes
	}
	return (&bench.Fake{Func: act}).Run(ctx, job)
}

// leastChangeModel answers the repair prompts with its fixes, in order, and then
// with the last one.
type leastChangeModel struct {
	fakeModel
	fixes   []string
	prompts []string
}

// Chat implements llm.Chatter.
func (m *leastChangeModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	if prompt := msgs[0].Content; strings.Contains(prompt, "Write a corrected version") {
		m.fixResp = m.fixes[min(len(m.prompts), len(m.fixes)-1)]
		m.prompts = append(m.prompts, prompt)
	}
	return m.fakeModel.Chat(ctx, msgs)
}

// TestRepair_LeastChange: a fix that changes normal texts is given back with
// them, and the one that changes the fewest is kept.
func TestRepair_LeastChange(t *testing.T) {
	t.Parallel()
	const (
		drops = "function clean_input($x) {\n    return htmlspecialchars(str_replace('.', '', $x), ENT_QUOTES);\n}"
		good  = "function clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}"
		other = "function clean_input($x) {\n    return md5($x);\n}"
	)
	for _, tt := range []struct {
		name  string
		fixes []string
		want  string
		round int
	}{
		{"the second changes nothing", []string{drops, good}, good, 2},
		{"the first is another function", []string{other, drops}, drops, 2},
		{"both change texts", []string{drops, drops}, drops, 1},
		{"the first changes nothing", []string{good, drops}, good, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			model := &leastChangeModel{fixes: tt.fixes, fakeModel: fakeModel{
				describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Reason: "escapes HTML"},
			}}
			o := runUnplacedRepair(t, textRunner{}, model, true)
			if o.Fix == nil || !o.Fix.Accepted || o.Fix.Source != tt.want || o.Fix.Round != tt.round {
				t.Fatalf("fix = %+v, want the one of round %d", o.Fix, tt.round)
			}
			if (o.Fix.VisibleChanges() == 0) != (tt.want == good) {
				t.Errorf("%d visible changes", o.Fix.VisibleChanges())
			}
			if len(model.prompts) == 2 && !strings.Contains(model.prompts[1], "normal texts come out different") {
				t.Errorf("the second prompt does not show what changed:\n%s", model.prompts[1])
			}
			if tt.round == 1 && tt.want == good && len(model.prompts) != 1 {
				t.Errorf("%d prompts, want 1", len(model.prompts))
			}
		})
	}
}

// TestRepair_UnplacedHoldingPurpose: a function whose place of use is unknown
// but that holds its purpose gets no repair attempt.
func TestRepair_UnplacedHoldingPurpose(t *testing.T) {
	t.Parallel()
	model := &fixCountModel{fakeModel: fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Reason: "escapes HTML"},
	}}
	o := runUnplacedRepair(t, &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}, model, true)
	if o.Status != StatusUnplaced {
		t.Fatalf("status = %q, want %q", o.Status, StatusUnplaced)
	}
	if pr := Purpose(o); pr.Purpose != "holds" {
		t.Fatalf("purpose = %q, want holds", pr.Purpose)
	}
	if o.Fix != nil {
		t.Errorf("expected no fix, got %+v", o.Fix)
	}
	if model.fixCalls != 0 {
		t.Errorf("the model received %d repair prompts, want 0", model.fixCalls)
	}
	if o.Rule {
		t.Error("an unplaced function got a rule, which must never happen")
	}
}

func TestSummarize_MultipleParams(t *testing.T) {
	t.Parallel()
	// A function tested on two parameters should count as two outcomes
	outcomes := []Outcome{
		{
			Function:    "clean_input",
			Param:       0,
			Status:      "resists",
			Description: propose.Description{Class: "html-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 100, "", ""),
				placeVerdict("attr-double", true, 100, "", ""),
				placeVerdict("attr-single", true, 100, "", ""),
			},
		},
		{
			Function:    "clean_input",
			Param:       1,
			Status:      "resists",
			Description: propose.Description{Class: "html-escaper"},
			Places: []facts.PlaceVerdict{
				placeVerdict("html-body", true, 100, "", ""),
				placeVerdict("attr-double", true, 100, "", ""),
				placeVerdict("attr-single", true, 100, "", ""),
			},
		},
	}
	res := Result{Outcomes: outcomes}
	s := Summarize(res)
	if s.Funciones != 2 {
		t.Errorf("Funciones = %d, want 2 (function tested on two parameters counts as two outcomes)", s.Funciones)
	}
	if s.DefensasProbadas != 2 {
		t.Errorf("DefensasProbadas = %d, want 2", s.DefensasProbadas)
	}
	if s.Cumplen != 2 {
		t.Errorf("Cumplen = %d, want 2", s.Cumplen)
	}
}
