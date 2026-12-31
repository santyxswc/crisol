/*
 * @file detect_test.go
 * @brief Tests of what the detector knows of HTML, JavaScript and PHP, and of
 *        when it answers that the place is unknown.
 * @author Santiago Caicedo
 */

package place

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// detectCase is a piece of a page and the place of its output. The position
// is that of the mark `@`, which is taken out, or that of the last `echo` or
// `<?=` when there is no mark.
type detectCase struct {
	name string
	src  string
	want Place
}

// runCases checks the cases inside the body of a document.
func runCases(t *testing.T, cases []detectCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			src := "<!doctype html>\n<html><body>\n" + tt.src
			off := strings.Index(src, "@")
			if off >= 0 {
				src = src[:off] + src[off+1:]
			} else {
				off = max(strings.LastIndex(src, "echo"), strings.LastIndex(src, "<?="))
			}
			line, col := positionOf(src, off)
			if got := Detect([]byte(src), line, col); got != tt.want {
				t.Errorf("place of %q = %s, want %s", tt.src, got, tt.want)
			}
		})
	}
}

// positionOf returns the 1-based line and byte column of an offset.
func positionOf(src string, off int) (line, col int) {
	before := src[:off]
	return strings.Count(before, "\n") + 1, off - strings.LastIndex(before, "\n")
}

// TestDetectLiteralsBefore: a block before the position is transparent only
// when its literals cannot change the state of the page.
func TestDetectLiteralsBefore(t *testing.T) {
	runCases(t, []detectCase{
		{"text, tag in single quotes", `<?php echo '<script>'; ?><?= $x ?>`, Unknown},
		{"text, tag in double quotes", `<?php echo "<a title='"; ?><?= $x ?>`, Unknown},
		{"text, tag in a heredoc", "<?php echo <<<A\n<b>\nA;\n?><?= $x ?>", Unknown},
		{"text, tag in a nowdoc", "<?php echo <<<'A'\n<b>\n  A;\n?><?= $x ?>", Unknown},
		{"text, tag as an escape", `<?php echo "\x3cscript>"; ?><?= $x ?>`, Unknown},
		{"text, tag as an octal escape", `<?php echo "\74script>"; ?><?= $x ?>`, Unknown},
		{"text, tag as a code point", `<?php echo "\u{3c}script>"; ?><?= $x ?>`, Unknown},
		{"text, tag inside an interpolation", `<?php echo "{$f('<b>')}"; ?><?= $x ?>`, Unknown},
		{"text, the escape is not one in single quotes", `<?php echo '\x3cb>'; ?><?= $x ?>`, HTMLBody},
		{"text, harmless literals", `<?php echo 'a > b', "it's"; ?><?= $x ?>`, HTMLBody},
		{"text, harmless heredoc", "<?php echo <<<A\n\"hi\" {$b['A']}\nA;\n?><?= $x ?>", HTMLBody},
		{"text, tag only in a comment", `<?php /* '<b>' */ // "<b>" ?><?= $x ?>`, HTMLBody},
		{"text, a comparison is not a literal", `<?php if ($a < 3) { $b = 'c'; } ?><?= $x ?>`, HTMLBody},
		{"same block, earlier statement", `<?php echo '<script>'; echo $x; ?>`, Unknown},
		{"double quotes, the quote", `<p title="<?php echo '"'; ?><?= $x ?>">`, Unknown},
		{"double quotes, the other quote", `<p title="<?php echo "<'>"; ?><?= $x ?>">`, AttrDouble},
		{"single quotes, the quote", `<p title='<?php echo "'"; ?><?= $x ?>'>`, Unknown},
		{"single quotes, the quote escaped", `<p title='<?php echo 'it\'s'; ?><?= $x ?>'>`, Unknown},
		{"single quotes, the other quote", `<p title='<?php echo '"'; ?><?= $x ?>'>`, AttrSingle},
		{"handler, the other quote", `<p onclick="f('<?php echo '"'; ?><?= $x ?>')">`, Unknown},
		{"handler, the quote of the string", `<p onclick="f('<?php echo "'"; ?><?= $x ?>')">`, Unknown},
		{"handler, a backslash", `<p onclick="f('<?php echo '\\'; ?><?= $x ?>')">`, Unknown},
		{"handler, a quote as an entity", `<p onclick="f('<?php echo '&#39;'; ?><?= $x ?>')">`, Unknown},
		{"handler, harmless", `<p onclick="f('<?php echo 'a/b'; ?><?= $x ?>')">`, HandlerSingle},
		{"tag, a space", `<p <?php echo 'a b'; ?> title="<?= $x ?>">`, Unknown},
		{"tag, an equals sign", `<p <?php echo 'a='; ?> title="<?= $x ?>">`, Unknown},
		{"tag, a word", `<p <?php echo 'hidden'; ?> title="<?= $x ?>">`, AttrDouble},
		{"no quotes, a space", `<p class=a<?php echo ' '; ?><?= $x ?>>`, Unknown},
		{"no quotes, a backtick", "<p class=a<?php echo '`'; ?><?= $x ?>>", Unknown},
		{"no quotes, a word", `<p class=a<?php echo 'b'; ?><?= $x ?>>`, AttrUnquoted},
		{"script, a quote", `<script>var a = "<?php echo "'"; ?><?= $x ?>"</script>`, Unknown},
		{"script, a slash", `<script>var a = "<?php echo 'a/b'; ?><?= $x ?>"</script>`, Unknown},
		{"script, a line break", `<script>var a = "<?php echo "\n"; ?><?= $x ?>"</script>`, Unknown},
		{"script, a line break that is not one", `<script>var a = "<?php echo 'n'; ?><?= $x ?>"</script>`, ScriptDouble},
		{"script, a backtick after the string", "<script>var a = <?php echo '`'; ?>; var b = \"<?= $x ?>\"</script>", Unknown},
		{"comment, its end", `<!-- <?php echo '-->'; ?> --><?= $x ?>`, Unknown},
		{"comment, a word", `<!-- <?php echo 'a'; ?> --><?= $x ?>`, HTMLBody},
	})
}

