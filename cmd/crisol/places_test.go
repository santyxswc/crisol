/*
 * @file places_test.go
 * @brief Tests of the places command.
 * @author Santiago Caicedo
 */

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/place"
)

// fakeAnalyzer writes a project of two pages and a program that reports
// findings in them the way the analyzer does, and returns both paths.
func fakeAnalyzer(t *testing.T) (bin, root string) {
	t.Helper()
	dir := t.TempDir()
	root = filepath.Join(dir, "project")
	report := `{"version": 1, "findings": 5, "candidates": [
{"function": "esc", "findings": [
{"ruleId": "php/reflected-xss", "path": "page.php", "line": 2, "column": 7, "fingerprint": "a"},
{"ruleId": "php/reflected-xss", "path": "page.php", "line": 2, "column": 7, "fingerprint": "b"},
{"ruleId": "php/reflected-xss", "path": "part.php", "line": 1, "column": 7, "fingerprint": "c"},
{"ruleId": "php/reflected-xss", "path": "part.php", "line": 2, "column": 7, "fingerprint": "d"},
{"ruleId": "php/sql-injection", "path": "page.php", "line": 9, "column": 1, "fingerprint": "e"}]},
{"function": "other", "findings": [
{"ruleId": "php/reflected-xss", "path": "page.php", "line": 2, "column": 7, "fingerprint": "a"}]}]}`
	bin = filepath.Join(dir, "analyzer")
	for path, content := range map[string]string{
		filepath.Join(root, "page.php"): "<!doctype html><html><body>\n<?php echo '<p title=\"' . esc($x) . '\">';\n",
		filepath.Join(root, "part.php"): "<?php echo esc($x); ?>\n<?php echo build(esc($x));\n",
		filepath.Join(dir, "report"):    report,
		bin:                             "#!/bin/sh\ncat ../report\nexit 1\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin, root
}

// TestPlaces: the table counts findings and positions, and says why a place
// is unknown.
func TestPlaces(t *testing.T) {
	bin, root := fakeAnalyzer(t)
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"attr-double 2 1", "unknown 2 2", "total 4 3", "nested 1 1 lo", "fragment 1 1 el"}},
		{[]string{"-fragments-in-body"}, []string{"html-body 1 1", "attr-double 2 1", "unknown 1 1", "nested 1 1 lo"}},
		{[]string{"-list", "nested"}, []string{"part.php:2:7"}},
		{[]string{"-list", "fragment"}, []string{"part.php:1:7"}},
	} {
		var out strings.Builder
		args := append([]string{"-sink-php", bin}, append(tt.args, root)...)
		if code := runPlaces(args, &out); code != 0 {
			t.Fatalf("%v: exit status %d", tt.args, code)
		}
		got := strings.Join(strings.Fields(out.String()), " ")
		for _, want := range tt.want {
			if !strings.Contains(got, want) {
				t.Errorf("%v: the output lacks %q:\n%s", tt.args, want, out.String())
			}
		}
		if len(tt.args) == 2 && strings.Count(out.String(), "\n") != 1 {
			t.Errorf("%v: want one position:\n%s", tt.args, out.String())
		}
	}
	if code := runPlaces([]string{"-sink-php", bin, "-list", "nothing", root}, &strings.Builder{}); code != 2 {
		t.Errorf("exit status %d with a reason that does not exist, want 2", code)
	}
}

// TestReasonsInSpanish: every reason has its text.
func TestReasonsInSpanish(t *testing.T) {
	for _, r := range place.Reasons() {
		if reasonSpanish[r] == "" {
			t.Errorf("the reason %s has no text", r)
		}
	}
}
