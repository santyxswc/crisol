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
	"slices"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/place"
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
	prelude       string // PHP code that the answer carries unasked
	fixResp       string
	fixErr        error
	describeCalls int
	confirmResp   string // JSON response for ConfirmPurpose, e.g. {"why":"safe","reason":"..."}
}

func (f *fakeModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	prompt := msgs[0].Content
	if strings.Contains(prompt, "Do not judge whether it works") {
		f.describeCalls++
		d := describeJSON{
			Class:   f.describeResp.Class,
			Call:    f.describeResp.Call,
			Prelude: f.prelude,
			Reason:  f.describeResp.Reason,
		}
		data, _ := json.Marshal(d)
		return string(data), nil
	}
	if strings.Contains(prompt, "Say why its author wrote it.") {
		// ConfirmPurpose prompt
		if f.confirmResp != "" {
			return f.confirmResp, nil
		}
		// Default to "safe" for existing tests
		return `{"why": "safe", "reason": "escapes HTML"}`, nil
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
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	t.Parallel()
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
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 19, Snippet: "<?= clean_input($_GET['x']) ?>", Params: []int{0}},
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
	pageContent := "<!doctype html><html><body>\n" + `<input value='<?= clean_input($_GET['x']) ?>'>`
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
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "Helper::clean($x)", Reason: ""},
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
	pageContent := "<!doctype html><html><body><?php\necho Helper::clean($_GET['x']);\n"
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
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{Class: "none", Call: "clean_input($x)", Reason: "not a sanitizer"},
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
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Reason: ""},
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
	heredocContent := `<!doctype html><html><body><?php
$template = <<<HTML
<div title="Hello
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
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x, $y)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x'], $_GET['y']);\n"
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
	t.Parallel()
	runner := &constantRunner{value: "safe"}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "returns constant",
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
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	t.Parallel()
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
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	t.Parallel()
	runner := &probeFailRunner{
		missingFunc: "nonexistent_func",
		addedFunc:   "nonexistent_func",
	}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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

// recordingRunner keeps the jobs that another runner is given.
type recordingRunner struct {
	runner bench.Runner
	jobs   []bench.Job
}

// Run records the job and passes it on.
func (r *recordingRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	r.jobs = append(r.jobs, job)
	return r.runner.Run(ctx, job)
}

// Test D: a function that needs a constant of the program is not run with a
// value that the model made up, and ends with the message of PHP.
func TestRun_NeedsConstantOfTheProgram(t *testing.T) {
	t.Parallel()
	const message = `Undefined constant "ESCAPE_FLAGS"`
	runner := &recordingRunner{runner: &sourceRunner{needs: "define(", missing: bench.MissingPrefix + message}}
	o := runOne(t, Config{Runner: runner, Model: &fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)", Reason: "needs a constant"},
		prelude:      "define('ESCAPE_FLAGS', ENT_QUOTES);",
	}}, "function clean_input($x) {\n    return htmlspecialchars($x, ESCAPE_FLAGS);\n}")

	if o.Status != "not-run" || o.ReasonCode != "needs-state" || o.Reason != message {
		t.Errorf("status %q, code %q, reason %q; want not-run, needs-state and the message of PHP", o.Status, o.ReasonCode, o.Reason)
	}
	for _, job := range runner.jobs {
		if job.Prelude != "" {
			t.Errorf("a job was given the prelude %q", job.Prelude)
		}
	}
	if o.Rule {
		t.Error("a function that was not run got a rule")
	}
}

// Test D: PHP code that the model gives unasked is ignored, and the function
// is run without it.
func TestRun_ModelPreludeIgnored(t *testing.T) {
	t.Parallel()
	runner := &recordingRunner{runner: &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}}
	o := runOne(t, Config{Runner: runner, Model: &fakeModel{
		describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)"},
		prelude:      "function helper() { return 1; }",
	}}, "function clean_input($x) {\n    return $x;\n}")

	if o.Status != "resists" {
		t.Errorf("status: got %q, want resists; reason: %s", o.Status, o.Reason)
	}
	for _, job := range runner.jobs {
		if job.Prelude != "" {
			t.Errorf("a job was given the prelude %q", job.Prelude)
		}
	}
}

// TestRun_StaticMethodResists tests a static method that resists and gets a rule.
func TestRun_StaticMethodResists(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "URL::sanitize($x)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho URL::sanitize($_GET['x']);\n"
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

// TestRun_NonStaticMethod tests a non-static method: it now runs on a new
// object of its class, without getting a rule.
func TestRun_NonStaticMethod(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "Helper::clean($x)",
			Reason: "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "Helper::clean",
					Declared: engine.Declared{Path: "lib.php", StartLine: 3, EndLine: 5},
					Findings: []engine.Finding{
						{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 20, Snippet: "$h = new Helper(); echo $h->clean($_GET['x']);", Params: []int{0}},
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
	pageContent := "<!doctype html><html><body><?php\n$h = new Helper(); echo $h->clean($_GET['x']);\n"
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
	// Nothing says which class $h is, so the place of this use is unknown.
	if o.Status != StatusUnplaced || Purpose(o).Purpose != "holds" {
		t.Errorf("status %q, purpose %q (%s); want unplaced and holds", o.Status, Purpose(o).Purpose, o.Reason)
	}
	if !o.ObjectMethod {
		t.Error("expected the outcome to be marked as an object method")
	}
	if o.Rule {
		t.Error("a non-static method must not get a rule")
	}
}

// TestRun_StaticMethodCallsSelf tests a static method that calls self::other() which is then added.
func TestRun_StaticMethodCallsSelf(t *testing.T) {
	t.Parallel()
	runner := &sourceRunner{needs: "function escape", missing: "Call to undefined method Helper::escape()"}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "Helper::sanitize($x)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho Helper::sanitize($_GET['x']);\n"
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
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: func(input string) string {
		panic("Undefined class constant 'Helper::FLAGS'")
	}}}

	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "Helper::sanitize($x)",
			Reason: "escapes HTML",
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
	pageContent := "<!doctype html><html><body><?php\necho Helper::sanitize($_GET['x']);\n"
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

// --- Task A tests: Multiple declarations with same name ---

// TestRun_DeclaredOnceGetsRule tests that a function declared once and
// resisting gets its rule written.
func TestRun_DeclaredOnceGetsRule(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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
	libContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	if !o.Rule {
		t.Errorf("expected rule to be written for function declared once, got Rule=%v, DeclConflict=%q", o.Rule, o.DeclConflict)
	}
	if o.DeclConflict != "" {
		t.Errorf("expected no DeclConflict, got %q", o.DeclConflict)
	}
	// Silenced count depends on settle with fake scanner; Rule is the key assertion.
}

// TestRun_DeclaredTwiceDifferentBodyNoRule tests that a function declared
// in two files with different bodies gets no rule, and the report contains
// the conflict message.
func TestRun_DeclaredTwiceDifferentBodyNoRule(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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

	// First declaration in lib.php
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	// Second declaration in other.php with different body
	otherPath := filepath.Join(cfg.Root, "other.php")
	otherContent := "<?php\nfunction clean_input($x) {\n    return strip_tags($x);\n}\n"
	if err := os.WriteFile(otherPath, []byte(otherContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	if o.Rule {
		t.Errorf("expected no rule for function declared twice with different bodies, got Rule=%v", o.Rule)
	}
	if o.DeclConflict == "" {
		t.Errorf("expected DeclConflict message, got empty")
	}
	expectedMsg := "el proyecto declara 2 funciones con este nombre y solo se probó una: sus alarmas se mantienen"
	if o.DeclConflict != expectedMsg {
		t.Errorf("DeclConflict = %q, want %q", o.DeclConflict, expectedMsg)
	}
	if res.Silenced != 0 {
		t.Errorf("expected 0 silenced alarms, got %d", res.Silenced)
	}
}

// TestRun_DeclaredTwiceSameBodyGetsRule tests that a function declared
// twice with identical bodies still gets its rule.
func TestRun_DeclaredTwiceSameBodyGetsRule(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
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

	// First declaration in lib.php
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	// Second declaration in other.php with SAME body
	otherPath := filepath.Join(cfg.Root, "other.php")
	otherContent := "<?php\nfunction clean_input($x) {\n    return htmlspecialchars($x, ENT_QUOTES);\n}\n"
	if err := os.WriteFile(otherPath, []byte(otherContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	if !o.Rule {
		t.Errorf("expected rule for function declared twice with same body, got Rule=%v, DeclConflict=%q", o.Rule, o.DeclConflict)
	}
	if o.DeclConflict != "" {
		t.Errorf("expected no DeclConflict, got %q", o.DeclConflict)
	}
	// Silenced count depends on settle with fake scanner; Rule is the key assertion.
}

// TestRun_DeclaredTwiceInOneFileUnderIfNoRule tests that a function
// declared twice in one file under if (!function_exists(...)) with
// different bodies gets no rule.
func TestRun_DeclaredTwiceInOneFileUnderIfNoRule(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "clean_input($x)",
			Reason: "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "clean_input",
					Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 8},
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

	// Both declarations in lib.php under if blocks
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
if (!function_exists('clean_input')) {
    function clean_input($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
if (!function_exists('clean_input')) {
    function clean_input($x) {
        return strip_tags($x);
    }
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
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
	if o.Rule {
		t.Errorf("expected no rule for function declared twice under if with different bodies, got Rule=%v", o.Rule)
	}
	if o.DeclConflict == "" {
		t.Errorf("expected DeclConflict message, got empty")
	}
	expectedMsg := "el proyecto declara 2 funciones con este nombre y solo se probó una: sus alarmas se mantienen"
	if o.DeclConflict != expectedMsg {
		t.Errorf("DeclConflict = %q, want %q", o.DeclConflict, expectedMsg)
	}
	if res.Silenced != 0 {
		t.Errorf("expected 0 silenced alarms, got %d", res.Silenced)
	}
}

// TestRun_StaticMethodTwoClassesSameShortNameDifferentNamespaceNoRule tests
// that a static method in two classes with the same short name but different
// namespaces gets no rule if bodies differ.
func TestRun_StaticMethodTwoClassesSameShortNameDifferentNamespaceNoRule(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "Helper::clean($x)",
			Reason: "escapes HTML",
		},
	}
	scanner := &fakeScanner{
		report: engine.Report{
			Version:  1,
			Findings: 1,
			Candidates: []engine.Candidate{
				{
					Function: "App\\Utils\\Helper::clean",
					Declared: engine.Declared{Path: "lib.php", StartLine: 3, EndLine: 5},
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

	// Two Helper classes in different namespaces with different method bodies
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
namespace App\Utils;
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
namespace Other\Utils;
class Helper {
    public static function clean($x) {
        return strip_tags($x);
    }
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pagePath := filepath.Join(cfg.Root, "page.php")
	pageContent := "<!doctype html><html><body><?php\nuse App\\Utils\\Helper;\necho Helper::clean($_GET['x']);\n"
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
	if o.Rule {
		t.Errorf("expected no rule for static method in two classes with same short name and different bodies, got Rule=%v", o.Rule)
	}
	if o.DeclConflict == "" {
		t.Errorf("expected DeclConflict message, got empty")
	}
	expectedMsg := "el proyecto declara 2 métodos con este nombre y solo se probó uno: sus alarmas se mantienen"
	if o.DeclConflict != expectedMsg {
		t.Errorf("DeclConflict = %q, want %q", o.DeclConflict, expectedMsg)
	}
	if res.Silenced != 0 {
		t.Errorf("expected 0 silenced alarms, got %d", res.Silenced)
	}
}

// TestRun_StaticMethodTwoClassesDifferentShortNameEachGetsRule tests that
// a static method in two classes with different short names each gets its
// own rule (they are different declarations).
func TestRun_StaticMethodTwoClassesDifferentShortNameEachGetsRule(t *testing.T) {
	t.Parallel()
	// Test each class separately since the fake model returns a fixed response.
	for _, tc := range []struct {
		name       string
		function   string
		shortClass string
		startLine  int
		endLine    int
		snippet    string
	}{
		{
			name:       "Helper",
			function:   "App\\Utils\\Helper::clean",
			shortClass: "Helper",
			startLine:  3,
			endLine:    5,
			snippet:    "echo Helper::clean($_GET['x']);",
		},
		{
			name:       "Helper2",
			function:   "Other\\Utils\\Helper2::clean",
			shortClass: "Helper2",
			startLine:  10,
			endLine:    12,
			snippet:    "echo Helper2::clean($_GET['y']);",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}
			model := &fakeModel{
				describeResp: propose.Description{
					Class:  "html-escaper",
					Call:   tc.shortClass + "::clean($x)",
					Reason: "escapes HTML",
				},
			}
			scanner := &fakeScanner{
				report: engine.Report{
					Version:  1,
					Findings: 1,
					Candidates: []engine.Candidate{
						{
							Function: tc.function,
							Declared: engine.Declared{Path: "lib.php", StartLine: tc.startLine, EndLine: tc.endLine},
							Findings: []engine.Finding{
								{RuleID: "php/reflected-xss", Path: "page.php", Line: 4, Column: 6, Snippet: tc.snippet, Params: []int{0}},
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
namespace App\Utils;
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
namespace Other\Utils;
class Helper2 {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
			if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
				t.Fatal(err)
			}
			pagePath := filepath.Join(cfg.Root, "page.php")
			pageContent := "<!doctype html><html><body><?php\nuse App\\Utils\\Helper;\nuse Other\\Utils\\Helper2;\n" + tc.snippet + "\n"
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
			if !o.Rule {
				t.Errorf("expected rule for %s, got Rule=%v, DeclConflict=%q", o.Function, o.Rule, o.DeclConflict)
			}
			if o.DeclConflict != "" {
				t.Errorf("expected no DeclConflict for %s, got %q", o.Function, o.DeclConflict)
			}
		})
	}
}

// --- Task B test: settle must compare against all candidates from first scan ---

// maxLimitedScanner is a scanner for testing Config.Max behavior with settle.
// It returns a base report with two candidates. When rules are provided, it
// simulates the routedScanner logic: each alarm has routes through functions,
// and a rule for a function silences alarms on routes containing that function.
type maxLimitedScanner struct {
	baseReport engine.Report
	alarms     []routedAlarm
	scanCount  int
}

func (s *maxLimitedScanner) Scan(ctx context.Context, dir string, ruleDirs []string) (engine.Report, error) {
	if len(ruleDirs) == 0 {
		return s.baseReport, nil
	}
	s.scanCount++
	rules := ""
	for _, d := range ruleDirs {
		data, err := os.ReadFile(filepath.Join(d, "crisol.yaml"))
		if err != nil {
			return engine.Report{}, err
		}
		rules += string(data)
	}
	var report engine.Report
	for _, a := range s.alarms {
		silent := true
		for _, route := range a.routes {
			clean := false
			for _, fn := range route {
				if strings.Contains(rules, "function: "+fn+"\n") {
					clean = true
				}
			}
			if !clean {
				silent = false
			}
		}
		if silent {
			continue
		}
		report.Findings++
		report.Candidates = append(report.Candidates, engine.Candidate{
			Function: a.routes[0][0],
			Findings: []engine.Finding{a.finding},
		})
	}
	return report, nil
}

// attrUnquotedBreakingRunner is a bench.Runner that returns outputs that
// resist in basic places (html-body, attr-double, attr-single) but break
// in attr-unquoted (by returning a space for the first input).
type attrUnquotedBreakingRunner struct{}

func (r *attrUnquotedBreakingRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i, in := range job.Inputs {
		if i == 0 {
			// First input: return a space, which breaks attr-unquoted but not
			// html-body, attr-double, or attr-single.
			result.Outputs[i] = bench.Output{Value: " "}
		} else {
			// Other inputs: return properly escaped output.
			result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
		}
	}
	return result, nil
}

// TestRun_MaxLimitSettleChecksAllCandidates tests that when Config.Max limits
// the candidates tested, settle still compares against all candidates from the
// first scan. Scenario: two candidates, Max=1, only first is tested and gets a
// rule. The first function resists in basic places but not in attr-unquoted.
// The second candidate has an alarm in attr-unquoted that goes through the first
// function. The rule must be withdrawn because it silenced an alarm in a place
// where the function doesn't resist.
func TestRun_MaxLimitSettleChecksAllCandidates(t *testing.T) {
	t.Parallel()
	// Candidate 1: "basic" - resists in basic places (html-body, attr-double, attr-single)
	// Candidate 2: "other" - has an alarm in attr-unquoted that goes through "basic"
	//
	// Initial scan (no rules): both alarms present
	// After testing "basic" (Max=1): rule written for "basic"
	// Settle scan with rule: "basic" rule silences its own alarm (in html-body)
	//   AND silences "other" alarm (in attr-unquoted, route through "basic")
	//   But "basic" doesn't resist in attr-unquoted, so rule must be withdrawn.
	//   After withdrawal, both alarms should be present again.

	runner := &attrUnquotedBreakingRunner{}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "basic($x)",
			Reason: "escapes HTML",
		},
	}

	ctx := context.Background()
	cfg := Config{
		Root:    t.TempDir(),
		Scanner: nil, // will be set after creating page
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		Max:     1, // Only test first candidate
		Repair:  false,
		Rounds:  2,
		Log:     io.Discard,
	}

	// Create the source files
	libPath := filepath.Join(cfg.Root, "lib.php")
	libContent := `<?php
