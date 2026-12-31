/*
 * @file code_test.go
 * @brief Tests of CodeOnly.
 * @author Santiago Caicedo
 */

package deps

import (
	"slices"
	"strings"
	"testing"
)

// TestCodeOnly: comments and the text of strings are removed, and the code
// around them stays.
func TestCodeOnly(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string // words left, in order
	}{
		{"line comment", "a // $_GET\nb", []string{"a", "b"}},
		{"hash comment", "a # $_GET\nb", []string{"a", "b"}},
		{"block comment", "a /* $_GET\n */ b", []string{"a", "b"}},
		{"unterminated comment", "a /* $_GET", []string{"a"}},
		{"single quotes", `a '$_GET it\'s' b`, []string{"a", "b"}},
		{"double quotes", `a "global \$no {$_SESSION['u']} $name" b`, []string{"a", "$_SESSION", "$name", "b"}},
		{"unterminated string", `a "$x`, []string{"a", "$x"}},
		{"heredoc", "a <<<T\n it's; {$_GET['q']};\nTX\n  T;\nb $_ENV", []string{"a", "$_GET", ";", "b", "$_ENV"}},
		{"nowdoc", "a <<<'T'\n$_GET;\nT\n. b", []string{"a", ".", "b"}},
	}
	for _, c := range cases {
		if got := strings.Fields(CodeOnly(c.src)); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
