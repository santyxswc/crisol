/*
 * @file code.go
 * @brief Leaves of a PHP source only what is code.
 * @author Santiago Caicedo
 */

package deps

import (
	"regexp"
	"strings"
)

var (
	// heredocStart matches the opening of a heredoc or a nowdoc, with the
	// word that closes it.
	heredocStart = regexp.MustCompile("^<<<[ \t]*([\"']?)([A-Za-z_\\x80-\\xff][A-Za-z0-9_\\x80-\\xff]*)[\"']?\r?\n")
	// variable matches the name of a variable at the start of a text.
	variable = regexp.MustCompile(`^\$[A-Za-z_\x80-\xff][A-Za-z0-9_\x80-\xff]*`)
)

// CodeOnly returns src without its comments and without the text of its
// strings, so that a search for a word finds only code. A variable written
// inside a string that PHP fills in (double quotes, heredoc) is code: its
// name is kept, between spaces.
func CodeOnly(src string) string {
	var out strings.Builder
	for i := 0; i < len(src); {
		rest := src[i:]
		switch {
		case strings.HasPrefix(rest, "//") || rest[0] == '#':
			if end := strings.IndexByte(rest, '\n'); end >= 0 {
				i += end
			} else {
				i = len(src)
			}
		case strings.HasPrefix(rest, "/*"):
			if end := strings.Index(rest[2:], "*/"); end >= 0 {
				i += end + 4
			} else {
				i = len(src)
			}
			out.WriteByte(' ')
		case rest[0] == '\'' || rest[0] == '"':
			end := 1
			for end < len(rest) && rest[end] != rest[0] {
				if rest[end] == '\\' {
					end++
				}
				end++
			}
			if rest[0] == '"' {
				keepVariables(&out, rest[1:min(end, len(rest))])
			}
			i += end + 1
		case strings.HasPrefix(rest, "<<<"):
			m := heredocStart.FindStringSubmatch(rest)
			if m == nil {
				out.WriteByte(rest[0])
				i++
				continue
			}
			body := rest[len(m[0]):]
			// The closing word starts a line, maybe indented, and no letter
			// or digit follows it.
			closing := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(m[2]) + `($|[^A-Za-z0-9_\x80-\xff])`)
			length, after := len(body), len(body)
			if at := closing.FindStringSubmatchIndex(body); at != nil {
				length, after = at[0], at[2]
			}
			if m[1] != "'" {
				keepVariables(&out, body[:length])
			}
			i += len(m[0]) + after
		default:
			out.WriteByte(rest[0])
			i++
		}
	}
	return out.String()
}

// keepVariables writes to out the names of the variables that PHP would fill
// in inside text.
func keepVariables(out *strings.Builder, text string) {
	out.WriteByte(' ')
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '$':
			if name := variable.FindString(text[i:]); name != "" {
				out.WriteString(name + " ")
				i += len(name) - 1
			}
		}
	}
}
