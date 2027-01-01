/*
 * @file jobs_test.go
 * @brief Checks that testing several functions at once gives the same result.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/llm"
)

// slowFirstRunner answers later the earlier a function was declared, so that
// the last candidates end first, and keeps how many ran at the same time.
type slowFirstRunner struct{ now, most atomic.Int32 }

// Run waits, then returns the inputs with every special character removed.
func (r *slowFirstRunner) Run(ctx context.Context, job bench.Job) (bench.Result, error) {
	n := r.now.Add(1)
	defer r.now.Add(-1)
	for m := r.most.Load(); n > m && !r.most.CompareAndSwap(m, n); m = r.most.Load() {
	}
	var k int
	fmt.Sscanf(job.Call, "f%d(", &k)
	time.Sleep(time.Duration(6-k) * 10 * time.Millisecond)
	outputs := make([]bench.Output, len(job.Inputs))
	for i := range outputs {
		outputs[i].Value = fmt.Sprint("x", len(job.Inputs[i]))
	}
	return bench.Result{Outputs: outputs}, nil
}

// calledName finds the name of the function in the prompt.
var calledName = regexp.MustCompile(`function (f\d)\(`)

// echoCallModel says that the function in the prompt escapes HTML. It keeps
// nothing, so that many calls at the same time are safe.
type echoCallModel struct{}

// Chat answers with the call of the function that the prompt shows.
func (echoCallModel) Chat(_ context.Context, msgs []llm.Message) (string, error) {
	name := calledName.FindStringSubmatch(msgs[0].Content)[1]
	return fmt.Sprintf(`{"class": "html-escaper", "call": "%s($x)", "reason": "filters"}`, name), nil
}

// TestRunJobsKeepOrder runs six functions one by one and four at a time: the
// outcomes, the log and the facts must be the same.
func TestRunJobsKeepOrder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	lib, html := "<?php\n", "<!doctype html><html><body>\n"
	var cands []engine.Candidate
	for i := range 6 {
		lib += fmt.Sprintf("function f%d($x) { return preg_replace('/\\W/', '', $x); }\n", i)
		html += fmt.Sprintf("<?php echo f%d($_GET['a']); ?>\n", i)
		cands = append(cands, engine.Candidate{
			Function: fmt.Sprint("f", i),
			Declared: engine.Declared{Path: "lib.php", StartLine: i + 2, EndLine: i + 2},
			Findings: []engine.Finding{{RuleID: "php/reflected-xss", Path: "page.php", Line: i + 2, Column: 7, Params: []int{0}, Fingerprint: fmt.Sprint(i)}},
		})
	}
	for name, text := range map[string]string{"lib.php": lib, "page.php": html} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(jobs int) (Result, string, string, int32) {
		runner, log, out := &slowFirstRunner{}, &bytes.Buffer{}, t.TempDir()
		res, err := Run(context.Background(), Config{
			Root: root, OutDir: out, Jobs: jobs, Log: log, Runner: runner,
			Scanner: &fakeScanner{report: engine.Report{Version: 1, Findings: 6, Candidates: cands}},
			Model:   echoCallModel{},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res, log.String(), out, runner.most.Load()
	}
	one, oneLog, _, oneMost := run(1)
	four, fourLog, _, fourMost := run(4)
	if oneMost != 1 || fourMost < 2 || fourMost > 4 {
		t.Errorf("at the same time: %d with one job, %d with four", oneMost, fourMost)
	}
	if len(one.Outcomes) != 6 || !reflect.DeepEqual(one.Outcomes, four.Outcomes) {
		t.Errorf("outcomes differ:\n%+v\n%+v", one.Outcomes, four.Outcomes)
	}
	if oneLog != fourLog {
		t.Errorf("logs differ:\n%s\n%s", oneLog, fourLog)
	}
}
