/*
 * @file scan.go
 * @brief Finds declarations in PHP source whose text and comments are blanked.
 * @author Santiago Caicedo
 */

package deps

import "strings"

// blank returns src with the same length and the same lines, but with spaces
// in the place of comments, strings, heredocs and the HTML outside PHP tags.
// What is left is code: a brace in it is a brace of the program.
func blank(src string) string {
	out := []byte(src)
	wipe := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	i := 0
	// A piece of a program may come without its opening tag.
	if strings.Contains(src, "<?") {
		i = skipHTML(src, 0)
		wipe(0, i)
	}
	for i < len(src) {
		start := i
		switch c := src[i]; {
		case strings.HasPrefix(src[i:], "?>"):
			i = skipHTML(src, i+2)
		case c == '#' && strings.HasPrefix(src[i:], "#["):
			i += 2 // an attribute is code
			continue
		case c == '#' || strings.HasPrefix(src[i:], "//"):
			i = skipLineComment(src, i)
		case strings.HasPrefix(src[i:], "/*"):
			i = skipPast(src, i+2, "*/")
		case c == '\'' || c == '"' || c == '`':
			i = skipQuoted(src, i)
		case strings.HasPrefix(src[i:], "<<<"):
			end := skipHeredoc(src, i)
			if end == i {
				i += 3
				continue
			}
			i = end
		default:
			i++
			continue
		}
		wipe(start, i)
	}
	return string(out)
}

// skipHTML returns the position after the next opening tag of PHP.
func skipHTML(src string, i int) int {
	for i < len(src) {
		at := strings.Index(src[i:], "<?")
		if at < 0 {
			return len(src)
		}
		i += at + 2
		switch {
		case len(src) >= i+3 && strings.EqualFold(src[i:i+3], "php"):
			return i + 3
		case len(src) >= i+3 && strings.EqualFold(src[i:i+3], "xml"):
			continue
		case strings.HasPrefix(src[i:], "="):
			return i + 1
		}
		return i
	}
	return len(src)
}

// skipLineComment returns the end of a comment of one line, which a closing
// tag of PHP also ends.
func skipLineComment(src string, i int) int {
	for i < len(src) && src[i] != '\n' && !strings.HasPrefix(src[i:], "?>") {
		i++
	}
	return i
}

// skipPast returns the position after the next mark, or the end of src.
func skipPast(src string, i int, mark string) int {
	if i >= len(src) {
		return len(src)
	}
	at := strings.Index(src[i:], mark)
	if at < 0 {
		return len(src)
	}
	return i + at + len(mark)
}

// skipQuoted returns the position after the string that starts at i.
func skipQuoted(src string, i int) int {
	quote := src[i]
	for i++; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case quote:
			return i + 1
		}
	}
	return len(src)
}

// skipHeredoc returns the position after the heredoc or nowdoc that starts at
// i, or i when there is none.
func skipHeredoc(src string, i int) int {
	at := i + 3
	for at < len(src) && (src[at] == ' ' || src[at] == '\t') {
		at++
	}
	if at < len(src) && (src[at] == '\'' || src[at] == '"') {
		at++
	}
	end := wordEnd(src, at)
	if end == at || (src[at] >= '0' && src[at] <= '9') {
		return i
	}
	name := src[at:end]
	for {
		line := strings.IndexByte(src[end:], '\n')
		if line < 0 {
			return len(src)
		}
		end += line + 1
		// The closing name may be indented and followed by more code.
		first := end
		for first < len(src) && (src[first] == ' ' || src[first] == '\t') {
			first++
		}
		if strings.HasPrefix(src[first:], name) && wordEnd(src, first) == first+len(name) {
			return first + len(name)
		}
	}
}

