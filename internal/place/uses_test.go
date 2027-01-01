/*
 * @file uses_test.go
 * @brief Tests of the search of the points that write what a function returns.
 * @author Santiago Caicedo
 */

package place

import (
	"fmt"
	"slices"
	"testing"
)

// TestUses checks which points of a page are found and with which place.
func TestUses(t *testing.T) {
	src := `<!doctype html><html><body>
<p><?= esc($a) ?></p>
<a title="<?php echo esc($b); ?>">x</a>
<input value=<?= \esc($c) ?>>
<script>var d = <?= esc($d) ?>; var e = '<?php echo Text::js($e) ?>';</script>
<p><?= esc('always the same') ?></p>
<p><?= wrap(esc($f)) ?> <?= $esc($g) ?> <?= $o->esc($h) ?></p>
<?php
// echo esc($i);
$x = "echo esc($i)";
echo '<b class="' . esc($j) . '">';
if ($m) print esc($m);
?>
<a href="<?= esc($n) ?>">y</a>
`
	var got []string
	for _, u := range Uses([]byte(src), []string{"esc", "Text::js"}, Options{}) {
		got = append(got, fmt.Sprintf("%d %s %s", u.Line, u.Function, u.Place))
	}
	want := []string{
		"2 esc html-body",
		"3 esc attr-double",
		"4 esc attr-unquoted",
		"5 esc script-value",
		"5 Text::js script-single",
		"11 esc attr-double",
		"12 esc html-body",
	}
	if !slices.Equal(got, want) {
		t.Errorf("uses:\n%q\nwant:\n%q", got, want)
	}
	// A file that does not start the page, and a function.
	got = nil
	for _, u := range Uses([]byte("<?= esc($a) ?><p title='<?= esc($b) ?>'><?php\nfunction f($c) {\n echo esc($c), '<i title=\"', esc($c), '\">';\n echo '<i title=\"' . esc($c) . '\">'; }"), []string{"esc"}, Options{}) {
		got = append(got, fmt.Sprintf("%d %s", u.Line, u.Place))
	}
	if want := []string{"1 attr-single", "4 attr-double"}; !slices.Equal(got, want) {
		t.Errorf("uses in a fragment: %q, want %q", got, want)
	}
	// A method of an object, whatever the object is called.
	got = nil
	for _, u := range Uses([]byte(`<!doctype html><html><body><?= $this->text->e($a) ?><p title="<?= $t->E($b) ?>"><?= $t->e('x') ?><?= $t->e($c)->d() ?><?= $t->ee($c) ?><?= e($c) ?>`), []string{"->e"}, Options{}) {
		got = append(got, string(u.Place))
	}
	if want := []string{"html-body", "attr-double"}; !slices.Equal(got, want) {
		t.Errorf("uses of a method: %q, want %q", got, want)
	}
	if got := Uses([]byte(`<b <?= esc($a) ?>`), []string{"esc"}, Options{}); len(got) != 0 {
		t.Errorf("uses in a tag: %v", got)
	}
}
