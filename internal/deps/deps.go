/*
 * @file deps.go
 * @brief Indexes PHP function and method declarations for dependency resolution.
 * @author Santiago Caicedo
 */

package deps

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Decl represents a function declaration found in a PHP file.
type Decl struct {
	Path   string // Path to the file containing the declaration
	Source string // Source text from 'function' to the closing brace
}

// MethodDecl represents a method declaration found in a PHP class.
type MethodDecl struct {
	Class     string // Class name without namespace
	Method    string // Method name
	Source    string // Source text of the method (from 'function' to closing brace)
	Static    bool   // Whether the method is declared static
	Path      string // Path to the file containing the declaration
	StartLine int    // Line where the method declaration starts
	EndLine   int    // Line where the method declaration ends
}

// Idx holds an index of function and method declarations.
type Idx struct {
	decls   map[string][]Decl       // Lowercase function name -> declarations
	methods map[string][]MethodDecl // Lowercase "class::method" -> declarations
}

// Index walks every .php file under root and records functions declared outside
// classes, interfaces, traits and enums. It also indexes functions inside
// `if (!function_exists(...)) { ... }` blocks, and static methods inside classes.
func Index(root string) (*Idx, error) {
	idx := &Idx{
		decls:   make(map[string][]Decl),
		methods: make(map[string][]MethodDecl),
	}

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(path), ".php") {
			return nil
		}
		decls, methods, err := indexFile(path)
		if err != nil {
			// Log but continue
			fmt.Fprintf(os.Stderr, "indexing %s: %v\n", path, err)
			return nil
		}
		for _, decl := range decls {
			name := strings.ToLower(declName(decl.Source))
			idx.decls[name] = append(idx.decls[name], decl)
		}
		for _, method := range methods {
			key := strings.ToLower(method.Class + "::" + method.Method)
			idx.methods[key] = append(idx.methods[key], method)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return idx, nil
}

// indexFile parses a single PHP file and returns top-level function declarations
// and method declarations inside classes.
func indexFile(path string) ([]Decl, []MethodDecl, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}

	return parseDecls(string(data), path)
}

// parseDecls uses a small lexer to find function and method declarations.
func parseDecls(src, path string) ([]Decl, []MethodDecl, error) {
	var decls []Decl
	var methods []MethodDecl
	l := &lexer{src: src, path: path}

	for l.pos < len(l.src) {
		l.skipWhitespaceAndComments()
		if l.pos >= len(l.src) {
			break
		}

		// Check for class/interface/trait/enum
		if l.matchKeyword("class") || l.matchKeyword("interface") || l.matchKeyword("trait") || l.matchKeyword("enum") {
			isTrait := false
			// Check which keyword we matched by looking back
			keywordStart := l.pos - len("class")
			if keywordStart >= 0 && strings.EqualFold(l.src[keywordStart:l.pos], "trait") {
				isTrait = true
			}
			l.skipWhitespaceAndComments()
			className := l.parseIdentifier()
			l.skipWhitespaceAndComments()
			// Skip extends/implements
			for l.pos < len(l.src) && l.src[l.pos] != '{' && l.src[l.pos] != ';' {
				if l.src[l.pos] == '{' {
					break
				}
				l.pos++
			}
			if l.pos < len(l.src) && l.src[l.pos] == '{' {
				classStart := l.pos
				classEnd := l.matchBraces(classStart)
				if classEnd > classStart && !isTrait {
					// Parse methods inside the class
					classSrc := l.src[classStart:classEnd]
					classMethods := parseClassMethods(classSrc, path, className, classStart, l.src)
					methods = append(methods, classMethods...)
				}
				l.pos = classEnd
			}
			continue
		}

		// Check for function keyword
		if l.matchKeyword("function") {
			start := l.pos - len("function")
			// Parse function name
			l.skipWhitespaceAndComments()
			name := l.parseIdentifier()
			if name == "" {
				continue
			}
			// Parse parameter list (skip until {)
			l.skipWhitespaceAndComments()
			if l.pos < len(l.src) && l.src[l.pos] == '(' {
				l.pos++ // skip (
				l.skipUntilMatching('(', ')')
			}
			l.skipWhitespaceAndComments()
			l.skipReturnType()
			if l.pos < len(l.src) && l.src[l.pos] == '{' {
				// Found function body, match braces to find end
				bodyStart := l.pos
				end := l.matchBraces(bodyStart)
				if end > bodyStart {
					declSource := l.src[start:end]
					decls = append(decls, Decl{Path: path, Source: declSource})
					l.pos = end
					continue
				}
			}
		} else if l.matchKeyword("if") {
			// Check for if (!function_exists(...)) { function ... }
			l.skipWhitespaceAndComments()
			if l.pos < len(l.src) && l.src[l.pos] == '(' {
				l.pos++
				l.skipWhitespaceAndComments()
				if l.matchKeyword("!") {
					l.skipWhitespaceAndComments()
					if l.matchKeyword("function_exists") {
						l.skipWhitespaceAndComments()
						if l.pos < len(l.src) && l.src[l.pos] == '(' {
							l.pos++
							l.skipWhitespaceAndComments()
							// Skip the string literal
							l.skipString()
							l.skipWhitespaceAndComments()
							if l.pos < len(l.src) && l.src[l.pos] == ')' {
								l.pos++
								l.skipWhitespaceAndComments()
								if l.pos < len(l.src) && l.src[l.pos] == '{' {
									// Parse the body of the if for function declarations
									bodyStart := l.pos
									end := l.matchBraces(bodyStart)
									if end > bodyStart {
										// Recursively parse declarations inside the if block
										innerSrc := l.src[bodyStart:end]
										innerDecls, innerMethods, _ := parseDecls(innerSrc, path)
										decls = append(decls, innerDecls...)
										methods = append(methods, innerMethods...)
										l.pos = end
										continue
									}
								}
							}
						}
					}
				}
			}
		} else {
			l.pos++
		}
	}

	return decls, methods, nil
}