// isWordByte reports whether c may be part of a PHP name.
func isWordByte(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// wordEnd returns the end of the name that starts at i.
func wordEnd(src string, i int) int {
	for i < len(src) && isWordByte(src[i]) {
		i++
	}
	return i
}

// scanner collects the declarations of one file. src and code have the same
// length: what is found in code is copied from src.
type scanner struct {
	src, code, path string
	decls           []Decl
	methods         []MethodDecl
}

// space returns the position of the next byte that is not a space.
func (s *scanner) space(i int) int {
	for i < len(s.code) && strings.IndexByte(" \t\r\n\v\f", s.code[i]) >= 0 {
		i++
	}
	return i
}

// closing returns the position after the bracket that closes the one at i, or
// i when nothing closes it.
func (s *scanner) closing(i int, open, end byte) int {
	depth := 0
	for at := i; at < len(s.code); at++ {
		switch s.code[at] {
		case open:
			depth++
		case end:
			if depth--; depth == 0 {
				return at + 1
			}
		}
	}
	return i
}

// scan reads the code between two positions. class is the class it belongs
// to, or "" outside classes.
func (s *scanner) scan(i, to int, class string) {
	static := false
	for i < to {
		if !isWordByte(s.code[i]) {
			if strings.IndexByte(";{}", s.code[i]) >= 0 {
				static = false
			}
			i++
			continue
		}
		start := i
		i = wordEnd(s.code, i)
		if s.isMember(start) {
			continue
		}
		switch strings.ToLower(s.code[start:i]) {
		case "static":
			static = true
		case "function":
			i = s.function(start, i, class, static)
			static = false
		case "class", "interface", "trait", "enum":
			if class == "" {
				i = s.class(start, i)
			}
		}
	}
}

// isMember reports whether the name at i is a variable or a member of a class
// or namespace, and not a keyword: `$class`, `$a->function`, `A::class`.
func (s *scanner) isMember(i int) bool {
	before := strings.TrimRight(s.code[:i], " \t\r\n")
	return strings.HasSuffix(s.code[:i], "$") || strings.HasSuffix(s.code[:i], "\\") ||
		strings.HasSuffix(before, "->") || strings.HasSuffix(before, "::")
}

// function records the declaration whose keyword is at start and ends at i,
// and returns where to go on reading.
func (s *scanner) function(start, i int, class string, static bool) int {
	at := s.space(i)
	if at < len(s.code) && s.code[at] == '&' {
		at = s.space(at + 1)
	}
	nameEnd := wordEnd(s.code, at)
	open := s.space(nameEnd)
	if nameEnd == at || open >= len(s.code) || s.code[open] != '(' {
		return i // a closure, or `use function name;`
	}
	name := s.code[at:nameEnd]
	body := s.closing(open, '(', ')')
	if body == open {
		return i
	}
	// A type may follow, up to the body or to the semicolon of a method
	// without one.
	for body < len(s.code) && s.code[body] != '{' && s.code[body] != ';' {
		body++
	}
	if body >= len(s.code) || s.code[body] == ';' {
		return body
	}
	end := s.closing(body, '{', '}')
	if end == body {
		return body + 1
	}
	source := s.src[start:end]
	first := 1 + strings.Count(s.src[:start], "\n")
	last := first + strings.Count(source, "\n")
	if class == "" {
		s.decls = append(s.decls, Decl{Path: s.path, Source: source, StartLine: first, EndLine: last})
	} else {
		s.methods = append(s.methods, MethodDecl{
			Class: class, Method: name, Source: source, Static: static,
			Path: s.path, StartLine: first, EndLine: last,
		})
	}
	return end
}

// class reads the class, interface, trait or enum whose keyword is at start
// and ends at i, and returns where to go on reading.
func (s *scanner) class(start, i int) int {
	at := s.space(i)
	nameEnd := wordEnd(s.code, at)
	name := s.code[at:nameEnd]
	body := nameEnd
	if name == "" || strings.EqualFold(name, "extends") || strings.EqualFold(name, "implements") {
		if !strings.EqualFold(s.code[start:i], "class") {
			return i // `enum(` or `trait =` are names of other things
		}
		name = "" // a class without a name: nothing can call its methods
	}
	if name == "" && at < len(s.code) && s.code[at] == '(' {
		body = s.closing(at, '(', ')')
	}
	for body < len(s.code) && s.code[body] != '{' && s.code[body] != ';' {
		body++
	}
	if body >= len(s.code) || s.code[body] == ';' {
		return body
	}
	end := s.closing(body, '{', '}')
	if end == body {
		return body + 1
	}
	if name != "" && !strings.EqualFold(s.code[start:i], "trait") {
		s.scan(body+1, end-1, name)
	}
	return end
}
