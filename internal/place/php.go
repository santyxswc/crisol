/*
 * @file php.go
 * @brief Splits a PHP file into HTML and PHP blocks, and finds the string
 *        literals, the statements and the functions of a block.
 * @author Santiago Caicedo
 */

package place

import (
	"strconv"
	"strings"
)

// pieceKind says what a piece of a PHP block is.
type pieceKind int

const (
	pieceLiteral   pieceKind = iota // a string literal, heredocs included
	pieceShell                      // a command between backticks
	pieceComment                    // a comment
	pieceOpen                       // an opening bracket of any kind
	pieceClose                      // a closing bracket of any kind
	pieceSemicolon                  // the end of a statement
)

// piece is a part of a PHP block that matters to find its end, its literals
// or its statements.
type piece struct {
	kind       pieceKind
	start, end int    // offsets in the file, end not included
	text       string // value of a literal, with its escapes resolved
	parts      []part // the literal, with its variables apart from the text
	function   bool   // the bracket opens the body of a function
}

// part is a piece of what an expression writes: text that the program holds,
// or a value that is only known when it runs.
type part struct {
	text       string
	value      bool
	start, end int      // where the code of the value is
	literals   []string // the literals in the code of the value
	noText     bool     // the value is a number or a boolean
}

// phpBlock is one block of PHP code of a file.
type phpBlock struct {
	start      int     // offset of the opening tag
	inFunction int     // how many functions are open before the block
	codeStart  int     // offset where the position of a statement may be
	codeEnd    int     // offset of the closing tag, or of the end of the file
	end        int     // offset where the HTML goes on
	pieces     []piece // in the order in which they end
	broken     bool    // the code could not be read, so its end is not known
}

// nextPHP returns the offset of the next PHP opening tag at or after i, or
// the length of the text. `<?` alone opens a block too: a project that
// writes it runs with short tags on. `<?xml` is markup.
func nextPHP(text string, i int) int {
	for {
		n := strings.Index(text[i:], "<?")
		if n < 0 {
			return len(text)
		}
		i += n
		if !hasPrefixFold(text[i:], "<?xml") {
			return i
		}
		i += len("<?")
	}
}

// lexPHP reads the PHP block that opens at start.
func lexPHP(text string, start int) phpBlock {
	l := &phpLexer{text: text}
	block := phpBlock{start: start, codeStart: start}
	switch {
	case strings.HasPrefix(text[start:], "<?="):
		// The tag itself is the output statement.
		l.i = start + len("<?=")
	case hasPrefixFold(text[start:], "<?php"):
		l.i = start + len("<?php")
		block.codeStart = l.i
	default:
		l.i = start + len("<?")
		block.codeStart = l.i
	}
	l.code(false)
	block.pieces, block.broken = l.pieces, l.broken
	block.codeEnd, block.end = l.i, l.i
	if strings.HasPrefix(text[l.i:], "?>") {
		block.end += len("?>")
		// PHP drops the line break that follows the closing tag.
		if strings.HasPrefix(text[block.end:], "\r\n") {
			block.end += 2
		} else if strings.HasPrefix(text[block.end:], "\n") {
			block.end++
		}
	}
	return block
}

// isCode reports whether the offset is in the code of the block, and not in
// a comment, in the middle of a string or in one of the tags.
func (b *phpBlock) isCode(off int) bool {
	if off < b.codeStart || off >= b.codeEnd {
		return false
	}
	for _, p := range b.pieces {
		switch p.kind {
		case pieceLiteral, pieceShell:
			if off > p.start && off < p.end {
				return false
			}
		case pieceComment:
			if off >= p.start && off < p.end {
				return false
			}
		}
	}
	return true
}

// statementEnd returns the offset where the statement that contains off
// ends. A semicolon inside brackets, as in the body of a closure, does not
// end it.
func (b *phpBlock) statementEnd(off int) int {
	depth := 0
	for _, p := range b.pieces {
		if p.start < off {
			continue
		}
		switch p.kind {
		case pieceOpen:
			depth++
		case pieceClose:
			depth--
		case pieceSemicolon:
			if depth <= 0 {
				return p.start
			}
		}
	}
	return b.codeEnd
}

// literals returns the values of the string literals that start before the
// offset.
func (b *phpBlock) literals(before int) []string {
	return b.literalsIn(0, before)
}

// literalsIn returns the values of the string literals that start between two
// offsets, the second not included.
func (b *phpBlock) literalsIn(from, to int) []string {
	var out []string
	for _, p := range b.pieces {
		if p.kind == pieceLiteral && p.start >= from && p.start < to {
			out = append(out, p.text)
		}
	}
	return out
}

// phpLexer reads PHP code only as far as needed to tell strings and comments
// from the rest.
type phpLexer struct {
	text   string
	i      int
	pieces []piece
	broken bool
	parts  []part // of the string with variables that was read last
}

// add records a piece that ends at the current offset.
func (l *phpLexer) add(kind pieceKind, start int, text string) {
	l.pieces = append(l.pieces, piece{kind: kind, start: start, end: l.i, text: text})
}