// parseClassMethods parses method declarations inside a class body.
// fullSrc is the entire file source, classBodyStart is the position of '{' in the full source.
func parseClassMethods(src, path, className string, classBodyStart int, fullSrc string) []MethodDecl {
	var methods []MethodDecl
	l := &lexer{src: src, path: path}

	for l.pos < len(l.src) {
		l.skipWhitespaceAndComments()
		if l.pos >= len(l.src) {
			break
		}

		// Check for visibility or static keywords
		isStatic := false
		for {
			l.skipWhitespaceAndComments()
			if l.matchKeyword("public") || l.matchKeyword("protected") || l.matchKeyword("private") {
				continue
			}
			if l.matchKeyword("static") {
				isStatic = true
				continue
			}
			break
		}

		// Check for function keyword
		if l.matchKeyword("function") {
			start := l.pos - len("function")
			// Parse method name
			l.skipWhitespaceAndComments()
			methodName := l.parseIdentifier()
			if methodName == "" {
				continue
			}
			// Parse parameter list (skip until {)
			l.skipWhitespaceAndComments()
			if l.pos < len(l.src) && l.src[l.pos] == '(' {
				l.pos++ // skip (
				l.skipUntilMatching('(', ')')
			}
			l.skipWhitespaceAndComments()
			l.skipReturnType()
			if l.pos < len(l.src) && l.src[l.pos] == '{' {
				// Found method body, match braces to find end
				bodyStart := l.pos
				end := l.matchBraces(bodyStart)
				if end > bodyStart {
					methodSource := l.src[start:end]
					// Calculate line numbers using full source
					fullStart := classBodyStart + start
					fullEnd := classBodyStart + end
					startLine := 1
					for i := 0; i < fullStart && i < len(fullSrc); i++ {
						if fullSrc[i] == '\n' {
							startLine++
						}
					}
					endLine := startLine
					for i := fullStart; i < fullEnd && i < len(fullSrc); i++ {
						if fullSrc[i] == '\n' {
							endLine++
						}
					}
					methods = append(methods, MethodDecl{
						Class:     className,
						Method:    methodName,
						Source:    methodSource,
						Static:    isStatic,
						Path:      path,
						StartLine: startLine,
						EndLine:   endLine,
					})
					l.pos = end
					continue
				}
			}
		} else {
			l.pos++
		}
	}

	return methods
}

// declName extracts the function name from a declaration source.
func declName(source string) string {
	// Find "function" keyword
	idx := strings.Index(source, "function")
	if idx == -1 {
		return ""
	}
	rest := source[idx+len("function"):]
	// Skip whitespace
	i := 0
	for i < len(rest) && unicode.IsSpace(rune(rest[i])) {
		i++
	}
	// Read identifier
	start := i
	for i < len(rest) && (unicode.IsLetter(rune(rest[i])) || unicode.IsDigit(rune(rest[i])) || rest[i] == '_' || rest[i] == '\\') {
		i++
	}
	if i > start {
		return rest[start:i]
	}
	return ""
}

