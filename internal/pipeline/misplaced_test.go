/*
 * @file misplaced_test.go
 * @brief Tests of the search of points that trust a defence where it breaks.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"html"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/propose"
)

// TestMisplaced checks that the points that write the result of a defence in a
// place where it breaks are listed, and no others.
func TestMisplaced(t *testing.T) {
	t.Parallel()
	const page = `<!doctype html><html><body>
<p title="<?= clean_input($a) ?>"><?= clean_input($b) ?></p>
<a onclick="f('<?= clean_input($c) ?>', '<?= clean_input($d) ?>')">x</a>
<a onclick="f('<?= clean_input($e) ?>')">x</a>
<input value=<?= clean_input($f) ?>>
<script>var g = <?= clean_input('fixed') ?>;</script>
<?= other($h) ?>
`
	files := map[string]string{
		"page.php": page, "vendor/page.php": page, "notes.txt": page,
		"b/view.phtml": `<!doctype html><html><body><script>var a = <?= clean_input($a) ?>;</script>`,
	}
	run := func(extra map[string]string, act func(string) string) Result {
		cfg := actingConfig(t, "html-escaper", act)
		for _, set := range []map[string]string{files, extra} {
			for name, text := range set {
				path := filepath.Join(cfg.Root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		_, res := runConfig(t, cfg)
		return res
	}

	inTests := map[string]string{"tests/stubs.php": "<?php\nfunction clean_input($x) {\n    return $x;\n}\n"}
	res := run(inTests, html.EscapeString)
	type row struct {
		path, place string
		lines       []int
	}
	want := []row{
		{"b/view.phtml", "script-value", []int{1}},
		{"page.php", "handler-single", []int{3, 4}},
		{"page.php", "attr-unquoted", []int{5}},
	}
	got := MisplacedRows(res)
	if len(got) != len(want) {
		t.Fatalf("rows = %+v", got)
	}
	for i, w := range want {
		g := got[i]
		if g.Path != w.path || g.Place != w.place || !slices.Equal(g.Lines, w.lines) || g.Function != "clean_input" || g.BrokenBy == "" || Advice(g.Place) == "" {
			t.Errorf("row %d = %+v, want %+v", i, g, w)
		}
	}
	if s := Summarize(res); s.UsosPorRevisar != 4 {
		t.Errorf("summary says %d points, want 4", s.UsosPorRevisar)
	}

	// A call to a name with two declarations may be to the one not tested.
	twice := map[string]string{"old.php": "<?php\nfunction clean_input($x) {\n    return $x;\n}\n"}
	if got := MisplacedRows(run(twice, html.EscapeString)); len(got) != 0 {
		t.Errorf("declared twice: %+v", got)
	}
	// What does nothing for a page is no defence to misplace.
	if got := MisplacedRows(run(nil, func(s string) string { return s })); len(got) != 0 {
		t.Errorf("not a defence: %+v", got)
	}
}

// TestMisplacedMethod checks that the calls to a tested method are followed on
// any object while only one class of the project has a method of that name.
func TestMisplacedMethod(t *testing.T) {
	t.Parallel()
	lib := "class Helper {\n    public function sanitize($x) {\n        return other($x);\n    }\n}"
	run := func(other string) []MisplacedRow {
		cfg := Config{
			Runner: &fakeRunner{fake: &bench.Fake{Func: html.EscapeString}},
			Model: &fakeModel{describeResp: propose.Description{
				Class: "html-escaper", Call: "Helper::sanitize($x)", Reason: "escapes"}},
		}
		res, _ := runObjectMethod(t, cfg, lib+"\n"+other)
		return MisplacedRows(res)
	}
	view := "function view($t, $a) { ?>\n<a onclick=\"f('<?= $t->helper->sanitize($a) ?>')\">x</a>\n<?php }"
	if got := run(view); len(got) != 1 || got[0].Place != "handler-single" || got[0].Function != "Helper::sanitize" {
		t.Errorf("only one class has the method: %+v", got)
	}
	if got := run(view + "\nclass Other { function sanitize($x) { return $x; } }"); len(got) != 0 {
		t.Errorf("two classes have the method: %+v", got)
	}
}
