/*
 * @file value.go
 * @brief Reads a JavaScript literal value, to tell a whole value from code.
 * @author Santiago Caicedo
 */

package oracle

import (
	"regexp"
	"strings"
)

// plainWords matches names and numbers with blanks and plain signs around
// them. Code made only of that calls nothing: a call needs parentheses, a
// template or an object with a method in it, and a change needs an equals sign.
// It has no quotes, slashes or angle brackets either, which could take in the
// code that follows. At worst the script does not run.
var plainWords = regexp.MustCompile(`^[\w$\s.,+*%-]*$`)

// maxDepth is how many arrays and objects a value may have one inside another.
const maxDepth = 200

// inertValue reports whether s, written where a script expects a value, can
// run nothing: it is one literal value, or plain words, or nothing at all.
func inertValue(s string) bool {
	return plainWords.MatchString(s) || literalValue(s)
}

// literalValue reports whether s is exactly one literal JavaScript value,
// with nothing before or after it but blanks: a string between double or
// single quotes, a number, true, false, null, an array or an object of such
// values with string keys. Identifiers, calls, template strings and comments
// are not accepted: anything of the kind would be code that runs.
//
// It says nothing about the end of the script element, which a string may
// contain. The comparison of the structure of the page sees that.
func literalValue(s string) bool {
	p := valueReader{s: s}
	p.blanks()
	if !p.value() {
		return false
	}
	p.blanks()
	return p.i == len(p.s)
}

// blanks are the characters that may be around the parts of a value.
const blanks = " \t\n\r"

// valueReader reads a literal value from the start of a string.
type valueReader struct {
	s     string
	i     int
	depth int // arrays and objects that are open
}

// blanks skips the white space between the parts of a value.
func (p *valueReader) blanks() {
	for p.i < len(p.s) && strings.IndexByte(blanks, p.s[p.i]) >= 0 {
		p.i++
	}
}

// value reads one literal value and reports whether it is well formed.
func (p *valueReader) value() bool {
	if p.i >= len(p.s) {
		return false
	}
	switch c := p.s[p.i]; {
	case c == '"' || c == '\'':
		return p.string()
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	case c == '[' || c == '{':
		if p.depth++; p.depth > maxDepth {
			return false
		}
		defer func() { p.depth-- }()
		if c == '[' {
			return p.array()
		}
		return p.object()
	case strings.HasPrefix(p.s[p.i:], "true"):
		p.i += 4
		return true
	case strings.HasPrefix(p.s[p.i:], "false"):
		p.i += 5
		return true
	case strings.HasPrefix(p.s[p.i:], "null"):
		p.i += 4
		return true
	}
	return false
}

// string reads a string between quotes, whose escapes are made with a
// backslash. A raw line break ends the string in JavaScript, so it is not
// accepted.
func (p *valueReader) string() bool {
	quote := p.s[p.i]
	p.i++
	for p.i < len(p.s) {
		switch c := p.s[p.i]; c {
		case '\\':
			p.i++
			if p.i >= len(p.s) {
				return false // the backslash has nothing to escape
			}
			p.i++
		case quote, '\n', '\r':
			if c == quote {
				p.i++
				return true
			}
			return false
		default:
			p.i++
		}
	}
	return false // the closing quote is missing
}

// number reads a number: an optional minus, digits, optional decimals and
// an optional exponent.
func (p *valueReader) number() bool {
	if p.i < len(p.s) && p.s[p.i] == '-' {
		p.i++
	}
	if !p.digits() {
		return false
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		if !p.digits() {
			return false
		}
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if !p.digits() {
			return false
		}
	}
	return true
}

// digits reads one or more decimal digits.
func (p *valueReader) digits() bool {
	start := p.i
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
	}
	return p.i > start
}

// array reads the values of an array between brackets.
func (p *valueReader) array() bool {
	p.i++ // the opening bracket
	p.blanks()
	if p.i < len(p.s) && p.s[p.i] == ']' {
		p.i++
		return true
	}
	for {
		if !p.value() {
			return false
		}
		p.blanks()
		if p.i >= len(p.s) {
			return false
		}
		if p.s[p.i] == ']' {
			p.i++
			return true
		}
		if p.s[p.i] != ',' {
			return false
		}
		p.i++
		p.blanks()
	}
}

// object reads the members of an object between braces: a string key, a
// colon and a value, separated by commas.
func (p *valueReader) object() bool {
	p.i++ // the opening brace
	p.blanks()
	if p.i < len(p.s) && p.s[p.i] == '}' {
		p.i++
		return true
	}
	for {
		if p.i >= len(p.s) || p.s[p.i] != '"' && p.s[p.i] != '\'' || !p.string() {
			return false
		}
		p.blanks()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return false
		}
		p.i++
		p.blanks()
		if !p.value() {
			return false
		}
		p.blanks()
		if p.i >= len(p.s) {
			return false
		}
		if p.s[p.i] == '}' {
			p.i++
			return true
		}
		if p.s[p.i] != ',' {
			return false
		}
		p.i++
		p.blanks()
	}
}
