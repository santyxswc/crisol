/*
 * @file judge_test.go
 * @brief Tests of what the test says about functions that it cannot judge.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/place"
	"github.com/santyxswc/crisol/internal/propose"
)

// runActing runs the whole sequence on one function that behaves like act and
// that the model calls a defence of the given class.
func runActing(t *testing.T, class string, act func(string) string) (Outcome, Result) {
	t.Helper()
	return runConfig(t, actingConfig(t, class, act))
}

// actingConfig writes the project of runActing and returns its configuration.
func actingConfig(t *testing.T, class string, act func(string) string) Config {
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
	return cfg
}

// runConfig runs a configuration that has one candidate and returns its outcome.
func runConfig(t *testing.T, cfg Config) (Outcome, Result) {
	t.Helper()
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
		"own tag": {"html-escaper", func(s string) string { return "<b>" + html.EscapeString(s) + "</b>" }},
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

// jsonWith returns what json_encode does with a text, and then replaces what
// the pairs say, as the flags of json_encode do.
func jsonWith(pairs ...string) func(string) string {
	flags := strings.NewReplacer(pairs...)
	return func(s string) string {
		if !utf8.ValidString(s) {
			return ""
		}
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		if err := e.Encode(s); err != nil {
			return ""
		}
		return flags.Replace(strings.TrimSuffix(b.String(), "\n"))
	}
}

// TestWholeValue checks the functions that write a JavaScript value with its
// quotes, which are judged where a value goes and not inside a string.
func TestWholeValue(t *testing.T) {
	t.Parallel()
	const inScript = "<!doctype html><html><body><script>var a = <?php\necho clean_input($_GET['x']);\n?>;</script>"
	const nowhere = "<?php\necho clean_input($_GET['x']);\n"
	for name, c := range map[string]struct {
		class, page     string
		act             func(string) string
		status, purpose string
		output          string // what the breaking output contains
		fix             bool   // whether a repair is tried
	}{
		"hex tag":           {"js-escaper", inScript, jsonWith("<", `\u003C`, ">", `\u003E`), "resists", "holds", "", false},
		"hex tag, no place": {"js-escaper", nowhere, jsonWith("<", `\u003C`, ">", `\u003E`), StatusUnplaced, "holds", "", false},
		"plain":             {"js-escaper", inScript, jsonWith("/", `\/`), "broken", "partial", "<!--<script>", true},
		"unescaped slashes": {"js-escaper", nowhere, jsonWith(), StatusUnplaced, "fails", "</script>", true},
		"strings, no code":  {"js-escaper", nowhere, strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`, "</", `<\/`, "\n", `\n`, "\r", `\r`, "\u2028", " ", "\u2029", " ").Replace, StatusUnplaced, "partial", "+alert(1)+", true},
		"html escaper":      {"html-escaper", inScript, html.EscapeString, "broken", "holds", "+alert(1)+", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := actingConfig(t, c.class, c.act)
			if err := os.WriteFile(filepath.Join(cfg.Root, "page.php"), []byte(c.page), 0o600); err != nil {
				t.Fatal(err)
			}
			o, _ := runConfig(t, cfg)
			if got := Purpose(o).Purpose; o.Status != c.status || got != c.purpose || (o.Fix != nil) != c.fix || o.Rule {
				t.Errorf("status %q, purpose %q, fix %v, rule %v", o.Status, got, o.Fix, o.Rule)
			}
			for _, v := range o.Places {
				if v.Place == "script-value" && (v.Resists != (c.output == "") || !strings.Contains(v.Output, c.output)) {
					t.Errorf("verdict %+v", v)
				}
			}
		})
	}
}

// TestSameValue checks that two ways to write one value are no change for the
// people who see the page.
func TestSameValue(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{`"5 < 6"`, `"5 \u003C 6"`, true},
		{`{"a":[1]}`, `{ "a": [1] }`, true},
		{`"5 < 6"`, `"5  6"`, false},
		{`5 < 6`, `5 \u003C 6`, false},
	} {
		if got := sameValue(tt.a, tt.b, false); got != tt.want {
			t.Errorf("sameValue(%s, %s) = %v", tt.a, tt.b, got)
		}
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
		return strings.Map(func(r rune) rune {
			if r < ' ' || r > '~' {
				return -1
			}
			return r
		}, s)
	})
	if got := Purpose(o).Purpose; got != "other" {
		t.Errorf("only ASCII: purpose %q", got)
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

// runConfirming is runActing with the answer that the model gives when it is
// asked again what the function was written for.
func runConfirming(t *testing.T, second string, echo string, act func(string) string) (Outcome, Result) {
	t.Helper()
	cfg := actingConfig(t, "html-escaper", act)
	cfg.Model.(*fakeModel).confirmResp = second
	if echo != "" {
		if err := os.WriteFile(filepath.Join(cfg.Root, "page.php"), []byte(echo), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return runConfig(t, cfg)
}

// TestSecondReadingDecidesDoubt checks that a function is called a failed
// defence only when the two readings of the model agree that it is one.
func TestSecondReadingDecidesDoubt(t *testing.T) {
	t.Parallel()
	weak := func(s string) string { return strings.ReplaceAll(s, "<script>", "") }
	nowhere := "<?php\necho page(clean_input($_GET['x']));\n"

	o, res := runConfirming(t, `{"why":"convert","reason":"it turns mail into text"}`, nowhere, weak)
	if got := Purpose(o).Purpose; got != "unclear" || o.Doubt != "it turns mail into text" || o.Fix != nil || o.Rule {
		t.Errorf("convert: purpose %q, outcome %+v", got, o)
	}
	if sum := Summarize(res); sum.Dudosas != 1 || sum.DefensasProbadas != 0 || sum.Fallan != 0 {
		t.Errorf("convert: summary %+v", sum)
	}

	o, _ = runConfirming(t, "no idea", nowhere, weak)
	if got := Purpose(o).Purpose; got != "unclear" {
		t.Errorf("unreadable: purpose %q", got)
	}

	o, _ = runConfirming(t, `{"why":"safe","reason":"it strips scripts"}`, nowhere, weak)
	if got := Purpose(o).Purpose; got != "fails" || o.Doubt != "" || o.Fix == nil {
		t.Errorf("safe: purpose %q, outcome %+v", got, o)
	}

	// Where the project writes the result and it breaks, the doubt about why
	// it was written changes nothing.
	o, res = runConfirming(t, `{"why":"format","reason":"looks"}`, "", weak)
	if got := Purpose(o); got.Purpose != "misused" || got.Verdict.Place != "html-body" || o.Status != "broken" || o.Fix == nil {
		t.Errorf("used: purpose %+v, outcome %+v", got, o)
	}
	if sum := Summarize(res); sum.MalUsadas != 1 || sum.Dudosas != 0 {
		t.Errorf("used: summary %+v", sum)
	}
}

// TestMarkupOnlyForSomeTexts checks the functions that escape well and then
// write tags of their own for a line break or an address.
func TestMarkupOnlyForSomeTexts(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(string) string{
		"line breaks": func(s string) string { return strings.ReplaceAll(html.EscapeString(s), "\n", "<br />\n") },
		"links": func(s string) string {
			return regexp.MustCompile(`https?://[^\s&]+`).ReplaceAllString(html.EscapeString(s), `<a href="$0">$0</a>`)
		},
	} {
		if o, _ := runActing(t, "html-escaper", act); o.Status != StatusWritesMarkup || o.Fix != nil || o.Rule {
			t.Errorf("%s: outcome %+v", name, o)
		}
	}
}

// TestEncodingCheckIsNotAnEscaper checks that a function that only touches
// texts that are not valid UTF-8 is not called a failed escaper.
func TestEncodingCheckIsNotAnEscaper(t *testing.T) {
	t.Parallel()
	inputs := []string{"word", "<script>", "a\xff<b>", "\xc0\xbcscript"}
	outputs := []bench.Output{{Value: "word"}, {Value: "<script>"}, {Value: ""}, {Value: ""}}
	if !onlyBlanks(inputs, outputs) {
		t.Error("a check of the encoding is taken for an escaper")
	}
	// A zero with a control character before it is a word: `?: ''` drops it.
	if !onlyBlanks(append(inputs, "\x000"), append(outputs, bench.Output{})) {
		t.Error("a function that loses a zero is taken for an escaper")
	}
	outputs[1].Value = "script"
	if onlyBlanks(inputs, outputs) {
		t.Error("a function that removes < is taken for one that does nothing")
	}
}

// TestBracketsAreNotMarkup checks that what only touches the marks of Markdown or
// of a forum is not called a failed escaper, while addslashes still is.
func TestBracketsAreNotMarkup(t *testing.T) {
	t.Parallel()
	inputs := []string{"<b>[x]</b>", `<i a="1">`, `\[`}
	for _, out := range [][]string{{`<b>\[x\]</b>`, `<i a="1">`}, {"<b>x</b>", `<i a="1">`}} {
		if !onlyBlanks(inputs, []bench.Output{{Value: out[0]}, {Value: out[1]}, {Value: `\\[`}}) {
			t.Errorf("%q is taken for an escaper", out)
		}
	}
	if onlyBlanks(inputs, []bench.Output{{Value: inputs[0]}, {Value: `<i a=\"1\">`}, {Value: `\[`}}) {
		t.Error("addslashes is taken for a function that does nothing")
	}
}

// TestShowing checks that the attack that a reader understands goes before the
// ones that only change the structure of the page or stop a script.
func TestShowing(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		place       place.Place
		better, out string
	}{
		{place.HTMLBody, "<script>alert(1)</script>", "<b>bold</b>"},
		{place.AttrDouble, `" onmouseover="alert(1)`, `a href="javascript:alert(1)"k/a`},
		{place.AttrSingle, `'&gt; autofocus onfocus='alert(1)`, `it's`},
		{place.AttrUnquoted, "x onmouseover=alert(1)", "a b"},
		{place.ScriptDouble, `";alert(1);//`, `\`},
		{place.ScriptSingle, `\`, "a\nb"},
		{place.ScriptSingle, `\\';alert(1)//`, `\';alert(1)//\`},
		{place.ScriptValue, "+alert(1)+x", "&lt;b&gt;"},
		{place.ScriptValue, "&lt;b&gt;", `"<!--<script>"`},
	} {
		if a, b := showing(tt.place, tt.better), showing(tt.place, tt.out); a <= b {
			t.Errorf("%s: %q shows %d and %q shows %d", tt.place, tt.better, a, tt.out, b)
		}
	}
}

// TestSameValueInString: two ways to write one JavaScript text are the same text.
func TestSameValueInString(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b     string
		inString bool
		want     bool
	}{
		{`"<"`, `"\u003C"`, false, true},
		{`it\'s\n`, `it\x27s\u000a`, true, true},
		{`it\'s`, `it\x27s`, false, false},
		{`a\\b`, `ab`, true, false},
		{`a\/b`, `a/b`, true, true},
		{`it\'s`, `its`, true, false},
	} {
		if got := sameValue(tt.a, tt.b, tt.inString); got != tt.want {
			t.Errorf("sameValue(%q, %q, %v) = %v", tt.a, tt.b, tt.inString, got)
		}
	}
}
