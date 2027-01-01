/*
 * @file statement.go
 * @brief Reads what the expressions of a PHP file join and what an echo
 *        writes, and tells where a value comes from.
 * @author Santiago Caicedo
 */

package place

import (
	"regexp"
	"slices"
	"strings"
)

// chain is what an expression joins with dots: texts and values, in order.
type chain struct {
	parts []part
	depth int  // brackets around it
	dot   bool // a dot was read last, so the next operand is joined
}

// chains splits the code between two offsets into what each expression joins.
// Everything that is not a dot ends a chain; with commas, so do not the commas
// outside brackets, which echo takes as dots. An expression in brackets is a
// chain of its own and a value of the one around it.
func (b *phpBlock) chains(text string, from, to int, commas bool) []chain {
	pieces := make(map[int]piece)
	for _, p := range b.pieces {
		if p.kind == pieceLiteral || p.kind == pieceShell || p.kind == pieceComment {
			pieces[p.start] = p
		}
	}
	var done []chain
	open := []chain{{}}
	starts := []int{from} // where the bracket around each open chain is
	end := func() {
		top := &open[len(open)-1]
		if len(top.parts) > 0 {
			done = append(done, *top)
		}
		*top = chain{depth: len(open) - 1}
	}
	// value adds code to the last chain, as a new value after a dot or as more
	// of the value that is being read.
	value := func(start, stop int) {
		top := &open[len(open)-1]
		if n := len(top.parts); n > 0 && !top.dot {
			if !top.parts[n-1].value {
				end()
			} else {
				top.parts[n-1].end = stop
				return
			}
		}
		top.parts = append(top.parts, part{value: true, start: start, end: stop})
		top.dot = false
	}
	for i := from; i < to; {
		if p, ok := pieces[i]; ok {
			i = p.end
			switch p.kind {
			case pieceShell:
				value(p.start, p.end)
			case pieceLiteral:
				top := &open[len(open)-1]
				if len(top.parts) > 0 && !top.dot {
					end()
				}
				top.parts = append(top.parts, p.parts...)
				top.dot = false
			}
			continue
		}
		c, rest := text[i], text[i:to]
		switch {
		case strings.IndexByte(" \t\r\n", c) >= 0:
			i++
		case c == '(' || c == '[' || c == '{':
			if c == '{' {
				end()
			}
			open, starts = append(open, chain{depth: len(open)}), append(starts, i)
			i++
		case c == ')' || c == ']' || c == '}':
			end()
			i++
			if len(open) == 1 {
				continue // it closes a bracket opened before
			}
			start := starts[len(starts)-1]
			open, starts = open[:len(open)-1], starts[:len(starts)-1]
			if c == '}' {
				end()
			} else {
				value(start, i)
			}
		case strings.HasPrefix(rest, "->"), strings.HasPrefix(rest, "::"):
			value(i, i+2)
			i += 2
		case strings.HasPrefix(rest, "?->"):
			value(i, i+3)
			i += 3
		case c == '.' && len(rest) > 1 && isDigit(rest[1]) && (i == 0 || !isWordByte(text[i-1]) || isDigit(text[i-1])):
			value(i, i+1) // the point of a number
			i++
		case c == ',' && commas && len(open) == 1, c == '.' && !strings.HasPrefix(rest, ".=") && !strings.HasPrefix(rest, "..."):
			open[len(open)-1].dot = true
			i++
		case isWordByte(c) || c == '$' || c == '\\':
			start := i
			for i < to && (isWordByte(text[i]) || text[i] == '$' || text[i] == '\\') {
				i++
			}
			value(start, i)
		default:
			end()
			i++
		}
	}
	for len(open) > 0 {
		end()
		open = open[:len(open)-1]
		if len(open) > 0 {
			end()
		}
	}
	for _, c := range done {
		for i := range c.parts {
			if p := &c.parts[i]; p.value {
				p.literals = b.literalsIn(p.start, p.end)
			}
		}
	}
	return done
}

// output is an echo, a print or a `<?= ... ?>`.
type output struct {
	start int    // offset of the statement
	parts []part // what it writes, nil when that depends on a condition
	// literals are all the literals of the statement.
	literals []string
}

// outputKeyword matches the start of an output statement up to a position in
// it before its expression.
var outputKeyword = regexp.MustCompile(`(?i)(?:^|[^\w$>:\\\x80-\xff])(echo|print)\s*$`)

// startsOutput matches an output statement at its keyword.
var startsOutput = regexp.MustCompile(`(?i)^(echo|print)\b`)