// TestDetectEndOfBlock: the end of a PHP block is found as PHP does.
func TestDetectEndOfBlock(t *testing.T) {
	runCases(t, []detectCase{
		{"in single quotes", `<p title="<?php $a = '?>">'; ?>"><?= $x ?>`, Unknown},
		{"in single quotes, harmless", `<p title="<?php $a = '?>'; ?>"><?= $x ?>`, HTMLBody},
		{"in double quotes", `<p title='<?php $a = "?>"; ?>'><?= $x ?>`, HTMLBody},
		{"in a block comment", `<p title="<?php /* ?>"> */ ?><?= $x ?>">`, AttrDouble},
		{"in a line comment", `<p title="<?php // it's ?>"><?= $x ?>`, HTMLBody},
		{"in a hash comment", `<p title="<?php # it's ?>"><?= $x ?>`, HTMLBody},
		{"quote in a line comment", "<p title=\"<?php // it's\n ?>\"><?= $x ?>", HTMLBody},
		{"after an attribute", `<p title="<?php #[A('?>')] fn() => 1; ?>"><?= $x ?>`, HTMLBody},
		{"in an array key inside a string", `<p title='<?php $a = "{$b["?>"]}"; ?>'><?= $x ?>`, HTMLBody},
		{"in a heredoc", "<p title='<?php $a = <<<A\n?>\nA; ?>'><?= $x ?>", HTMLBody},
		{"in a command", "<p title='<?php $a = `?>`; ?>'><?= $x ?>", HTMLBody},
		{"short tag", `<p title="<? f(); ?>"><?= $x ?>`, HTMLBody},
		{"XML declaration", `<?xml version="1.0"?><?= $x ?>`, HTMLBody},
		{"string without an end", `<?php $a = 'b; ?><?= $x ?>`, Unknown},
		{"heredoc without an end", "<?php $a = <<<A\nb\n ?><?= $x ?>", Unknown},
		{"line break after the block is dropped", "<script>// <?php f(); ?>\nvar a = \"<?= $x ?>\"</script>", Unknown},
		{"second line break is not", "<script>// <?php f(); ?>\n\nvar a = \"<?= $x ?>\"</script>", ScriptDouble},
	})
}

