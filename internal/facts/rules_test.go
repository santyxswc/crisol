/*
 * @file rules_test.go
 * @brief Tests for the rule pack renderer, including a validation pass with the sink-php binary.
 * @author Santiago Caicedo
 */

package facts

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// holdingFact builds an html-escaper fact that resists everywhere.
func holdingFact(call, path string, startLine int) Fact {
	return Fact{
		Function:   call,
		Path:       path,
		StartLine:  startLine,
		EndLine:    startLine + 4,
		SourceHash: HashSource("line source"),
		Class:      "html-escaper",
		Call:       call,
		Param:      0,
		Places:     []PlaceVerdict{{Place: "html-body", Resists: true, Inputs: 10, Used: true}, {Place: "attr-double", Resists: true, Inputs: 10, Used: true}, {Place: "attr-single", Resists: true, Inputs: 10, Used: true}},
		Checked:    time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC),
	}
}

// brokenFact builds an html-escaper fact that fails in a required place.
func brokenFact(call, path string, startLine int) Fact {
	f := holdingFact(call, path, startLine)
	f.Places = []PlaceVerdict{
		{Place: "html-body", Resists: true, Inputs: 10, Used: true},
		{Place: "attr-double", Resists: false, Inputs: 10, BrokenBy: breakingCall, Output: breakingCall, Used: true},
	}
	return f
}

// TestRules covers which facts produce entries and how they are rendered.
func TestRules(t *testing.T) {
	tests := []struct {
		name      string
		facts     []Fact
		wantIn    []string
		wantNotIn []string
		wantErr   bool
	}{
		{
			"holding html-escaper produces a function entry",
			[]Fact{holdingFact("clean_input", "lib.php", 2)},
			[]string{
				"version: 1\n",
				"sanitizers:\n",
				"- id: crisol.clean_input-p0\n",
				"function: clean_input\n",
				"removes: [html]\n",
				"from: arg[0]\n",
				"declared: true\n",
			},
			nil,
			false,
		},
		{
			"static method call produces a method entry",
			[]Fact{holdingFact("Acme\\Cleaner::escapeHtml", "lib.php", 2)},
			[]string{
				"- id: crisol.Acme-Cleaner-escapeHtml-p0\n",
				"method: { class: Acme\\Cleaner, name: escapeHtml }\n",
				"removes: [html]\n",
				"from: arg[0]\n",
				"declared: true\n",
			},
			[]string{"function:"},
			false,
		},
		{
			"broken fact produces no entry",
			[]Fact{brokenFact("clean_input", "lib.php", 2)},
			nil,
			[]string{"clean_input", "sanitizers:"},
			false,
		},
		{
			"fact with no places produces no entry",
			[]Fact{{Function: "clean_input", Path: "lib.php", StartLine: 2, EndLine: 6, Class: "html-escaper", Call: "clean_input"}},
			nil,
			[]string{"clean_input"},
			false,
		},
		{
			"sql-escaper class produces entry (not none/insufficient/untold)",
			[]Fact{func() Fact { f := holdingFact("clean_input", "lib.php", 2); f.Class = "sql-escaper"; return f }()},
			[]string{
				"version: 1\n",
				"sanitizers:\n",
				"- id: crisol.clean_input-p0\n",
				"function: clean_input\n",
				"removes: [html]\n",
				"from: arg[0]\n",
				"declared: true\n",
			},
			nil,
			false,
		},
		{
			"none class produces no entry",
			[]Fact{func() Fact { f := holdingFact("clean_input", "lib.php", 2); f.Class = "none"; return f }()},
			nil,
			[]string{"clean_input", "sanitizers:"},
			false,
		},
		{
			"insufficient class produces no entry",
			[]Fact{func() Fact { f := holdingFact("clean_input", "lib.php", 2); f.Class = "insufficient"; return f }()},
			nil,
			[]string{"clean_input", "sanitizers:"},
			false,
		},
		{
			"untold class produces no entry",
			[]Fact{func() Fact { f := holdingFact("clean_input", "lib.php", 2); f.Class = "untold"; return f }()},
			nil,
			[]string{"clean_input", "sanitizers:"},
			false,
		},
		{
			"two facts for the same call produce one entry",
			[]Fact{holdingFact("clean_input", "a.php", 2), holdingFact("clean_input", "b.php", 9)},
			[]string{"- id: crisol.clean_input-p0\n"},
			nil,
			false,
		},
		{
			"entries are ordered by path then line",
			[]Fact{holdingFact("zulu", "b.php", 3), holdingFact("mike", "a.php", 30), holdingFact("alpha", "a.php", 10)},
			[]string{"- id: crisol.alpha-p0\n    function: alpha\n    removes: [html]\n    from: arg[0]\n    declared: true\n  - id: crisol.mike-p0\n    function: mike\n    removes: [html]\n    from: arg[0]\n    declared: true\n  - id: crisol.zulu-p0\n    function: zulu\n    removes: [html]\n    from: arg[0]\n    declared: true\n"},
			nil,
			false,
		},
		{
			"call with empty class is an error",
			[]Fact{holdingFact("::escape", "lib.php", 2)},
			nil,
			nil,
			true,
		},
		{
			"call with empty method is an error",
			[]Fact{holdingFact("Acme\\Cleaner::", "lib.php", 2)},
			nil,
			nil,
			true,
		},
		{
			"call with more than one separator is an error",
			[]Fact{holdingFact("a::b::c", "lib.php", 2)},
			nil,
			nil,
			true,
		},
		{
			"call with a space is an error",
			[]Fact{holdingFact("clean input", "lib.php", 2)},
			nil,
			nil,
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Rules(tt.facts)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			text := string(got)
			for _, want := range tt.wantIn {
				if !strings.Contains(text, want) {
					t.Errorf("pack does not contain %q:\n%s", want, text)
				}
			}
			for _, unwanted := range tt.wantNotIn {
				if strings.Contains(text, unwanted) {
					t.Errorf("pack contains %q:\n%s", unwanted, text)
				}
			}
			if !bytes.HasSuffix(got, []byte("\n")) {
				t.Errorf("pack does not end with a newline")
			}
		})
	}
}