// outputAt returns the output statement whose keyword is at the offset or
// just before it, or the one of a `<?=` tag that contains the offset. It
// returns nil for any other position.
func (b *phpBlock) outputAt(text string, off int) *output {
	expr := 0
	out := &output{start: off}
	switch {
	case strings.HasPrefix(text[b.start:], "<?="):
		if b.statementEnd(b.start) < off {
			return nil
		}
		out.start, expr = b.start, b.start+len("<?=")
	case startsOutput.MatchString(text[off:b.codeEnd]):
		if off > 0 && (isWordByte(text[off-1]) || strings.IndexByte("$>:\\", text[off-1]) >= 0) {
			return nil
		}
		expr = off + len(startsOutput.FindString(text[off:b.codeEnd]))
	default:
		m := outputKeyword.FindStringSubmatchIndex(text[b.codeStart:off])
		if m == nil || !b.isCode(b.codeStart+m[2]) {
			return nil
		}
		out.start, expr = b.codeStart+m[2], b.codeStart+m[3]
	}
	end := b.statementEnd(expr)
	out.literals = b.literalsIn(expr, end)
	var whole []chain
	for _, c := range b.chains(text, expr, end, true) {
		if c.depth == 0 {
			whole = append(whole, c)
		}
	}
	// More than one chain means a condition or another operator, whose result
	// is not simply the pieces one after the other.
	if len(whole) == 1 && !hasOperator(text, b, expr, end) {
		out.parts = whole[0].parts
		for i := range out.parts {
			p := &out.parts[i]
			p.noText = p.value && noText.MatchString(text[p.start:p.end])
		}
	}
	return out
}

// hasOperator reports whether the expression between two offsets has, outside
// brackets, something other than operands, dots and commas.
func hasOperator(text string, b *phpBlock, from, to int) bool {
	depth := 0
	for i := from; i < to; i++ {
		skipped := false
		for _, p := range b.pieces {
			if p.start == i && (p.kind == pieceLiteral || p.kind == pieceShell || p.kind == pieceComment) {
				i, skipped = p.end-1, true
				break
			}
		}
		if skipped {
			continue
		}
		rest := text[i:to]
		switch c := text[i]; {
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth > 0 || isWordByte(c) || strings.IndexByte(" \t\r\n.,$\\", c) >= 0:
		case strings.HasPrefix(rest, "->"), strings.HasPrefix(rest, "::"):
			i++
		case strings.HasPrefix(rest, "?->"):
			i += 2
		default:
			return true
		}
	}
	return false
}

// write adds to the page what a chain writes and reports whether the state is
// still known. It calls at, when there is one, before each value.
func (p *page) write(parts []part, at func(part)) bool {
	text := ""
	for _, part := range parts {
		if !part.value {
			text += part.text // texts that touch are read as one
			continue
		}
		p.feed(text)
		text = ""
		if p.lost || p.cut || anyMatters(part.literals, p.special()) {
			return false
		}
		if at != nil {
			at(part)
		}
		p.block()
	}
	p.feed(text)
	return !p.lost
}

// place returns the place of the values that the statement writes in a page.
// All of them have to be in the same one, because the position does not say
// which is meant. What comes after a value, in the statement and then in after,
// only matters in the code of a script, where it has to end the expression.
func (o *output) place(pg page, after string) (Place, Reason) {
	last := -1
	for i, p := range o.parts {
		if p.value && !p.noText {
			last = i
		}
	}
	switch {
	case o.parts == nil:
		return o.conditional(pg)
	case last < 0:
		return Unknown, ReasonPosition // it writes nothing of a user
	}
	found, reason := Place(""), Reason("")
	i := -1
	ok := pg.write(o.parts[:last+1], func(p part) {
		for i++; !o.parts[i].value; i++ {
		}
		if p.noText {
			return
		}
		pg.rest = textAfter(o.parts[i+1:], after)
		where, why := pg.place()
		switch {
		case found == "", where == Unknown && found != Unknown:
			found, reason = where, why
		case where != found && found != Unknown:
			found, reason = Unknown, ReasonSeveral
		}
	})
	if !ok {
		return Unknown, ReasonMarkup
	}
	return found, reason
}

// textAfter returns the text that the parts write before their first value,
// and after when they have none.
func textAfter(parts []part, after string) string {
	text := ""
	for _, p := range parts {
		if p.value {
			return text
		}
		text += p.text
	}
	return text + after
}