// TestDetectStatement: the literals of the statement itself pass the same
// test, up to its end and no further.
func TestDetectStatement(t *testing.T) {
	runCases(t, []detectCase{
		{"tag before the data", `<?php echo '<b>' . esc($x); ?>`, Unknown},
		{"tag after the data", `<?php echo esc($x) . '</b>'; ?>`, Unknown},
		{"tag before the position", `<?php echo '<b>' . @esc($x); ?>`, Unknown},
		{"handler before the data", `<p <?php echo "onclick='" . f($x); ?>>`, Unknown},
		{"quote in an attribute", `<p title="<?php echo $x . '" id="'; ?>">`, Unknown},
		{"short echo", `<?= '<b>' . $x ?>`, Unknown},
		{"heredoc", "<?php echo <<<A\n<b>$x</b>\nA; ?>", Unknown},
		{"harmless literals", `<?php echo 'Name: ' . esc($_GET['n'] ?? ''); ?>`, HTMLBody},
		{"next statement", `<?php @echo $x; $b = '<b>'; ?>`, HTMLBody},
		{"no semicolon", `<?php echo $x ?><b>`, HTMLBody},
		{"semicolon in a closure", `<?php @echo g(function ($a) { f(); return '<b>'; }, $x); ?>`, Unknown},
		{"semicolon in a string", `<?php @echo ';' . $x . '<b>'; ?>`, Unknown},
		{"inside a block of code", `<?php if ($a) { @echo $x; } else { $b = '<'; } ?>`, HTMLBody},
	})
}

// TestDetectOutsidePHP: a position that is not in the code of a block has no
// place.
func TestDetectOutsidePHP(t *testing.T) {
	runCases(t, []detectCase{
		{"in the text", `<p>@text</p><?= $x ?>`, Unknown},
		{"in an attribute", `<p title="@a"><?= $x ?>`, Unknown},
		{"after the last block", `<?= $x ?><p>@text</p>`, Unknown},
		{"on the opening tag", `<@?php echo $x ?>`, Unknown},
		{"on the closing tag", `<?php echo $x ?@>`, Unknown},
		{"in a comment", `<?php /* @echo */ echo $x ?>`, Unknown},
		{"in a string", `<?php echo 'a@b' . $x ?>`, Unknown},
		{"on a short echo tag", `@<?= $x ?>`, HTMLBody},
		{"inside a short echo", `<?= @$x ?>`, HTMLBody},
	})
	src := []byte("<!doctype html>\n<?= $x ?>\n")
	for _, pos := range [][2]int{{0, 1}, {1, 0}, {2, -1}, {1, 17}, {2, 10}, {3, 1}, {9, 1}} {
		if got := Detect(src, pos[0], pos[1]); got != Unknown {
			t.Errorf("Detect at %v = %s, want %s", pos, got, Unknown)
		}
	}
}

