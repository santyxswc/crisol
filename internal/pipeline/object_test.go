/*
 * @file object_test.go
 * @brief Tests of the non-static methods that are run on a new object.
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
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/propose"
)

// runObjectMethod runs the pipeline on a project whose page calls the one
// method of lib.php, with the given runner and model, and returns the result
// with the outcomes.
func runObjectMethod(t *testing.T, cfg Config, lib string) (Result, []bench.Job) {
	t.Helper()
	// The method starts in the second line of lib, the third of the file.
	end := 3
	if body, _, found := strings.Cut(lib, "\n    }"); found {
		end += strings.Count(body, "\n")
	}
	cfg.Root, cfg.OutDir, cfg.Log = t.TempDir(), t.TempDir(), io.Discard
	cfg.Scanner = &fakeScanner{report: engine.Report{
		Version:  1,
		Findings: 1,
		Candidates: []engine.Candidate{{
			Function: "Helper::sanitize",
			Declared: engine.Declared{Path: "lib.php", StartLine: 3, EndLine: end},
			Findings: []engine.Finding{{
				RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6,
				Snippet: "echo Helper::sanitize($_GET['x']);", Params: []int{0},
			}},
		}},
	}}
	page := "<!doctype html><html><body><?php\necho Helper::sanitize($_GET['x']);\n"
	for file, content := range map[string]string{"lib.php": "<?php\n" + lib + "\n", "page.php": page} {
		if err := os.WriteFile(filepath.Join(cfg.Root, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 {
		t.Fatalf("got %d outcomes, want 1", len(res.Outcomes))
	}
	return res, nil
}

// runObjectJobs is runObjectMethod with a recording runner, so that the jobs
// that the bench received can be checked.
func runObjectJobs(t *testing.T, runner bench.Runner, model *fakeModel, lib string) (Outcome, []bench.Job) {
	t.Helper()
	recorder := &recordingRunner{runner: runner}
	cfg := Config{Runner: recorder, Model: model, Repair: false}
	res, _ := runObjectMethod(t, cfg, lib)
	return res.Outcomes[0], recorder.jobs
}

// TestObjectMethodJobCall checks that a non-static method is run on a new
// object: the job's call is translated, the outcome resists, the fact is
// recorded and no rule is written although the method resists.
func TestObjectMethodJobCall(t *testing.T) {
	t.Parallel()
	model := &fakeModel{describeResp: propose.Description{
		Class: "html-escaper", Call: "Helper::sanitize($x)", Reason: "escapes HTML",
	}}
	o, jobs := runObjectJobs(t, &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}, model,
		"class Helper {\n    public function sanitize($x)\n    {\n        return htmlspecialchars($x, ENT_QUOTES);\n    }\n}")
	if o.Status != "resists" {
		t.Errorf("status %q, want resists (reason: %s)", o.Status, o.Reason)
	}
	if !o.ObjectMethod {
		t.Error("the outcome is not marked as an object method")
	}
	if o.Rule {
		t.Error("a rule was written for an object method")
	}
	for _, job := range jobs {
		if job.Call != "(new Helper)->sanitize($x)" {
			t.Errorf("job call %q, want \"(new Helper)->sanitize($x)\"", job.Call)
		}
	}
}

// TestObjectMethodFactRecorded checks that the fact of an object method is in
// the facts file even though no rule is written for it.
func TestObjectMethodFactRecorded(t *testing.T) {
	t.Parallel()
	recorder := &recordingRunner{runner: &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}}
	cfg := Config{
		Runner: recorder,
		Model: &fakeModel{describeResp: propose.Description{
			Class: "html-escaper", Call: "Helper::sanitize($x)",
		}},
	}
	res, _ := runObjectMethod(t, cfg,
		"class Helper {\n    public function sanitize($x)\n    {\n        return htmlspecialchars($x, ENT_QUOTES);\n    }\n}")
	store, err := facts.Load(res.FactsFile)
	if err != nil {
		t.Fatalf("loading facts: %v", err)
	}
	if len(store.Facts) != 1 {
		t.Fatalf("got %d facts, want 1", len(store.Facts))
	}
	if store.Facts[0].Function != "Helper::sanitize" {
		t.Errorf("fact function %q, want Helper::sanitize", store.Facts[0].Function)
	}
}

// TestObjectMethodNeedsState checks that a method that reads $this->charset
// ends as needs-state and the model is not asked about it.
func TestObjectMethodNeedsState(t *testing.T) {
	t.Parallel()
	model := &promptModel{fakeModel: escaperModel("Helper::sanitize")}
	o, _ := runObjectJobs(t, &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}, model.fakeModel,
		"class Helper {\n    public function sanitize($x)\n    {\n        return htmlspecialchars($this->charset.$x, ENT_QUOTES);\n    }\n}")
	if o.Status != "needs-state" {
		t.Errorf("status %q, want needs-state (reason: %s)", o.Status, o.Reason)
	}
	if model.fakeModel.describeCalls != 0 {
		t.Errorf("the model was asked %d times, want 0", model.fakeModel.describeCalls)
	}
}

// TestObjectMethodCallsSelf checks that a method that the subject calls
// through $this-> or self:: is added to the class, with its real modifiers.
func TestObjectMethodCallsSelf(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		call     string
		helper   string
		wantCode string
	}{
		{"object helper", "$this->tidy(htmlspecialchars($x, ENT_QUOTES))", "private function", "public function tidy("},
		{"static helper", "self::tidy(htmlspecialchars($x, ENT_QUOTES))", "protected static function", "public static function tidy("},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			lib := "class Helper {\n    public function sanitize($x)\n    {\n        return " + c.call + ";\n    }\n    " + c.helper + " tidy($v) {\n        return $v;\n    }\n}"
			o, jobs := runObjectJobs(t, methodRunner{t}, &fakeModel{describeResp: propose.Description{
				Class: "html-escaper", Call: "Helper::sanitize($x)",
			}}, lib)
			if o.Status != "resists" {
				t.Errorf("status %q, want resists (reason: %s)", o.Status, o.Reason)
			}
			found := false
			for _, a := range o.Added {
				if strings.EqualFold(a, "Helper::tidy") {
					found = true
				}
			}
			if !found {
				t.Errorf("added %v, want Helper::tidy", o.Added)
			}
			if !strings.Contains(jobs[len(jobs)-1].Source, c.wantCode) {
				t.Errorf("the added method is not %q in:\n%s", c.wantCode, jobs[len(jobs)-1].Source)
			}
		})
	}
}

// TestObjectMethodPrivateRuns checks that a private method is run: the copy
// that the test holds is made public.
func TestObjectMethodPrivateRuns(t *testing.T) {
	t.Parallel()
	o, jobs := runObjectJobs(t, &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}},
		&fakeModel{describeResp: propose.Description{Class: "html-escaper", Call: "Helper::sanitize($x)"}},
		"class Helper {\n    private function sanitize($x)\n    {\n        return htmlspecialchars($x, ENT_QUOTES);\n    }\n}")
	if o.Status != "resists" {
		t.Errorf("status %q, want resists (reason: %s)", o.Status, o.Reason)
	}
	if !strings.Contains(jobs[len(jobs)-1].Source, "public function sanitize(") {
		t.Errorf("the private method was not made public:\n%s", jobs[len(jobs)-1].Source)
	}
}

// TestObjectMethodNamespaced checks that a method of a class under a
// namespace is run on a new object of its short class name.
func TestObjectMethodNamespaced(t *testing.T) {
	t.Parallel()
	recorder := &recordingRunner{runner: &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}}
	cfg := Config{Runner: recorder, Model: &fakeModel{describeResp: propose.Description{
		Class: "html-escaper", Call: "Clean::sanitize($x)",
	}}}
	cfg.Root, cfg.OutDir, cfg.Log = t.TempDir(), t.TempDir(), io.Discard
	cfg.Scanner = &fakeScanner{report: engine.Report{
		Version:  1,
		Findings: 1,
		Candidates: []engine.Candidate{{
			Function: "App\\Util\\Clean::sanitize",
			Declared: engine.Declared{Path: "lib.php", StartLine: 3, EndLine: 5},
			Findings: []engine.Finding{{
				RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6,
				Snippet: "echo Clean::sanitize($_GET['x']);", Params: []int{0},
			}},
		}},
	}}
	page := "<!doctype html><html><body><?php\necho Clean::sanitize($_GET['x']);\n"
	for file, content := range map[string]string{
		"lib.php":  "<?php\nnamespace App\\Util;\nclass Clean {\n    public function sanitize($x)\n    {\n        return htmlspecialchars($x, ENT_QUOTES);\n    }\n}\n",
		"page.php": page,
	} {
		if err := os.WriteFile(filepath.Join(cfg.Root, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 {
		t.Fatalf("got %d outcomes, want 1", len(res.Outcomes))
	}
	o := res.Outcomes[0]
	if o.Status != "resists" {
		t.Errorf("status %q, want resists (reason: %s)", o.Status, o.Reason)
	}
	if !o.ObjectMethod {
		t.Error("the outcome is not marked as an object method")
	}
	for _, job := range recorder.jobs {
		if job.Call != "(new Clean)->sanitize($x)" {
			t.Errorf("job call %q, want \"(new Clean)->sanitize($x)\"", job.Call)
		}
	}
}

// TestStaticMethodJobUnchanged checks that the job of a static method keeps
// the call of the model as it is.
func TestStaticMethodJobUnchanged(t *testing.T) {
	t.Parallel()
	o, jobs := runObjectJobs(t, &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}},
		&fakeModel{describeResp: propose.Description{Class: "html-escaper", Call: "Helper::sanitize($x)"}},
		"class Helper {\n    public static function sanitize($x)\n    {\n        return htmlspecialchars($x, ENT_QUOTES);\n    }\n}")
	if o.Status != "resists" {
		t.Errorf("status %q, want resists (reason: %s)", o.Status, o.Reason)
	}
	if o.ObjectMethod {
		t.Error("a static method is marked as an object method")
	}
	for _, job := range jobs {
		if job.Call != "Helper::sanitize($x)" {
			t.Errorf("job call %q, want \"Helper::sanitize($x)\"", job.Call)
		}
	}
}

// TestObjectMethodAbstractOrNoBody checks that an abstract method or one
// without a body stays not-run.
func TestObjectMethodAbstractOrNoBody(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		lib  string
	}{
		{"abstract", "abstract class Helper {\n    abstract public function sanitize($x);\n}"},
		{"no body", "class Helper {\n    public function sanitize($x);\n}"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			o, jobs := runObjectJobs(t, &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}},
				&fakeModel{describeResp: propose.Description{Class: "html-escaper", Call: "Helper::sanitize($x)"}},
				c.lib)
			if len(jobs) != 0 {
				t.Errorf("the bench received %d jobs, want none", len(jobs))
			}
			if o.Status != "not-run" {
				t.Errorf("status %q, want not-run", o.Status)
			}
			if o.ReasonCode != "method" {
				t.Errorf("reason code %q, want method", o.ReasonCode)
			}
		})
	}
}
