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
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Decl represents a function declaration found in a PHP file.
type Decl struct {
	Path      string // Path to the file containing the declaration
	Source    string // Source text from 'function' to the closing brace
	StartLine int    // First line of the declaration in its file (1-based)
	EndLine   int    // Last line of the declaration in its file (1-based)
}

// NamedDecl pairs a declared function name, as written in the source, with
// its declaration.
type NamedDecl struct {
	Name string // Function name as written in the source
	Decl Decl   // The declaration itself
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
	all     map[string][]Decl       // The same, with the stand-ins of the tests
	methods map[string][]MethodDecl // Lowercase "class::method" -> declarations
	consts  map[string][]constDef   // Exact constant name -> definitions
	calls   map[string]int          // Lowercase name -> calls outside the tests
}

// Index walks every .php file under root and records the functions declared
// outside classes, those inside an `if` included, and the methods of classes
// and enums. The methods of traits are left out.
func Index(root string) (*Idx, error) {
	idx := &Idx{
		decls:   make(map[string][]Decl),
		methods: make(map[string][]MethodDecl),
		consts:  make(map[string][]constDef),
		calls:   make(map[string]int),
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
		decls, methods, consts, err := idx.indexFile(root, path)
		if err != nil {
			// Log but continue
			fmt.Fprintf(os.Stderr, "indexing %s: %v\n", path, err)
			return nil
		}
		for _, def := range consts {
			if inTests(root, path) {
				continue
			}
			idx.consts[def.c.Name] = append(idx.consts[def.c.Name], def)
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
	idx.all = maps.Clone(idx.decls)
	for name, list := range idx.decls {
		idx.decls[name] = withoutTests(root, list)
	}
	return idx, nil
}

// inTests reports whether path is a file of the tests of the project.
func inTests(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = path
	}
	parts := strings.Split(strings.ToLower(filepath.ToSlash(filepath.Dir(rel))), "/")
	return slices.Contains(parts, "test") || slices.Contains(parts, "tests")
}

// withoutTests leaves out the declarations in the tests of the project when
// the same function is also declared outside them: a stand-in written for a
// test does not make the real one ambiguous.
func withoutTests(root string, list []Decl) []Decl {
	var real []Decl
	for _, d := range list {
		rel, err := filepath.Rel(root, d.Path)
		if err != nil {
			rel = d.Path
		}
		parts := strings.Split(strings.ToLower(filepath.ToSlash(filepath.Dir(rel))), "/")
		if !slices.Contains(parts, "test") && !slices.Contains(parts, "tests") {
			real = append(real, d)
		}
	}
	if len(real) == 0 {
		return list
	}
	return real
}

// indexFile parses a single PHP file and returns top-level function declarations
// and method declarations inside classes, and counts the calls in it.
func (i *Idx) indexFile(root, path string) ([]Decl, []MethodDecl, []constDef, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, nil, err
	}

	if !inTests(root, path) {
		countCalls(blank(string(data)), i.calls)
	}
	return parseDecls(string(data), path)
}

// countCalls adds to calls how many times the code, without its texts and
// comments, calls each name. Methods count by their name alone, whatever their
// class is.
func countCalls(code string, calls map[string]int) {
	for i := 0; i < len(code); i++ {
		if code[i] != '(' {
			continue
		}
		start := i
		for start > 0 && isWordByte(code[start-1]) {
			start--
		}
		if start < i && !strings.HasSuffix(strings.TrimRight(code[:start], " &"), "function") {
			calls[strings.ToLower(code[start:i])]++
		}
	}
}

// Calls returns how many times the project calls a function, or a method of
// any class with its name.
func (i *Idx) Calls(name string) int {
	return i.calls[strings.ToLower(name[strings.LastIndexAny(name, `\:`)+1:])]
}

// parseDecls finds the function and method declarations of a file.
func parseDecls(src, path string) ([]Decl, []MethodDecl, []constDef, error) {
	sc := scanner{src: src, code: blank(src), path: path}
	sc.scan(0, len(src), "")
	return sc.decls, sc.methods, findConstants(src), nil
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
	for i < len(rest) && (unicode.IsSpace(rune(rest[i])) || rest[i] == '&') {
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

// FindAll returns what Find does and also the declarations that it leaves out
// because they are stand-ins written for a test. A rule speaks of every
// function with its name, so whoever writes one has to look at all of them.
func (i *Idx) FindAll(name string) []Decl {
	return i.all[strings.ToLower(strings.TrimPrefix(name, "\\"))]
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

// Declared returns every function and method declaration of the index,
// ordered by path, line and name.
func (i *Idx) Declared() (functions []NamedDecl, methods []MethodDecl) {
	for _, list := range i.decls {
		for _, d := range list {
			functions = append(functions, NamedDecl{Name: declName(d.Source), Decl: d})
		}
	}
	for _, list := range i.methods {
		methods = append(methods, list...)
	}
	sort.SliceStable(functions, func(a, b int) bool {
		fa, fb := functions[a].Decl, functions[b].Decl
		if fa.Path != fb.Path {
			return fa.Path < fb.Path
		}
		if fa.StartLine != fb.StartLine {
			return fa.StartLine < fb.StartLine
		}
		return functions[a].Name < functions[b].Name
	})
	sort.SliceStable(methods, func(a, b int) bool {
		ma, mb := methods[a], methods[b]
		if ma.Path != mb.Path {
			return ma.Path < mb.Path
		}
		if ma.StartLine != mb.StartLine {
			return ma.StartLine < mb.StartLine
		}
		return ma.Method < mb.Method
	})
	return functions, methods
}

// ClassesWith returns how many classes of the project declare a method with a
// name, so that a call to it on any object can be told.
func (i *Idx) ClassesWith(method string) int {
	n := 0
	for key := range i.methods {
		if _, name, _ := strings.Cut(key, "::"); name == strings.ToLower(method) {
			n++
		}
	}
	return n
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
