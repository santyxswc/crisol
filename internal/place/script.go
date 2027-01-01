/*
 * @file script.go
 * @brief Follows the strings and comments of JavaScript code that is written
 *        in pieces, with PHP blocks between them.
 * @author Santiago Caicedo
 */

package place

import (
	"slices"
	"strings"
)

// jsState says what the code is in the middle of.
type jsState int

const (
	jsCode         jsState = iota // code
	jsString                      // a string, whose quote is in script.quote
	jsLineComment                 // a comment up to the end of the line
	jsBlockComment                // a comment between /* and */
)

// regexWords are the words after which a slash starts a regular expression
// and not a division.
var regexWords = []string{
	"return", "typeof", "case", "in", "of", "do", "else", "void", "delete",
	"throw", "new", "instanceof", "yield", "await", "extends", "default",
}

// conditionWords are the words whose parentheses are followed by a
// statement, which may start with a regular expression.
var conditionWords = []string{"if", "while", "for", "with"}

// script is the state of the JavaScript of a script element or of an event
// handler.
type script struct {
	handler bool // the code is the value of an attribute
	state   jsState
	quote   byte // quote of the string that is open
	// unknown is set when the strings of the rest of the code can no longer
	// be told: after a template literal, a possible regular expression or
	// something that is not valid.
	unknown bool
	cut     bool // the last piece ended in the middle of a token
	last    byte // last byte of code that is not a space, 0 when not known
	word    string
	spaced  bool   // a space or comment came after word
	parens  []bool // for each open parenthesis, whether it is a condition
	divides bool   // a slash after the last `)` is a division
}

// feed reads the next piece of the code.
func (s *script) feed(text string) {
	if text == "" {
		return
	}
	s.cut = false
	for i := 0; i < len(text) && !s.unknown; {
		c := text[i]
		if s.handler {
			// The browser resolves entities before it reads the code, so
			// `&quot;` is a quote. The templates have neither entities nor
			// escapes.
			if c == '\\' {
				s.unknown = true
				return
			}
			if c == '&' {
				if i+1 == len(text) {
					s.cut = true
				} else if text[i+1] == '#' || isWordByte(text[i+1]) {
					s.unknown = true
					return
				}
			}
		}
		switch s.state {
		case jsString:
			i += s.inString(text[i:])
		case jsLineComment:
			if c == '\n' || c == '\r' {
				s.state = jsCode
			} else if strings.HasPrefix(text[i:], "\u2028") || strings.HasPrefix(text[i:], "\u2029") {
				// Two more line breaks of JavaScript, seldom meant as such.
				s.unknown = true
			}
			i++
		case jsBlockComment:
			if strings.HasPrefix(text[i:], "*/") {
				s.state = jsCode
				i++
			} else if text[i:] == "*" {
				s.cut = true
			}
			i++
		default:
			i += s.inCode(text[i:])
		}
	}
}

// inString reads the start of text, which is inside a string, and returns
// the number of bytes read.
func (s *script) inString(text string) int {
	switch text[0] {
	case s.quote:
		s.state = jsCode
		s.last = s.quote
	case '\\':
		if len(text) == 1 {
			s.cut = true
			return 1
		}
		if strings.HasPrefix(text[1:], "\r\n") {
			return 3
		}
		return 2
	case '\n', '\r':
		// A string cannot contain a line break: the code is not valid.
		s.unknown = true
	}
	return 1
}

// inCode reads the start of text, which is code, and returns the number of
// bytes read.
func (s *script) inCode(text string) int {
	c := text[0]
	switch {
	case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
		s.spaced = true
		return 1
	case c == '"' || c == '\'':
		s.state, s.quote = jsString, c
		return 1
	case c == '`':
		s.unknown = true
		return 1
	case strings.HasPrefix(text, "//"):
		s.state, s.spaced = jsLineComment, true
		return 2
	case strings.HasPrefix(text, "/*"):
		s.state, s.spaced = jsBlockComment, true
		return 2
	case strings.HasPrefix(text, "<!--"):
		// Old pages hide the code from older browsers with this, and it is
		// a comment up to the end of the line.
		s.state, s.spaced = jsLineComment, true
		return 4
	case strings.HasPrefix(text, "-->"):
		// The same at the start of a line, and an operator elsewhere.
		s.unknown = true
		return 1
	case c == '/':
		s.cut = len(text) == 1
		s.unknown = s.mayStartRegex()
	case c == '(':
		s.parens = append(s.parens, slices.Contains(conditionWords, s.lastWord()))
	case c == ')':
		s.divides = true
		if n := len(s.parens); n > 0 {
			s.divides = !s.parens[n-1]
			s.parens = s.parens[:n-1]
		}
	case isNameByte(c):
		if s.spaced || !isNameByte(s.last) {
			s.word = ""
		}
		s.word += string(rune(c))
	}
	s.last, s.spaced = c, false
	return 1
}

// lastWord returns the word that the code ends with, or nothing when it ends
// with something else.
func (s *script) lastWord() string {
	if isNameByte(s.last) {
		return s.word
	}
	return ""
}

// mayStartRegex reports whether a slash at this point can start a regular
// expression, which may contain quotes that open no string. A slash after a
// value is a division.
func (s *script) mayStartRegex() bool {
	switch {
	case isNameByte(s.last):
		return slices.Contains(regexWords, s.word)
	case s.last == ')':
		return !s.divides
	}
	return s.last == 0 || strings.IndexByte(`]"'`, s.last) < 0
}

// block goes over a PHP block in the code. A block in the middle of a token
// may complete it in more than one way.
func (s *script) block() {
	if s.cut {
		s.unknown = true
	}
	if s.state == jsCode {
		s.last, s.spaced = 0, false
	}
}

// openString returns the quote of the string that is open, or 0 when the
// code is not in a string or that is not known.
func (s *script) openString() byte {
	if s.unknown || s.cut || s.state != jsString {
		return 0
	}
	return s.quote
}

// wantsValue reports whether the code is at a point where a whole value is
// expected, as after `var a = `.
func (s *script) wantsValue() bool {
	if s.unknown || s.cut || s.handler || s.state != jsCode {
		return false
	}
	return s.last != 0 && strings.IndexByte("=(,:[", s.last) >= 0 || s.lastWord() == "return"
}

// endsValue reports whether the code that follows a value ends its expression,
// so that the value is all there is in it. A line break does not: the
// expression may go on in the next line.
func endsValue(rest string) bool {
	rest = strings.TrimLeft(rest, spaces)
	if rest == "" {
		return false
	}
	if strings.IndexByte(";,)]}", rest[0]) >= 0 {
		return true
	}
	const end = "</script"
	return hasPrefixFold(rest, end) && len(rest) > len(end) && strings.IndexByte(spaces+"/>", rest[len(end)]) >= 0
}

// isNameByte reports whether c can be part of a name or a number in
// JavaScript.
func isNameByte(c byte) bool {
	return isWordByte(c) || c == '$'
}
