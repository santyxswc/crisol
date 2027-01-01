/*
 * @file place_test.go
 * @brief Tests for place detection and templates
 * @author Santiago Caicedo
 */

package place

import (
	"strings"
	"testing"
)

func TestAll(t *testing.T) {
	places := All()
	expected := []Place{
		HTMLBody,
		AttrDouble,
		AttrSingle,
		AttrUnquoted,
		ScriptDouble,
		ScriptSingle,
		HandlerDouble,
		HandlerSingle,
		ScriptValue,
	}
	if len(places) != len(expected) {
		t.Fatalf("All() returned %d places, want %d", len(places), len(expected))
	}
	for i, p := range places {
		if p != expected[i] {
			t.Errorf("All()[%d] = %q, want %q", i, p, expected[i])
		}
	}
}

// TestTemplate checks the templates against the ones used by the measured
// reference: value holder with id="pre", attribute and handler places followed
// by a trailing paragraph with id="after", and the script places holding a
// JavaScript assignment.
func TestTemplate(t *testing.T) {
	tests := []struct {
		name   string
		place  Place
		prefix string
		suffix string
		hasID  bool
	}{
		{"HTMLBody", HTMLBody, `<div id="pre">`, `</div><p id="after">t</p>`, true},
		{"AttrDouble", AttrDouble, `<input id="pre" value="`, `"><p id="after">t</p>`, true},
		{"AttrSingle", AttrSingle, `<input id='pre' value='`, `'><p id="after">t</p>`, true},
		{"AttrUnquoted", AttrUnquoted, `<input id=pre value=`, `><p id="after">t</p>`, true},
		{"ScriptDouble", ScriptDouble, `<script>var a = "`, `";</script><p id="after">t</p>`, false},
		{"ScriptSingle", ScriptSingle, `<script>var a = '`, `';</script><p id="after">t</p>`, false},
		{"ScriptValue", ScriptValue, `<script>var a = `, `;</script><p id="after">t</p>`, false},
		{"HandlerDouble", HandlerDouble, `<button id='pre' onclick='f("`, `")'>x</button><p id="after">t</p>`, true},
		{"HandlerSingle", HandlerSingle, `<button id="pre" onclick="f('`, `')">x</button><p id="after">t</p>`, true},
		{"Unknown", Unknown, ``, ``, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prefix, suffix := tt.place.Template()
			if prefix != tt.prefix {
				t.Errorf("prefix = %q, want %q", prefix, tt.prefix)
			}
			if suffix != tt.suffix {
				t.Errorf("suffix = %q, want %q", suffix, tt.suffix)
			}
			if tt.hasID {
				if !strings.Contains(prefix, `id="pre"`) && !strings.Contains(prefix, `id='pre'`) && !strings.Contains(prefix, `id=pre`) {
					t.Errorf("prefix %q does not contain id=pre", prefix)
				}
			}
		})
	}
}

