/*
 * @file constants_test.go
 * @brief Tests of the constants of a project that hold one literal value.
 * @author Santiago Caicedo
 */

package deps

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLiteralConstantsKinds tells the literal values from what is not one.
func TestLiteralConstantsKinds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want []Constant // nil when nothing must come out
	}{
		{
			"integer with define",
			"<?php\ndefine('LIMIT', 10);\n",
			[]Constant{{Name: "LIMIT", Code: "defined('LIMIT') || define('LIMIT', 10);", Line: 2}},
		},
		{
			"negative integer",
			"<?php\ndefine('OFFSET', -3);\n",
			[]Constant{{Name: "OFFSET", Code: "defined('OFFSET') || define('OFFSET', -3);", Line: 2}},
		},
		{
			"float",
			"<?php\ndefine('RATE', 0.75);\n",
			[]Constant{{Name: "RATE", Code: "defined('RATE') || define('RATE', 0.75);", Line: 2}},
		},
		{
			"true with capital",
			"<?php\ndefine('DEBUG', TRUE);\n",
			[]Constant{{Name: "DEBUG", Code: "defined('DEBUG') || define('DEBUG', TRUE);", Line: 2}},
		},
		{
			"false",
			"<?php\ndefine('STRICT', false);\n",
			[]Constant{{Name: "STRICT", Code: "defined('STRICT') || define('STRICT', false);", Line: 2}},
		},
		{
			"null",
			"<?php\ndefine('FALLBACK', null);\n",
			[]Constant{{Name: "FALLBACK", Code: "defined('FALLBACK') || define('FALLBACK', null);", Line: 2}},
		},
		{
			"single-quoted string",
			"<?php\ndefine('GREETING', 'hello');\n",
			[]Constant{{Name: "GREETING", Code: "defined('GREETING') || define('GREETING', 'hello');", Line: 2}},
		},
		{
			"double-quoted string without variable",
			"<?php\ndefine('SCHEME', \"https://\");\n",
			[]Constant{{Name: "SCHEME", Code: "defined('SCHEME') || define('SCHEME', \"https://\");", Line: 2}},
		},
		{
			"top-level const",
			"<?php\nconst ENT_FLAGS = ENT_QUOTES | ENT_SUBSTITUTE;\n",
			[]Constant{{Name: "ENT_FLAGS", Code: "defined('ENT_FLAGS') || define('ENT_FLAGS', ENT_QUOTES | ENT_SUBSTITUTE);", Line: 2}},
		},
		{
			"const with one flag",
			"<?php\nconst MODE = JSON_HEX_TAG;\n",
			[]Constant{{Name: "MODE", Code: "defined('MODE') || define('MODE', JSON_HEX_TAG);", Line: 2}},
		},
		{
			"flags joined with integers",
			"<?php\ndefine('FILTERS', FILTER_FLAG_ENCODE_LOW | 8);\n",
			[]Constant{{Name: "FILTERS", Code: "defined('FILTERS') || define('FILTERS', FILTER_FLAG_ENCODE_LOW | 8);", Line: 2}},
		},
		{"call is not a literal", "<?php\ndefine('X', time());\n", nil},
		{"another constant alone is not a literal", "<?php\ndefine('X', OTHER);\n", nil},
		{"concatenation is not a literal", "<?php\ndefine('X', 'a' . 'b');\n", nil},
		{"array is not a literal", "<?php\ndefine('X', [1, 2]);\n", nil},
		{"double-quoted string with variable is not a literal", "<?php\ndefine('X', \"hi $name\");\n", nil},
		{"variable is not a literal", "<?php\ndefine('X', $v);\n", nil},
		{"arithmetic is not a literal", "<?php\ndefine('X', 1 + 2);\n", nil},
		{"const inside a class is left out", "<?php\nclass C {\n    const X = 1;\n}\n", nil},
		{"const of a name that is not a word is left out", "<?php\nconst 1 = 2;\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := literalConstants(c.src)
			if len(got) != len(c.want) {
				t.Fatalf("got %d constants %v, want %d", len(got), got, len(c.want))
			}
			for i, want := range c.want {
				if got[i].Name != want.Name || got[i].Code != want.Code || got[i].Line != want.Line {
					t.Errorf("got %+v, want %+v", got[i], want)
				}
			}
		})
	}
}

// TestLiteralConstantsIgnoresTexts: a define or const written inside a
// comment or a string is not a definition.
func TestLiteralConstantsIgnoresTexts(t *testing.T) {
	t.Parallel()
	src := `<?php
// define('IN_COMMENT', 1);
/* const IN_BLOCK = 2; */
$s = "define('IN_STRING', 3)";
define('REAL', 4);
`
	got := literalConstants(src)
	if len(got) != 1 || got[0].Name != "REAL" || got[0].Code != "defined('REAL') || define('REAL', 4);" {
		t.Fatalf("got %v, want only REAL", got)
	}
}

// writeProject writes the files of a small project under a directory.
func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestConstantAgreement: the constant is served when every definition of the
// project outside the tests holds the same literal, and refused otherwise.
func TestConstantAgreement(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files map[string]string
		want  bool
		code  string
	}{
		{
			"one definition",
			map[string]string{"lib.php": "<?php\ndefine('ON', 1);\n"},
			true, "defined('ON') || define('ON', 1);",
		},
		{
			"two equal values",
			map[string]string{
				"a.php": "<?php\ndefine('ON', 1);\n",
				"b.php": "<?php\nconst ON = 1;\n",
			},
			true, "defined('ON') || define('ON', 1);",
		},
		{
			"two different values",
			map[string]string{
				"a.php": "<?php\ndefine('ON', 1);\n",
				"b.php": "<?php\ndefine('ON', 2);\n",
			},
			false, "",
		},
		{
			"one definition that is not a literal",
			map[string]string{
				"a.php": "<?php\ndefine('ON', 1);\n",
				"b.php": "<?php\ndefine('ON', get_flags());\n",
			},
			false, "",
		},
		{
			"definition only in the tests",
			map[string]string{"tests/lib.php": "<?php\ndefine('ON', 1);\n"},
			false, "",
		},
		{
			"definition outside the tests with a different one in the tests",
			map[string]string{
				"lib.php":       "<?php\ndefine('ON', 1);\n",
				"tests/lib.php": "<?php\ndefine('ON', 9);\n",
			},
			true, "defined('ON') || define('ON', 1);",
		},
		{
			"unknown constant",
			map[string]string{"lib.php": "<?php\ndefine('OTHER', 1);\n"},
			false, "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			idx, err := Index(writeProject(t, c.files))
			if err != nil {
				t.Fatal(err)
			}
			got, ok := idx.Constant("ON")
			if ok != c.want {
				t.Fatalf("Constant gives %v with %+v, want %v", ok, got, c.want)
			}
			if ok && got.Code != c.code {
				t.Errorf("code %q, want %q", got.Code, c.code)
			}
		})
	}
}

// TestConstantIsCaseSensitive: PHP constants are case-sensitive, so ON and
// on are different names.
func TestConstantIsCaseSensitive(t *testing.T) {
	t.Parallel()
	idx, err := Index(writeProject(t, map[string]string{"lib.php": "<?php\ndefine('on', 1);\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := idx.Constant("ON"); ok {
		t.Error("ON was served for the definition of on")
	}
	if got, ok := idx.Constant("on"); !ok || got.Code != "defined('on') || define('on', 1);" {
		t.Errorf("on: got %+v ok %v", got, ok)
	}
}
