/*
 * @file value_test.go
 * @brief Tests of the reader of literal JavaScript values.
 * @author Santiago Caicedo
 */

package oracle

import "testing"

// TestLiteralValue: only one whole literal value, quotes included, is
// accepted; code of any other kind is refused.
func TestLiteralValue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"double-quoted string", `"a"`, true},
		{"single-quoted string", `'a'`, true},
		{"escaped angle bracket", `"\u003c"`, true},
		{"escaped quote of the other kind", `"it's"`, true},
		{"escaped backslash", `"a\\"`, true},
		{"empty string", `""`, true},
		{"array", `[1,"b"]`, true},
		{"empty array", `[]`, true},
		{"object", `{"a":null}`, true},
		{"empty object", `{}`, true},
		{"negative number in an exponent", `-1.5e3`, true},
		{"number with a plus exponent", `1E+2`, true},
		{"blanks around", ` [ 1 , 2 ] `, true},
		{"nested", `{"a":[{"b":"c"},-2]}`, true},
		{"a call", `alert(1)`, false},
		{"a sum with a call", `"a"+alert(1)`, false},
		{"an identifier", `a`, false},
		{"an open string", `"a`, false},
		{"a dangling backslash", `"a\"`, false},
		{"code after the value", `"a";alert(1)//`, false},
		{"the end of the script in a string, which the page sees", `"</script><script>alert(1)</script>"`, true},
		{"empty text", ``, false},
		{"only blanks", `   `, false},
		{"a raw line break in a string", "\"a\nb\"", false},
		{"a raw line break in a single-quoted string", "'a\rb'", false},
		{"two values", `"a" "b"`, false},
		{"a comma after the value", `"a",`, false},
		{"a template string", "`a`", false},
		{"a comment", `/* x */ "a"`, false},
		{"a number without digits", `-`, false},
		{"a number with two points", `1.2.3`, false},
		{"an object with a bare key", `{a:1}`, false},
		{"an object without a colon", `{"a"}`, false},
		{"an unterminated array", `[1`, false},
		{"an object key that is not a string", `{1:2}`, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := literalValue(tt.in); got != tt.want {
				t.Errorf("literalValue(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// TestCheckScriptValue: a function that returns one whole literal value
// holds in the script-value place; anything that is not one value, or that
// closes the script, breaks it.
func TestCheckScriptValue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		output string
		broken bool
	}{
		{"a harmless word", "zqxj7", false}, // the name of nothing: it runs nothing
		{"nothing", "", false},
		{"a date", "2026-12-31", false},
		{"a tag without its signs", "img srcx onerroralert1", false},
		{"a call without parentheses", "+{valueOf:alert}", true},
		{"a comment", "a /*", true},
		{"a call", "alert(1)", true},
		{"a call between signs", "+alert(1)+x", true},
		{"a call with a template", "alert`1`", true},
		{"an assignment", "a=b", true},
		{"a tag in a string", `"<script>alert(1)<\/script>"`, false},
		{"a comment that hides the end of the script", `"<!--<script>"`, true},
		{"the same, escaped", `"\u003C!--\u003Cscript\u003E"`, false},
		{"a quoted string", `"zqxj7"`, false},
		{"a JSON object", `{"a":"b"}`, false},
		{"an escaped tag", `"\u003C/script\u003E"`, false},
		{"code after the value", `"a";alert(1)//`, true},
		{"a closing script", `"</script><script>alert(1)</script>"`, true},
		{"an open string", `"a`, true},
		{"an escaped quote that ends nothing", `"a\"`, true},
		{"a raw line break", "\"a\nb\"", true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v := Check("script-value", tt.output)
			if v.Broken != tt.broken {
				t.Errorf("Check(script-value, %q) broken = %v (%s), want %v", tt.output, v.Broken, v.Reason, tt.broken)
			}
		})
	}
}