// writtenAfter returns what is known to be written to the page after the
// statement that ends at an offset of the block: the texts of the output
// statements that follow it with nothing in between, and the HTML after the
// block. It stops at anything else.
func (b *phpBlock) writtenAfter(text string, end int) string {
	written := ""
	for {
		for end < b.codeEnd && strings.IndexByte("; \t\r\n", text[end]) >= 0 {
			end++
		}
		if end >= b.codeEnd {
			return written + text[b.end:nextPHP(text, b.end)]
		}
		keyword := startsOutput.FindString(text[end:b.codeEnd])
		next := b.outputAt(text, end)
		if keyword == "" || next == nil || next.parts == nil {
			return written
		}
		for _, p := range next.parts {
			if p.value {
				return written
			}
			written += p.text
		}
		end = b.statementEnd(end + len(keyword))
	}
}

// conditional returns the place of a statement whose expression has other
// operators, so that some of its pieces may not be written. The place is known
// when none of its literals could change the state.
func (o *output) conditional(pg page) (Place, Reason) {
	if anyMatters(o.literals, pg.special()) {
		return Unknown, ReasonMarkup
	}
	return pg.place()
}

// scope is the function that contains a position, or the file outside its
// functions.
type scope struct {
	start    int    // offset where its code starts
	end      int    // offset where its code ends
	function int    // how many functions contain the position
	header   string // code between the function before it and its body
}

// scopeOf returns the scope of an offset, given all the blocks of the file.
func scopeOf(text string, blocks []*phpBlock, off int) scope {
	type bracket struct {
		piece
		header int // where the statement that opens it starts
	}
	var open []bracket
	s := scope{end: len(text)}
	depth := -1 // brackets up to the body of the function, once off is passed
	settle := func() {
		depth = 0
		for i, o := range open {
			if o.function {
				s.start, s.function, depth = o.end, s.function+1, i+1
				s.header = text[o.header:o.start]
			}
		}
	}
	last := 0
	for _, b := range blocks {
		for _, p := range b.pieces {
			if p.start >= off && depth < 0 {
				settle()
			}
			switch p.kind {
			case pieceOpen:
				open = append(open, bracket{p, last})
				if text[p.start] == '{' {
					last = p.end
				}
			case pieceClose:
				if len(open) > 0 {
					open = open[:len(open)-1]
				}
				if depth > 0 && len(open) < depth {
					s.end = p.start
					return s
				}
				if text[p.start] == '}' {
					last = p.end
				}
			case pieceSemicolon:
				last = p.end
			}
		}
	}
	if depth < 0 {
		settle()
	}
	return s
}

// noText matches a value that is turned into a number or a boolean, which
// carries nothing of what a user wrote.
var noText = regexp.MustCompile(`(?i)^\(\s*(?:int|integer|float|double|bool|boolean)\s*\)`)

// writesResultOf reports whether every value that the statement writes is what
// one of the functions returned, or holds no text.
func writesResultOf(text string, blocks []*phpBlock, o *output, s scope, functions []string) bool {
	found := false
	for _, p := range o.parts {
		if !p.value || p.noText {
			continue
		}
		code := strings.TrimSpace(text[p.start:p.end])
		if strings.HasPrefix(code, "{$") {
			code = strings.TrimSpace(code[1 : len(code)-1])
		}
		if !isCallTo(code, className(text[:o.start]), functions) && !s.holdsResultOf(text, blocks, o.start, code, functions) {
			return false
		}
		found = true
	}
	return found
}

// call matches the name of what is called at the start of a value.
var call = regexp.MustCompile(`^\\?([\w\\\x80-\xff]+(?:::\w+)?|\$this->\w+)\s*\(`)

// isCallTo reports whether the code is a call to one of the functions and
// nothing else. A call on an object is not known to be one, except on $this.
func isCallTo(code, class string, functions []string) bool {
	for strings.HasPrefix(code, "(") && closing(code) == len(code)-1 {
		code = strings.TrimSpace(code[1 : len(code)-1])
	}
	m := call.FindStringSubmatch(code)
	if m == nil {
		return false
	}
	open := len(m[0]) - 1
	if closing(code[open:]) != len(code)-open-1 {
		return false
	}
	name := m[1]
	for _, own := range []string{"$this->", "self::", "static::"} {
		if hasPrefixFold(name, own) {
			name = class + "::" + name[len(own):]
		}
	}
	return slices.ContainsFunc(functions, func(f string) bool {
		return strings.EqualFold(shortName(f), shortName(name))
	})
}

// closing returns the offset of the bracket that closes the one that code
// starts with, or -1.
func closing(code string) int {
	b := lexPHP("<?="+code, 0)
	depth := 0
	for _, p := range b.pieces {
		switch p.kind {
		case pieceOpen:
			depth++
		case pieceClose:
			depth--
			if depth == 0 {
				return p.start - len("<?=")
			}
		}
	}
	return -1
}