// TestDetectMarkup covers comments, what opens a tag, and the elements whose
// content is not read as tags.
func TestDetectMarkup(t *testing.T) {
	runCases(t, []detectCase{
		{"inside a comment", `<!-- <?= $x ?> -->`, Unknown},
		{"attribute inside a comment", `<!-- <p title="<?= $x ?>"> -->`, Unknown},
		{"after a comment with a tag", `<!-- <p title=" --><?= $x ?>`, HTMLBody},
		{"after a comment with a script", `<!-- <script> --><?= $x ?>`, HTMLBody},
		{"after an empty comment", `<!--><?= $x ?>`, HTMLBody},
		{"after an empty comment with a dash", `<!---><?= $x ?>`, HTMLBody},
		{"after a comment closed with a mark", `<!-- a --!><?= $x ?>`, HTMLBody},
		{"block that may close a comment", `<!--<?php f(); ?>><?= $x ?>`, Unknown},
		{"block inside the end of a comment", `<!-- a --<?php f(); ?>> <?= $x ?>`, Unknown},
		{"inside a bogus comment", `<!foo <?= $x ?>>`, Unknown},

		{"less than and a space", `a < b <?= $x ?>`, HTMLBody},
		{"less than and a digit", `a <3 "<?= $x ?>`, HTMLBody},
		{"end tag without a name", `</><?= $x ?>`, HTMLBody},
		{"end tag with a space", `</ p title="><?= $x ?>`, HTMLBody},
		{"block after less than", `<<?php f(); ?>p><?= $x ?>`, Unknown},
		{"data as the name of a tag", `<<?= $x ?>>`, Unknown},
		{"block in a tag name", `<h<?php f(); ?>><?= $x ?>`, HTMLBody},
		{"block in what may be a script", `<s<?php f(); ?>><?= $x ?>`, Unknown},
		{"CDATA", `<svg><![CDATA[ > <?= $x ?>`, Unknown},

		{"style", `<style>a { color: <?= $x ?> }</style>`, Unknown},
		{"after a style", `<style>a > b { content: "<p title='" }</style><?= $x ?>`, HTMLBody},
		{"title", `<title>a <b title="<?= $x ?></title>`, HTMLBody},
		{"textarea", `<textarea><?= $x ?></textarea>`, HTMLBody},
		{"after a textarea", `<textarea><p title="</TEXTAREA ><?= $x ?>`, HTMLBody},
		{"iframe", `<iframe><?= $x ?></iframe>`, Unknown},
		{"noscript", `<noscript><p title="<?= $x ?>"></noscript>`, Unknown},
		{"plaintext", `<plaintext></plaintext><?= $x ?>`, Unknown},
		{"script, end tag in a string", `<script>var a = "</ScRiPt><?= $x ?>`, HTMLBody},
		{"script, longer name", `<script>var a = "</scripts><?= $x ?>"</script>`, ScriptDouble},
		{"script, less than is not a tag", `<script>if (a <b) c = "<?= $x ?>"</script>`, ScriptDouble},
		{"script, tag in a string", `<script>var a = '<p title="<?= $x ?>">'</script>`, ScriptSingle},
		{"script, code", `<script>var a = <?= $x ?>;</script>`, Unknown},
		{"script, block in the end tag", `<script>a</scr<?php f(); ?>ipt><?= $x ?>`, Unknown},
		{"script hidden from old browsers", "<script><!--\nvar a = \"<?= $x ?>\";\n//--></script>", ScriptDouble},
		{"after a hidden script", "<script><!--\nvar a = 1;\n//--></script><?= $x ?>", HTMLBody},
		{"script inside a hidden script", `<script><!-- <script> </script><?= $x ?>`, Unknown},

		{"title of an image", `<svg><title>a</title></svg><?= $x ?>`, HTMLBody},
		{"tag in the title of an image", `<svg><title><p title="<?= $x ?>"></title></svg>`, Unknown},
		{"script of an image", `<svg><script>var a = "<?= $x ?>"</script></svg>`, Unknown},
		{"script after an image", `<svg/><script>var a = "<?= $x ?>"</script>`, ScriptDouble},
	})
}

