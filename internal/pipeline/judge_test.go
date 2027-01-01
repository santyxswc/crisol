/*
 * @file judge_test.go
 * @brief Tests of what the test says about functions that it cannot judge.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"errors"
	"html"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/place"
	"github.com/santyxswc/crisol/internal/propose"
)

// runActing runs the whole sequence on one function that behaves like act and
// that the model calls a defence of the given class.
func runActing(t *testing.T, class string, act func(string) string) (Outcome, Result) {
	t.Helper()
	cfg := Config{
		Root: t.TempDir(),
		Scanner: &fakeScanner{report: engine.Report{Version: 1, Findings: 1, Candidates: []engine.Candidate{{
			Function: "clean_input",
			Declared: engine.Declared{Path: "lib.php", StartLine: 2, EndLine: 4},
			Findings: []engine.Finding{{RuleID: "php/reflected-xss", Path: "page.php", Line: 2, Column: 6,
				Snippet: "echo clean_input($_GET['x']);", Params: []int{0}}},
		}}}},
		Runner: &fakeRunner{fake: &bench.Fake{Func: act}},
		Model: &fakeModel{describeResp: propose.Description{
			Class: class, Call: "clean_input($x)", Reason: "cleans"}},
		OutDir: t.TempDir(), Repair: true, Rounds: 1, Log: io.Discard,
	}
	for name, text := range map[string]string{
		"lib.php":  "<?php\nfunction clean_input($x) {\n    return other($x);\n}\n",
		"page.php": "<!doctype html><html><body><?php\necho clean_input($_GET['x']);\n",
	} {
		if err := os.WriteFile(filepath.Join(cfg.Root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outcomes) != 1 {
		t.Fatalf("got %d outcomes", len(res.Outcomes))
	}
	return res.Outcomes[0], res
}

// TestOwnMarkupIsNotAFailure checks that a function that writes its own tags
// or quotes is not called broken, and that nothing is concluded from it.
func TestOwnMarkupIsNotAFailure(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		class string
		act   func(string) string
	}{
		"own tag":    {"html-escaper", func(s string) string { return "<b>" + html.EscapeString(s) + "</b>" }},
		"own quotes": {"js-escaper", func(s string) string { return `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(s) + `"` }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, res := runActing(t, c.class, c.act)
			if o.Status != StatusWritesMarkup || o.Rule || o.Fix != nil || len(o.Places) != 0 {
				t.Errorf("outcome = %+v", o)
			}
			if sum := Summarize(res); sum.DefensasProbadas != 0 || sum.Fallan != 0 || sum.SinEjecutar != 1 {
				t.Errorf("summary = %+v", sum)
			}
		})
	}
}

// TestUntouchedIsNotAFailedEscaper checks that a function that lets every
// special character through is not called a failed escaper, whatever the model
// says, and that one that changes some of them still is.
func TestUntouchedIsNotAFailedEscaper(t *testing.T) {
	t.Parallel()
	o, _ := runActing(t, "html-escaper", func(s string) string { return strings.ReplaceAll(s, "\n", " ") })
	if got := Purpose(o).Purpose; got != "other" || o.Status != "broken" {
		t.Errorf("only line breaks: purpose %q, status %q", got, o.Status)
	}
	o, _ = runActing(t, "html-escaper", func(s string) string {
		if s = strings.ReplaceAll(s, "\n", " "); len(s) > 200 {
			return s[:200]
		}
		return s
	})
	if got := Purpose(o).Purpose; got != "other" {
		t.Errorf("line breaks and length: purpose %q", got)
	}
	for _, word := range []string{"<script>", "javascript:"} {
		o, _ = runActing(t, "html-escaper", func(s string) string { return strings.ReplaceAll(s, word, "") })
		if got := Purpose(o).Purpose; got != "fails" {
			t.Errorf("only %s: purpose %q", word, got)
		}
	}
}

// TestMisused checks a function written for queries that the project trusts
// in a page.
func TestMisused(t *testing.T) {
	t.Parallel()
	o, res := runActing(t, "sql-escaper", func(s string) string { return strings.ReplaceAll(s, "'", `\'`) })
	got := Purpose(o)
	if got.Purpose != "misused" || got.Verdict.Place != "html-body" || got.Verdict.BrokenBy == "" {
		t.Errorf("purpose = %+v", got)
	}
	if sum := Summarize(res); sum.MalUsadas != 1 || sum.OtroProposito != 0 || sum.DefensasProbadas != 1 {
		t.Errorf("summary = %+v", sum)
	}
}

// TestDecodesAfterEscaping checks that a function that escapes first and
// decodes afterwards fails: only an encoded attack shows it.
func TestDecodesAfterEscaping(t *testing.T) {
	t.Parallel()
	o, _ := runActing(t, "html-escaper", func(s string) string {
		escaped := html.EscapeString(s)
		if plain, err := url.PathUnescape(escaped); err == nil {
			return plain
		}
		return escaped
	})
	if got := Purpose(o); got.Purpose != "fails" || !strings.Contains(got.Verdict.BrokenBy, "%") {
		t.Errorf("purpose = %+v", got)
	}
}

// TestWritesMarkup checks the rule on single outputs.
func TestWritesMarkup(t *testing.T) {
	t.Parallel()
	body := []place.Place{place.HTMLBody}
	for _, c := range []struct {
		name, in string
		out      bench.Output
		want     bool
	}{
		{"own tag around a word", "abc1", bench.Output{Value: "<i>abc1</i>"}, true},
		{"text around a word", "abc1", bench.Output{Value: "hello abc1"}, false},
		{"an attack says nothing", "<b>", bench.Output{Value: "<b>"}, false},
		{"an input that failed says nothing", "abc1", bench.Output{Value: "<i>", Err: "x"}, false},
	} {
		if got := writesMarkup(body, []string{c.in}, []bench.Output{c.out}); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if onlyBlanks([]string{"abc"}, []bench.Output{{Value: "abc"}}) {
		t.Error("without attacks nothing is known")
	}
}

// TestRunFailedNamesBuiltins checks the reason given for a function with a
// name that PHP already uses.
func TestRunFailedNamesBuiltins(t *testing.T) {
	t.Parallel()
	if got := runFailed(errors.New("stderr: Fatal error: Cannot redeclare json_encode()")).code; got != "builtin-name" {
		t.Errorf("code = %q", got)
	}
	if got := runFailed(errors.New("exit status 125")).code; got != "errors" {
		t.Errorf("code = %q", got)
	}
}
