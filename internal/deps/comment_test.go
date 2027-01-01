/*
 * @file comment_test.go
 * @brief Tests for CommentAbove.
 * @author Santiago Caicedo
 */
package deps

import (
	"strings"
	"testing"
)

func TestCommentAbove(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		src      string
		line     int
		expected string
	}{
		{
			name:     "docblock comment",
			src:      "/**\n * This function cleans input\n * @param string $x\n */\nfunction clean($x) {\n}\n",
			line:     5,
			expected: "This function cleans input @param string $x",
		},
		{
			name:     "block comment",
			src:      "/*\n * Cleans the input\n */\nfunction clean($x) {\n}\n",
			line:     4,
			expected: "Cleans the input",
		},
		{
			name:     "consecutive // comments",
			src:      "// Cleans input\n// Removes bad chars\nfunction clean($x) {\n}\n",
			line:     3,
			expected: "Cleans input Removes bad chars",
		},
		{
			name:     "consecutive # comments",
			src:      "# Cleans input\n# Removes bad chars\nfunction clean($x) {\n}\n",
			line:     3,
			expected: "Cleans input Removes bad chars",
		},
		{
			name:     "one blank line between comment and declaration",
			src:      "// Cleans input\n\nfunction clean($x) {\n}\n",
			line:     3,
			expected: "Cleans input",
		},
		{
			name:     "attribute line skipped",
			src:      "// Cleans input\n#[Attribute]\nfunction clean($x) {\n}\n",
			line:     3,
			expected: "Cleans input",
		},
		{
			name:     "no comment",
			src:      "function clean($x) {\n}\n",
			line:     1,
			expected: "",
		},
		{
			name:     "code between comment and declaration",
			src:      "// Cleans input\n$x = 1;\nfunction clean($x) {\n}\n",
			line:     4,
			expected: "",
		},
		{
			name:     "two blank lines - only one skipped",
			src:      "// Cleans input\n\n\nfunction clean($x) {\n}\n",
			line:     5,
			expected: "",
		},
		{
			name:     "comment above attribute above declaration",
			src:      "/**\n * Cleans\n */\n#[Attr]\nfunction clean($x) {\n}\n",
			line:     5,
			expected: "Cleans",
		},
		{
			name:     "limit 1500 runes",
			src:      "// " + strings.Repeat("a", 2000) + "\nfunction clean($x) {\n}\n",
			line:     2,
			expected: strings.Repeat("a", 1500),
		},
		{
			name:     "mixed // and # consecutive",
			src:      "// First\n# Second\nfunction clean($x) {\n}\n",
			line:     3,
			expected: "First Second",
		},
		{
			name:     "two slashes inside a block comment",
			src:      "/*\n * Starts\n // Not a line comment\n */\nfunction clean($x) {\n}\n",
			line:     5,
			expected: "Starts // Not a line comment",
		},
		{
			name:     "comment after declaration not returned",
			src:      "function clean($x) {\n}\n// This is after\n",
			line:     1,
			expected: "",
		},
		{
			name:     "empty comment lines removed",
			src:      "// First\n//\n// Third\nfunction clean($x) {\n}\n",
			line:     4,
			expected: "First Third",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result := CommentAbove(tt.src, tt.line)
			if result != tt.expected {
				t.Errorf("CommentAbove() = %q, want %q", result, tt.expected)
			}
		})
	}
}
