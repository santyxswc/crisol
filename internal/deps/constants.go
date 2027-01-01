/*
 * @file constants.go
 * @brief Finds the constants of a PHP project that are given one literal value.
 * @author Santiago Caicedo
 */

package deps

import (
	"regexp"
	"strings"
)

// Constant is a constant of the project that is defined with one literal
// value, and the PHP statement that defines it only when it is missing.
type Constant struct {
	Name string // name of the constant, as written in the project
	Code string // PHP statement that defines it only when missing
	Line int    // line of the definition in its file (1-based)
}

// Constant reports the constant of the project with the exact given name,
// which is case-sensitive. It gives it only when every definition found
// outside the directories test and tests holds the same literal value; two
// different values, or one definition that is not a literal, give false.
func (i *Idx) Constant(name string) (Constant, bool) {
	defs := i.consts[name]
	if len(defs) == 0 {
		return Constant{}, false
	}
	first := Constant{}
	for n, def := range defs {
		if !def.literal {
			return Constant{}, false
		}
		if n == 0 {
			first = def.c
		} else if def.c.Code != first.Code {
			return Constant{}, false
		}
	}
	return first, true
}

// constDef is one definition of a constant found in the project. A
// definition whose value is not a literal is kept with literal false, so
// that a name with one of them is never served.
type constDef struct {
	c       Constant
	literal bool
}

var (
	// constName matches a PHP name for a constant.
	constName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// literalInt matches an integer literal.
	literalInt = regexp.MustCompile(`^[+-]?[0-9]+$`)
	// literalFloat matches a float literal.
	literalFloat = regexp.MustCompile(`^[+-]?([0-9]+\.[0-9]*|\.[0-9]+|[0-9]+)([eE][+-]?[0-9]+)?$`)
	// literalWord matches true, false and null in any case.
	literalWord = regexp.MustCompile(`^(?i)(true|false|null)$`)
	// literalSingle matches a single-quoted PHP string.
	literalSingle = regexp.MustCompile(`^'(?:[^'\\]|\\.)*'$`)
	// literalDouble matches a double-quoted PHP string without variables.
	literalDouble = regexp.MustCompile(`^"(?:[^"$\\]|\\.)*"$`)
	// literalFlag matches a built-in constant of the flag families that the
	// functions of PHP take.
	literalFlag = regexp.MustCompile(`^(ENT|JSON|FILTER)_[A-Za-z0-9_]+$`)
)

// isLiteralExpr reports whether text is only a literal value: an integer, a
// float, true, false, null, a string without variables, or integers and
// built-in ENT_*, JSON_* and FILTER_* constants joined with |.
func isLiteralExpr(text string) bool {
	expr := strings.TrimSpace(stripComments(text))
	if expr == "" {
		return false
	}
	if literalInt.MatchString(expr) || literalFloat.MatchString(expr) ||
		literalWord.MatchString(expr) || literalSingle.MatchString(expr) ||
		literalDouble.MatchString(expr) {
		return true
	}
	for _, part := range strings.Split(expr, "|") {
		part = strings.TrimSpace(part)
		if !literalInt.MatchString(part) && !literalFlag.MatchString(part) {
			return false
		}
	}
	return true
}

