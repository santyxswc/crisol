/*
 * @file audit_test.go
 * @brief Tests the selection of project functions that look like defences although no alarm names them.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/deps"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/propose"
)

// writeAuditProject writes a PHP project with the given file contents and
// returns its dependency index.
func writeAuditProject(t *testing.T, files map[string]string) (string, *deps.Idx) {
	t.Helper()
	// A project may live under a directory whose name the audit skips.
	dir := filepath.Join(t.TempDir(), "test", "app")
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := deps.Index(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, idx
}

func TestAuditCandidates(t *testing.T) {
	t.Parallel()
	cleanLong := "function long_clean($x) {\n"
	for i := 0; i < 70; i++ {
		cleanLong += "    $x = htmlspecialchars($x);\n"
	}
	cleanLong += "    return $x;\n}\n"

	tests := []struct {
		name    string
		files   map[string]string
		known   []engine.Candidate
		want    []string
		wantNot []string
	}{
		{
			name: "function is selected",
			files: map[string]string{"lib.php": `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`},
			want: []string{"clean_input"},
		},
		{
			name: "static method is selected with its class",
			files: map[string]string{"lib.php": `<?php
class Util {
    public static function limpiar($x) {
        return strip_tags($x);
    }
}
`},
			want: []string{"Util::limpiar"},
		},
		{
			name: "method that needs an object is selected",
			files: map[string]string{"lib.php": `<?php
class Util {
    public function limpiar($x) {
        return strip_tags($x);
    }
}
`},
			want: []string{"Util::limpiar"},
		},
		{
			name: "function without parameters is left out",
			files: map[string]string{"lib.php": `<?php
function fixed_clean() {
    return htmlspecialchars($_GET['x']);
}
`},
			wantNot: []string{"fixed_clean"},
		},
		{
			name: "function without a return of a value is left out",
			files: map[string]string{"lib.php": `<?php
function echo_clean($x) {
    echo htmlspecialchars($x);
}
`},
			wantNot: []string{"echo_clean"},
		},
		{
			name:    "long function is left out",
			files:   map[string]string{"lib.php": "<?php\n" + cleanLong},
			wantNot: []string{"long_clean"},
		},
		{
			name: "function without sanitizer call is left out",
			files: map[string]string{"lib.php": `<?php
function join_text($a, $b) {
    return $a . $b;
}
`},
			wantNot: []string{"join_text"},
		},
		{
			name: "function already known is left out",
			files: map[string]string{"lib.php": `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`},
			known: []engine.Candidate{
				{Function: "Clean_Input", Declared: engine.Declared{Path: "lib.php"}},
			},
			wantNot: []string{"clean_input"},
		},
		{
			name: "known function in another path is kept",
			files: map[string]string{"lib.php": `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`},
			known: []engine.Candidate{
				{Function: "clean_input", Declared: engine.Declared{Path: "other.php"}},
			},
			want: []string{"clean_input"},
		},
		{
			name:  "function of another file with the same name is kept",
			files: map[string]string{"admin/lib.php": "<?php\nfunction clean_input($x) { return htmlspecialchars($x); }\n"},
			known: []engine.Candidate{
				{Function: "clean_input", Declared: engine.Declared{Path: "lib.php"}},
			},
			want: []string{"clean_input"},
		},
		{
			name: "what the code does counts more than the name",
			files: map[string]string{"lib.php": `<?php
function validate_date($x) {
    return preg_match('/^[0-9-]+$/', $x) ? $x : '';
}
function h($x) {
    return str_replace('<', '&lt;', $x);
}
`},
			want: []string{"h", "validate_date"},
		},
		{
			name: "function under vendor is left out",
			files: map[string]string{filepath.Join("vendor", "lib.php"): `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`},
			wantNot: []string{"clean_input"},
		},
		{
			name: "names that suggest a sanitizer come first",
			files: map[string]string{"lib.php": `<?php
function compose_text($a, $b) {
    return addslashes($a) . addslashes($b);
}
function escape_text($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`},
			want: []string{"escape_text", "compose_text"},
		},
		{
			name: "the framework and the libraries inside the project are left out",
			files: map[string]string{
				"system/core/Security.php":        "<?php\nclass CI_Security { function clean($x) { return htmlspecialchars($x); } }",
				"system/helpers/html_helper.php":  "<?php\nfunction escape_helper($x) { return htmlspecialchars($x); }",
				"inc/Smarty/escape.php":           "<?php\nfunction escape_smarty($x) { return htmlspecialchars($x); }",
				"application/helpers/my_html.php": "<?php\nfunction escape_own($x) { return htmlspecialchars($x); }",
			},
			want: []string{"escape_own"},
		},
		{
			name:  "one that the scanner names with its namespace is known",
			files: map[string]string{"a.php": "<?php\nnamespace App;\nclass Text { static function escape($x) { return htmlspecialchars($x); } }"},
			known: []engine.Candidate{{Function: `App\Text::escape`, Declared: engine.Declared{Path: "a.php", StartLine: 3, EndLine: 3}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, idx := writeAuditProject(t, tt.files)
			got := auditCandidates(root, idx, tt.known)
			names := make([]string, 0, len(got))
			for _, c := range got {
				if len(c.Findings) != 0 {
					t.Errorf("%s: audited candidate carries findings", c.Function)
				}
				if c.Declared.Path == "" || c.Declared.StartLine == 0 || c.Declared.EndLine < c.Declared.StartLine {
					t.Errorf("%s: declaration lines not filled: %+v", c.Function, c.Declared)
				}
				names = append(names, c.Function)
			}
			if len(tt.want) > 1 && !slices.Equal(names, tt.want) {
				t.Errorf("order = %v, want %v", names, tt.want)
			}
			for _, w := range tt.want {
				found := false
				for _, n := range names {
					if n == w {
						found = true
					}
				}
				if !found {
					t.Errorf("want %q among %v", w, names)
				}
			}
			for _, w := range tt.wantNot {
				for _, n := range names {
					if strings.EqualFold(n, w) {
						t.Errorf("did not want %q among %v", w, names)
					}
				}
			}
			// The order of the wanted names must be the order of the result.
			pos := 0
			for _, w := range tt.want {
				found := -1
				for i := pos; i < len(names); i++ {
					if names[i] == w {
						found = i
					}
				}
				if found < 0 {
					t.Errorf("%q out of order in %v", w, names)
					return
				}
				pos = found + 1
			}
		})
	}
}

// runAuditProject runs the pipeline over a small project: one alarm that goes
// through clean_input, and one sanitize_text that no alarm names.
// quoteAwareRunner escapes like htmlspecialchars without quotes while the
// code under test forgets ENT_QUOTES, and like a full escaper once the fix
// carries it.
type quoteAwareRunner struct{}

// Run answers every input of the job according to the code it carries.
func (quoteAwareRunner) Run(_ context.Context, job bench.Job) (bench.Result, error) {
	result := bench.Result{Outputs: make([]bench.Output, len(job.Inputs))}
	for i, in := range job.Inputs {
		if strings.Contains(job.Source, "ENT_QUOTES") {
			result.Outputs[i] = bench.Output{Value: htmlEscapeQuotes(in)}
		} else {
			result.Outputs[i] = bench.Output{Value: htmlEscapeNoQuotes(in)}
		}
	}
	return result, nil
}

// auditModel answers every describe prompt with the same class, calling the
// function that the prompt names.
type auditModel struct{}

// Chat answers the describe prompt; it never gets a fix prompt here.
func (auditModel) Chat(_ context.Context, msgs []llm.Message) (string, error) {
	d := describeJSON{Class: "html-escaper", Call: "TODO($x)", Reason: "escapes HTML"}
	data, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	answer := string(data)
	// The answer must call the function of the prompt; its declaration is
	// part of the source in the prompt.
	if m := regexp.MustCompile(`function\s+(\w+)\s*\(`).FindStringSubmatch(msgs[0].Content); m != nil {
		answer = strings.Replace(answer, "TODO", m[1], 1)
	}
	return answer, nil
}

func runAuditProject(t *testing.T, all, repair bool) Result {
	t.Helper()
	root := t.TempDir()
	libContent := `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
function sanitize_text($x) {
    return htmlspecialchars($x);
}
`
	if err := os.WriteFile(filepath.Join(root, "lib.php"), []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	pageContent := "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n"
	if err := os.WriteFile(filepath.Join(root, "page.php"), []byte(pageContent), 0o644); err != nil {
		t.Fatal(err)
	}
	model := auditModel{}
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
		Root:    root,
		Scanner: scanner,
		Runner:  &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}},
		Model:   model,
		OutDir:  t.TempDir(),
		All:     all,
		Repair:  repair,
		Log:     io.Discard,
	}
	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	return res
}

func TestRun_AllAddsAuditedButSilencesNothing(t *testing.T) {
	t.Parallel()
	without := runAuditProject(t, false, false)
	with := runAuditProject(t, true, false)

	if n := len(without.Outcomes); n != 1 {
		t.Fatalf("without All: %d outcomes, want 1", n)
	}
	if n := len(with.Outcomes); n != 2 {
		t.Fatalf("with All: %d outcomes, want 2", n)
	}
	var audited *Outcome
	for i := range with.Outcomes {
		if with.Outcomes[i].Function == "sanitize_text" {
			audited = &with.Outcomes[i]
		}
	}
	if audited == nil {
		t.Fatalf("sanitize_text not tested with All: outcomes %v", with.Outcomes)
	}
	if !audited.Audited {
		t.Error("sanitize_text is not marked as audited")
	}
	if audited.Findings != 0 {
		t.Errorf("audited findings = %d, want 0", audited.Findings)
	}
	if audited.Param != 0 {
		t.Errorf("audited param = %d, want 0", audited.Param)
	}
	// Its verdicts are kept, but not among the facts that rules come from.
	for name, want := range map[string]string{"facts.json": "clean_input", AuditedFile: "sanitize_text"} {
		kept, err := facts.Load(filepath.Join(filepath.Dir(with.FactsFile), name))
		if err != nil {
			t.Fatal(err)
		}
		if len(kept.Facts) != 1 || kept.Facts[0].Function != want || len(kept.Facts[0].Places) == 0 {
			t.Errorf("%s holds %+v, want only %s", name, kept.Facts, want)
		}
	}
	if audited.Status != StatusUnplaced {
		t.Errorf("audited status = %q, want %q", audited.Status, StatusUnplaced)
	}
	if audited.Reason != "no alarm goes through it; only its purpose is judged" {
		t.Errorf("audited reason = %q", audited.Reason)
	}
	if audited.Rule {
		t.Error("an audited function must not get a rule")
	}

	// The same rules and the same silenced alarms with and without All.
	rulesBytes, err := os.ReadFile(with.RulesFile)
	if err != nil {
		t.Fatal(err)
	}
	withoutBytes, err := os.ReadFile(without.RulesFile)
	if err != nil {
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		withoutBytes = nil
	}
	if string(rulesBytes) != string(withoutBytes) {
		t.Error("the rules differ with and without All")
	}
	if with.Silenced != without.Silenced {
		t.Errorf("silenced = %d with All, %d without", with.Silenced, without.Silenced)
	}
	if with.After != without.After {
		t.Errorf("findings after = %d with All, %d without", with.After, without.After)
	}
}

func TestRun_AllAuditedBrokenGetsFix(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// sanitize_text forgets the quotes: it fails its purpose as html-escaper.
	libContent := `<?php
function sanitize_text($x) {
    return htmlspecialchars($x);
}
`
	if err := os.WriteFile(filepath.Join(root, "lib.php"), []byte(libContent), 0o644); err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{
		describeResp: propose.Description{
			Class:  "html-escaper",
			Call:   "sanitize_text($x)",
			Reason: "escapes HTML",
		},
		fixResp: `function sanitize_text($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}`,
	}
	scanner := &fakeScanner{report: engine.Report{Version: 1}}
	// The original code leaves the quotes; the fix escapes them.
	runner := quoteAwareRunner{}
	ctx := context.Background()
	cfg := Config{
		Root:    root,
		Scanner: scanner,
		Runner:  runner,
		Model:   model,
		OutDir:  t.TempDir(),
		All:     true,
		Repair:  true,
		Log:     io.Discard,
	}
	res, err := Run(ctx, cfg)
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if n := len(res.Outcomes); n != 1 {
		t.Fatalf("%d outcomes, want 1", n)
	}
	o := res.Outcomes[0]
	if !o.Audited {
		t.Error("sanitize_text is not marked as audited")
	}
	if o.Rule {
		t.Error("an audited function must not get a rule")
	}
	if o.Fix == nil {
		t.Fatalf("expected a fix for the audited function, status %q, reason %q", o.Status, o.Reason)
	}
	if !o.Fix.Accepted {
		t.Errorf("expected the fix to be accepted, failure: %s", o.Fix.Failure)
	}
	if !strings.Contains(o.Fix.Source, "ENT_QUOTES") {
		t.Errorf("fix does not escape the quotes: %q", o.Fix.Source)
	}
}

// TestShare checks that a limit leaves room for the two lists.
func TestShare(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ named, audit, limit, wantNamed, wantAudit int }{
		{100, 100, 60, 30, 30},
		{100, 10, 60, 50, 10},
		{10, 100, 60, 10, 50},
		{100, 100, 1, 1, 0},
		{100, 0, 60, 60, 0},
		{20, 30, 60, 20, 30},
		{20, 30, 0, 20, 30},
	} {
		named := slices.Repeat([]engine.Candidate{{Function: "named"}}, tt.named)
		audit := slices.Repeat([]engine.Candidate{{Function: "audit"}}, tt.audit)
		got := map[string]int{}
		for _, c := range share(named, audit, tt.limit) {
			got[c.Function]++
		}
		if got["named"] != tt.wantNamed || got["audit"] != tt.wantAudit {
			t.Errorf("%+v: got %v", tt, got)
		}
	}
}
