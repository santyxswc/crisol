/*
 * @file compare_test.go
 * @brief Tests of the compare command with a fake model: no container and no
 *        network.
 * @author Santiago Caicedo
 */

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
	"github.com/santyxswc/crisol/internal/pipeline"
)

// fakeChatter answers every call with the queued replies, in order.
type fakeChatter struct {
	replies []string
	calls   int
}

func (f *fakeChatter) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	f.calls++
	if len(f.replies) == 0 {
		return "broken", nil
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	return r, nil
}

// safeReply builds an answer with all nine keys set to true.
func safeReply() string {
	return `{"places": {"html-body": true, "attr-double": true, "attr-single": true, "attr-unquoted": true, "script-double": true, "script-single": true, "script-value": true, "handler-double": true, "handler-single": true}, "reason": "escapes"}`
}

// setupCompare writes a project with one function (source, without a
// trailing newline), a facts file for it, and returns the project dir, the
// facts path and the fact hash of the source.
func setupCompare(t *testing.T, source string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "project")
	file := filepath.Join(root, "util.php")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	fact := facts.Fact{
		Function:  "clean",
		Path:      "util.php",
		StartLine: 1,
		EndLine:   1,
		Class:     "html-escaper",
		Param:     0,
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: false, BrokenBy: `<img src=x onerror=alert(1)>`, Output: `<img src=x onerror=alert(1)>`},
			{Place: "attr-double", Resists: true},
		},
		Checked: time.Now(),
	}
	fact.SourceHash = facts.HashSource(source)
	factsPath := filepath.Join(dir, "facts.json")
	store := &facts.Store{Facts: []facts.Fact{fact}}
	if err := store.Save(factsPath); err != nil {
		t.Fatal(err)
	}
	return root, factsPath, fact.SourceHash
}

// TestCompareRunWritesReports checks the happy path: reports written, model
// name in the Markdown, the false-safe table with the attack, and the summary.
func TestCompareRunWritesReports(t *testing.T) {
	t.Parallel()
	root, factsPath, _ := setupCompare(t, "<?php function clean($x) { return strip_tags($x); }")
	model := &fakeChatter{replies: []string{safeReply()}}
	var out strings.Builder
	code := runCompare([]string{"-facts", factsPath, root}, &out, model)
	if code != 0 {
		t.Fatalf("exit = %d, out = %s", code, out.String())
	}
	md, err := os.ReadFile(filepath.Join(filepath.Dir(factsPath), "comparacion.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), "| clean |") {
		t.Error("false-safe table lacks the function")
	}
	if !strings.Contains(string(md), "Falso seguro") {
		t.Error("Markdown lacks the false-safe section")
	}
	if !strings.Contains(string(md), "batería no tenga el ataque") {
		t.Error("Markdown lacks the false-alarm note")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(factsPath), "comparacion.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"falseSafe": 1`) {
		t.Errorf("JSON lacks the false-safe count: %s", data)
	}
	if !strings.Contains(out.String(), "Falsos seguros: 1") {
		t.Errorf("summary lacks the count: %s", out.String())
	}
	if model.calls != 1 {
		t.Errorf("asked %d times, want 1", model.calls)
	}
}

// TestCompareRunReadsTheAudit checks that the functions that no alarm names,
// whose verdicts are in a file of their own, are compared too.
func TestCompareRunReadsTheAudit(t *testing.T) {
	t.Parallel()
	root, factsPath, _ := setupCompare(t, "<?php function clean($x) { return strip_tags($x); }")
	if err := os.Rename(factsPath, filepath.Join(filepath.Dir(factsPath), pipeline.AuditedFile)); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if code := runCompare([]string{"-facts", factsPath, root}, &out, &fakeChatter{replies: []string{safeReply()}}); code != 0 {
		t.Fatalf("exit = %d, out = %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Falsos seguros: 1") {
		t.Errorf("summary lacks the count: %s", out.String())
	}
}

// TestCompareRunOmitsChangedSource checks that a function whose source hash
// does not match the project is left out with a message.
func TestCompareRunOmitsChangedSource(t *testing.T) {
	t.Parallel()
	root, factsPath, _ := setupCompare(t, "<?php function clean($x) { return strip_tags($x); }")
	if err := os.WriteFile(filepath.Join(root, "util.php"), []byte("<?php function clean($x) { return $x; }"), 0o644); err != nil {
		t.Fatal(err)
	}
	model := &fakeChatter{replies: []string{safeReply()}}
	var out strings.Builder
	code := runCompare([]string{"-facts", factsPath, root}, &out, model)
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if model.calls != 0 {
		t.Errorf("asked the model %d times, want 0", model.calls)
	}
	if !strings.Contains(out.String(), "cambió") {
		t.Errorf("message about the changed source missing: %s", out.String())
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(factsPath), "comparacion.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"functions": 0`) {
		t.Errorf("JSON counts the omitted function: %s", data)
	}
}

// TestCompareRunRetriesOnBadAnswer checks that a bad answer is asked again
// once, and a second bad answer leaves the function out with a message.
func TestCompareRunRetriesOnBadAnswer(t *testing.T) {
	t.Parallel()
	root, factsPath, _ := setupCompare(t, "<?php function clean($x) { return strip_tags($x); }")
	model := &fakeChatter{replies: []string{
		`{"places": {"html-body": true}, "reason": "short"}`,
		`{"places": {"html-body": true}, "reason": "still short"}`,
	}}
	var out strings.Builder
	code := runCompare([]string{"-facts", factsPath, root}, &out, model)
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if model.calls != 2 {
		t.Errorf("asked %d times, want 2 (one retry)", model.calls)
	}
	if !strings.Contains(out.String(), "no dio una respuesta válida") {
		t.Errorf("message about the bad answer missing: %s", out.String())
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(factsPath), "comparacion.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"functions": 0`) {
		t.Errorf("JSON counts the failed function: %s", data)
	}
}

// TestCompareRunMissingFactsFlag checks that the command refuses to run
// without -facts.
func TestCompareRunMissingFactsFlag(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	if code := runCompare([]string{"."}, &out, &fakeChatter{}); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}