// TestDetectScript covers the code of a script element.
func TestDetectScript(t *testing.T) {
	runCases(t, []detectCase{
		{"escaped quote", `<script>var a = 'it\'s <?= $x ?>'</script>`, ScriptSingle},
		{"escaped backslash", `<script>var a = 'b\\', c = "<?= $x ?>"</script>`, ScriptDouble},
		{"escaped line break", "<script>var a = 'b\\\n<?= $x ?>'</script>", ScriptSingle},
		{"backslash before the data", `<script>var a = 'b\<?= $x ?>'</script>`, Unknown},
		{"line break in a string", "<script>var a = 'b\n<?= $x ?>'</script>", Unknown},
		{"quote in a line comment", "<script>// it's\nvar a = \"<?= $x ?>\"</script>", ScriptDouble},
		{"quote in a block comment", `<script>/* it's */ var a = "<?= $x ?>"</script>`, ScriptDouble},
		{"inside a line comment", `<script>// "<?= $x ?>"</script>`, Unknown},
		{"inside a block comment", `<script>/* "<?= $x ?>" */</script>`, Unknown},
		{"address in a string", `<script>var a = "http://b/<?= $x ?>"</script>`, ScriptDouble},
		{"template literal", "<script>var a = `<?= $x ?>`</script>", Unknown},
		{"string in a template literal", "<script>var a = `${\"<?= $x ?>\"}`</script>", Unknown},
		{"after a script with a template literal", "<script>var a = `\"`</script><?= $x ?>", HTMLBody},
		{"regular expression", `<script>var a = /"/, b = "<?= $x ?>"</script>`, Unknown},
		{"regular expression as an argument", `<script>f(/'/); b = "<?= $x ?>"</script>`, Unknown},
		{"regular expression after a word", `<script>function f() { return /"/ } b = "<?= $x ?>"</script>`, Unknown},
		{"regular expression after a condition", `<script>if (a) /"/.test(b); b = "<?= $x ?>"</script>`, Unknown},
		{"after a script with a regular expression", `<script>var a = /"/</script><?= $x ?>`, HTMLBody},
		{"division by a name", `<script>var a = b / 2, c = "<?= $x ?>"</script>`, ScriptDouble},
		{"division after parentheses", `<script>var a = (b + c) / 2, d = "<?= $x ?>"</script>`, ScriptDouble},
		{"division after brackets", `<script>var a = b[0] / 2, d = "<?= $x ?>"</script>`, ScriptDouble},
		{"division after a digit", `<script>var a = 4 / 2, d = "<?= $x ?>"</script>`, ScriptDouble},
		{"division after a string", `<script>var a = "4" / 2, d = "<?= $x ?>"</script>`, ScriptDouble},
		{"slash after a block", `<script>var a = <?php f(); ?> / 2, d = "<?= $x ?>"</script>`, Unknown},
		{"block before the string", `<script>var a = <?php f(); ?>, d = "<?= $x ?>"</script>`, ScriptDouble},
		{"block inside a comment mark", `<script>var a = b /<?php f(); ?>/ "<?= $x ?>"</script>`, Unknown},

		{"JavaScript type", `<script type="text/javascript">var a = "<?= $x ?>"</script>`, ScriptDouble},
		{"module", `<script type=module>var a = "<?= $x ?>"</script>`, ScriptDouble},
		{"type in capitals", `<SCRIPT TYPE=" Text/JavaScript ">var a = "<?= $x ?>"</SCRIPT>`, ScriptDouble},
		{"type without a value", `<script type>var a = "<?= $x ?>"</script>`, ScriptDouble},
		{"JSON", `<script type="application/json">{"a": "<?= $x ?>"}</script>`, Unknown},
		{"template", `<script type="text/template"><p title="<?= $x ?>"></script>`, Unknown},
		{"after a template", `<script type="text/template"><p title="</script><?= $x ?>`, HTMLBody},
		{"other language", `<script language="vbscript">a = "<?= $x ?>"</script>`, Unknown},
		{"type from PHP", `<script type="<?php f(); ?>">var a = "<?= $x ?>"</script>`, Unknown},
		{"attributes from PHP", `<script <?php f(); ?>>var a = "<?= $x ?>"</script>`, Unknown},
		{"other attribute from PHP", `<script nonce="<?php f(); ?>">var a = "<?= $x ?>"</script>`, ScriptDouble},
	})
}

