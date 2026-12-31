/*
 * @file pipeline_test.go
 * @brief Tests for the pipeline package.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/propose"
)

// fakeScanner implements Scanner for testing.
type fakeScanner struct {
	report engine.Report
	err    error
}

func (f *fakeScanner) Scan(ctx context.Context, dir string, ruleDirs []string) (engine.Report, error) {
	return f.report, f.err
}

// sourceRunner is a bench that fails the way PHP does while the code under
// test lacks a piece, and escapes like htmlspecialchars once it is there.
type sourceRunner struct {
	needs   string // text that the code must contain
	missing string // error of every input while it does not
}

// Run answers every input of the job.
func (r *sourceRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i, in := range job.Inputs {
		if strings.Contains(job.Source, r.needs) {
			result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
		} else {
			result.Outputs[i] = bench.Output{Err: r.missing}
		}
	}
	return result, nil
}

// fakeModel implements llm.Chatter for testing.
type fakeModel struct {
	describeResp  propose.Description
	fixResp       string
	fixErr        error
	describeCalls int
}

func (f *fakeModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	prompt := msgs[0].Content
	if strings.Contains(prompt, "Do not judge whether it works") {
		f.describeCalls++
		d := describeJSON{
			Class:   f.describeResp.Class,
			Call:    f.describeResp.Call,
			Prelude: f.describeResp.Prelude,
			Reason:  f.describeResp.Reason,
		}
		data, _ := json.Marshal(d)
		return string(data), nil
	}
	if f.fixErr != nil {
		return "", f.fixErr
	}
	return fmt.Sprintf("```php\n%s\n```", f.fixResp), nil
}

// fakeRunner implements bench.Runner for testing using bench.Fake.
type fakeRunner struct {
	fake *bench.Fake
}

func (f *fakeRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	return f.fake.Run(ctx, job)
}

// describeJSON is the wire format for describe responses.
type describeJSON struct {
	Class   string `json:"class"`
	Call    string `json:"call"`
	Prelude string `json:"prelude"`
	Reason  string `json:"reason"`
}

// Helper to mimic htmlspecialchars with ENT_QUOTES.
func htmlEscapeQuotes(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"\"", "&quot;",
		"'", "&#039;",
	)
	return replacer.Replace(s)
}

// Helper to mimic htmlspecialchars without ENT_QUOTES (broken in attr-single).
func htmlEscapeNoQuotes(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
	)
	return replacer.Replace(s)
}

// constantRunner returns the same output for all inputs.
type constantRunner struct {
	value string
}

func (c *constantRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	var result bench.Result
	result.Outputs = make([]bench.Output, len(job.Inputs))
	for i := range job.Inputs {
		result.Outputs[i] = bench.Output{Value: c.value}
	}
	return result, nil
}

// probeFailRunner fails with "Call to undefined function" until the named function
// is added to the prelude, then succeeds.
type probeFailRunner struct {
	missingFunc string
	addedFunc   string
	probeDone   bool
}

func (p *probeFailRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	// Check if the missing function is now DECLARED in the prelude or source
	// Look for "function helper_escape(" pattern to distinguish declarations from calls
	code := job.Prelude + "\n" + job.Source
	declPattern := "function " + p.missingFunc + "("
	if strings.Contains(code, declPattern) {
		// Succeed with proper escaping
		fake := &bench.Fake{Func: htmlEscapeQuotes}
		return fake.Run(ctx, job)
	}
	// Fail with undefined function error
	var result bench.Result
	result.Outputs = make([]bench.Output, len(job.Inputs))
	for i := range job.Inputs {
		result.Outputs[i] = bench.Output{Err: fmt.Sprintf("Call to undefined function %s()", p.missingFunc)}
	}
	return result, nil
}

func TestRun_Resists(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}

	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 2,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "resists" {
		t.Errorf("expected status 'resists', got %q, reason: %s, places: %+v", o.Status, o.Reason, o.Places)
	}
	if o.Function != "clean_input" {
		t.Errorf("expected function 'clean_input', got %q", o.Function)
	}
	if o.Param != 0 {
		t.Errorf("expected param 0, got %d", o.Param)
	}
	if o.ReasonCode != "resists" {
		t.Errorf("expected reason code 'resists', got %q", o.ReasonCode)
	}
	if len(o.Places) == 0 {
		t.Error("expected at least one place verdict")
	}
	// Only used places must resist for status "resists"
	for _, p := range o.Places {
		if p.Used && !p.Resists {
			t.Errorf("used place %s should resist", p.Place)
		}
	}
	if o.Fix != nil {
		t.Error("expected no fix when Repair=false")
	}
}

func TestRun_BrokenInAttrSingle_Repaired(t *testing.T) {
	// Use a runner that fails first (probe), then succeeds with fix
	runCount := 0
	runner := &fakeRunner{fake: &bench.Fake{Func: func(input string) string {
		runCount++
		if runCount <= 3 {
			// Probe runs (3 inputs) - broken
			return htmlEscapeNoQuotes(input)
		}
		if runCount <= 3+16587 {
			// Full battery - broken
			return htmlEscapeNoQuotes(input)
		}
		// Fix attempt - fixed
		return htmlEscapeQuotes(input)
	}}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
		fixResp: `function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}`,
	}

	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 2,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 1, Column: 19, Snippet: "<?= clean_input($_GET['x']) ?>", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  true,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := `<input value='<?= clean_input($_GET['x']) ?>'>`
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	// The function is still broken: the fix is a proposal, not a change.
	if o.Status != "broken" {
		t.Errorf("the status is %q after a proposal that passes, want broken: %s", o.Status, o.Reason)
	}
	if o.Fix == nil {
		t.Fatal("expected fix when Repair=true")
	}
	if !o.Fix.Accepted {
		t.Errorf("expected fix to be accepted, failure: %s", o.Fix.Failure)
	}
}

func TestRun_Method(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "Helper::clean($x)", Prelude: "", Reason: ""},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "Helper::clean",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo Helper::clean($_GET['x']);", Params: []int{-1}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nclass Helper {\n    static function clean($x) { return htmlspecialchars($x, ENT_QUOTES); }\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho Helper::clean($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "not-run" {
		t.Errorf("expected status 'not-run', got %q", o.Status)
	}
	if o.ReasonCode != "object" {
		t.Errorf("expected reason code 'object', got %q", o.ReasonCode)
	}
	if o.Param != -1 {
		t.Errorf("expected param -1, got %d", o.Param)
	}
}

func TestRun_ModelNone(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{Class: "none", Call: "clean_input($x)", Prelude: "", Reason: "not a sanitizer"},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 2},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return $x;\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "not-a-defence" {
		t.Errorf("expected status 'not-a-defence', got %q, reason: %s", o.Status, o.Reason)
	}
	if o.Reason != "not a sanitizer" {
		t.Errorf("expected reason 'not a sanitizer', got %q", o.Reason)
	}
}

func TestRun_UnknownPlace(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Prelude: "", Reason: ""},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 2},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 5, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) { return htmlspecialchars($x, ENT_QUOTES); }\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	heredocContent := `<?php
$template = <<<HTML
<div>Hello</div>
HTML;
echo clean_input($_GET['x']);
`
	if err := os.WriteFile(pagePath, []byte(heredocContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	hasUnknown := false
	for _, p := range o.Places {
		if p.Place == "unknown" {
			hasUnknown = true
			if p.Resists {
				t.Error("unknown place should not resist")
			}
			if p.Reason == "" {
				t.Error("the unknown place has no reason")
			}
		}
	}
	if !hasUnknown {
		t.Errorf("expected an 'unknown' place verdict, got places: %+v", o.Places)
	}
	// The function resists where its use is known and not in every place,
	// so the use in the undetermined place leaves it without a verdict.
	if o.Status != StatusUnplaced {
		t.Errorf("status: got %q, want %q; reason: %s", o.Status, StatusUnplaced, o.Reason)
	}
	if o.ReasonCode != "unknown-place" {
		t.Errorf("reason code: got %q, want unknown-place", o.ReasonCode)
	}
	if o.Rule {
		t.Error("a function without a verdict got a rule")
	}
}

// Test A: Multiple parameters - each param tested separately
func TestRun_MultipleParams(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x, $y)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 2,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x'], $_GET['y']);", Params: []int{0, 1}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x, $y) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x'], $_GET['y']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	// Should have 2 outcomes (one per param)
	if len(res.Outcomes) != 2 {
		t.Fatalf("expected 2 outcomes (one per param), got %d", len(res.Outcomes))
	}
	// Both should have param 0 and 1
	params := make(map[int]bool)
	for _, o := range res.Outcomes {
		params[o.Param] = true
	}
	if !params[0] || !params[1] {
		t.Errorf("expected outcomes for param 0 and 1, got params: %v", params)
	}
}

// Test B: Constant output detection
func TestRun_ConstantOutput(t *testing.T) {
	runner := &constantRunner{value: "safe"}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "",
			Reason:  "returns constant",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 2},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) { return 'safe'; }\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "not-run" {
		t.Errorf("expected status 'not-run', got %q", o.Status)
	}
	if o.ReasonCode != "constant-output" {
		t.Errorf("expected reason code 'constant-output', got %q", o.ReasonCode)
	}
	if !strings.Contains(o.Reason, "same for every input") {
		t.Errorf("expected reason about constant output, got %q", o.Reason)
	}
}

// Test C: Dependency resolution with undefined function
func TestRun_UndefinedFunctionResolved(t *testing.T) {
	// First, test the probeFailRunner directly
	t.Run("probeFailRunner_direct", func(t *testing.T) {
		runner := &probeFailRunner{
			missingFunc: "helper_escape",
			addedFunc:   "helper_escape",
		}
		source := `function clean_input($x) { return helper_escape($x); }`
		job := bench.Job{Prelude: "", Source: source, Call: "clean_input($x)", Inputs: []string{"test"}}
		result, err := runner.Run(context.Background(), job)
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if len(result.Outputs) == 0 || result.Outputs[0].Err == "" {
			t.Error("expected error for missing function, got success")
		}
		t.Logf("Direct run result: %+v", result)
	})

	// Now test the full pipeline
	runner := &probeFailRunner{
		missingFunc: "helper_escape",
		addedFunc:   "helper_escape",
	}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	// Main function calls helper_escape
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
function clean_input($x) {
    return helper_escape($x);
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	// Helper function in another file
	helperPath := filepath.Join(cfg.Root, "helper.php")
	helperContent := `<?php
function helper_escape($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	if err := os.WriteFile(helperPath, []byte(helperContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	t.Logf("Outcome: %+v", o)
	t.Logf("Added: %v", o.Added)
	if o.Status != "resists" {
		t.Errorf("expected status 'resists', got %q, reason: %s", o.Status, o.Reason)
	}
	// Should have added helper_escape
	if len(o.Added) == 0 || o.Added[0] != "helper_escape" {
		t.Errorf("expected added function 'helper_escape', got %v", o.Added)
	}
}

// Test C: Undefined function not found -> not-run
func TestRun_UndefinedFunctionNotFound(t *testing.T) {
	runner := &probeFailRunner{
		missingFunc: "nonexistent_func",
		addedFunc:   "nonexistent_func",
	}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
function clean_input($x) {
    return nonexistent_func($x);
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "not-run" {
		t.Errorf("expected status 'not-run', got %q", o.Status)
	}
	if o.ReasonCode != "undefined-function" {
		t.Errorf("expected reason code 'undefined-function', got %q", o.ReasonCode)
	}
	if !strings.Contains(o.Reason, "nonexistent_func") {
		t.Errorf("reason should mention the missing function, got %q", o.Reason)
	}
}

// Test D: Model provides prelude to make function runnable
func TestRun_ModelProvidesPrelude(t *testing.T) {
	runCount := 0
	runner := &fakeRunner{fake: &bench.Fake{Func: func(input string) string {
		runCount++
		if runCount <= 3 {
			// Probe runs fail with undefined constant
			panic("undefined constant 'ESCAPE_FLAGS'")
		}
		// Full battery with prelude succeeds
		return htmlEscapeQuotes(input)
	}}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "define('ESCAPE_FLAGS', ENT_QUOTES);",
			Reason:  "needs constant",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
function clean_input($x) {
    return htmlspecialchars($x, ESCAPE_FLAGS);
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "resists" {
		t.Errorf("expected status 'resists', got %q, reason: %s", o.Status, o.Reason)
	}
}

// Test D: a prelude with forbidden words is dropped and the function is still run
func TestRun_ModelPreludeRejected(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "clean_input($x)",
			Prelude: "function helper() { return 1; }", // Forbidden: function declaration
			Reason:  "bad prelude",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo clean_input($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return $x;\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	// A prelude that declares a function is dropped, and the function under
	// test is run without it.
	if o.Status != "resists" {
		t.Errorf("status: got %q, want resists; reason: %s", o.Status, o.Reason)
	}
	if o.Description.Prelude != "" || !strings.Contains(o.Description.Dropped, "forbidden") {
		t.Errorf("prelude %q, dropped %q; want no prelude and the reason it was dropped", o.Description.Prelude, o.Description.Dropped)
	}
}

// TestRun_StaticMethodResists tests a static method that resists and gets a rule.
func TestRun_StaticMethodResists(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "URL::sanitize($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}

	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 2,
			Candidates: []engine.Candidate{
				{
					Function: "Glpi\\Toolbox\\URL::sanitize",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 5},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo URL::sanitize($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
namespace Glpi\Toolbox;
class URL {
    public static function sanitize($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho URL::sanitize($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "resists" {
		t.Errorf("expected status 'resists', got %q, reason: %s", o.Status, o.Reason)
	}
	// Function should keep the full name from analyzer
	if o.Function != "Glpi\\Toolbox\\URL::sanitize" {
		t.Errorf("expected full function name, got %q", o.Function)
	}
	if o.Param != 0 {
		t.Errorf("expected param 0, got %d", o.Param)
	}
	if len(o.Places) == 0 {
		t.Error("expected at least one place verdict")
	}
	// Only used places must resist for status "resists"
	for _, p := range o.Places {
		if p.Used && !p.Resists {
			t.Errorf("used place %s should resist", p.Place)
		}
	}
	// Call should use short name
	if o.Description.Call != "URL::sanitize($x)" {
		t.Errorf("expected call 'URL::sanitize($x)', got %q", o.Description.Call)
	}
}

// TestRun_NonStaticMethod tests a non-static method (should be not-run).
func TestRun_NonStaticMethod(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "Helper::clean($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "Helper::clean",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 5},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo Helper::clean($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
class Helper {
    public function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\n$h = new Helper(); echo $h->clean($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "not-run" {
		t.Errorf("expected status 'not-run', got %q", o.Status)
	}
	if o.ReasonCode != "method" {
		t.Errorf("expected reason code 'method', got %q", o.ReasonCode)
	}
	if !strings.Contains(o.Reason, "not static") {
		t.Errorf("expected reason about not static, got %q", o.Reason)
	}
}

// TestRun_StaticMethodCallsSelf tests a static method that calls self::other() which is then added.
func TestRun_StaticMethodCallsSelf(t *testing.T) {
	runner := &sourceRunner{needs: "function escape", missing: "Call to undefined method Helper::escape()"}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "Helper::sanitize($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}

	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "Helper::sanitize",
					Declared: engine.Declared{Path: "lib.php", StartLine: 3, EndLine: 5},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo Helper::sanitize($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
class Helper {
    public static function sanitize($x) {
        return self::escape($x);
    }
    public static function escape($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho Helper::sanitize($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	t.Logf("Outcome: %+v", o)
	t.Logf("Added: %v", o.Added)
	if o.Status != "resists" {
		t.Errorf("expected status 'resists', got %q, reason: %s", o.Status, o.Reason)
	}
	// Should have added Helper::escape
	found := false
	for _, a := range o.Added {
		if a == "Helper::escape" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected added method 'Helper::escape', got %v", o.Added)
	}
}

// TestRun_StaticMethodNeedsClassConstant tests a static method that needs a class constant.
func TestRun_StaticMethodNeedsClassConstant(t *testing.T) {
	runner := &fakeRunner{fake: &bench.Fake{Func: func(input string) string {
		panic("Undefined class constant 'Helper::FLAGS'")
	}}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:   "html-escaper",
			Call:    "Helper::sanitize($x)",
			Prelude: "",
			Reason:  "escapes HTML",
		},
	}

	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "Helper::sanitize",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 5},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6, Snippet: "echo Helper::sanitize($_GET['x']);", Params: []int{0}},
					},
				},
			},
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     0,
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
class Helper {
    public static function sanitize($x) {
        return htmlspecialchars($x, self::FLAGS);
    }
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<?php\necho Helper::sanitize($_GET['x']);\n"
	if err := os.WriteFile(pagePath, []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome, got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "not-run" {
		t.Errorf("expected status 'not-run', got %q", o.Status)
	}
	if o.ReasonCode != "needs-class" {
		t.Errorf("expected reason code 'needs-class', got %q", o.ReasonCode)
	}
	if !strings.Contains(o.Reason, "Undefined class constant") {
		t.Errorf("expected reason about undefined class constant, got %q", o.Reason)
	}
}

// --- Part C tests: Silenced alarm withdrawal ---

// countingScanner returns different reports based on the number of scans with rules.
type countingScanner struct {
	baseReport  engine.Report
	firstRules  engine.Report
	secondRules engine.Report
	scanCount   int
}

func (c *countingScanner) Scan(ctx context.Context, dir string, ruleDirs []string) (engine.Report, error) {
	if len(ruleDirs) == 0 {
		return c.baseReport, nil
	}
	c.scanCount++
	if c.scanCount == 1 {
		return c.firstRules, nil
	}
	if c.secondRules.Findings > 0 || len(c.secondRules.Candidates) > 0 {
		return c.secondRules, nil
	}
	return c.firstRules, nil
}
