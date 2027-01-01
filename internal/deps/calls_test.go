/*
 * @file calls_test.go
 * @brief Tests of the count of the calls to each function of a project.
 * @author Santiago Caicedo
 */

package deps

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCalls checks that the calls are counted in the code and not in texts,
// comments, declarations or tests.
func TestCalls(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"lib.php":       "<?php\nfunction esc($x) { return trim($x); }\nclass T { static function &js($x) { return Esc($x); } }\n",
		"page.php":      "esc(1) <?= esc($a) ?> <?php // esc($b)\necho 'esc($c)' . T::js(esc($d)); $o->js($e);",
		"tests/one.php": "<?php esc(1); esc(2);",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := Index(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"esc": 3, `App\ESC`: 3, "T::js": 2, "trim": 1, "none": 0} {
		if got := idx.Calls(name); got != want {
			t.Errorf("Calls(%s) = %d, want %d", name, got, want)
		}
	}
}
