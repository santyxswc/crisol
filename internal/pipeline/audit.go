/*
 * @file audit.go
 * @brief Finds project functions that look like defences although no alarm names them.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"cmp"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/deps"
	"github.com/santyxswc/crisol/internal/engine"
)

// maxAuditLines is the longest function that the audit still tests: a real
// sanitizer is short, and a long one is hard to judge.
const maxAuditLines = 60

// auditSanitizerCalls matches a call to a PHP function that sanitizers use,
// and casts to int or float, in code without strings or comments.
var auditSanitizerCalls = regexp.MustCompile(
	`(?i)\b(htmlspecialchars|htmlentities|strip_tags|addslashes|str_replace|str_ireplace|strtr|preg_replace|preg_match|filter_var|intval|floatval|number_format|ctype_[a-z_]+)\s*\(|\(int\)|\(float\)`)

// auditNameHint matches the names that people give to sanitizers.
var auditNameHint = regexp.MustCompile(`(?i)esc|clean|clear|sanit|limpi|filt|purif|safe|segur|quote|strip|encod|xss|valid|html|attr`)

// auditSkipDirs are directories whose files the audit never reads: tests and
// libraries that many projects carry inside, which are not their own defences.
var auditSkipDirs = map[string]bool{
	"vendor":       true,
	"node_modules": true,
	"tests":        true,
	"test":         true,
	"cache":        true,
	"ckeditor":     true,
	"dompdf":       true,
	"fckeditor":    true,
	"htmlpurifier": true,
	"phpexcel":     true,
	"phpmailer":    true,
	"smarty":       true,
	"tcpdf":        true,
	"third_party":  true,
}

// auditCandidates takes the functions and the methods of the project
// that look like defences although no alarm names them: they call a sanitizer
// (or cast to int or float), they return a value, and they are short. The ones
// that look most like an escaper of HTML come first, and of those, the ones that
// the project calls most. The ones already in
// known, by file and name without case or namespace, are left out, and so is the
// code of CodeIgniter, which comes inside the projects that use it.
func auditCandidates(root string, idx *deps.Idx, known []engine.Candidate) []engine.Candidate {
	type entry struct {
		candidate engine.Candidate
		score     int
		calls     int
	}
	knownSet := make(map[string]bool, len(known))
	for _, c := range known {
		knownSet[auditKey(c.Function, auditRelative(root, c.Declared.Path))] = true
	}
	functions, methods := idx.Declared()
	framework := map[string]bool{}
	for _, m := range methods {
		if strings.HasPrefix(m.Class, "CI_") {
			// system/core/Security.php and system/libraries/Input.php.
			framework[pathpkg.Dir(pathpkg.Dir(auditRelative(root, m.Path)))+"/"] = true
		}
	}

	var entries []entry
	add := func(function, path, source string, start, end int) {
		path = auditRelative(root, path)
		if auditSkipsPath(path) {
			return
		}
		for dir := range framework {
			if dir != "./" && strings.HasPrefix(path, dir) {
				return
			}
		}
		if end-start+1 > maxAuditLines {
			return
		}
		if auditParamCount(source) < 1 {
			return
		}
		code := deps.CodeOnly(source)
		if !auditReturnsValue(code) || !auditSanitizerCalls.MatchString(code) {
			return
		}
		if knownSet[auditKey(function, path)] {
			return
		}
		entries = append(entries, entry{
			candidate: engine.Candidate{
				Function: function,
				Declared: engine.Declared{Path: path, StartLine: start, EndLine: end},
			},
			score: auditScore(function, source),
			calls: idx.Calls(function),
		})
	}

	for _, f := range functions {
		add(f.Name, f.Decl.Path, f.Decl.Source, f.Decl.StartLine, f.Decl.EndLine)
	}
	for _, m := range methods {
		add(m.Class+"::"+m.Method, m.Path, m.Source, m.StartLine, m.EndLine)
	}

	// The more a project trusts a function, the more its test is worth. For
	// equal ones the order by path, line and name of Declared is kept.
	slices.SortStableFunc(entries, func(a, b entry) int {
		return cmp.Or(b.score-a.score, b.calls-a.calls)
	})
	out := make([]engine.Candidate, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.candidate)
	}
	return out
}

// auditKey tells a function of a file, whether its name comes with the namespace,
// as the scanner writes it, or without, as the index does.
func auditKey(function, path string) string {
	return strings.ToLower(function[strings.LastIndex(function, `\`)+1:]) + "\x00" + path
}

// auditHTMLHint matches what the code of an escaper of HTML or JavaScript has
// in it: the functions of PHP for that, or the entities it writes.
var auditHTMLHint = regexp.MustCompile(`(?i)htmlspecialchars|htmlentities|strip_tags|addslashes|&lt;|&quot;|&#0?39;|<script`)

// auditScore says how much a function looks like a defence of a page: what
// its code does counts more than its name.
func auditScore(function, source string) int {
	score := 0
	if auditHTMLHint.MatchString(source) {
		score += 2
	}
	if auditNameHint.MatchString(function[strings.LastIndex(function, ":")+1:]) {
		score++
	}
	return score
}

// auditRelative returns the path of a file from the root of the project, with
// slashes, so that the paths of the scanner and of the index can be compared.
func auditRelative(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && filepath.IsAbs(path) == filepath.IsAbs(root) && !strings.HasPrefix(rel, "..") {
		path = rel
	}
	return filepath.ToSlash(filepath.Clean(path))
}

// auditSkipsPath says whether the file sits under a directory that the audit
// never reads.
func auditSkipsPath(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if auditSkipDirs[strings.ToLower(part)] {
			return true
		}
	}
	return false
}

// auditParamCount counts the parameters of a declaration source. It counts
// the commas at the first level of the parameter list, so that array and
// closure defaults do not confuse it.
func auditParamCount(source string) int {
	open := strings.IndexByte(source, '(')
	if open < 0 {
		return 0
	}
	depth := 0
	params, hasContent := 0, false
	for i := open; i < len(source); i++ {
		switch source[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if hasContent {
					params++
				}
				return params
			}
		case ',':
			if depth == 1 {
				params++
			}
		default:
			if depth == 1 && source[i] != ' ' && source[i] != '\t' && source[i] != '\n' && source[i] != '\r' {
				hasContent = true
			}
		}
	}
	return 0
}

// auditReturnsValue says whether the code returns a value: a return keyword
// followed by something other than a semicolon or the end of a block.
func auditReturnsValue(code string) bool {
	for i := 0; i+6 <= len(code); i++ {
		if code[i:i+6] != "return" {
			continue
		}
		if i > 0 && auditIsWordByte(code[i-1]) {
			continue
		}
		if i+6 < len(code) && auditIsWordByte(code[i+6]) {
			continue
		}
		rest := strings.TrimLeft(code[i+6:], " \t\n\r")
		if rest == "" || rest[0] == ';' || rest[0] == '}' {
			continue
		}
		return true
	}
	return false
}

// auditIsWordByte says whether the byte belongs to a PHP identifier.
func auditIsWordByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b >= 0x80
}