// shortName returns the name of a function or method without its namespace.
func shortName(name string) string {
	return name[strings.LastIndexByte(name, '\\')+1:]
}

// classDeclaration matches the start of a class and its name.
var classDeclaration = regexp.MustCompile(`(?im)^\s*(?:(?:abstract|final|readonly)\s+)*(?:class|trait|enum)\s+(\w+)`)

// className returns the name of the last class declared in the text.
func className(text string) string {
	all := classDeclaration.FindAllStringSubmatch(text, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1][1]
}

// plainVariable matches a value that is a variable and nothing else.
var plainVariable = regexp.MustCompile(`^\$[A-Za-z_\x80-\xff][\w\x80-\xff]*$`)

// indirect matches the ways to change a variable without naming it.
var indirect = regexp.MustCompile(`(?i)\$\$|\$\{|\bextract\s*\(|\bparse_str\s*\(|\bGLOBALS\b`)

var (
	// writtenBefore and writtenAfter match what is around a variable that is
	// only written to the page.
	writtenBefore = regexp.MustCompile(`(?i)(?:\becho|\bprint|<\?=|\.|,)\s*$`)
	writtenAfter  = regexp.MustCompile(`^\s*(?:;|,|\?>|\.(?:[^=]|$)|$)`)
	// assigned matches what follows a variable that gets a value.
	assigned = regexp.MustCompile(`^\s*=[^=>&]`)
)

// blockEnds matches the words that close a condition or a loop written without
// braces.
var blockEnds = regexp.MustCompile(`(?i)\bend(?:if|for|foreach|while|switch)\b`)

// holdsResultOf reports whether the code is a variable that at the offset
// holds what one of the functions returned: the scope gives it a value once,
// before the offset, with a call to the function, and does nothing else with
// it but write it. When it may have had a value before, that call has to be
// outside every condition.
func (s scope) holdsResultOf(text string, blocks []*phpBlock, off int, code string, functions []string) bool {
	if !plainVariable.MatchString(code) || code == "$this" {
		return false
	}
	named := func(in string) bool {
		return regexp.MustCompile(regexp.QuoteMeta(code) + `(?:[^\w\x80-\xff]|$)`).MatchString(in)
	}
	found, always, hadValue := false, false, named(s.header)
	for _, b := range blocks {
		from, to := max(b.codeStart, s.start), min(b.codeEnd, s.end)
		if from >= to {
			continue
		}
		// What strings and comments say is no code.
		masked := []byte(text[from:to])
		for _, p := range b.pieces {
			if (p.kind == pieceLiteral || p.kind == pieceComment || p.kind == pieceShell) && p.start >= from && p.end <= to {
				for i := p.start; i < p.end; i++ {
					masked[i-from] = ' '
				}
				if p.kind != pieceComment {
					masked[p.start-from] = '\''
				}
			}
		}
		body := string(masked)
		if indirect.MatchString(body) {
			return false
		}
		if blockEnds.MatchString(body) {
			hadValue = hadValue || found // the call may be in a condition
			always = false
		}
		for i := 0; ; {
			n := strings.Index(body[i:], code)
			if n < 0 {
				break
			}
			at := i + n
			i = at + len(code)
			if i < len(body) && isWordByte(body[i]) {
				continue
			}
			if !assigned.MatchString(body[i:]) {
				if !writtenBefore.MatchString(body[:at]) || !writtenAfter.MatchString(body[i:]) {
					return false
				}
				continue
			}
			before := strings.TrimRight(body[:at], " \t\r\n")
			if found || from+at >= off || before != "" && strings.IndexByte(";{}:)", before[len(before)-1]) < 0 {
				return false
			}
			start := from + i + strings.IndexByte(body[i:], '=') + 1
			stop := b.statementEnd(start)
			if stop > to || !isCallTo(strings.TrimSpace(text[start:stop]), className(text[:start]), functions) {
				return false
			}
			found = true
			hadValue = hadValue || named(text[start:stop])
			always = b.depthAt(from+at)-b.depthAt(from) == 0 && !blockEnds.MatchString(body) &&
				(before == "" || strings.IndexByte(";{}", before[len(before)-1]) >= 0)
			i = stop - from
		}
	}
	return found && (always || !hadValue)
}

// depthAt returns how many brackets of the block are open at the offset.
func (b *phpBlock) depthAt(off int) int {
	depth := 0
	for _, p := range b.pieces {
		if p.start >= off {
			break
		}
		switch p.kind {
		case pieceOpen:
			depth++
		case pieceClose:
			depth--
		}
	}
	return depth
}
