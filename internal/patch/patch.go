/*
 * @file patch.go
 * @brief Builds a unified diff that replaces a function in a source file.
 * @author Santiago Caicedo
 */

package patch

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// contextLines is the number of unchanged lines shown around each change.
const contextLines = 3

// errNoChange is returned when the new source equals the old one.
var errNoChange = errors.New("nothing to change")

// Unified returns a unified diff that replaces lines startLine..endLine
// (1-based, inclusive) of old with newSource. The diff keeps three lines of
// context and uses the headers "--- a/<path>" and "+++ b/<path>" with
// forward slashes, so that git apply and patch -p1 accept it.
func Unified(path string, old []byte, startLine, endLine int, newSource string) (string, error) {
	if startLine < 1 || endLine < startLine {
		return "", fmt.Errorf("lines out of range: %d..%d", startLine, endLine)
	}
	// A line keeps its "\r": a file may mix both line endings.
	text := string(old)
	hasFinalNewline := strings.HasSuffix(text, "\n")
	oldLines := strings.Split(text, "\n")
	if hasFinalNewline {
		oldLines = oldLines[:len(oldLines)-1]
	}
	if endLine > len(oldLines) {
		return "", fmt.Errorf("lines out of range: %d..%d of %d lines", startLine, endLine, len(oldLines))
	}
	// The lines are replaced whole, so nothing else may be in them.
	if whole := strings.Join(oldLines[startLine-1:endLine], "\n"); !onlyFunction.MatchString(whole) {
		return "", errors.New("the lines do not contain a function declaration and nothing else")
	}

	indent := leadingIndent(oldLines[startLine-1])
	newLines := splitNewSource(newSource, indent)
	if strings.HasSuffix(oldLines[startLine-1], "\r") {
		for i := range newLines {
			newLines[i] += "\r"
		}
	}

	// The new source must differ from the old function.
	if equalLines(oldLines[startLine-1:endLine], newLines) {
		return "", errNoChange
	}

	// Full new file: the range replaced by the new lines.
	all := make([]string, 0, len(oldLines)+len(newLines))
	all = append(all, oldLines[:startLine-1]...)
	all = append(all, newLines...)
	all = append(all, oldLines[endLine:]...)

	return render(strings.ReplaceAll(path, `\`, "/"), oldLines, all, !hasFinalNewline), nil
}

// onlyFunction matches a function or method declaration with nothing before
// its modifiers and nothing after its closing brace.
var onlyFunction = regexp.MustCompile(`(?is)^\s*((public|protected|private|static|final)\s+)*function\b.*\}\s*$`)

// leadingIndent returns the whitespace before the first character of line.
func leadingIndent(line string) string {
	for i, r := range line {
		if r != ' ' && r != '\t' {
			return line[:i]
		}
	}
	return line
}

// splitNewSource splits newSource into lines and applies indent to every
// line that has none itself. A trailing newline of newSource does not add
// an empty final line.
func splitNewSource(newSource, indent string) []string {
	src := strings.ReplaceAll(newSource, "\r\n", "\n")
	src = strings.TrimSuffix(src, "\n")
	if src == "" {
		return nil
	}
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		if line != "" && leadingIndent(line) == "" {
			lines[i] = indent + line
		}
	}
	return lines
}

// equalLines compares two slices of lines.
func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// lcsTable computes the longest-common-subsequence lengths of a and b.
func lcsTable(a, b []string) [][]int {
	n, m := len(a), len(b)
	table := make([][]int, n+1)
	for i := range table {
		table[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else if table[i+1][j] >= table[i][j+1] {
				table[i][j] = table[i+1][j]
			} else {
				table[i][j] = table[i][j+1]
			}
		}
	}
	return table
}

// op is one line of the diff: its operation, old and new 0-based indexes
// (-1 when the line exists only on one side) and its text.
type op struct {
	oldLine int
	newLine int
	kind    byte // ' ', '-' or '+'
	text    string
}

// diffOps walks the LCS table and returns the edit operations between a and b.
func diffOps(a, b []string) []op {
	// What both files have before and after the change is not compared: the
	// table has one cell for each pair of lines.
	var ops []op
	i, j := 0, 0
	for i < len(a) && j < len(b) && a[i] == b[j] {
		ops = append(ops, op{oldLine: i, newLine: j, kind: ' ', text: a[i]})
		i++
		j++
	}
	endA, endB := len(a), len(b)
	for endA > i && endB > j && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	baseA, baseB := i, j
	table := lcsTable(a[i:endA], b[j:endB])
	for i < endA && j < endB {
		switch {
		case a[i] == b[j]:
			ops = append(ops, op{oldLine: i, newLine: j, kind: ' ', text: a[i]})
			i++
			j++
		case table[i+1-baseA][j-baseB] >= table[i-baseA][j+1-baseB]:
			ops = append(ops, op{oldLine: i, newLine: -1, kind: '-', text: a[i]})
			i++
		default:
			ops = append(ops, op{oldLine: -1, newLine: j, kind: '+', text: b[j]})
			j++
		}
	}
	for ; i < endA; i++ {
		ops = append(ops, op{oldLine: i, newLine: -1, kind: '-', text: a[i]})
	}
	for ; j < endB; j++ {
		ops = append(ops, op{oldLine: -1, newLine: j, kind: '+', text: b[j]})
	}
	for ; i < len(a); i++ {
		ops = append(ops, op{oldLine: i, newLine: j, kind: ' ', text: a[i]})
		j++
	}
	return ops
}

// group splits the operations into hunks. Two changes share one when the
// lines between them would be the context of both.
func group(ops []op) [][]op {
	var groups [][]op
	start, end := -1, -1 // the hunk being built, with its context
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		if start >= 0 && i-contextLines > end {
			groups = append(groups, ops[start:end])
			start = -1
		}
		if start < 0 {
			start = max(0, i-contextLines)
		}
		end = min(len(ops), i+1+contextLines)
	}
	if start >= 0 {
		groups = append(groups, ops[start:end])
	}
	return groups
}

// render builds the whole patch text for one file. noNewline says that
// neither file ends in a line break.
func render(path string, oldLines, newLines []string, noNewline bool) string {
	var b strings.Builder
	b.WriteString("--- a/" + path + "\n+++ b/" + path + "\n")
	for _, g := range group(diffOps(oldLines, newLines)) {
		oldStart, newStart, oldCount, newCount := 0, 0, 0, 0
		for _, o := range g {
			if o.kind != '+' {
				if oldCount == 0 {
					oldStart = o.oldLine + 1
				}
				oldCount++
			}
			if o.kind != '-' {
				if newCount == 0 {
					newStart = o.newLine + 1
				}
				newCount++
			}
		}
		fmt.Fprintf(&b, "@@ -%s +%s @@\n", rangeSpec(oldStart, oldCount), rangeSpec(newStart, newCount))
		for _, o := range g {
			b.WriteString(string(o.kind) + o.text + "\n")
			lastOld := o.kind != '+' && o.oldLine == len(oldLines)-1
			lastNew := o.kind != '-' && o.newLine == len(newLines)-1
			if noNewline && (lastOld || lastNew) {
				b.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	return b.String()
}

// rangeSpec formats a hunk range: "start" for one line, "start,count"
// otherwise, and "start,0" for an empty old side.
func rangeSpec(start, count int) string {
	if count == 1 {
		return fmt.Sprintf("%d", start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}