function basic($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
function other($x) {
    return $x; // This one is not tested due to Max=1
}
`
	if err := os.WriteFile(libPath, []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Page with two outputs: one in body (basic), one in unquoted attr (other)
	// Use the page function from settle_test.go for consistent place detection
	inBodyBasic := `<p><?php echo basic($_GET['a']); ?></p>`
	inUnquotedOther := `<a class=x-<?php echo basic(other($_GET['b'])); ?>>x</a>`
	pageFindings := page(t, cfg.Root, inBodyBasic, inUnquotedOther)
	// pageFindings[0] is for basic (html-body), pageFindings[1] is for other (attr-unquoted)
	baseFinding := pageFindings[0]
	baseFinding.Fingerprint = "a"
	otherFinding := pageFindings[1]
	otherFinding.Fingerprint = "b"

	baseReport := engine.Report{
		Version:  1,
		Findings: 2,
		Candidates: []engine.Candidate{
			{
				Function: "basic",
				Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
				Findings: []engine.Finding{baseFinding},
			},
			{
				Function: "other",
				Declared: engine.Declared{Path: "lib.php", StartLine: 10, EndLine: 12},
				Findings: []engine.Finding{otherFinding},
			},
		},
	}

	// Alarms with routes:
	// - Alarm "a" (fingerprint a): in html-body, route through "basic" only
	// - Alarm "b" (fingerprint b): in attr-unquoted, route through "basic" only
	// This means the "basic" rule would silence BOTH alarms.
	// But "basic" only resists in basic places, not attr-unquoted.
	alarms := []routedAlarm{
		{finding: baseFinding, routes: [][]string{{"basic"}}},
		{finding: otherFinding, routes: [][]string{{"basic"}}},
	}

	scanner := &maxLimitedScanner{
		baseReport: baseReport,
		alarms:     alarms,
	}
	cfg.Scanner = scanner

	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}

	// Only first candidate should be tested
	if len(res.Outcomes) != 1 {
		t.Fatalf("expected 1 outcome (Max=1), got %d", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Function != "basic" {
		t.Errorf("expected outcome for 'basic', got %q", o.Function)
	}

	// Debug: print places verdicts
	t.Logf("Outcome places:")
	for _, p := range o.Places {
		t.Logf("  Place=%s Resists=%v Used=%v Reason=%s", p.Place, p.Resists, p.Used, p.Reason)
	}
	t.Logf("Rule=%v Withdrawn=%q DeclConflict=%q", o.Rule, o.Withdrawn, o.DeclConflict)
	t.Logf("Scanner scans with rules: %d", scanner.scanCount)

	// The rule for "basic" should be withdrawn because it silenced an alarm
	// in attr-unquoted where "basic" doesn't resist.
	if o.Rule {
		t.Errorf("expected rule for 'basic' to be withdrawn, but Rule=%v, Withdrawn=%q", o.Rule, o.Withdrawn)
	}
	if o.Withdrawn != string(place.AttrUnquoted) {
		t.Errorf("expected Withdrawn=%q, got %q", place.AttrUnquoted, o.Withdrawn)
	}

	// After withdrawal, no alarms should be silenced
	if res.Silenced != 0 {
		t.Errorf("expected 0 silenced alarms after withdrawal, got %d", res.Silenced)
	}
	// All original findings should be back
	if res.After != 2 {
		t.Errorf("expected 2 findings after withdrawal, got %d", res.After)
	}
}

// TestRequiredPlaces: a fix has to hold in the basic places of a page, except for
// a function that is made for JavaScript.
func TestRequiredPlaces(t *testing.T) {
	t.Parallel()
	plain := []bench.Output{{Value: "abc"}}
	js := []place.Place{place.ScriptDouble, place.ScriptSingle}
	if got := requiredPlaces("js-escaper", js, plain); !slices.Equal(got, js) {
		t.Errorf("JavaScript: %v, want %v", got, js)
	}
	want := []place.Place{place.AttrSingle, place.HTMLBody, place.AttrDouble}
	if got := requiredPlaces("html-escaper", want[:1:1], plain); !slices.Equal(got, want) {
		t.Errorf("HTML: %v, want %v", got, want)
	}
}
