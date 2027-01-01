/*
 * @file fix_test.go
 * @brief Tests for the fix call against a fake Chatter.
 * @author Santiago Caicedo
 */
package propose

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fixInput returns a sample input used across tests.
func fixInput() FixInput {
	return FixInput{
		Function: "clean_input",
		Source:   "/**\n * Cleans user input before it is used.\n */\nfunction clean_input($value)\n{\n    $value = trim($value);\n    $value = stripslashes($value);\n    return $value;\n}",
		Usage:    "echo '<p>Results for: ' . clean_input($_GET['q']) . '</p>';",
		Place:    "the HTML body of a <p> element",
	}
}

// fencedAnswer is a valid fenced model reply used across tests.
const fencedAnswer = "```php\nfunction clean_input($value)\n{\n    return htmlspecialchars((string) $value, ENT_QUOTES, 'UTF-8');\n}\n```"

// TestFix checks extraction of the corrected function table-driven.
func TestFix(t *testing.T) {
	tests := []struct {
		name       string
		reply      string
		chatterErr error
		wantErr    string
		check      func(t *testing.T, got string)
	}{
		{
			name:  "well-formed fenced answer",
			reply: fencedAnswer,
			check: func(t *testing.T, got string) {
				if !strings.Contains(got, "function clean_input($value)") {
					t.Errorf("got %q, want the corrected function", got)
				}
				if strings.Contains(got, "```") {
					t.Errorf("got %q, want the fences stripped", got)
				}
			},
		},
		{
			name:  "answer with opening and closing php tags is stripped",
			reply: "```php\n<?php\nfunction clean_input($value)\n{\n    return htmlspecialchars((string) $value);\n}\n?>\n```",
			check: func(t *testing.T, got string) {
				if strings.HasPrefix(strings.TrimSpace(got), "<?php") {
					t.Errorf("got %q, want the opening tag stripped", got)
				}
				if strings.HasSuffix(strings.TrimSpace(got), "?>") {
					t.Errorf("got %q, want the closing tag stripped", got)
				}
			},
		},
		{
			name:  "plain fenced block without language tag",
			reply: "```\nfunction clean_input($value)\n{\n    return $value;\n}\n```",
			check: func(t *testing.T, got string) {
				if !strings.Contains(got, "function clean_input($value)") {
					t.Errorf("got %q", got)
				}
			},
		},
		{
			name:  "first block without the function is skipped",
			reply: "```php\nfunction other_fn($value)\n{\n    return $value;\n}\n```\n" + fencedAnswer,
			check: func(t *testing.T, got string) {
				if !strings.Contains(got, "function clean_input($value)") {
					t.Errorf("got %q, want the block that declares clean_input", got)
				}
			},
		},
		{
			name:    "no code block",
			reply:   "Just return htmlspecialchars($value);",
			wantErr: "no fenced code block",
		},
		{
			name:    "code block that does not declare the function",
			reply:   "```php\nfunction other_fn($value)\n{\n    return $value;\n}\n```",
			wantErr: `no code block declares a function with the name "clean_input"`,
		},
		{
			name:       "chatter error is wrapped",
			chatterErr: errors.New("boom"),
			wantErr:    "boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: tt.reply, err: tt.chatterErr}
			got, err := Fix(context.Background(), c, fixInput())
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, got)
			}
		})
	}
}