// Find returns all declarations for a function name (case-insensitive, without leading backslash).
func (i *Idx) Find(name string) []Decl {
	name = strings.TrimPrefix(name, "\\")
	name = strings.ToLower(name)
	return i.decls[name]
}

// FindMethods returns all method declarations for a class::method name (case-insensitive).
func (i *Idx) FindMethods(class, method string) []MethodDecl {
	key := strings.ToLower(class + "::" + method)
	return i.methods[key]
}

// FindStaticMethod returns the unique static method declaration for a class::method name,
// or an error if none or multiple exist.
func (i *Idx) FindStaticMethod(class, method string) (MethodDecl, error) {
	decls := i.FindMethods(class, method)
	var staticDecls []MethodDecl
	for _, d := range decls {
		if d.Static {
			staticDecls = append(staticDecls, d)
		}
	}
	if len(staticDecls) == 0 {
		return MethodDecl{}, ErrNotFound
	}
	if len(staticDecls) > 1 {
		return MethodDecl{}, ErrAmbiguous
	}
	return staticDecls[0], nil
}

// lexer is a small PHP lexer that skips comments, strings, heredocs/nowdocs, and inline HTML.
type lexer struct {
	src  string
	path string
	pos  int
}

func (l *lexer) skipWhitespaceAndComments() {
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if unicode.IsSpace(rune(ch)) {
			l.pos++
			continue
		}
		// Skip PHP opening tags (<?php, <?, <?=) but not closing tags
		if ch == '<' && l.pos+1 < len(l.src) {
			next := l.src[l.pos+1]
			if next == '?' || next == '=' {
				// <?php ... or <?= ... - skip just the opening tag
				l.pos += 2
				// Skip "php" if present
				if l.pos+2 < len(l.src) && strings.EqualFold(l.src[l.pos:l.pos+3], "php") {
					l.pos += 3
				}
				continue
			}
		}
		// Skip PHP closing tag ?>
		if ch == '?' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '>' {
			l.pos += 2
			continue
		}
		// Check for comments
		if ch == '/' && l.pos+1 < len(l.src) {
			next := l.src[l.pos+1]
			if next == '/' {
				// Single-line comment
				l.pos += 2
				for l.pos < len(l.src) && l.src[l.pos] != '\n' {
					l.pos++
				}
				continue
			}
			if next == '*' {
				// Multi-line comment
				l.pos += 2
				for l.pos+1 < len(l.src) {
					if l.src[l.pos] == '*' && l.src[l.pos+1] == '/' {
						l.pos += 2
						break
					}
					l.pos++
				}
				continue
			}
		}
		// Check for # comment
		if ch == '#' {
			l.pos++
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
			continue
		}
		break
	}
}

func (l *lexer) matchKeyword(keyword string) bool {
	if l.pos+len(keyword) > len(l.src) {
		return false
	}
	if !strings.EqualFold(l.src[l.pos:l.pos+len(keyword)], keyword) {
		return false
	}
	// Check word boundary
	end := l.pos + len(keyword)
	if end < len(l.src) {
		ch := l.src[end]
		if unicode.IsLetter(rune(ch)) || unicode.IsDigit(rune(ch)) || ch == '_' || ch == '\\' {
			return false
		}
	}
	l.pos = end
	return true
}

func (l *lexer) parseIdentifier() string {
	start := l.pos
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if unicode.IsLetter(rune(ch)) || unicode.IsDigit(rune(ch)) || ch == '_' || ch == '\\' {
			l.pos++
		} else {
			break
		}
	}
	if l.pos > start {
		return l.src[start:l.pos]
	}
	return ""
}

func (l *lexer) skipString() {
	if l.pos >= len(l.src) {
		return
	}
	quote := l.src[l.pos]
	if quote != '"' && quote != '\'' {
		return
	}
	l.pos++ // skip opening quote
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if ch == '\\' {
			l.pos += 2 // skip escape sequence
			continue
		}
		if ch == quote {
			l.pos++ // skip closing quote
			break
		}
		l.pos++
	}
}

