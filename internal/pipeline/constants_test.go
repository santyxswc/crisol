/*
 * @file constants_test.go
 * @brief Tests of the constants of the project that are added to the run.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/propose"
)

// runWithConstants runs the pipeline on a project whose lib.php holds the
// function under test and other files hold extra definitions, and returns
// its outcome.
func runWithConstants(t *testing.T, cfg Config, lib string, extra map[string]string) Outcome {
	t.Helper()
	cfg.Root, cfg.OutDir, cfg.Log = t.TempDir(), t.TempDir(), io.Discard
	name := "clean_input"
	page := "<!doctype html><html><body><?php\necho " + name + "($_GET['x']);\n?>"
	for file, content := range map[string]string{
		"lib.php":  "<?php\n" + lib + "\n",
		"page.php": page,
	} {
		if err := os.WriteFile(filepath.Join(cfg.Root, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for file, content := range extra {
		path := filepath.Join(cfg.Root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Scanner = &fakeScanner{report: engine.Report{
		Version:  1,
		Findings: 1,
		Candidates: []engine.Candidate{{
			Function: name,
			Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 3},
			Findings: []engine.Finding{{
				RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6,
				Snippet: "echo " + name + "($_GET['x']);", Params: []int{0},
			}},
		}},
	}}
	res, err := Run(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 {
		t.Fatalf("got %d outcomes, want 1", len(res.Outcomes))
	}
	return res.Outcomes[0]
}

// projectConstantRunner escapes like an HTML escaper with quotes once the code has
// the piece it needs, and fails with the missing constant before that.
type projectConstantRunner struct {
	needs   string // text that the code must contain
	missing string // error of every input while it does not
}

// Run answers every input of the job.
func (r *projectConstantRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i, in := range job.Inputs {
		if strings.Contains(job.Prelude+job.Source, r.needs) {
			result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
		} else {
			result.Outputs[i] = bench.Output{Err: r.missing}
		}
	}
	return result, nil
}

// TestRunAddsProjectConstant: a function that reads a constant of the
// project with one literal value everywhere gets it in the prelude and is
// judged.
func TestRunAddsProjectConstant(t *testing.T) {
	t.Parallel()
	rec := &recordingRunner{runner: &projectConstantRunner{
		needs:   "define('FLAGS', 2)",
		missing: `missing: Undefined constant "FLAGS"`,
	}}
	o := runWithConstants(t,
		Config{Runner: rec, Model: &fakeModel{describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)"}}},
		"function clean_input($x) {\n    return htmlspecialchars($x, FLAGS);\n}",
		map[string]string{"flags.php": "<?php\ndefine('FLAGS', 2);\n"})
	if o.Status != "resists" {
		t.Fatalf("status %q, reason %q; want resists", o.Status, o.Reason)
	}
	if !slices.Contains(o.Added, "const FLAGS") {
		t.Errorf("added %v, want \"const FLAGS\"", o.Added)
	}
	var prelude string
	for _, job := range rec.jobs {
		if strings.Contains(job.Prelude, "define('FLAGS', 2)") {
			prelude = job.Prelude
		}
	}
	if prelude == "" {
		t.Error("the constant was never put in the prelude")
	}
	if !strings.Contains(prelude, "defined('FLAGS')") {
		t.Errorf("the prelude does not define FLAGS only when missing:\n%s", prelude)
	}
}

// TestRunAmbiguousConstantIsNeedsState: two definitions of the constant with
// different values leave the outcome as it was without constants.
func TestRunAmbiguousConstantIsNeedsState(t *testing.T) {
	t.Parallel()
	const message = `Undefined constant "FLAGS"`
	runner := &projectConstantRunner{needs: "never there", missing: bench.MissingPrefix + message}
	o := runWithConstants(t,
		Config{Runner: runner, Model: &fakeModel{describeResp: propose.Description{Class: "html-escaper", Call: "clean_input($x)"}}},
		"function clean_input($x) {\n    return htmlspecialchars($x, FLAGS);\n}",
		map[string]string{
			"a.php": "<?php\ndefine('FLAGS', 2);\n",
			"b.php": "<?php\ndefine('FLAGS', 3);\n",
		})
	if o.Status != "not-run" || o.ReasonCode != StatusNeedsState || o.Reason != message {
		t.Errorf("status %q, code %q, reason %q; want not-run/%s/%s", o.Status, o.ReasonCode, o.Reason, StatusNeedsState, message)
	}
	if slices.Contains(o.Added, "const FLAGS") {
		t.Errorf("added %v, want no constant", o.Added)
	}
}