// TestFixFirstRoundPrompt checks the first-round prompt against the reference example.
func TestFixFirstRoundPrompt(t *testing.T) {
	tests := []struct {
		name  string
		in    FixInput
		check func(t *testing.T, prompt string)
	}{
		{
			name: "contains source, usage and place",
			in:   fixInput(),
			check: func(t *testing.T, prompt string) {
				for _, want := range []string{
					"function clean_input($value)",
					"echo '<p>Results for: ' . clean_input($_GET['q']) . '</p>';",
					"the HTML body of a <p> element",
				} {
					if !strings.Contains(prompt, want) {
						t.Errorf("prompt does not contain %q", want)
					}
				}
			},
		},
		{
			name: "mirrors the round one reference example",
			in:   fixInput(),
			check: func(t *testing.T, prompt string) {
				for _, want := range []string{
					"This PHP function is meant to make untrusted input harmless before it is written out:",
					"It is used in this statement (the HTML body of a <p> element):",
					"Testing by execution showed that in this exact place the function does NOT make every input harmless.",
					"same function name and same parameter list, PHP 8.2, standard library only, no network and no files",
					"Answer with ONLY the corrected function in one ```php code block and nothing else.",
				} {
					if !strings.Contains(prompt, want) {
						t.Errorf("prompt does not contain %q", want)
					}
				}
			},
		},
		{
			name: "first round carries no previous proposal",
			in:   fixInput(),
			check: func(t *testing.T, prompt string) {
				if strings.Contains(prompt, "Your previous corrected version was:") {
					t.Error("first-round prompt mentions a previous version")
				}
			},
		},
		{
			name: "empty place falls back to the plain statement line",
			in:   FixInput{Function: "clean_input", Source: "src", Usage: "usage;"},
			check: func(t *testing.T, prompt string) {
				if !strings.Contains(prompt, "It is used in this statement:\n") {
					t.Error("prompt does not contain the plain statement line")
				}
				if strings.Contains(prompt, "():") {
					t.Error("prompt contains an empty placeholder")
				}
			},
		},
		{
			name: "without a statement the place is named, with every place to hold",
			in:   FixInput{Function: "clean_input", Source: "src", Place: "attr-single", Places: []string{"<b>...</b>", "<i title='...'>"}},
			check: func(t *testing.T, prompt string) {
				if strings.Contains(prompt, "this statement") {
					t.Error("prompt speaks of a statement that it does not have")
				}
				for _, want := range []string{"in this place of a page: attr-single.", "    <b>...</b>\n    <i title='...'>\n"} {
					if !strings.Contains(prompt, want) {
						t.Errorf("prompt does not contain %q", want)
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: fencedAnswer}
			if _, err := Fix(context.Background(), c, tt.in); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(c.got) != 1 || c.got[0].Role != "user" {
				t.Fatalf("got %+v, want a single user message", c.got)
			}
			tt.check(t, c.got[0].Content)
		})
	}
}

// TestFixLaterRoundPrompt checks the later-round prompt adds previous proposal and failure.
func TestFixLaterRoundPrompt(t *testing.T) {
	tests := []struct {
		name  string
		in    FixInput
		check func(t *testing.T, prompt string)
	}{
		{
			name: "adds the previous proposal and the failure",
			in: FixInput{
				Function: "clean_input",
				Source:   "src",
				Usage:    "usage;",
				Place:    "place",
				Previous: "function clean_input($value) { return htmlspecialchars($value); }",
				Failure:  `Legitimate input "C:\\Users\\ana" was altered.`,
			},
			check: func(t *testing.T, prompt string) {
				for _, want := range []string{
					"Your previous corrected version was:",
					"```php\nfunction clean_input($value) { return htmlspecialchars($value); }\n```",
					"It was tested by execution and failed.",
					`Legitimate input "C:\\Users\\ana" was altered.`,
				} {
					if !strings.Contains(prompt, want) {
						t.Errorf("prompt does not contain %q", want)
					}
				}
			},
		},
		{
			name: "later round keeps the same task statement",
			in: FixInput{
				Function: "clean_input",
				Source:   "src",
				Usage:    "usage;",
				Previous: "prev",
				Failure:  "boom",
			},
			check: func(t *testing.T, prompt string) {
				if !strings.Contains(prompt, "same function name and same parameter list, PHP 8.2") {
					t.Error("later-round prompt lost the task statement")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: fencedAnswer}
			if _, err := Fix(context.Background(), c, tt.in); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(c.got) != 1 {
				t.Fatalf("got %+v, want a single message", c.got)
			}
			tt.check(t, c.got[0].Content)
		})
	}
}
