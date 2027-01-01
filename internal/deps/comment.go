/*
 * @file comment.go
 * @brief Extracts the comment block that sits right above a declaration.
 * @author Santiago Caicedo
 */
package deps

import (
	"strings"
)

// CommentAbove returns the comment (/** */, /* */ or consecutive // or # lines)
// that ends right above the declaration that starts at the given 1-based line,
// skipping at most one blank line and any #[Attribute] lines.
// It returns the comment text without the comment marks and without leading *.
// Returns "" when there is no comment or other code is between the comment and the declaration.
// The result is limited to 1500 runes.
func CommentAbove(src string, line int) string {
	lines := strings.Split(src, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	// line is 1-based, convert to 0-based index of the declaration start
	declIdx := line - 1
	// Move up skipping at most one blank line and any #[Attribute] lines
	i := declIdx - 1
	blankSkipped := false
	for i >= 0 {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			if !blankSkipped {
				blankSkipped = true
				i--
				continue
			}
			break
		}
		// Skip #[Attribute] lines
		if strings.HasPrefix(trimmed, "#[") {
			i--
			continue
		}
		// Found a non-blank, non-attribute line - this should be the comment
		break
	}
	if i < 0 {
		return ""
	}
	// Now i points to the last line of the potential comment
	trimmed := strings.TrimSpace(lines[i])
	var commentLines []string
	// Check for block comment ending here
	if strings.HasSuffix(trimmed, "*/") {
		// Find the start of the block comment
		endIdx := i
		for j := i; j >= 0; j-- {
			t := strings.TrimSpace(lines[j])
			if strings.HasPrefix(t, "/*") {
				// Found the start
				for k := j; k <= endIdx; k++ {
					commentLines = append(commentLines, lines[k])
				}
				return cleanCommentBlock(commentLines)
			}
			if j < i && strings.Contains(t, "*/") {
				break // the line also holds code before its comment
			}
		}
		return ""
	}
	// Check for consecutive line comments (// or #)
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
		for j := i; j >= 0; j-- {
			t := strings.TrimSpace(lines[j])
			if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#[") {
				commentLines = append([]string{lines[j]}, commentLines...)
			} else {
				break
			}
		}
		return cleanLineComments(commentLines)
	}
	return ""
}

// cleanCommentBlock removes the comment delimiters and leading * from a block comment.
func cleanCommentBlock(lines []string) string {
	var parts []string
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		// Remove leading /** or /* or */
		trimmed = strings.TrimPrefix(trimmed, "/**")
		trimmed = strings.TrimPrefix(trimmed, "/*")
		trimmed = strings.TrimSuffix(trimmed, "*/")
		// Remove leading *
		trimmed = strings.TrimPrefix(trimmed, "*")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	result := strings.Join(parts, " ")
	return limitRunes(result, 1500)
}

// cleanLineComments removes the // or # prefix from consecutive line comments.
func cleanLineComments(lines []string) string {
	var parts []string
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		trimmed = strings.TrimPrefix(trimmed, "//")
		trimmed = strings.TrimPrefix(trimmed, "#")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	result := strings.Join(parts, " ")
	return limitRunes(result, 1500)
}

// limitRunes truncates a string to at most n runes.
func limitRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