// stripComments returns text without PHP comments, keeping strings whole.
func stripComments(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case c == '\'' || c == '"':
			end := skipQuoted(text, i)
			b.WriteString(text[i:end])
			i = end
		case strings.HasPrefix(text[i:], "//") || strings.HasPrefix(text[i:], "/*") || c == '#':
			var end int
			if strings.HasPrefix(text[i:], "/*") {
				end = skipPast(text, i+2, "*/")
			} else {
				end = skipLineComment(text, i)
			}
			b.WriteByte(' ')
			i = end
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// literalConstants returns the constants that src defines with one literal
// value, each with a statement that defines it only when missing.
func literalConstants(src string) []Constant {
	var out []Constant
	for _, def := range findConstants(src) {
		if def.literal {
			out = append(out, def.c)
		}
	}
	return out
}

// defineCode returns the PHP statement that defines name with the literal
// value only when the constant is not already defined.
func defineCode(name, value string) string {
	q := strings.ReplaceAll(strings.ReplaceAll(name, `\`, `\\`), `'`, `\'`)
	return "defined('" + q + "') || define('" + q + "', " + value + ");"
}

// isBareName reports whether the word at i in code is a name of its own and
// not a member, a variable or the end of another word.
func isBareName(code string, i int) bool {
	if i > 0 && isWordByte(code[i-1]) {
		return false
	}
	if strings.HasSuffix(code[:i], "$") {
		return false
	}
	before := strings.TrimRight(code[:i], " \t\r\n\v\f")
	return !strings.HasSuffix(before, "->") && !strings.HasSuffix(before, "::")
}

// findConstants reads src over its blanked code and returns every definition
// of a constant that it tells by name: a call of define with a literal
// string name, and a top-level const statement. Definitions whose value is
// not a literal come back with literal false.
func findConstants(src string) []constDef {
	code := blank(src)
	var out []constDef
	record := func(nameStart, nameEnd, exprStart, exprEnd int) {
		name := src[nameStart:nameEnd]
		value := src[exprStart:exprEnd]
		def := constDef{c: Constant{
			Name: name,
			Line: 1 + strings.Count(src[:nameStart], "\n"),
		}}
		if constName.MatchString(name) && isLiteralExpr(value) {
			def.literal = true
			def.c.Code = defineCode(name, strings.TrimSpace(stripComments(value)))
		}
		out = append(out, def)
	}
	depth := 0
	for i := 0; i < len(code); {
		switch code[i] {
		case '{', '(', '[':
			depth++
			i++
		case '}', ')', ']':
			depth--
			i++
		default:
			if !isWordByte(code[i]) {
				i++
				continue
			}
			start := i
			i = wordEnd(code, i)
			word := code[start:i]
			switch strings.ToLower(word) {
			case "define":
				if !isBareName(code, start) {
					continue
				}
				if at := sSpace(code, i); at < len(code) && code[at] == '(' {
					if nameStart, nameEnd, exprStart, exprEnd, ok := defineArgs(src, at); ok {
						record(nameStart, nameEnd, exprStart, exprEnd)
					}
				}
			case "const":
				if depth != 0 || !isBareName(code, start) {
					continue
				}
				if nameStart, nameEnd, exprStart, exprEnd, ok := constParts(src, code, i); ok {
					record(nameStart, nameEnd, exprStart, exprEnd)
				}
			}
		}
	}
	return out
}

// sSpace returns the position of the next byte that is not a space, over a
// string that shares its offsets with the blanked code.
func sSpace(s string, i int) int {
	for i < len(s) && strings.IndexByte(" \t\r\n\v\f", s[i]) >= 0 {
		i++
	}
	return i
}

// skipWSComments returns the position after the spaces and the comments
// that start at i in src.
func skipWSComments(src string, i int) int {
	for i < len(src) {
		switch c := src[i]; {
		case strings.IndexByte(" \t\r\n\v\f", c) >= 0:
			i++
		case strings.HasPrefix(src[i:], "//") || c == '#':
			i = skipLineComment(src, i)
		case strings.HasPrefix(src[i:], "/*"):
			i = skipPast(src, i+2, "*/")
		default:
			return i
		}
	}
	return i
}

// defineArgs reads the arguments of the call of define whose open parenthesis
// is at i. The arguments are read on src, with its strings and comments
// whole. It returns the offsets of the name and of the value in src, and
// whether both are there.
func defineArgs(src string, i int) (nameStart, nameEnd, exprStart, exprEnd int, ok bool) {
	at := skipWSComments(src, i+1)
	if at >= len(src) || (src[at] != '\'' && src[at] != '"') {
		return 0, 0, 0, 0, false
	}
	nameStart = at + 1
	nameEnd = skipQuoted(src, at) - 1
	if nameEnd <= nameStart {
		return 0, 0, 0, 0, false
	}
	at = skipWSComments(src, nameEnd+1)
	if at >= len(src) || src[at] != ',' {
		return 0, 0, 0, 0, false
	}
	at = skipWSComments(src, at+1)
	exprStart = at
	depth := 0
	for at < len(src) {
		switch c := src[at]; {
		case c == '\'' || c == '"':
			at = skipQuoted(src, at)
			continue
		case strings.HasPrefix(src[at:], "//") || c == '#':
			at = skipLineComment(src, at)
			continue
		case strings.HasPrefix(src[at:], "/*"):
			at = skipPast(src, at+2, "*/")
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')':
			if depth == 0 {
				return nameStart, nameEnd, exprStart, at, true
			}
			depth--
		case c == ']' || c == '}':
			depth--
		case c == ',':
			if depth == 0 {
				return nameStart, nameEnd, exprStart, at, true
			}
		}
		at++
	}
	return 0, 0, 0, 0, false
}

// constParts reads the top-level const statement whose keyword ends at i. It
// returns the offsets of the name and of the value in src, and whether the
// statement has the shape `const NAME = value;`.
func constParts(src, code string, i int) (nameStart, nameEnd, exprStart, exprEnd int, ok bool) {
	at := sSpace(code, i)
	if at >= len(code) || !isWordByte(code[at]) {
		return 0, 0, 0, 0, false
	}
	nameStart = at
	nameEnd = wordEnd(code, at)
	at = sSpace(code, nameEnd)
	if nameEnd == nameStart || at >= len(code) || code[at] != '=' {
		return 0, 0, 0, 0, false
	}
	at = sSpace(code, at+1)
	exprStart = at
	for at < len(code) && code[at] != ';' {
		at++
	}
	if at >= len(code) {
		return 0, 0, 0, 0, false
	}
	return nameStart, nameEnd, exprStart, at, true
}
