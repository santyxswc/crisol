/*
 * @file pieces_test.go
 * @brief Tests of the errors that mean that the test lacks a piece.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/attack"
	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/propose"
)

// runOne is runOnPage with a page that writes the result in its text.
func runOne(t *testing.T, cfg Config, lib string) Outcome {
	t.Helper()
	return runOnPage(t, cfg, lib, "<!doctype html><html><body>", "")
}

// runOnPage runs the pipeline on a project that writes into a page the result
// of the one function that lib.php starts with, and returns its outcome. The
// configuration needs the runner and the model; the rest is filled in. The
// page has before in front of the output and after behind it.
func runOnPage(t *testing.T, cfg Config, lib, before, after string) Outcome {
	t.Helper()
	cfg.Root, cfg.OutDir, cfg.Log = t.TempDir(), t.TempDir(), io.Discard
	name := "clean_input"
	// The function under test ends at the first line that closes it: "}" for
	// a function, indented for the method that a class starts with.
	lines := strings.Split(lib, "\n")
	declared := engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 2 + slices.Index(lines, "}")}
	if strings.HasPrefix(lib, "class Helper") {
		name = "Helper::sanitize"
		declared.StartLine, declared.EndLine = 3, 2+slices.Index(lines, "    }")
	}
	page := before + "<?php\necho " + name + "($_GET['x']);\n?>" + after
	for file, content := range map[string]string{"lib.php": "<?php\n" + lib + "\n", "page.php": page} {
		if err := os.WriteFile(filepath.Join(cfg.Root, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Scanner = &fakeScanner{report: engine.Report{
		Version:  1,
		Findings: 1,
		Candidates: []engine.Candidate{{
			Function: name,
			Declared: declared,
			Findings: []engine.Finding{{
				RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6,
				Snippet: "echo " + name + "($_GET['x']);", Params: []int{0},
			}},
		}},
	}}
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 {
		t.Fatalf("got %d outcomes, want 1", len(res.Outcomes))
	}
	return res.Outcomes[0]
}

// escaperModel describes the function of runOne as an HTML escaper.
func escaperModel(name string) *fakeModel {
	return &fakeModel{describeResp: propose.Description{Class: "html-escaper", Call: name + "($x)"}}
}

// TestClassifyError tells the errors of a missing piece from the errors of
// the function.
func TestClassifyError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		text        string
		kind        missingKind
		class, name string
	}{
		{"Call to undefined function helper()", missingFunction, "", "helper"},
		{"script died at input 3: Uncaught Error: Call to undefined function helper() in -:4", missingFunction, "", "helper"},
		{"Call to undefined method Helper::escape()", missingMethod, "Helper", "escape"},
		{`Class "Html" not found`, missingClass, "", ""},
		{`missing: Trait "Html" not found`, missingClass, "", ""},
		{"Undefined class constant 'FLAGS'", missingClassConstant, "", ""},
		{"Undefined constant Helper::FLAGS", missingClassConstant, "", ""},
		{"Access to undeclared static property Helper::$map", missingStaticProperty, "", ""},
		{"missing: Undefined variable $map", missingValue, "", ""},
		{`missing: Undefined constant "FLAGS"`, missingValue, "", ""},
		{"", missingNothing, "", ""},
		{"not run", missingNothing, "", ""},
		{"non-string result", missingNothing, "", ""},
		{"result too long", missingNothing, "", ""},
		{"Division by zero", missingNothing, "", ""},
		{"the value is missing: give one", missingNothing, "", ""},
	}
	for _, c := range cases {
		got := classifyError(c.text)
		if got.kind != c.kind || got.class != c.class || got.name != c.name {
			t.Errorf("classifyError(%q) = %+v, want kind %d, class %q, name %q", c.text, got, c.kind, c.class, c.name)
		}
	}
}

// lateRunner fails one input of the full battery, and none of the probe,
// until the code has the piece that it needs.
type lateRunner struct {
	needs   string // text that the code must contain, "" when nothing helps
	missing string // error of the input that asks for the piece
	fatal   bool   // whether the error ends the run
}

// Run escapes every input, but the hundredth one while the piece is missing.
func (r *lateRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i, in := range job.Inputs {
		result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
	}
	there := r.needs != "" && strings.Contains(job.Prelude+job.Source, r.needs)
	if len(job.Inputs) > 100 && !there {
		result.Outputs[100] = bench.Output{Err: r.missing}
		if r.fatal {
			result.Fatal = "script died at input 100: " + r.missing
		}
	}
	return result, nil
}

// TestRunAddsWhatOnlySomeInputsAskFor: a helper that one input of the
// battery calls is added and the battery run again.
func TestRunAddsWhatOnlySomeInputsAskFor(t *testing.T) {
	t.Parallel()
	for _, fatal := range []bool{false, true} {
		runner := &recordingRunner{runner: &lateRunner{needs: "function helper(", missing: "Call to undefined function helper()", fatal: fatal}}
		o := runOne(t, Config{Runner: runner, Model: escaperModel("clean_input")},
			"function clean_input($x) {\n    return $x === 'a' ? helper($x) : htmlspecialchars($x);\n}\nfunction helper($v) {\n    return $v;\n}")
		if o.Status != "resists" || !slices.Equal(o.Added, []string{"helper"}) {
			t.Errorf("fatal %v: status %q, added %v, reason %q; want resists with helper", fatal, o.Status, o.Added, o.Reason)
		}
		full := 0
		for _, job := range runner.jobs {
			if len(job.Inputs) == len(attack.Battery()) {
				full++
			}
		}
		if full != 2 {
			t.Errorf("fatal %v: the full battery ran %d times, want 2", fatal, full)
		}
	}
}

// TestRunNeverToleratesAMissingPiece: one input in the whole battery that
// lacks a piece the project cannot give is enough to conclude nothing.
func TestRunNeverToleratesAMissingPiece(t *testing.T) {
	t.Parallel()
	cases := []struct{ message, code string }{
		{"Call to undefined function nowhere()", "undefined-function"},
		{`Class "Html" not found`, "needs-class"},
		{"Undefined constant Html::FLAGS", "needs-class"},
		{"missing: Undefined array key \"k\"", "needs-state"},
	}
	for _, c := range cases {
		o := runOne(t, Config{Runner: &lateRunner{missing: c.message}, Model: escaperModel("clean_input")},
			"function clean_input($x) {\n    return htmlspecialchars($x);\n}")
		if o.Status != "not-run" || o.ReasonCode != c.code || o.Reason != strings.TrimPrefix(c.message, "missing: ") || o.Rule {
			t.Errorf("%s: status %q, code %q, reason %q, rule %v", c.message, o.Status, o.ReasonCode, o.Reason, o.Rule)
		}
	}
}

// TestRunToleratesAFewOwnErrors: an exception that the function throws on one
// input is its own, and the rest is judged.
func TestRunToleratesAFewOwnErrors(t *testing.T) {
	t.Parallel()
	o := runOne(t, Config{Runner: &lateRunner{missing: "value not accepted"}, Model: escaperModel("clean_input")},
		"function clean_input($x) {\n    return htmlspecialchars($x);\n}")
	if o.Status != "resists" {
		t.Errorf("status %q, reason %q; want resists", o.Status, o.Reason)
	}
}

// TestRunAddsAtMostTheLimit: a chain of helpers longer than the limit ends
// the candidate.
func TestRunAddsAtMostTheLimit(t *testing.T) {
	t.Parallel()
	var lib strings.Builder
	lib.WriteString("function clean_input($x) {\n    return h0($x);\n}")
	for i := range maxAdded + 1 {
		fmt.Fprintf(&lib, "\nfunction h%d($v) {\n    return h%d($v);\n}", i, i+1)
	}
	o := runOne(t, Config{Runner: &chainRunner{}, Model: escaperModel("clean_input")}, lib.String())
	if o.Status != "not-run" || o.ReasonCode != "undefined-function" || len(o.Added) != maxAdded {
		t.Errorf("status %q, code %q, %d added, reason %q", o.Status, o.ReasonCode, len(o.Added), o.Reason)
	}
}

// chainRunner asks for the helper that follows the ones it was given.
type chainRunner struct{}

// Run fails every input with the next missing helper.
func (chainRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	next := strings.Count(job.Prelude, "function h")
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i := range result.Outputs {
		result.Outputs[i] = bench.Output{Err: fmt.Sprintf("Call to undefined function h%d()", next)}
	}
	return result, nil
}

// TestApplyFixKeepsAddedMethods: the fix of a method runs next to the
// methods that the original needed.
func TestApplyFixKeepsAddedMethods(t *testing.T) {
	t.Parallel()
	s := subject{wrapped: true, class: "Helper", methods: []string{"function escape($v) { return $v; }"}}
	got := s.applyFix("public static function sanitize($x) { return self::escape($x); }")
	for _, want := range []string{"class Helper {", "public static function sanitize(", "public static function escape("} {
		if !strings.Contains(got, want) {
			t.Errorf("the code lacks %q:\n%s", want, got)
		}
	}
}

// fixRunner breaks the original, and fails one input of the fixed code with
// a missing piece.
type fixRunner struct{}

// Run tells the fix from the original by what it calls.
func (fixRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	fixed := strings.Contains(job.Source, "nowhere(")
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i, in := range job.Inputs {
		result.Outputs[i] = bench.Output{Value: in}
		if fixed {
			result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
		}
	}
	if fixed && len(job.Inputs) > 100 {
		result.Outputs[100] = bench.Output{Err: "Call to undefined function nowhere()"}
	}
	return result, nil
}

// TestRepairRejectsAFixThatLacksAPiece: a fix that was not run whole is not
// accepted.
func TestRepairRejectsAFixThatLacksAPiece(t *testing.T) {
	t.Parallel()
	model := escaperModel("clean_input")
	model.fixResp = "function clean_input($x) {\n    return $x === 'a' ? nowhere($x) : htmlspecialchars($x);\n}"
	o := runOne(t, Config{Runner: fixRunner{}, Model: model, Repair: true},
		"function clean_input($x) {\n    return $x;\n}")
	if o.Status != "broken" || o.Fix == nil {
		t.Fatalf("status %q, fix %+v; want broken with a fix tried", o.Status, o.Fix)
	}
	if o.Fix.Accepted || !strings.Contains(o.Fix.Failure, "nowhere") {
		t.Errorf("accepted %v, failure %q; want the fix rejected for the missing function", o.Fix.Accepted, o.Fix.Failure)
	}
}

// methodRunner runs a method as PHP would: the class has to hold the method
// and its helper once each. The code escapes single quotes only when it asks
// for them.
type methodRunner struct{ t *testing.T }

// Run answers every input of the job.
func (r methodRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	if strings.Count(job.Source, "function sanitize(") != 1 || strings.Count(job.Source, "class Helper {") != 1 {
		r.t.Errorf("the code does not hold the method once in its class:\n%s", job.Source)
	}
	for i, in := range job.Inputs {
		switch {
		case !strings.Contains(job.Source, "function tidy("):
			result.Outputs[i] = bench.Output{Err: "Call to undefined method Helper::tidy()"}
		case strings.Contains(job.Source, "ENT_QUOTES"):
			result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
		default:
			result.Outputs[i] = bench.Output{Value: in}
		}
	}
	return result, nil
}

// promptModel is a fakeModel that keeps what it was asked.
type promptModel struct {
	*fakeModel
	prompts []string
}

// Chat keeps the prompt and answers as the fakeModel.
func (m *promptModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	m.prompts = append(m.prompts, msgs[0].Content)
	return m.fakeModel.Chat(ctx, msgs)
}

// TestRepairStaticMethod: the model gets and returns the text of the method
// alone, and the fix is run in the class with the helper that was added.
func TestRepairStaticMethod(t *testing.T) {
	t.Parallel()
	const fix = "public static function sanitize($x) {\n    return self::tidy(htmlspecialchars($x, ENT_QUOTES));\n}"
	model := &promptModel{fakeModel: escaperModel("Helper::sanitize")}
	model.fixResp = fix
	o := runOne(t, Config{Runner: methodRunner{t}, Model: model, Repair: true},
		"class Helper {\n    public static function sanitize($x) {\n        return self::tidy($x);\n    }\n"+
			"    public static function tidy($v) {\n        return trim($v);\n    }\n}")
	if o.Status != "broken" || o.Fix == nil {
		t.Fatalf("status %q (%s), fix %+v; want broken with a fix tried", o.Status, o.Reason, o.Fix)
	}
	if !o.Fix.Accepted || o.Fix.Round != 1 {
		t.Fatalf("accepted %v in round %d, failure %q; want it accepted in the first", o.Fix.Accepted, o.Fix.Round, o.Fix.Failure)
	}
	if o.Fix.Source != fix {
		t.Errorf("the fix is\n%s\nwant the method alone:\n%s", o.Fix.Source, fix)
	}
	if last := model.prompts[len(model.prompts)-1]; !strings.Contains(last, "function sanitize(") || strings.Contains(last, "class Helper") {
		t.Errorf("the model was not given the method alone:\n%s", last)
	}
}

// TestApplyFixVisibility: whatever the model writes before the word function,
// the test can call the method, and it is static only when the original is.
func TestApplyFixVisibility(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ original, fix, want string }{
		{"protected function esc($v) { }", "protected function esc($v) { f(); }", "public function esc($v) { f(); }"},
		{"private static function esc($v) { }", "/** esc($v) */\nprivate static function esc($v) { }", "/** esc($v) */\npublic static function esc($v) { }"},
		{"function esc($v) { }", "function esc($v) { }", "public function esc($v) { }"},
		{"static function esc($v) { }", "function esc($v) { }", "public static function esc($v) { }"},
	} {
		s := subject{name: "Helper::esc", class: "Helper", wrapped: true, originalSrc: tt.original}
		if got := s.applyFix(tt.fix); !strings.Contains(got, "\n"+tt.want+"\n") || strings.Contains(got, "static "+tt.want) {
			t.Errorf("the fix %q runs as\n%s\nwant %q", tt.fix, got, tt.want)
		}
	}
}

