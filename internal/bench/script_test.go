/*
 * @file script_test.go
 * @brief Tests for Script and Parse functions.
 * @author Santiago Caicedo
 */

package bench

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestScriptBasic(t *testing.T) {
	job := Job{
		Prelude: "",
		Source:  "function clean_input($x) { return htmlspecialchars($x, ENT_QUOTES, 'UTF-8'); }",
		Call:    "clean_input($x)",
		Inputs:  []string{"<script>", "hello", "&quot;"},
	}
	script := Script(job)

	// Check that the script contains the embedded inputs
	if !strings.Contains(script, "json_decode(base64_decode") {
		t.Error("script missing inputs decoding")
	}
	// Check that the call is present
	if !strings.Contains(script, "clean_input($x)") {
		t.Error("script missing call")
	}
	// Check that the output format is correct
	if !strings.Contains(script, "base64_encode($__crisol_res)") {
		t.Error("script missing result encoding")
	}
	if !strings.Contains(script, "base64_encode($__crisol_err)") {
		t.Error("script missing error encoding")
	}
	// Check shutdown handler
	if !strings.Contains(script, "register_shutdown_function") {
		t.Error("script missing shutdown handler")
	}
	// Check #done line
	if !strings.Contains(script, "#done") {
		t.Error("script missing #done")
	}
}

func TestScriptWithPrelude(t *testing.T) {
	job := Job{
		Prelude: "define('CONSTANT', 'value');",
		Source:  "function f($x) { return $x; }",
		Call:    "f($x)",
		Inputs:  []string{"test"},
	}
	script := Script(job)
	if !strings.Contains(script, "define('CONSTANT', 'value');") {
		t.Error("prelude not included")
	}
}

func TestScriptWithSource(t *testing.T) {
	job := Job{
		Source: "function myfunc($x) { return strtoupper($x); }",
		Call:   "myfunc($x)",
		Inputs: []string{"abc"},
	}
	script := Script(job)
	if !strings.Contains(script, "function myfunc($x) { return strtoupper($x); }") {
		t.Error("source not included")
	}
}

func TestParseBasic(t *testing.T) {
	// Simulate output for 3 inputs:
	// 0: success "hello"
	// 1: error "boom"
	// 2: success "world"
	val0 := base64.StdEncoding.EncodeToString([]byte("hello"))
	val2 := base64.StdEncoding.EncodeToString([]byte("world"))
	err1 := base64.StdEncoding.EncodeToString([]byte("boom"))
	empty := base64.StdEncoding.EncodeToString([]byte(""))

	stdout := []byte(
		"0\t" + val0 + "\t" + empty + "\n" +
			"1\t" + empty + "\t" + err1 + "\n" +
			"2\t" + val2 + "\t" + empty + "\n" +
			"#done 3\n",
	)

	result, err := Parse(stdout, 3)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(result.Outputs) != 3 {
		t.Fatalf("Outputs length = %d, want 3", len(result.Outputs))
	}
	if result.Outputs[0].Value != "hello" || result.Outputs[0].Err != "" {
		t.Errorf("output[0] = %+v, want Value=hello Err=''", result.Outputs[0])
	}
	if result.Outputs[1].Value != "" || result.Outputs[1].Err != "boom" {
		t.Errorf("output[1] = %+v, want Value='' Err=boom", result.Outputs[1])
	}
	if result.Outputs[2].Value != "world" || result.Outputs[2].Err != "" {
		t.Errorf("output[2] = %+v, want Value=world Err=''", result.Outputs[2])
	}
	if result.Fatal != "" {
		t.Errorf("Fatal = %q, want empty", result.Fatal)
	}
}

