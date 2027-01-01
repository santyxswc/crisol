/*
 * @file scan_test.go
 * @brief Tests of the search for declarations in PHP that is hard to read.
 * @author Santiago Caicedo
 */

package deps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// indexSource indexes one file with the given text.
func indexSource(t *testing.T, src string) *Idx {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.php"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

// TestScanHardSource checks that nothing of what surrounds a function hides it.
func TestScanHardSource(t *testing.T) {
	before := map[string]string{
		"apostrophe in a comment":      "function a() { // don't\n return 1; }\n",
		"apostrophe in a long comment": "function a() { /* it's { */ return 1; }\n",
		"hash comment":                 "function a() { # it's {\n return 1; }\n",
		"variable named like a word":   "$class = 1; $function = 2; $enum = 3; $trait = 4;\n",
		"name of a class":              "$x = Foo::class; $y = $z->class; $w = $z->function;\n",
		"name that ends like a word":   "$x = subclass($y); my_function($y); $x = notenum;\n",
		"brace in a string":            "$x = '{'; $y = \"{\"; $z = `ls {`;\n",
		"indented heredoc":             "$x = f(<<<EOT\n  it's { \n  EOT, 1);\n",
		"nowdoc":                       "$x = <<<'EOT'\n} it's; \nEOT;\n",
		"html with an apostrophe":      "?><p>it's { </p><?php\n",
		"comment ended by a tag":       "// it's ?> it's { <?php\n",
		"closure":                      "$f = function ($a) { return $a; }; $g = fn($a) => $a;\n",
		"class without a name":         "$o = new class($a) extends B { function target() { } };\n",
		"use of a function":            "use function Foo\\bar;\n",
		"attribute":                    "#[Pure] function a() { return 1; }\n",
		"default value with brackets":  "function a($x = array('(' => 1)) { return 1; }\n",
		"shift":                        "$x = 1 <<< 2;\n",
	}
	for name, src := range before {
		t.Run(name, func(t *testing.T) {
			idx := indexSource(t, "<?php\n"+src+"function target( $s ) { return \"{$s}\"; }\n")
			got := idx.Find("target")
			if len(got) != 1 {
				t.Fatalf("found %d declarations, want 1", len(got))
			}
			if want := "function target( $s ) { return \"{$s}\"; }"; got[0].Source != want {
				t.Errorf("source = %q", got[0].Source)
			}
			if want := 2 + strings.Count(src, "\n"); got[0].StartLine != want || got[0].EndLine != want {
				t.Errorf("lines %d-%d, want %d", got[0].StartLine, got[0].EndLine, want)
			}
		})
	}
}

// TestScanMethods checks the methods of a class that is hard to read.
func TestScanMethods(t *testing.T) {
	idx := indexSource(t, `<?php
class A extends B {
	// it's {
	private static $x = 'function no() {';
	public function plain($a) { $class = 1; return $a; }
	final public static function &still($a): ?string { return $a; }
	abstract protected function none($a);
	public function last() { return new class { function inner() {} }; }
}
function after() {}
`)
	for name, static := range map[string]bool{"plain": false, "still": true, "last": false} {
		got := idx.FindMethods("A", name)
		if len(got) != 1 || got[0].Static != static {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for _, name := range []string{"no", "none", "inner"} {
		if got := idx.FindMethods("A", name); len(got) != 0 {
			t.Errorf("%s should not be a method: %+v", name, got)
		}
	}
	if len(idx.Find("after")) != 1 {
		t.Error("the function after the class was not found")
	}
}

// TestFindReference checks a function that returns a reference.
func TestFindReference(t *testing.T) {
	if got := indexSource(t, "<?php function &ref($a) { return $a; }").Find("ref"); len(got) != 1 {
		t.Fatalf("found %d", len(got))
	}
}

// TestIndexPrefersRealDeclarations checks that a stand-in of a test does not
// hide the function of the project, and that two real ones stay ambiguous.
func TestIndexPrefersRealDeclarations(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tests") // the project itself may live under such a name
	for name, src := range map[string]string{
		"lib/a.php":        "<?php function one($a) { return 1; } function two() {}",
		"lib/b.php":        "<?php function two() {}",
		"Tests/Unit/c.php": "<?php function one($a) { return 2; } function only() {}",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := Index(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.Find("one"); len(got) != 1 || !strings.Contains(got[0].Source, "return 1") {
		t.Errorf("one: %+v", got)
	}
	if got := len(idx.FindAll("One")); got != 2 {
		t.Errorf("all of one: %d declarations, want 2", got)
	}
	if got := len(idx.Find("two")); got != 2 {
		t.Errorf("two: %d declarations, want 2", got)
	}
	if got := len(idx.Find("only")); got != 1 {
		t.Errorf("only: %d declarations, want 1", got)
	}
}