// code reads code up to the closing tag or the end of the file. When nested,
// it reads the code inside `{$...}` in a string, up to its closing brace.
// Brackets and semicolons of nested code are not recorded, since they belong
// to no statement of the block.
func (l *phpLexer) code(nested bool) {
	depth, function := 0, -1 // function is the depth of one without its body yet
	for l.i < len(l.text) && !l.broken {
		start, rest := l.i, l.text[l.i:]
		switch c := rest[0]; {
		case strings.HasPrefix(rest, "?>"):
			l.broken = nested
			return
		case strings.HasPrefix(rest, "//"), c == '#' && !strings.HasPrefix(rest, "#["):
			// `#[` opens an attribute, whose content is code.
			l.lineComment()
			l.add(pieceComment, start, "")
		case strings.HasPrefix(rest, "/*"):
			n := strings.Index(rest[2:], "*/")
			if n < 0 {
				l.broken = true
				return
			}
			l.i += n + 4
			l.add(pieceComment, start, "")
		case c == '\'':
			l.i++
			text := l.singleQuoted()
			l.addString(start, text, []part{{text: text}})
		case c == '"':
			l.i++
			text := l.interpolated('"', "")
			l.addString(start, text, l.parts)
		case c == '`':
			l.i++
			l.interpolated('`', "")
			l.add(pieceShell, start, "")
		case strings.HasPrefix(rest, "<<<"):
			text := l.heredoc()
			l.addString(start, text, l.parts)
		case c == '(' || c == '[' || c == '{':
			l.i++
			if !nested {
				l.add(pieceOpen, start, "")
				if c == '{' && depth == function {
					l.pieces[len(l.pieces)-1].function = true
					function = -1
				}
			}
			depth++
		case c == ')' || c == ']' || c == '}':
			l.i++
			if nested && c == '}' && depth == 0 {
				return
			}
			depth--
			if !nested {
				l.add(pieceClose, start, "")
			}
		case c == ';' && !nested:
			l.i++
			l.add(pieceSemicolon, start, "")
			if depth == function {
				function = -1 // declared without a body, or imported
			}
		case isWordByte(c):
			for l.i < len(l.text) && isWordByte(l.text[l.i]) {
				l.i++
			}
			if strings.EqualFold(l.text[start:l.i], "function") && strings.IndexByte("$>:", l.text[start-1]) < 0 {
				function = depth
			}
		default:
			l.i++
		}
	}
	if nested {
		l.broken = true
	}
}

// addString records a string literal that ends at the current offset.
func (l *phpLexer) addString(start int, text string, parts []part) {
	l.add(pieceLiteral, start, text)
	l.pieces[len(l.pieces)-1].parts = parts
}

// lineComment moves to the end of a `//` or `#` comment: the end of the line
// or the closing tag, whichever comes first.
func (l *phpLexer) lineComment() {
	for l.i < len(l.text) {
		if c := l.text[l.i]; c == '\n' || c == '\r' || strings.HasPrefix(l.text[l.i:], "?>") {
			return
		}
		l.i++
	}
}

// singleQuoted reads the rest of a single-quoted string and returns its
// value.
func (l *phpLexer) singleQuoted() string {
	var out strings.Builder
	for l.i < len(l.text) {
		c := l.text[l.i]
		l.i++
		if c == '\'' {
			return out.String()
		}
		if c == '\\' && l.i < len(l.text) && (l.text[l.i] == '\'' || l.text[l.i] == '\\') {
			c = l.text[l.i]
			l.i++
		}
		out.WriteByte(c)
	}
	l.broken = true
	return ""
}

// interpolated reads the rest of a string that may contain variables and
// returns the text around them. It ends at the quote or, for a heredoc, whose
// quote is 0, at the label. Code inside `{$...}` and `${...}` is read as
// code, because it may contain quotes; its literals are recorded on their
// own. A variable without braces is left in the text that is returned, which
// can only make an answer more careful; l.parts has it apart.
func (l *phpLexer) interpolated(quote byte, label string) string {
	var out, plain strings.Builder
	var parts []part
	value := func(start int) {
		parts = append(parts, part{text: plain.String()}, part{value: true, start: start, end: l.i})
		plain.Reset()
	}
	defer func() {
		text := plain.String()
		if quote == 0 {
			// The line break before the label is not part of a heredoc.
			text = strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r")
		}
		l.parts = append(parts, part{text: text})
	}()
	for l.i < len(l.text) && !l.broken {
		if quote == 0 && l.closesHeredoc(label) {
			return strings.TrimSuffix(strings.TrimSuffix(out.String(), "\n"), "\r")
		}
		rest := l.text[l.i:]
		switch c := rest[0]; {
		case quote != 0 && c == quote:
			l.i++
			return out.String()
		case c == '\\':
			text := l.escape(quote)
			out.WriteString(text)
			plain.WriteString(text)
		case strings.HasPrefix(rest, "{$"):
			start := l.i
			l.i++
			l.code(true)
			value(start)
		case strings.HasPrefix(rest, "${"):
			start := l.i
			l.i += 2
			l.code(true)
			value(start)
		case c == '$' && len(rest) > 1 && isWordByte(rest[1]) && !isDigit(rest[1]):
			start := l.i
			l.i += variableLength(rest)
			out.WriteString(l.text[start:l.i])
			value(start)
		default:
			out.WriteByte(c)
			plain.WriteByte(c)
			l.i++
		}
	}
	l.broken = true
	return ""
}