// TestRulesDeterministic checks that two runs over the same facts produce the
// same bytes.
func TestRulesDeterministic(t *testing.T) {
	facts := []Fact{
		holdingFact("zulu", "b.php", 3),
		holdingFact("clean_input", "lib.php", 2),
		holdingFact("Acme\\Cleaner::escapeHtml", "lib.php", 9),
	}
	first, err := Rules(facts)
	if err != nil {
		t.Fatalf("Rules: %v", err)
	}
	second, err := Rules(facts)
	if err != nil {
		t.Fatalf("Rules: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("Rules is not deterministic:\n%s\nvs\n%s", first, second)
	}
}

// TestRulesDuplicateCallEntryCount checks that deduplication leaves exactly
// one id line per distinct call.
func TestRulesDuplicateCallEntryCount(t *testing.T) {
	facts := []Fact{
		holdingFact("clean_input", "a.php", 2),
		holdingFact("clean_input", "b.php", 9),
	}
	pack, err := Rules(facts)
	if err != nil {
		t.Fatalf("Rules: %v", err)
	}
	if got := strings.Count(string(pack), "- id: "); got != 1 {
		t.Errorf("pack has %d entries, want 1:\n%s", got, pack)
	}
}

// TestRulesValidatedByAnalyzer writes the pack into a directory and checks it
// with `sink-php rules validate`. The test is skipped when the reference
// binary is not present or not executable.
func TestRulesValidatedByAnalyzer(t *testing.T) {
	bin := filepath.Join("..", "..", "reference", "sink-php")
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		t.Skipf("reference sink-php binary not available at %s", bin)
	}
	help, err := exec.Command(bin, "rules", "--help").CombinedOutput()
	if err != nil {
		t.Fatalf("rules --help: %v\n%s", err, help)
	}
	if !strings.Contains(string(help), "validate") {
		t.Skipf("reference sink-php has no validate subcommand:\n%s", help)
	}
	pack, err := Rules([]Fact{
		holdingFact("clean_input", "lib.php", 2),
		holdingFact("Acme\\Cleaner::escapeHtml", "helper.php", 4),
	})
	if err != nil {
		t.Fatalf("Rules: %v", err)
	}
	dir := t.TempDir()
	packDir := filepath.Join(dir, "rules")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("creating pack directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "crisol.yaml"), pack, 0o644); err != nil {
		t.Fatalf("writing pack: %v", err)
	}
	out, err := exec.Command(bin, "rules", "validate", packDir).CombinedOutput()
	if err != nil {
		t.Fatalf("rules validate failed: %v\n%s", err, out)
	}
}