func (l *lexer) skipHeredoc() {
	// Skip <<<IDENTIFIER ... IDENTIFIER;
	if l.pos+2 >= len(l.src) {
		return
	}
	if !(l.src[l.pos] == '<' && l.src[l.pos+1] == '<' && l.src[l.pos+2] == '<') {
		return
	}
	l.pos += 3 // skip <<<
	// Skip optional whitespace and identifier
	l.skipWhitespaceAndComments()
	// Skip identifier (alphanumeric and underscore)
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		if unicode.IsLetter(rune(ch)) || unicode.IsDigit(rune(ch)) || ch == '_' {
			l.pos++
		} else {
			break
		}
	}
	// Skip to end of line
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		l.pos++
	}
	if l.pos < len(l.src) {
		l.pos++ // skip newline
	}
	// Now skip content until we find the ending identifier at start of line
	// Simplified: just skip to next semicolon at start of line
	for l.pos < len(l.src) {
		if l.src[l.pos] == '\n' {
			l.pos++
			// Check if next line is the ending identifier
			lineStart := l.pos
			for l.pos < len(l.src) && l.src[l.pos] != '\n' && l.src[l.pos] != ';' {
				l.pos++
			}
			if l.pos < len(l.src) && l.src[l.pos] == ';' {
				l.pos++ // skip semicolon
				break
			}
			l.pos = lineStart
		} else {
			l.pos++
		}
	}
}

func (l *lexer) skipUntilMatching(open, close byte) {
	depth := 1
	for l.pos < len(l.src) && depth > 0 {
		ch := l.src[l.pos]
		if ch == '\\' {
			l.pos += 2
			continue
		}
		if ch == '"' || ch == '\'' {
			l.skipString()
			continue
		}
		if ch == '<' && l.pos+2 < len(l.src) && l.src[l.pos+1] == '<' && l.src[l.pos+2] == '<' {
			l.skipHeredoc()
			continue
		}
		if ch == open {
			depth++
		} else if ch == close {
			depth--
		}
		l.pos++
	}
}

// skipReturnType skips the `: type` that may follow a parameter list, up to
// the body or to the semicolon of a declaration without one.
func (l *lexer) skipReturnType() {
	if l.pos >= len(l.src) || l.src[l.pos] != ':' {
		return
	}
	for l.pos < len(l.src) && l.src[l.pos] != '{' && l.src[l.pos] != ';' {
		l.pos++
	}
}

// skipBraces skips a block in braces, with the blocks nested in it.
func (l *lexer) skipBraces() {
	depth := 0
	for l.pos < len(l.src) && depth >= 0 {
		ch := l.src[l.pos]
		if ch == '\\' {
			l.pos += 2
			continue
		}
		if ch == '"' || ch == '\'' {
			l.skipString()
			continue
		}
		if ch == '<' && l.pos+2 < len(l.src) && l.src[l.pos+1] == '<' && l.src[l.pos+2] == '<' {
			l.skipHeredoc()
			continue
		}
		if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
			if depth == 0 {
				l.pos++
				break
			}
		}
		l.pos++
	}
}

func (l *lexer) matchBraces(start int) int {
	depth := 0
	for i := start; i < len(l.src); i++ {
		ch := l.src[i]
		if ch == '\\' {
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			// Skip string
			quote := ch
			i++
			for i < len(l.src) {
				if l.src[i] == '\\' {
					i += 2
					continue
				}
				if l.src[i] == quote {
					break
				}
				i++
			}
			continue
		}
		if ch == '<' && i+2 < len(l.src) && l.src[i+1] == '<' && l.src[i+2] == '<' {
			// Skip heredoc
			i += 3
			for i < len(l.src) && l.src[i] != '\n' {
				i++
			}
			if i < len(l.src) {
				i++
			}
			for i < len(l.src) {
				if l.src[i] == '\n' {
					i++
					lineStart := i
					for i < len(l.src) && l.src[i] != '\n' && l.src[i] != ';' {
						i++
					}
					if i < len(l.src) && l.src[i] == ';' {
						i++
						break
					}
					i = lineStart
				} else {
					i++
				}
			}
			continue
		}
		if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return start
}

var ErrNotFound = errors.New("function not found")
var ErrAmbiguous = errors.New("multiple declarations found")

// FindUnique returns the single declaration for name, or an error if none or multiple.
func (i *Idx) FindUnique(name string) (Decl, error) {
	decls := i.Find(name)
	if len(decls) == 0 {
		return Decl{}, ErrNotFound
	}
	if len(decls) > 1 {
		return Decl{}, ErrAmbiguous
	}
	return decls[0], nil
}

// FindAllMethodsForShortClass returns all method declarations for a given
// short class name and method name, across all namespaces. The class and
// method names are matched case-insensitively.
func (i *Idx) FindAllMethodsForShortClass(class, method string) []MethodDecl {
	key := strings.ToLower(class + "::" + method)
	return i.methods[key]
}