// TestDeclaredName: the name in a declaration has no class and no namespace.
func TestDeclaredName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"esc": "esc", `App\esc`: "esc", "Helper::esc": "esc", `App\Helper::esc`: "esc"} {
		if got := (subject{name: name}).declaredName(); got != want {
			t.Errorf("declaredName of %s = %q, want %q", name, got, want)
		}
	}
}

// TestRunUnknownUseIsNeverConcluded: the function resists in the nine places,
// and its only use is at the start of an address, which none of them covers.
func TestRunUnknownUseIsNeverConcluded(t *testing.T) {
	t.Parallel()
	letters := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
				return r
			}
			return -1
		}, s)
	}
	cfg := Config{Runner: &fakeRunner{fake: &bench.Fake{Func: letters}}, Model: escaperModel("clean_input")}
	o := runOnPage(t, cfg, "function clean_input($x) {\n    return preg_replace('/[^a-z]/i', '', $x);\n}",
		`<!doctype html><html><body><a href="`, `">x</a>`)
	known := 0
	for _, v := range o.Places {
		if v.Place == "unknown" {
			if v.Resists || !v.Used || v.Reason == "" {
				t.Errorf("verdict on the unknown place: %+v; want used, not resisting, with a reason", v)
			}
			continue
		}
		known++
		if !v.Resists {
			t.Errorf("the function does not resist in %s", v.Place)
		}
	}
	if known != 9 || len(o.Places) != 10 {
		t.Errorf("%d known places of %d, want 9 of 10", known, len(o.Places))
	}
	if o.Status != StatusUnplaced || o.ReasonCode != "unknown-place" || o.Rule {
		t.Errorf("status %q, code %q, rule %v; want %q, unknown-place and no rule", o.Status, o.ReasonCode, o.Rule, StatusUnplaced)
	}
}

// TestStatusOf: a broken place of use decides before an unknown one.
func TestStatusOf(t *testing.T) {
	t.Parallel()
	holds := facts.PlaceVerdict{Place: "html-body", Resists: true, Used: true}
	broken := facts.PlaceVerdict{Place: "attr-single", Used: true}
	unused := facts.PlaceVerdict{Place: "attr-unquoted"}
	unknown := facts.PlaceVerdict{Place: "unknown", Used: true}
	for _, tt := range []struct {
		verdicts []facts.PlaceVerdict
		want     string
	}{
		{[]facts.PlaceVerdict{holds, unused}, "resists"},
		{[]facts.PlaceVerdict{holds, unknown}, StatusUnplaced},
		{[]facts.PlaceVerdict{holds, broken, unknown}, "broken"},
		{[]facts.PlaceVerdict{unknown, broken}, "broken"},
	} {
		if got := statusOf(tt.verdicts); got != tt.want {
			t.Errorf("statusOf(%+v) = %q, want %q", tt.verdicts, got, tt.want)
		}
	}
}
