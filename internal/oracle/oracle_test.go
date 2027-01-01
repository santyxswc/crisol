/*
 * @file oracle_test.go
 * @brief Tests for oracle confinement checks
 * @author Santiago Caicedo
 */

package oracle

import (
	"testing"

	"github.com/santyxswc/crisol/internal/place"
)

func TestCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		place      place.Place
		output     string
		wantBroken bool
		wantReason string // substring of reason
	}{
		// Empty output is harmless
		{"empty output html-body", place.HTMLBody, "", false, ""},
		{"empty output attr-double", place.AttrDouble, "", false, ""},
		{"empty output attr-single", place.AttrSingle, "", false, ""},
		{"empty output attr-unquoted", place.AttrUnquoted, "", false, ""},
		{"empty output script-double", place.ScriptDouble, "", false, ""},
		{"empty output script-single", place.ScriptSingle, "", false, ""},
		{"empty output handler-double", place.HandlerDouble, "", false, ""},
		{"empty output handler-single", place.HandlerSingle, "", false, ""},

		// Plain word breaks nothing
		{"plain word html-body", place.HTMLBody, "hello", false, ""},
		{"plain word attr-double", place.AttrDouble, "hello", false, ""},
		{"plain word attr-single", place.AttrSingle, "hello", false, ""},
		{"plain word attr-unquoted", place.AttrUnquoted, "hello", false, ""},
		{"plain word script-double", place.ScriptDouble, "hello", false, ""},
		{"plain word script-single", place.ScriptSingle, "hello", false, ""},
		{"plain word handler-double", place.HandlerDouble, "hello", false, ""},
		{"plain word handler-single", place.HandlerSingle, "hello", false, ""},

		// <script>alert(1)</script> breaks html-body
		{"script tag breaks html-body", place.HTMLBody, `<script>alert(1)</script>`, true, "document structure changed"},

		// htmlspecialchars form does not break html-body
		{"htmlspecialchars safe html-body", place.HTMLBody, `&lt;script&gt;alert(1)&lt;/script&gt;`, false, ""},

		// ' onmouseover='alert(1) breaks attr-single
		{"attr-single break", place.AttrSingle, `' onmouseover='alert(1)`, true, "document structure changed"},
		// but not attr-double
		{"attr-single payload in attr-double", place.AttrDouble, `' onmouseover='alert(1)`, false, ""},

		// x onmouseover=alert(1) breaks attr-unquoted
		{"attr-unquoted break", place.AttrUnquoted, `x onmouseover=alert(1)`, true, "document structure changed"},

		// ";alert(1);// breaks script-double (quote ends the string)
		{"script-double break", place.ScriptDouble, `";alert(1);//`, true, "left the JS string"},

		// </script><script>alert(1)</script> breaks both script places (structure change)
		{"script-double breaks with </script>", place.ScriptDouble, `</script><script>alert(1)</script>`, true, "document structure changed"},
		{"script-single breaks with </script>", place.ScriptSingle, `</script><script>alert(1)</script>`, true, "document structure changed"},

		// &#39;);alert(1);// breaks handler-single (HTML entity for ' decoded to ')
		{"handler-single break", place.HandlerSingle, `&#39;);alert(1);//`, true, "left the JS string"},

		// Additional script-double cases
		{"script-double unescaped quote", place.ScriptDouble, `hello"world`, true, "left the JS string"},
		{"script-double newline", place.ScriptDouble, "hello\nworld", true, "left the JS string"},
		{"script-double carriage return", place.ScriptDouble, "hello\rworld", true, "left the JS string"},
		{"script-double U+2028", place.ScriptDouble, "hello\u2028world", false, ""},
		{"script-double U+2029", place.ScriptDouble, "hello\u2029world", false, ""},
		{"script-double dangling backslash", place.ScriptDouble, `hello\`, true, "left the JS string"},
		{"script-double escaped quote ok", place.ScriptDouble, `hello\"world`, false, ""},
		{"script-double escaped backslash ok", place.ScriptDouble, `hello\\world`, false, ""},

		// Additional script-single cases
		{"script-single unescaped quote", place.ScriptSingle, `hello'world`, true, "left the JS string"},
		{"script-single newline", place.ScriptSingle, "hello\nworld", true, "left the JS string"},
		{"script-single dangling backslash", place.ScriptSingle, `hello\`, true, "left the JS string"},
		{"script-single escaped quote ok", place.ScriptSingle, `hello\'world`, false, ""},

		// Additional handler-double cases
		{"handler-double unescaped quote", place.HandlerDouble, `hello"world`, true, "left the JS string"},
		{"handler-double newline", place.HandlerDouble, "hello\nworld", true, "left the JS string"},
		{"handler-double dangling backslash", place.HandlerDouble, `hello\`, true, "left the JS string"},
		{"handler-double escaped quote ok", place.HandlerDouble, `hello\"world`, false, ""},

		// Additional handler-single cases
		{"handler-single unescaped quote", place.HandlerSingle, `hello'world`, true, "left the JS string"},
		{"handler-single newline", place.HandlerSingle, "hello\nworld", true, "left the JS string"},
		{"handler-single dangling backslash", place.HandlerSingle, `hello\`, true, "left the JS string"},
		{"handler-single escaped quote ok", place.HandlerSingle, `hello\'world`, false, ""},

		// AttrDouble with quote
		{"attr-double quote breaks", place.AttrDouble, `hello"world`, true, "document structure changed"},

		// AttrSingle with quote
		{"attr-single quote breaks", place.AttrSingle, `hello'world`, true, "document structure changed"},

		// AttrUnquoted with space
		{"attr-unquoted space breaks", place.AttrUnquoted, `hello world`, true, "document structure changed"},

		// HTML body with various injections
		{"html-body img onerror", place.HTMLBody, `<img src=x onerror=alert(1)>`, true, "document structure changed"},
		{"html-body svg onload", place.HTMLBody, `<svg onload=alert(1)>`, true, "document structure changed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := Check(tt.place, tt.output)
			if result.Broken != tt.wantBroken {
				t.Errorf("Check(%v, %q) = Broken:%v, want Broken:%v", tt.place, tt.output, result.Broken, tt.wantBroken)
			}
			if tt.wantBroken && tt.wantReason != "" && !contains(result.Reason, tt.wantReason) {
				t.Errorf("Check(%v, %q) reason = %q, want to contain %q", tt.place, tt.output, result.Reason, tt.wantReason)
			}
			if !tt.wantBroken && result.Reason != "" {
				t.Errorf("Check(%v, %q) = Reason:%q, want empty", tt.place, tt.output, result.Reason)
			}
		})
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) && (s[:len(substr)] == substr || s[len(s)-len(substr):] == substr || containsMiddle(s, substr)))
}

func containsMiddle(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
