/*
 * @file deps_test.go
 * @brief Tests for the dependency indexer.
 * @author Santiago Caicedo
 */

package deps

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexSimpleFunction(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
	if !strings.Contains(decls[0].Source, "clean_input") {
		t.Errorf("source missing function name: %q", decls[0].Source)
	}
	if !strings.Contains(decls[0].Source, "htmlspecialchars") {
		t.Errorf("source missing body: %q", decls[0].Source)
	}
	if decls[0].Path != filepath.Join(dir, "lib.php") {
		t.Errorf("path = %q, want %q", decls[0].Path, filepath.Join(dir, "lib.php"))
	}
}

func TestIndexFunctionExistsWrapper(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
if (!function_exists('clean_input')) {
    function clean_input($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
	if !strings.Contains(decls[0].Source, "clean_input") {
		t.Errorf("source missing function name: %q", decls[0].Source)
	}
}

func TestIndexBracesInStrings(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
function clean_input($x) {
    $s = "function fake() {"; // brace in string
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
	// Source should include the full function body including string content
	// Check that brace matching worked - source should end with the closing brace
	if !strings.HasSuffix(strings.TrimSpace(decls[0].Source), "}") {
		t.Errorf("source should end with closing brace: %q", decls[0].Source)
	}
}

func TestIndexHeredocWithFunction(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
function clean_input($x) {
    $s = <<<EOT
function fake() {
EOT;
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
	// Source should include the full function body including heredoc content
	if !strings.HasSuffix(strings.TrimSpace(decls[0].Source), "}") {
		t.Errorf("source should end with closing brace: %q", decls[0].Source)
	}
}

func TestIndexMethodNotIndexed(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
class Helper {
    function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Method should not be indexed
	decls := idx.Find("clean")
	if len(decls) != 0 {
		t.Errorf("method should not be indexed, got %d", len(decls))
	}

	// Top-level function should be indexed
	decls = idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 top-level function, got %d", len(decls))
	}
}

func TestIndexTwoDeclarationsSameName(t *testing.T) {
	dir := t.TempDir()
	content1 := `<?php
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	content2 := `<?php
function clean_input($x) {
    return strip_tags($x);
}
`
	if err := os.WriteFile(filepath.Join(dir, "a.php"), []byte(content1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.php"), []byte(content2), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 2 {
		t.Fatalf("expected 2 declarations, got %d", len(decls))
	}
}

func TestIndexTwoDeclarationsSameNameInOneFileUnderIf(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
if (!function_exists('clean_input')) {
    function clean_input($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
if (!function_exists('clean_input')) {
    function clean_input($x) {
        return strip_tags($x);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 2 {
		t.Fatalf("expected 2 declarations in one file under if, got %d", len(decls))
	}
}

func TestIndexTwoClassesSameShortNameDifferentNamespace(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
namespace App\Utils;
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
namespace Other\Utils;
class Helper {
    public static function clean($x) {
        return strip_tags($x);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Each class has one method
	helperMethods := idx.FindMethods("Helper", "clean")
	if len(helperMethods) != 2 {
		t.Fatalf("expected 2 Helper::clean methods (one per namespace), got %d", len(helperMethods))
	}
	foundHtmlspecialchars, foundStripTags := false, false
	for _, m := range helperMethods {
		if strings.Contains(m.Source, "htmlspecialchars") {
			foundHtmlspecialchars = true
		}
		if strings.Contains(m.Source, "strip_tags") {
			foundStripTags = true
		}
	}
	if !foundHtmlspecialchars || !foundStripTags {
		t.Errorf("missing expected method bodies")
	}

	// FindStaticMethod should return ambiguous error
	_, err = idx.FindStaticMethod("Helper", "clean")
	if err == nil {
		t.Error("FindStaticMethod should return error for multiple static methods")
	}
	if !errors.Is(err, ErrAmbiguous) {
		t.Errorf("expected ErrAmbiguous, got %v", err)
	}
}

func TestIndexCaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
function Clean_Input($x) {
    return $x;
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
	decls = idx.Find("CLEAN_INPUT")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
}

func TestIndexLeadingBackslash(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
function clean_input($x) {
    return $x;
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("\\clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration with leading backslash, got %d", len(decls))
	}
}

func TestIndexNamespaceFunction(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
namespace App\Utils;
function clean_input($x) {
    return htmlspecialchars($x, ENT_QUOTES);
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Should find by short name
	decls := idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 declaration, got %d", len(decls))
	}
}

func TestIndexInterfaceTraitEnumNotIndexed(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
interface I { function clean($x); }
trait T { function clean($x) { return $x; } }
enum E { case A; function clean($x) { return $x; } }
function clean_input($x) { return $x; }
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	decls := idx.Find("clean")
	if len(decls) != 0 {
		t.Errorf("interface/trait/enum methods should not be indexed, got %d", len(decls))
	}

	decls = idx.Find("clean_input")
	if len(decls) != 1 {
		t.Fatalf("expected 1 top-level function, got %d", len(decls))
	}
}

func TestIndexStaticMethod(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	methods := idx.FindMethods("Helper", "clean")
	if len(methods) != 1 {
		t.Fatalf("expected 1 static method, got %d", len(methods))
	}
	if !methods[0].Static {
		t.Errorf("method should be static")
	}
	if methods[0].Class != "Helper" {
		t.Errorf("class name = %q, want Helper", methods[0].Class)
	}
	if methods[0].Method != "clean" {
		t.Errorf("method name = %q, want clean", methods[0].Method)
	}
	if !strings.Contains(methods[0].Source, "htmlspecialchars") {
		t.Errorf("source missing body: %q", methods[0].Source)
	}

	// FindStaticMethod should return the static method
	decl, err := idx.FindStaticMethod("Helper", "clean")
	if err != nil {
		t.Fatalf("FindStaticMethod error: %v", err)
	}
	if !decl.Static {
		t.Errorf("FindStaticMethod should return static method")
	}
}

func TestIndexNonStaticMethod(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
class Helper {
    public function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	methods := idx.FindMethods("Helper", "clean")
	if len(methods) != 1 {
		t.Fatalf("expected 1 method, got %d", len(methods))
	}
	if methods[0].Static {
		t.Errorf("method should not be static")
	}

	// FindStaticMethod should not find non-static method
	_, err = idx.FindStaticMethod("Helper", "clean")
	if err == nil {
		t.Error("FindStaticMethod should not find non-static method")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestIndexTwoClassesSameMethod(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
class Other {
    public static function clean($x) {
        return strip_tags($x);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Should find both methods
	helperMethods := idx.FindMethods("Helper", "clean")
	if len(helperMethods) != 1 {
		t.Fatalf("expected 1 Helper::clean, got %d", len(helperMethods))
	}
	otherMethods := idx.FindMethods("Other", "clean")
	if len(otherMethods) != 1 {
		t.Fatalf("expected 1 Other::clean, got %d", len(otherMethods))
	}

	// FindStaticMethod should work for each
	helperDecl, err := idx.FindStaticMethod("Helper", "clean")
	if err != nil {
		t.Fatalf("FindStaticMethod Helper::clean error: %v", err)
	}
	if !strings.Contains(helperDecl.Source, "htmlspecialchars") {
		t.Errorf("Helper::clean source wrong: %q", helperDecl.Source)
	}

	otherDecl, err := idx.FindStaticMethod("Other", "clean")
	if err != nil {
		t.Fatalf("FindStaticMethod Other::clean error: %v", err)
	}
	if !strings.Contains(otherDecl.Source, "strip_tags") {
		t.Errorf("Other::clean source wrong: %q", otherDecl.Source)
	}
}

func TestIndexNamespacedClass(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
namespace App\Utils;
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Should find by short class name
	methods := idx.FindMethods("Helper", "clean")
	if len(methods) != 1 {
		t.Fatalf("expected 1 method, got %d", len(methods))
	}
	if methods[0].Class != "Helper" {
		t.Errorf("class name should be short name, got %q", methods[0].Class)
	}
}

func TestIndexTraitMethodIgnored(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
trait T {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
class Helper {
    use T;
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Trait methods should not be indexed
	methods := idx.FindMethods("T", "clean")
	if len(methods) != 0 {
		t.Errorf("trait methods should not be indexed, got %d", len(methods))
	}

	// Class using trait - the method is not directly declared in the class
	methods = idx.FindMethods("Helper", "clean")
	if len(methods) != 0 {
		t.Errorf("trait methods used in class should not be indexed, got %d", len(methods))
	}
}

// TestFindAllMethodsForShortClass returns methods from classes with the same
// short name in different namespaces.
func TestFindAllMethodsForShortClass(t *testing.T) {
	dir := t.TempDir()
	content := `<?php
namespace App\Utils;
class Helper {
    public static function clean($x) {
        return htmlspecialchars($x, ENT_QUOTES);
    }
}
namespace Other\Utils;
class Helper {
    public static function clean($x) {
        return strip_tags($x);
    }
}
class OtherHelper {
    public static function clean($x) {
        return $x;
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Should find both Helper::clean methods (different namespaces, same short class name)
	methods := idx.FindAllMethodsForShortClass("Helper", "clean")
	if len(methods) != 2 {
		t.Fatalf("expected 2 Helper::clean methods, got %d", len(methods))
	}
	foundHtmlspecialchars, foundStripTags := false, false
	for _, m := range methods {
		if strings.Contains(m.Source, "htmlspecialchars") {
			foundHtmlspecialchars = true
		}
		if strings.Contains(m.Source, "strip_tags") {
			foundStripTags = true
		}
	}
	if !foundHtmlspecialchars || !foundStripTags {
		t.Errorf("missing expected method bodies: htmlspecialchars=%v, strip_tags=%v", foundHtmlspecialchars, foundStripTags)
	}

	// Should not find OtherHelper::clean (different short class name)
	methods = idx.FindAllMethodsForShortClass("OtherHelper", "clean")
	if len(methods) != 1 {
		t.Fatalf("expected 1 OtherHelper::clean method, got %d", len(methods))
	}
	if !strings.Contains(methods[0].Source, "$x") {
		t.Errorf("unexpected source: %q", methods[0].Source)
	}
}

// TestReturnTypes: a function or a static method that declares the type of
// its result is indexed like any other.
func TestReturnTypes(t *testing.T) {
	dir := t.TempDir()
	src := `<?php
function plain($a) { return $a; }
function typed(mixed $a): string
{
    return (string) $a;
}
function nullable(?string $a): ?string { return $a; }
function union(int|string $a): int|string { return $a; }
class Html
{
    public static function clean(string $name): string
    {
        return trim($name);
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plain", "typed", "nullable", "union"} {
		if got := len(idx.Find(name)); got != 1 {
			t.Errorf("function %s: %d declarations, want 1", name, got)
		}
	}
	if _, err := idx.FindStaticMethod("Html", "clean"); err != nil {
		t.Errorf("static method Html::clean: %v", err)
	}
}

func TestDeclared(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	content := `<?php
function zeta($x) {
    return $x;
}
function alpha($x) {
    return htmlspecialchars($x);
}
class Util {
    public static function limpiar($x) {
        return strip_tags($x);
    }
    private function hidden($x) {
        return $x;
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "a.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// A second file so that the order by path can be checked.
	if err := os.WriteFile(filepath.Join(dir, "b.php"), []byte("<?php\nfunction b_func($x) {\n    return $x;\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}

	functions, methods := idx.Declared()
	gotFuncs := make([]string, 0, len(functions))
	for _, f := range functions {
		gotFuncs = append(gotFuncs, f.Name)
		if f.Decl.StartLine <= 0 || f.Decl.EndLine < f.Decl.StartLine {
			t.Errorf("%s: lines not filled: %d-%d", f.Name, f.Decl.StartLine, f.Decl.EndLine)
		}
		if !strings.Contains(f.Decl.Source, f.Name) {
			t.Errorf("%s: source does not carry the name: %q", f.Name, f.Decl.Source)
		}
	}
	// Order by path, line, name: a.php before b.php, zeta (line 2) before
	// alpha (line 6).
	wantFuncs := []string{"zeta", "alpha", "b_func"}
	if len(gotFuncs) != len(wantFuncs) {
		t.Fatalf("functions = %v, want %v", gotFuncs, wantFuncs)
	}
	for i, w := range wantFuncs {
		if gotFuncs[i] != w {
			t.Errorf("functions[%d] = %q, want %q", i, gotFuncs[i], w)
		}
	}

	gotMethods := make([]string, 0, len(methods))
	for _, m := range methods {
		gotMethods = append(gotMethods, m.Class+"::"+m.Method)
		if m.StartLine <= 0 || m.EndLine < m.StartLine {
			t.Errorf("%s::%s: lines not filled: %d-%d", m.Class, m.Method, m.StartLine, m.EndLine)
		}
	}
	// Both methods appear; the non-static one too: Declared lists them all.
	wantMethods := []string{"Util::limpiar", "Util::hidden"}
	if len(gotMethods) != len(wantMethods) {
		t.Fatalf("methods = %v, want %v", gotMethods, wantMethods)
	}
	for i, w := range wantMethods {
		if gotMethods[i] != w {
			t.Errorf("methods[%d] = %q, want %q", i, gotMethods[i], w)
		}
	}
}

func TestDeclaredLineNumbers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	content := "<?php\n// first line\nfunction clean_input($x) {\n    return htmlspecialchars($x);\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, err := Index(dir)
	if err != nil {
		t.Fatal(err)
	}
	functions, methods := idx.Declared()
	if len(functions) != 1 || len(methods) != 0 {
		t.Fatalf("functions = %d, methods = %d, want 1 and 0", len(functions), len(methods))
	}
	d := functions[0].Decl
	// The declaration starts on the line of "function" and ends on its "}".
	if d.StartLine != 3 || d.EndLine != 5 {
		t.Errorf("lines = %d-%d, want 3-5", d.StartLine, d.EndLine)
	}
	lines := strings.Split(content, "\n")
	if !strings.Contains(lines[d.StartLine-1], "function clean_input") {
		t.Errorf("line %d does not start the declaration: %q", d.StartLine, lines[d.StartLine-1])
	}
	if strings.TrimSpace(lines[d.EndLine-1]) != "}" {
		t.Errorf("line %d does not end the declaration: %q", d.EndLine, lines[d.EndLine-1])
	}
}
