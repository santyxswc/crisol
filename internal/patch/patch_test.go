/*
 * @file patch_test.go
 * @brief Tests the unified diff builder with exact expected patches.
 * @author Santiago Caicedo
 */

package patch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// apply parses a tiny subset of unified diff: one file, hunks with the
// marker "\ No newline at end of file". It returns the patched content.
func apply(old string, diff string) (string, error) {
	if !strings.HasPrefix(diff, "--- a/") {
		return "", errors.New("missing header")
	}
	lines := strings.Split(diff, "\n")
	// Drop the trailing empty element from the final newline.
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	i := 0
	if !strings.HasPrefix(lines[i], "--- ") {
		return "", errors.New("bad old header")
	}
	i++
	if !strings.HasPrefix(lines[i], "+++ ") {
		return "", errors.New("bad new header")
	}
	i++
	oldLines := strings.Split(strings.ReplaceAll(old, "\r\n", "\n"), "\n")
	if strings.HasSuffix(old, "\n") {
		oldLines = oldLines[:len(oldLines)-1]
	}
	var out []string
	pos := 0 // 0-based next old line to copy
	for i < len(lines) {
		line := lines[i]
		if !strings.HasPrefix(line, "@@ ") {
			return "", errors.New("unexpected line: " + line)
		}
		var oldStart, oldCount int
		if _, err := fmt.Sscanf(line, "@@ -%d,%d", &oldStart, &oldCount); err != nil {
			// "start" without ",count" means one line.
			if _, err2 := fmt.Sscanf(line, "@@ -%d ", &oldStart); err2 != nil {
				return "", errors.New("bad hunk header: " + line)
			}
			oldCount = 1
		}
		for pos < oldStart-1 && pos < len(oldLines) {
			out = append(out, oldLines[pos])
			pos++
		}
		i++
		for i < len(lines) && !strings.HasPrefix(lines[i], "@@ ") {
			l := lines[i]
			switch {
			case strings.HasPrefix(l, "\\ No newline at end of file"):
				i++
				continue
			case strings.HasPrefix(l, " "):
				out = append(out, l[1:])
				pos++
			case strings.HasPrefix(l, "-"):
				pos++
			case strings.HasPrefix(l, "+"):
				out = append(out, l[1:])
			default:
				return "", errors.New("bad diff line: " + l)
			}
			i++
		}
	}
	for pos < len(oldLines) {
		out = append(out, oldLines[pos])
		pos++
	}
	return strings.Join(out, "\n") + "\n", nil
}

func TestUnifiedTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		path      string
		old       string
		start     int
		end       int
		newSource string
		want      string
	}{
		{
			name: "one line changed in the middle",
			path: "src/lib.php",
			old: "line1\n" +
				"function clean($x) {\n" +
				"    return $x;\n" +
				"}\n" +
				"line5\n",
			start:     2,
			end:       4,
			newSource: "function clean($x) {\n    return htmlspecialchars($x);\n}",
			want: "--- a/src/lib.php\n" +
				"+++ b/src/lib.php\n" +
				"@@ -1,5 +1,5 @@\n" +
				" line1\n" +
				" function clean($x) {\n" +
				"-    return $x;\n" +
				"+    return htmlspecialchars($x);\n" +
				" }\n" +
				" line5\n",
		},
		{
			name:      "function at the start of the file",
			path:      "a.php",
			old:       "function f($x) {\n    return $x;\n}\nrest\n",
			start:     1,
			end:       3,
			newSource: "function f($x) {\n    return trim($x);\n}",
			want: "--- a/a.php\n" +
				"+++ b/a.php\n" +
				"@@ -1,4 +1,4 @@\n" +
				" function f($x) {\n" +
				"-    return $x;\n" +
				"+    return trim($x);\n" +
				" }\n" +
				" rest\n",
		},
		{
			name:      "function at the end of the file",
			path:      "a.php",
			old:       "first\nfunction g($x) {\n    return $x;\n}\n",
			start:     2,
			end:       4,
			newSource: "function g($x) {\n    return (int) $x;\n}",
			want: "--- a/a.php\n" +
				"+++ b/a.php\n" +
				"@@ -1,4 +1,4 @@\n" +
				" first\n" +
				" function g($x) {\n" +
				"-    return $x;\n" +
				"+    return (int) $x;\n" +
				" }\n",
		},
		{
			name:      "crlf file keeps the ending",
			path:      "a.php",
			old:       "a\r\nfunction h($x) {\r\n    return $x;\r\n}\r\nb\r\n",
			start:     2,
			end:       4,
			newSource: "function h($x) {\n    return strip_tags($x);\n}",
			want: "--- a/a.php\n" +
				"+++ b/a.php\n" +
				"@@ -1,5 +1,5 @@\n" +
				" a\r\n" +
				" function h($x) {\r\n" +
				"-    return $x;\r\n" +
				"+    return strip_tags($x);\r\n" +
				" }\r\n" +
				" b\r\n",
		},
		{
			name:      "no final newline in the old file",
			path:      "a.php",
			old:       "top\nfunction i($x) {\n    return $x;\n}",
			start:     2,
			end:       4,
			newSource: "function i($x) {\n    return urlencode($x);\n}",
			want: "--- a/a.php\n" +
				"+++ b/a.php\n" +
				"@@ -1,4 +1,4 @@\n" +
				" top\n" +
				" function i($x) {\n" +
				"-    return $x;\n" +
				"+    return urlencode($x);\n" +
				" }\n" +
				"\\ No newline at end of file\n",
		},
		{
			name:      "indented method keeps the indentation",
			path:      "src/C.php",
			old:       "class C {\n    function m($x) {\n        return $x;\n    }\n}\n",
			start:     2,
			end:       4,
			newSource: "function m($x) {\n    return nl2br($x);\n}",
			// The body line of the new source already has indentation, so
			// it is kept as it is.
			want: "--- a/src/C.php\n" +
				"+++ b/src/C.php\n" +
				"@@ -1,5 +1,5 @@\n" +
				" class C {\n" +
				"     function m($x) {\n" +
				"-        return $x;\n" +
				"+    return nl2br($x);\n" +
				"     }\n" +
				" }\n",
		},
		{
			name:      "new function shorter than the old one",
			path:      "a.php",
			old:       "function j($x) {\n    $a = 1;\n    $b = 2;\n    return $x . $a . $b;\n}\nend\n",
			start:     1,
			end:       5,
			newSource: "function j($x) {\n    return $x;\n}",
			want: "--- a/a.php\n" +
				"+++ b/a.php\n" +
				"@@ -1,6 +1,4 @@\n" +
				" function j($x) {\n" +
				"-    $a = 1;\n" +
				"-    $b = 2;\n" +
				"-    return $x . $a . $b;\n" +
				"+    return $x;\n" +
				" }\n" +
				" end\n",
		},
		{
			name:      "new function longer than the old one",
			path:      "a.php",
			old:       "start\nfunction k($x) {\n    return $x;\n}\nend\n",
			start:     2,
			end:       4,
			newSource: "function k($x) {\n    $y = trim($x);\n    return htmlspecialchars($y);\n}",
			want: "--- a/a.php\n" +
				"+++ b/a.php\n" +
				"@@ -1,5 +1,6 @@\n" +
				" start\n" +
				" function k($x) {\n" +
				"-    return $x;\n" +
				"+    $y = trim($x);\n" +
				"+    return htmlspecialchars($y);\n" +
				" }\n" +
				" end\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Unified(tt.path, []byte(tt.old), tt.start, tt.end, tt.newSource)
			if err != nil {
				t.Fatalf("Unified: %v", err)
			}
			if got != tt.want {
				t.Errorf("patch mismatch\nwant:\n%q\ngot:\n%q", tt.want, got)
			}
		})
	}
}

func TestUnifiedErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		old     string
		start   int
		end     int
		new     string
		wantErr string
	}{
		{
			name:    "identical source",
			old:     "function f($x) {\n    return $x;\n}\n",
			start:   1,
			end:     3,
			new:     "function f($x) {\n    return $x;\n}",
			wantErr: "nothing to change",
		},
		{
			name:    "range without function",
			old:     "one\ntwo\nthree\n",
			start:   1,
			end:     3,
			new:     "x",
			wantErr: "function declaration",
		},
		{
			name:    "end line out of range",
			old:     "function f($x) {\n}\n",
			start:   1,
			end:     9,
			new:     "function f($x) {\n}",
			wantErr: "out of range",
		},
		{
			name:    "start line below one",
			old:     "function f($x) {\n}\n",
			start:   0,
			end:     2,
			new:     "function f($x) {\n}",
			wantErr: "out of range",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Unified("a.php", []byte(tt.old), tt.start, tt.end, tt.new)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("want error with %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestUnifiedApplies(t *testing.T) {
	t.Parallel()
	old := "line1\nfunction clean($x) {\n    return $x;\n}\nline5\nline6\n"
	diff, err := Unified("src/lib.php", []byte(old), 2, 4,
		"function clean($x) {\n    return htmlspecialchars($x);\n}")
	if err != nil {
		t.Fatalf("Unified: %v", err)
	}
	got, err := apply(old, diff)
	if err != nil {
		t.Fatalf("applier: %v", err)
	}
	want := "line1\nfunction clean($x) {\n    return htmlspecialchars($x);\n}\nline5\nline6\n"
	if got != want {
		t.Errorf("applied file mismatch\nwant:\n%q\ngot:\n%q", want, got)
	}
}

// TestUnifiedAcceptedByTools applies patches of files that are hard to patch
// with the real tools and looks at the file they leave.
func TestUnifiedAcceptedByTools(t *testing.T) {
	t.Parallel()
	between := 12
	body := func(eol string, first, last string) string {
		lines := []string{"function f($x) {", first}
		for i := range between {
			lines = append(lines, fmt.Sprintf("    $a = %d;", i))
		}
		return strings.Join(append(lines, last, "}"), eol)
	}
	before, after := body("\n", "    $x = 1;", "    return $x;"), body("\n", "    $x = 2;", "    return h($x);")
	windows := strings.ReplaceAll(before, "\n", "\r\n")
	long := strings.Repeat("$line = 1;\n", 30000)
	cases := map[string]struct{ head, old, tail, want string }{
		"two places":                   {"<?php\n", before, "\nb();\n", after},
		"no final newline":             {"<?php\n", before, "", after},
		"text after, no final newline": {"<?php\n", before, "\nb();", after},
		"windows":                      {"<?php\r\n", windows, "\r\nb();\r\n", strings.ReplaceAll(after, "\n", "\r\n")},
		"mixed endings":                {"<?php\r\na();\n", before, "\nb();\r\n", after},
		"whole file":                   {"", before, "\n", after},
		"very long file":               {"<?php\n" + long, before, "\n" + long, after},
	}
	for between = range 9 {
		cases[fmt.Sprintf("%d lines between", between)] = struct{ head, old, tail, want string }{
			"<?php\n\n\n\n\n", body("\n", "    $x = 1;", "    return $x;"), "\n", body("\n", "    $x = 2;", "    return h($x);")}
	}
	for name, c := range cases {
		start := 1 + strings.Count(c.head, "\n")
		diff, err := Unified(`dir\a.php`, []byte(c.head+c.old+c.tail), start, start+strings.Count(c.old, "\n"), c.want)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, tool := range [][]string{{"git", "apply"}, {"patch", "-p1", "--binary", "-i"}} {
			if _, err := exec.LookPath(tool[0]); err != nil {
				continue
			}
			t.Run(name+" "+tool[0], func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				file, patchFile := filepath.Join(root, "dir", "a.php"), filepath.Join(t.TempDir(), "fix.patch")
				if err := os.Mkdir(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				for path, text := range map[string]string{file: c.head + c.old + c.tail, patchFile: diff} {
					if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.Command(tool[0], append(tool[1:], patchFile)...)
				cmd.Dir = root
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("rejected: %v\n%s", err, out)
				}
				got, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != c.head+c.want+c.tail {
					t.Errorf("the patched file is not the expected one (%d bytes)", len(got))
				}
			})
		}
	}
}

// TestUnifiedRefusesSharedLines checks that code that shares a line with the
// function is never lost.
func TestUnifiedRefusesSharedLines(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"if (!function_exists('f')) { function f($x) { return $x; } }",
		"$a = 1; function f($x) { return $x; }",
		"function f($x) { return $x; } f(1);",
	} {
		if diff, err := Unified("a.php", []byte(src+"\n"), 1, 1, "function f($x) { return 1; }"); err == nil {
			t.Errorf("%q: want an error, got %s", src, diff)
		}
	}
	if _, err := Unified("a.php", []byte("\tfinal public static function f($x) { return $x; }\n"), 1, 1, "final public static function f($x) { return 1; }"); err != nil {
		t.Errorf("method: %v", err)
	}
}
