/*
 * @file value_test.go
 * @brief Tests of the place where a whole JavaScript value is written.
 * @author Santiago Caicedo
 */

package place

import "testing"

// TestScriptValue checks where a value is the whole of an expression of a
// script, and that anything else in the code of a script stays unknown.
func TestScriptValue(t *testing.T) {
	runCases(t, []detectCase{
		{"assignment", `<script>var a = <?= $x ?>;</script>`, ScriptValue},
		{"closed by the script", "<script>var a = <?= $x ?>\n</script>", ScriptValue},
		{"argument", `<script>f(1, <?= $x ?>);</script>`, ScriptValue},
		{"two arguments", `<script>f(<?= $x ?>, <?= @$y ?>)</script>`, ScriptValue},
		{"property", `<script>var a = {b: <?= $x ?>};</script>`, ScriptValue},
		{"element", `<script>var a = [<?= $x ?>];</script>`, ScriptValue},
		{"return", `<script>function f() { return <?= $x ?>; }</script>`, ScriptValue},
		{"echo with a semicolon", `<script>var a = <?php echo $x; ?>;</script>`, ScriptValue},
		{"joined in the echo", `<?php echo '<script>var a = ' . $x . ';</script>'; ?>`, ScriptValue},
		{"two in the echo", `<?php echo "<script>f(" . $x . ", " . $y . ");</script>"; ?>`, ScriptValue},
		{"the next echo ends it", `<script><?php @echo 'var a = ' . $x; echo ";\n"; ?></script>`, ScriptValue},
		{"in a heredoc", "<?php echo <<<A\n<script>var a = {$x};</script>\nA;\n", ScriptValue},

		{"before an operator", `<script>var a = <?= $x ?> + 1;</script>`, Unknown},
		{"after an operator", `<script>var a = 1 + <?= $x ?>;</script>`, Unknown},
		{"the line goes on", "<script>var a = <?= $x ?>\n + b;</script>", Unknown},
		{"called", `<script>var a = <?= $x ?>(1);</script>`, Unknown},
		{"part of a name", `<script>var a<?= $x ?> = 1;</script>`, Unknown},
		{"start of the code", `<script><?= $x ?>;</script>`, Unknown},
		{"a statement", `<script>f(); <?= $x ?>;</script>`, Unknown},
		{"two values together", `<script>var a = <?= @$x ?><?= $y ?>;</script>`, Unknown},
		{"second of two together", `<script>var a = <?= $y ?><?= $x ?>;</script>`, Unknown},
		{"joined to another value", `<script>var a = <?= $x . $y ?>;</script>`, Unknown},
		{"followed by code", `<script>var a = <?php @echo $x; f(); ?>;</script>`, Unknown},
		{"followed by a condition", `<script>var a = <?php @echo $x; if ($b) echo '+1'; ?>;</script>`, Unknown},
		{"followed by the value of another echo", `<script>var a = <?php @echo $x; echo $y; ?>;</script>`, Unknown},
		{"end of the file", `<script>var a = <?= $x ?>`, Unknown},
		{"in a comment", `<script>// a = <?= $x ?>;</script>`, Unknown},
		{"in a template string", "<script>var a = `<?= $x ?>`;</script>", Unknown},
		{"in a handler", `<p onclick="f(<?= $x ?>);">`, Unknown},
		{"data and not code", `<script type="text/template">a = <?= $x ?>;</script>`, Unknown},
		{"in a string", `<script>var a = "<?= $x ?>";</script>`, ScriptDouble},
	})
}
