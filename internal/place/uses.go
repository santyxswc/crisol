/*
 * @file uses.go
 * @brief Finds where a PHP file writes what some functions return.
 * @author Santiago Caicedo
 */

package place

import (
	"regexp"
	"slices"
	"strings"
)

// Use is a point of a file that writes the result of a function.
type Use struct {
	Line, Col int // 1-based, of the output statement
	Function  string
	Place     Place
}

// anyOutput matches the keyword of every output statement.
var anyOutput = regexp.MustCompile(`(?i)\b(?:echo|print)\b`)

// Uses returns the points of a PHP file where an output statement writes the
// result of one of the functions as it comes, in a place that is known. Only
// direct calls count, and only those that are given something that may change:
// what f('text') writes is always the same.
//
// A function written `->name` stands for a method with that name of any
// object, for whoever knows that only one class has it.
func Uses(src []byte, functions []string, opts Options) []Use {
	text := string(src)
	functions = slices.DeleteFunc(slices.Clone(functions), func(f string) bool {
		return !containsFold(text, bareName(f))
	})
	if len(functions) == 0 {
		return nil
	}
	blocks := readBlocks(text)
	if n := len(blocks); n > 0 && blocks[n-1].broken {
		return nil
	}
	var uses []Use
	for at, block := range blocks {
		for _, off := range block.outputs(text) {
			out := block.outputAt(text, off)
			if out == nil {
				continue
			}
			for _, f := range functions {
				if !out.calls(text, f) {
					continue
				}
				// Every value of the statement is in the place that this
				// returns, so the result of the function is too.
				//
				// A file that does not start the page may be written anywhere,
				// but an attribute or a script that it opens is its own. Only
				// the text of the page has to be sure.
				p, _ := locateIn(text, blocks, at, off, Options{FragmentsInBody: true})
				if p == HTMLBody {
					p, _ = locateIn(text, blocks, at, off, Options{FragmentsInBody: opts.FragmentsInBody})
				}
				if p != Unknown {
					line := strings.Count(text[:off], "\n") + 1
					col := off - strings.LastIndexByte(text[:off], '\n')
					uses = append(uses, Use{Line: line, Col: col, Function: f, Place: p})
				}
			}
		}
	}
	return uses
}

// objectCall matches a call to a method of an object that is in a variable, or
// in a property of one, up to its parenthesis.
var objectCall = regexp.MustCompile(`^\$\w+(?:\??->\w+)*\??(->\w+)\s*\(`)

// onObject reports whether the code is a call to the method, written `->name`,
// on an object, and nothing else.
func (o *output) onObject(code, method string) bool {
	m := objectCall.FindStringSubmatch(code)
	if m == nil || !strings.EqualFold(m[1], method) {
		return false
	}
	open := len(m[0]) - 1
	return strings.Contains(code[open:], "$") && closing(code[open:]) == len(code)-open-1
}

// ownCall matches a call to a method of the class that the code is in.
var ownCall = regexp.MustCompile(`(?i)\$this->|\b(?:self|static)::`)

// bareName returns the name of a function or method without its namespace or
// class.
func bareName(name string) string {
	return name[strings.LastIndexAny(name, `\:>`)+1:]
}

// containsFold reports whether text contains s without regard to case.
func containsFold(text, s string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(s))
}

// outputs returns the offsets of the output statements of the block.
func (b *phpBlock) outputs(text string) []int {
	if strings.HasPrefix(text[b.start:], "<?=") {
		return []int{b.start}
	}
	var found []int
	for _, m := range anyOutput.FindAllStringIndex(text[b.codeStart:b.codeEnd], -1) {
		if off := b.codeStart + m[0]; b.isCode(off) {
			found = append(found, off)
		}
	}
	return found
}

// calls reports whether one of the values that the statement writes is a call
// to the function with a variable in it.
func (o *output) calls(text, function string) bool {
	for _, p := range o.parts {
		if !p.value || p.noText {
			continue
		}
		code := strings.TrimSpace(text[p.start:p.end])
		if !strings.Contains(code, "$") || !containsFold(code, bareName(function)) {
			continue
		}
		class := ""
		if ownCall.MatchString(code) {
			class = className(text[:o.start]) // it reads all the text before
		}
		if isCallTo(code, class, []string{function}) || o.onObject(code, function) {
			return true
		}
	}
	return false
}