// findPos returns the 1-based line and column of the first occurrence of substr in s.
func findPos(s, substr string) (line, col int) {
	idx := strings.Index(s, substr)
	if idx == -1 {
		return -1, -1
	}
	line = 1
	col = 1
	for i := 0; i < idx; i++ {
		if s[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// checkFragment checks the place of a position in a source that does not
// start the document: with the option on, as part of a document, and with the
// option off, when it is not known.
func checkFragment(t *testing.T, src string, line, col int, want Place) {
	t.Helper()
	if got := DetectWith([]byte(src), line, col, Options{FragmentsInBody: true}); got != want {
		t.Errorf("DetectWith(%q, %d, %d) = %v, want %v", src, line, col, got, want)
	}
	document := "<!doctype html><html><body>\n" + src
	if got := Detect([]byte(document), line+1, col); got != want {
		t.Errorf("Detect(%q, %d, %d) = %v, want %v", document, line+1, col, got, want)
	}
	if got := Detect([]byte(src), line, col); got != Unknown {
		t.Errorf("Detect(%q, %d, %d) = %v, want %v", src, line, col, got, Unknown)
	}
}

func TestDetect(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		target   string // substring to find position of
		expected Place
	}{
		// HTML Body cases
		{
			name:     "HTML body - simple echo",
			src:      `<?php echo $name; ?>`,
			target:   `$name`,
			expected: HTMLBody,
		},
		{
			name:     "HTML body - short echo tag",
			src:      `<?= $name ?>`,
			target:   `$name`,
			expected: HTMLBody,
		},
		{
			name:     "HTML body - in div",
			src:      `<div><?php echo $x; ?></div>`,
			target:   `$x`,
			expected: HTMLBody,
		},
		{
			name:     "HTML body - multiple echoes before",
			src:      `<?php echo "hello"; echo $x; ?>`,
			target:   `$x`,
			expected: HTMLBody,
		},

		// AttrDouble cases
		{
			name:     "AttrDouble - simple",
			src:      `<input value="<?php echo $x; ?>">`,
			target:   `$x`,
			expected: AttrDouble,
		},
		{
			name:     "AttrDouble - with preceding string in same echo",
			src:      `<input value="<?php echo 'prefix' . $x; ?>">`,
			target:   `$x`,
			expected: AttrDouble,
		},

		// AttrSingle cases
		{
			name:     "AttrSingle - simple",
			src:      `<input value='<?php echo $x; ?>'>`,
			target:   `$x`,
			expected: AttrSingle,
		},
		{
			name:     "AttrSingle - with preceding string",
			src:      `<input value='<?php echo "prefix" . $x; ?>'>`,
			target:   `$x`,
			expected: AttrSingle,
		},

		// AttrUnquoted cases
		{
			name:     "AttrUnquoted - simple",
			src:      `<input value=<?php echo $x; ?>>`,
			target:   `$x`,
			expected: AttrUnquoted,
		},

		// ScriptDouble cases
		{
			name:     "ScriptDouble - simple",
			src:      `<script>var x = "<?php echo $v; ?>";</script>`,
			target:   `$v`,
			expected: ScriptDouble,
		},
		{
			name:     "ScriptDouble - with preceding string",
			src:      `<script>var x = "prefix<?php echo $v; ?>";</script>`,
			target:   `$v`,
			expected: ScriptDouble,
		},

		// ScriptSingle cases
		{
			name:     "ScriptSingle - simple",
			src:      `<script>var x = '<?php echo $v; ?>';</script>`,
			target:   `$v`,
			expected: ScriptSingle,
		},
		{
			name:     "ScriptSingle - with preceding string",
			src:      `<script>var x = 'prefix<?php echo $v; ?>';</script>`,
			target:   `$v`,
			expected: ScriptSingle,
		},

		// HandlerDouble cases (attribute single-quoted, JS string double-quoted)
		{
			name:     "HandlerDouble - simple",
			src:      `<button onclick='f("<?php echo $v; ?>")'>x</button>`,
			target:   `$v`,
			expected: HandlerDouble,
		},
		{
			name:     "HandlerDouble - with preceding string",
			src:      `<button onclick='f("prefix<?php echo $v; ?>")'>x</button>`,
			target:   `$v`,
			expected: HandlerDouble,
		},

		// HandlerSingle cases (attribute double-quoted, JS string single-quoted)
		{
			name:     "HandlerSingle - simple",
			src:      `<button onclick="f('<?php echo $v; ?>')">x</button>`,
			target:   `$v`,
			expected: HandlerSingle,
		},
		{
			name:     "HandlerSingle - with preceding string",
			src:      `<button onclick="f('prefix<?php echo $v; ?>')">x</button>`,
			target:   `$v`,
			expected: HandlerSingle,
		},

		// Unknown cases
		{
			name:     "Unknown - position beyond source",
			src:      `<?php echo $x; ?>`,
			target:   ``, // empty target means position beyond end
			expected: Unknown,
		},
		{
			name:     "Unknown - inside tag but not in attribute",
			src:      `<div <?php echo $x; ?>>`,
			target:   `$x`,
			expected: Unknown,
		},
		{
			name:     "Unknown - heredoc (dynamic)",
			src:      `<?php echo <<<EOT\n$x\nEOT; ?>`,
			target:   `$x`,
			expected: Unknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var line, col int
			if tt.target == "" {
				// Position beyond end of source
				line = 1
				col = len(tt.src) + 10
			} else {
				line, col = findPos(tt.src, tt.target)
				if line == -1 {
					t.Fatalf("target %q not found in source %q", tt.target, tt.src)
				}
			}
			checkFragment(t, tt.src, line, col, tt.expected)
		})
	}
}

func TestDetect_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		target   string
		expected Place
	}{
		{
			name:     "Position after newline in PHP tag",
			src:      "<?php\n echo $x; ?>",
			target:   `$x`,
			expected: HTMLBody,
		},
		{
			name:     "Multiple PHP blocks",
			src:      `<?php echo "a"; ?><?php echo $x; ?>`,
			target:   `$x`,
			expected: HTMLBody,
		},
		{
			name:     "Script tag with nested content",
			src:      `<script>\nvar x = "<?php echo $v; ?>";\n</script>`,
			target:   `$v`,
			expected: ScriptDouble,
		},
		{
			name:     "Handler with actual quotes in attribute",
			src:      `<button onclick='f("<?php echo $v; ?>")'>`,
			target:   `$v`,
			expected: HandlerDouble,
		},
		{
			name:     "PHP tag at start of line",
			src:      "<?php echo $x; ?>",
			target:   `$x`,
			expected: HTMLBody,
		},
		{
			name:     "AttrUnquoted with number",
			src:      `<input value=42<?php echo $x; ?>>`,
			target:   `$x`,
			expected: AttrUnquoted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, col := findPos(tt.src, tt.target)
			if line == -1 {
				t.Fatalf("target %q not found in source %q", tt.target, tt.src)
			}
			checkFragment(t, tt.src, line, col, tt.expected)
		})
	}
}