// variableLength returns the length of the variable without braces that text
// starts with: a name and at most one key or property.
func variableLength(text string) int {
	word := func(i int) int {
		for i < len(text) && isWordByte(text[i]) {
			i++
		}
		return i
	}
	n := word(1)
	if n < len(text) && text[n] == '[' {
		if end := strings.IndexAny(text[n:], "]\n"); end > 0 && text[n+end] == ']' {
			return n + end + 1
		}
		return n
	}
	for _, arrow := range []string{"->", "?->"} {
		if after := n + len(arrow); strings.HasPrefix(text[n:], arrow) && after < len(text) && isWordByte(text[after]) && !isDigit(text[after]) {
			return word(after)
		}
	}
	return n
}

// escape reads an escape sequence of a string with variables and returns
// what it stands for. A sequence that PHP does not know is left as written.
func (l *phpLexer) escape(quote byte) string {
	l.i++ // the backslash
	if l.i == len(l.text) {
		return "\\"
	}
	c := l.text[l.i]
	switch simple := strings.IndexByte(`ntrvef\$`, c); {
	case simple >= 0:
		l.i++
		return "\n\t\r\v\x1b\f\\$"[simple : simple+1]
	case quote != 0 && c == quote:
		l.i++
		return string(quote)
	case c >= '0' && c <= '7':
		return l.number(8, 3, "\\")
	case c == 'x':
		l.i++
		return l.number(16, 2, "\\x")
	case strings.HasPrefix(l.text[l.i:], "u{"):
		n := strings.IndexByte(l.text[l.i:], '}')
		if n < 0 {
			return "\\"
		}
		value, err := strconv.ParseUint(l.text[l.i+2:l.i+n], 16, 32)
		if err != nil {
			return "\\"
		}
		l.i += n + 1
		return string(rune(value))
	}
	return "\\"
}

// number reads up to max digits of the base and returns the byte with that
// value, or the text of the escape when there is no digit.
func (l *phpLexer) number(base, max int, literal string) string {
	end := l.i
	for end < len(l.text) && end-l.i < max {
		if _, err := strconv.ParseUint(l.text[end:end+1], base, 8); err != nil {
			break
		}
		end++
	}
	value, err := strconv.ParseUint(l.text[l.i:end], base, 16)
	if err != nil {
		return literal
	}
	l.i = end
	return string([]byte{byte(value)})
}

// heredoc reads a heredoc or a nowdoc from its `<<<` and returns its text.
// Anything else after `<<<` is not PHP, and the block is not read further.
func (l *phpLexer) heredoc() string {
	l.parts = nil
	l.i += len("<<<")
	for l.i < len(l.text) && (l.text[l.i] == ' ' || l.text[l.i] == '\t') {
		l.i++
	}
	quote := byte(0)
	if l.i < len(l.text) && (l.text[l.i] == '\'' || l.text[l.i] == '"') {
		quote = l.text[l.i]
		l.i++
	}
	start := l.i
	for l.i < len(l.text) && isWordByte(l.text[l.i]) {
		l.i++
	}
	label := l.text[start:l.i]
	if quote != 0 {
		if l.i == len(l.text) || l.text[l.i] != quote {
			l.broken = true
			return ""
		}
		l.i++
	}
	if l.i < len(l.text) && l.text[l.i] == '\r' {
		l.i++
	}
	if label == "" || l.i == len(l.text) || l.text[l.i] != '\n' {
		l.broken = true
		return ""
	}
	l.i++
	if quote != '\'' {
		return l.interpolated(0, label)
	}
	body := l.i
	for ; l.i < len(l.text); l.i++ {
		end := l.i
		if l.closesHeredoc(label) {
			text := strings.TrimSuffix(strings.TrimSuffix(l.text[body:end], "\n"), "\r")
			l.parts = []part{{text: text}}
			return text
		}
	}
	l.broken = true
	return ""
}

// closesHeredoc reports whether the line that starts at the current offset
// closes the heredoc, and then moves past the label.
func (l *phpLexer) closesHeredoc(label string) bool {
	if l.text[l.i-1] != '\n' {
		return false
	}
	end := l.i
	for end < len(l.text) && (l.text[end] == ' ' || l.text[end] == '\t') {
		end++
	}
	if !strings.HasPrefix(l.text[end:], label) {
		return false
	}
	end += len(label)
	if end < len(l.text) && isWordByte(l.text[end]) {
		return false
	}
	l.i = end
	return true
}

// isWordByte reports whether c can be part of a name in PHP. Names in
// JavaScript have the same bytes and `$`.
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c >= 0x80
}

// isDigit reports whether c is a decimal digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// hasPrefixFold reports whether s starts with prefix, in any case.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