// TestDetectHandler covers the code of event handlers.
func TestDetectHandler(t *testing.T) {
	runCases(t, []detectCase{
		{"code, double quotes", `<p onclick="f(<?= $x ?>)">`, Unknown},
		{"code, single quotes", `<p onclick='f(<?= $x ?>)'>`, Unknown},
		{"code after a string", `<p onclick="f('a', <?= $x ?>)">`, Unknown},
		{"at the start", `<p onclick="<?= $x ?>">`, Unknown},
		{"string, single in double", `<p onclick="f('<?= $x ?>')">`, HandlerSingle},
		{"string, double in single", `<p onclick='f("<?= $x ?>")'>`, HandlerDouble},
		{"name in capitals", `<p onClick="f('<?= $x ?>')">`, HandlerSingle},
		{"same quote", `<p onclick="f("<?= $x ?>")">`, Unknown},
		{"no quotes", `<p onclick=f('<?= $x ?>')>`, Unknown},
		{"template literal", "<p onclick=\"f(`<?= $x ?>`)\">", Unknown},
		{"escape", `<p onclick="f('it\'s <?= $x ?>')">`, Unknown},
		{"quote as an entity", `<p onclick="f(&quot;<?= $x ?>&quot;)">`, Unknown},
		{"quote as an entity before a string", `<p onclick="f(&#39;, '<?= $x ?>')">`, Unknown},
		{"logical and", `<p onclick="a && f('<?= $x ?>')">`, HandlerSingle},
		{"quote in a comment", `<p onclick="/* ' */ f('<?= $x ?>')">`, HandlerSingle},
		{"after the handler", `<p onclick="f('" title="<?= $x ?>">`, AttrDouble},
	})
}

// TestDetectAttributes covers the names of attributes and the values that
// are not plain text.
func TestDetectAttributes(t *testing.T) {
	runCases(t, []detectCase{
		{"handler after a name without value", `<button disabled onclick="f(<?= $x ?>)">`, Unknown},
		{"string after a name without value", `<button disabled onclick="f('<?= $x ?>')">`, HandlerSingle},
		{"value after a name without value", `<input required value="<?= $x ?>">`, AttrDouble},
		{"spaces around the equals sign", `<input value = '<?= $x ?>'>`, AttrSingle},
		{"spaces before a value without quotes", `<input value= <?= $x ?>>`, AttrUnquoted},
		{"slash in a value without quotes", `<input value=a/b<?= $x ?>>`, AttrUnquoted},
		{"greater than in a value", `<input value="a>b<?= $x ?>">`, AttrDouble},
		{"no space between attributes", `<input value="a"onclick="f(<?= $x ?>)">`, Unknown},
		{"slash between attributes", `<input/onclick="f(<?= $x ?>)">`, Unknown},
		{"after an empty value", `<input value=><?= $x ?>`, HTMLBody},
		{"as a name", `<input <?= $x ?>>`, Unknown},
		{"after a name", `<input value <?= $x ?>>`, Unknown},
		{"in an end tag", `</p title="<?= $x ?>">`, Unknown},
		{"name from PHP", `<p <?php f(); ?>="<?= $x ?>">`, Unknown},
		{"name that may be a handler", `<p on<?php f(); ?>="g('<?= $x ?>')">`, Unknown},
		{"name that may be an address", `<p s<?php f(); ?>="<?= $x ?>">`, Unknown},
		{"name that cannot be either", `<p data-<?php f(); ?>="<?= $x ?>">`, AttrDouble},
		{"quote after a value from PHP", `<p title=<?php f(); ?>"<?= $x ?>">`, Unknown},

		{"style", `<p style="color: <?= $x ?>">`, Unknown},
		{"srcdoc", `<iframe srcdoc="a <?= $x ?>">`, Unknown},
		{"address with a start", `<a href="/buscar?q=<?= $x ?>">`, AttrDouble},
		{"address with a scheme", `<a href='https://a.b/<?= $x ?>'>`, AttrSingle},
		{"address with no quotes and a start", `<a href=/a<?= $x ?>>`, AttrUnquoted},
		{"address with no quotes", `<a href=<?= $x ?>>`, Unknown},
		{"address after a block", `<a href="<?php f(); ?><?= $x ?>">`, Unknown},
		{"address after a block and a slash", `<a href="<?php f(); ?>/<?= $x ?>">`, AttrDouble},
		{"address after a space", `<a href=" <?= $x ?>">`, Unknown},
		{"address after a space as an entity", `<a href="&#32;<?= $x ?>">`, Unknown},
		{"address that is code", `<a href="javascript:f('<?= $x ?>')">`, Unknown},
		{"address that is code, with entities", `<a href="java&#115;cript:f('<?= $x ?>')">`, Unknown},
		{"address that may become code", `<a href="java<?= $x ?>">`, Unknown},
		{"name in capitals", `<a HREF="<?= $x ?>">`, Unknown},
	})
	for _, name := range urlAttributes {
		runCases(t, []detectCase{
			{name + " at the start", `<a ` + name + `="<?= $x ?>">`, Unknown},
			{name + " with a start", `<a ` + name + `="/a/<?= $x ?>">`, AttrDouble},
		})
	}
}