func TestParseWithFatal(t *testing.T) {
	// Script died at input 1
	errMsg := base64.StdEncoding.EncodeToString([]byte("memory exhausted"))
	stdout := []byte(
		"0\t" + base64.StdEncoding.EncodeToString([]byte("ok")) + "\t" + base64.StdEncoding.EncodeToString([]byte("")) + "\n" +
			"#fatal 1\t" + errMsg + "\n",
	)

	result, err := Parse(stdout, 3)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if result.Outputs[0].Value != "ok" {
		t.Errorf("output[0] = %+v", result.Outputs[0])
	}
	if result.Outputs[1].Err != "memory exhausted" {
		t.Errorf("output[1].Err = %q, want 'memory exhausted'", result.Outputs[1].Err)
	}
	if result.Outputs[2].Err != "not run" {
		t.Errorf("output[2].Err = %q, want 'not run'", result.Outputs[2].Err)
	}
	if !strings.Contains(result.Fatal, "script died at input 1") {
		t.Errorf("Fatal = %q, want to mention input 1", result.Fatal)
	}
}

func TestParseNotRunDefaults(t *testing.T) {
	// Empty output - all inputs should be "not run"
	result, err := Parse([]byte(""), 2)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if result.Outputs[0].Err != "not run" {
		t.Errorf("output[0].Err = %q, want 'not run'", result.Outputs[0].Err)
	}
	if result.Outputs[1].Err != "not run" {
		t.Errorf("output[1].Err = %q, want 'not run'", result.Outputs[1].Err)
	}
	if result.Fatal != fatalUnfinished {
		t.Errorf("Fatal = %q, want %q", result.Fatal, fatalUnfinished)
	}
}

// TestParseUnfinished: output that stops before the last line is a run that
// did not finish, whatever it holds.
func TestParseUnfinished(t *testing.T) {
	line := "0\t" + base64.StdEncoding.EncodeToString([]byte("ok")) + "\t\n"
	for name, stdout := range map[string]string{"empty": "", "cut": line, "noise": "PHP says something\n"} {
		result, err := Parse([]byte(stdout), 2)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.Fatal != fatalUnfinished {
			t.Errorf("%s: Fatal = %q, want %q", name, result.Fatal, fatalUnfinished)
		}
	}
}

// TestScriptLimits checks that the program bounds each call and each result,
// and watches what the code reads.
func TestScriptLimits(t *testing.T) {
	script := Script(Job{Call: "f($x)", Inputs: []string{"a"}})
	for _, want := range []string{"set_time_limit(10)", "> 1048576", "result too long", "set_error_handler", MissingPrefix} {
		if !strings.Contains(script, want) {
			t.Errorf("the script lacks %q", want)
		}
	}
	if strings.Contains(script, "@SECONDS@") || strings.Contains(script, "@MISSING@") || strings.Contains(script, "@MAXRESULT@") {
		t.Error("the script keeps a placeholder")
	}
}

func TestScriptNonStringResult(t *testing.T) {
	job := Job{
		Source: "function returnsArray($x) { return [1,2,3]; }",
		Call:   "returnsArray($x)",
		Inputs: []string{"test"},
	}
	script := Script(job)
	// The script should check for array and object without __toString
	if !strings.Contains(script, "is_array") {
		t.Error("script missing array check")
	}
	if !strings.Contains(script, "method_exists") {
		t.Error("script missing __toString check")
	}
	if !strings.Contains(script, "non-string result") {
		t.Error("script missing non-string result error")
	}
}

func TestParseErrorEmptyResult(t *testing.T) {
	// When error is present, result should be empty
	errMsg := base64.StdEncoding.EncodeToString([]byte("exception"))
	stdout := []byte(
		"0\t" + base64.StdEncoding.EncodeToString([]byte("ignored")) + "\t" + errMsg + "\n" +
			"#done 1\n",
	)

	result, err := Parse(stdout, 1)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	// Value should be empty when error is present (the script sets result='' on error)
	if result.Outputs[0].Value != "" {
		t.Errorf("output[0].Value = %q, want empty when error present", result.Outputs[0].Value)
	}
	if result.Outputs[0].Err != "exception" {
		t.Errorf("output[0].Err = %q, want 'exception'", result.Outputs[0].Err)
	}
}
