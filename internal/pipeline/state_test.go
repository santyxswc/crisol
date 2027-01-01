/*
 * @file state_test.go
 * @brief Tests of the functions that read values of the program.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"slices"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
)

// TestStateReads finds the reads of state in code, and nothing in comments,
// strings or names that only look like them.
func TestStateReads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		code string
		want []string
	}{
		{"global $config;", []string{"global"}},
		{"if ($a) GLOBAL $a, $b;", []string{"global"}},
		{"return $GLOBALS['x'];", []string{"$GLOBALS"}},
		{"return $_GET['a'] . $_POST['b'] . $_REQUEST['c'] . $_COOKIE['d'];", []string{"$_GET", "$_POST", "$_REQUEST", "$_COOKIE"}},
		{"return $_SESSION['a'] . $_SERVER['b'] . $_FILES['c'] . $_ENV['d'] . $_SERVER['e'];", []string{"$_SESSION", "$_SERVER", "$_FILES", "$_ENV"}},
		{"return static::$map . self :: $other;", []string{"static::$", "self::$"}},
		{"return ini_get('a') . \\getenv('B');", []string{"ini_get()", "getenv()"}},
		{"return $a ? constant($b) : DEFINED ('X');", []string{"constant()", "defined()"}},
		{`return "host {$_SERVER['HTTP_HOST']}";`, []string{"$_SERVER"}},
		{"$a = func_get_args(); static $cache; return self::clean($x);", nil},
		{"// global $a; $_GET\n# getenv('A')\n/* $GLOBALS */ return 'ini_get($_ENV)';", nil},
		{`return "\$_GET global \$x";`, nil},
		{"$this->constant($x); Html::defined($x); $global = 1; $isdefined($x); return my_getenv($x);", nil},
		{"public static function constant($x) { return $_GETTER . $x; }", nil},
	}
	for _, c := range cases {
		var got []string
		for _, r := range stateReads(c.code, "") {
			got = append(got, r.What)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("stateReads(%q) = %q, want %q", c.code, got, c.want)
		}
	}
}

// TestRunFunctionThatReadsState: it is neither run nor asked about, and gets
// no rule, verdict or repair.
func TestRunFunctionThatReadsState(t *testing.T) {
	t.Parallel()
	runner := &recordingRunner{runner: &fakeRunner{fake: &bench.Fake{Func: htmlEscapeQuotes}}}
	model := escaperModel("clean_input")
	o := runOne(t, Config{Runner: runner, Model: model, Repair: true},
		"function clean_input($x) {\n    global $charset;\n    return htmlspecialchars($x, ENT_QUOTES, $charset ?? $_ENV['C']);\n}")
	if o.Status != StatusNeedsState || o.Rule || o.Fix != nil || len(o.Places) != 0 {
		t.Errorf("status %q, rule %v, fix %v, places %v", o.Status, o.Rule, o.Fix, o.Places)
	}
	if want := []StateRead{{What: "global"}, {What: "$_ENV"}}; !slices.Equal(o.State, want) {
		t.Errorf("state = %v, want %v", o.State, want)
	}
	if !strings.Contains(o.Reason, "global, $_ENV") {
		t.Errorf("reason = %q, want what is read", o.Reason)
	}
	if len(runner.jobs) != 0 || model.describeCalls != 0 {
		t.Errorf("%d runs and %d calls to the model, want none", len(runner.jobs), model.describeCalls)
	}
}

// TestRunAddedPieceThatReadsState: a helper that reads state is not run,
// whether a function or a method, asked for by the probe or later.
func TestRunAddedPieceThatReadsState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, lib, missing, helper string
	}{
		{
			name:    "function",
			lib:     "function clean_input($x) {\n    return helper($x);\n}\nfunction helper($v) {\n    return $_SERVER['A'] . $v;\n}",
			missing: "Call to undefined function helper()",
			helper:  "helper",
		},
		{
			name: "method",
			lib: "class Helper {\n    public static function sanitize($x) {\n        return self::escape($x);\n    }\n" +
				"    public static function escape($v) {\n        return $_SERVER['A'] . $v;\n    }\n}",
			missing: "Call to undefined method Helper::escape()",
			helper:  "Helper::escape",
		},
	}
	for _, c := range cases {
		for _, probe := range []bool{true, false} {
			var runner bench.Runner = &lateRunner{missing: c.missing}
			if probe {
				runner = &sourceRunner{needs: "never there", missing: c.missing}
			}
			recorded := &recordingRunner{runner: runner}
			call := "clean_input"
			if c.name == "method" {
				call = "Helper::sanitize"
			}
			o := runOne(t, Config{Runner: recorded, Model: escaperModel(call)}, c.lib)
			if o.Status != StatusNeedsState || o.Rule {
				t.Errorf("%s: status %q, reason %q; want needs-state", c.name, o.Status, o.Reason)
			}
			if want := []StateRead{{What: "$_SERVER", In: c.helper}}; !slices.Equal(o.State, want) {
				t.Errorf("%s: state = %v, want %v", c.name, o.State, want)
			}
			for _, job := range recorded.jobs {
				if strings.Contains(job.Prelude+job.Source, "$_SERVER") {
					t.Errorf("%s: a helper that reads state was run", c.name)
				}
			}
		}
	}
}

// TestRepairRejectsAFixThatReadsState: a proposal that reads state is not run.
func TestRepairRejectsAFixThatReadsState(t *testing.T) {
	t.Parallel()
	runner := &recordingRunner{runner: &fakeRunner{fake: &bench.Fake{Func: func(s string) string { return s }}}}
	model := escaperModel("clean_input")
	model.fixResp = "function clean_input($x) {\n    global $charset;\n    return htmlspecialchars($x, ENT_QUOTES, $charset);\n}"
	o := runOne(t, Config{Runner: runner, Model: model, Repair: true}, "function clean_input($x) {\n    return $x;\n}")
	if o.Fix == nil || o.Fix.Accepted || !strings.Contains(o.Fix.Failure, "global") {
		t.Fatalf("fix = %+v, want it rejected for reading state", o.Fix)
	}
	for _, job := range runner.jobs {
		if strings.Contains(job.Source, "global") {
			t.Error("a fix that reads state was run")
		}
	}
}