// TestDetectFragment: a file that does not start the document has a known
// place only when the option says where it is included.
func TestDetectFragment(t *testing.T) {
	tests := []struct {
		name           string
		src            string
		alone, assumed Place
	}{
		{"fragment", `<p><?= $x ?></p>`, Unknown, HTMLBody},
		{"attribute of a fragment", `<p title="<?= $x ?>">`, Unknown, AttrDouble},
		{"doctype", `<!DOCTYPE html><p><?= $x ?></p>`, HTMLBody, HTMLBody},
		{"html", `<HTML lang="es"><?= $x ?>`, HTMLBody, HTMLBody},
		{"head", `<head><title><?= $x ?></title>`, HTMLBody, HTMLBody},
		{"body", `<body class="a"><?= $x ?>`, HTMLBody, HTMLBody},
		{"header is not head", `<header><?= $x ?></header>`, Unknown, HTMLBody},
		{"only in a comment", `<!-- <html> --><?= $x ?>`, Unknown, HTMLBody},
		{"only after the position", `<p><?= $x ?></p><html>`, Unknown, HTMLBody},
		{"code before the document", "<?php\nf();\n?>\n<!doctype html><?= $x ?>", HTMLBody, HTMLBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, col := positionOf(tt.src, strings.LastIndex(tt.src, "<?="))
			if got := Detect([]byte(tt.src), line, col); got != tt.alone {
				t.Errorf("Detect = %s, want %s", got, tt.alone)
			}
			if got := DetectWith([]byte(tt.src), line, col, Options{FragmentsInBody: true}); got != tt.assumed {
				t.Errorf("with FragmentsInBody = %s, want %s", got, tt.assumed)
			}
		})
	}
}

// TestDetectExample checks the positions that the analyzer reports in the
// example project.
func TestDetectExample(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "examples", "tienda", "buscar.php"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		line, col int
		want      Place
	}{
		{11, 27, HTMLBody},
		{13, 46, AttrSingle},
		{14, 51, AttrDouble},
		{16, 22, HTMLBody},
		{17, 10, HTMLBody},
		{18, 54, AttrDouble},
		{19, 27, AttrUnquoted},
		{20, 27, HTMLBody},
	}
	for _, tt := range tests {
		if got := Detect(src, tt.line, tt.col); got != tt.want {
			t.Errorf("place at (%d,%d) = %s, want %s", tt.line, tt.col, got, tt.want)
		}
	}
}

// FuzzDetect: no input makes the detector fail or run forever.
func FuzzDetect(f *testing.F) {
	f.Add("<html><p onclick=\"f('<?= $x ?>')\">", 1, 25)
	f.Add("<html><script>a = \"<?php echo <<<A\n{$b}\nA; ?>\"</script>", 1, 28)
	f.Add("<html><!--<?php \"${a}\\u{3c}\" ?>-->", 1, 17)
	f.Fuzz(func(t *testing.T, src string, line, col int) {
		DetectWith([]byte(src), line, col, Options{FragmentsInBody: true})
	})
}
