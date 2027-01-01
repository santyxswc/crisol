/*
 * @file purpose_test.go
 * @brief Tests for ConfirmPurpose.
 * @author Santiago Caicedo
 */
package propose

import (
	"context"
	"testing"

	"github.com/santyxswc/crisol/internal/llm"
)

// purposeFakeChatter is a fake llm.Chatter for testing.
type purposeFakeChatter struct {
	answers []string
	callIdx int
}

func (f *purposeFakeChatter) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	if f.callIdx >= len(f.answers) {
		return "", nil
	}
	ans := f.answers[f.callIdx]
	f.callIdx++
	return ans, nil
}

func TestConfirmPurpose(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		answers    []string
		input      DescribeInput
		wantSafe   bool
		wantReason string
		wantErr    bool
	}{
		{
			name: "safe answer",
			answers: []string{
				`{"why": "safe", "reason": "escapes HTML"}`,
			},
			input:      DescribeInput{Source: "function esc($x) { return htmlspecialchars($x); }", Comment: "Escapes HTML"},
			wantSafe:   true,
			wantReason: "",
			wantErr:    false,
		},
		{
			name: "format answer",
			answers: []string{
				`{"why": "format", "reason": "adds bold tags"}`,
			},
			input:      DescribeInput{Source: "function bold($x) { return '<b>'.$x.'</b>'; }", Comment: "Makes text bold"},
			wantSafe:   false,
			wantReason: "adds bold tags",
			wantErr:    false,
		},
		{
			name: "convert answer",
			answers: []string{
				`{"why": "convert", "reason": "turns HTML to plain text"}`,
			},
			input:      DescribeInput{Source: "function html2text($x) { return strip_tags($x); }", Comment: "Converts HTML to text"},
			wantSafe:   false,
			wantReason: "turns HTML to plain text",
			wantErr:    false,
		},
		{
			name: "check answer",
			answers: []string{
				`{"why": "check", "reason": "validates URL"}`,
			},
			input:      DescribeInput{Source: "function checkURL($x) { return filter_var($x, FILTER_VALIDATE_URL); }", Comment: "Checks URL"},
			wantSafe:   false,
			wantReason: "validates URL",
			wantErr:    false,
		},
		{
			name: "other answer",
			answers: []string{
				`{"why": "other", "reason": "logs the input"}`,
			},
			input:      DescribeInput{Source: "function log($x) { error_log($x); return $x; }", Comment: "Logs input"},
			wantSafe:   false,
			wantReason: "logs the input",
			wantErr:    false,
		},
		{
			name: "first answer unreadable, second ok",
			answers: []string{
				"not json",
				`{"why": "safe", "reason": "escapes"}`,
			},
			input:      DescribeInput{Source: "function esc($x) { return htmlspecialchars($x); }", Comment: ""},
			wantSafe:   true,
			wantReason: "",
			wantErr:    false,
		},
		{
			name: "both answers unreadable",
			answers: []string{
				"not json",
				"still not json",
			},
			input:      DescribeInput{Source: "function esc($x) { return htmlspecialchars($x); }", Comment: ""},
			wantSafe:   false,
			wantReason: "",
			wantErr:    true,
		},
		{
			name: "invalid why value",
			answers: []string{
				`{"why": "invalid", "reason": "nope"}`,
				`{"why": "safe", "reason": "fixed"}`,
			},
			input:      DescribeInput{Source: "function esc($x) { return htmlspecialchars($x); }", Comment: ""},
			wantSafe:   true,
			wantReason: "",
			wantErr:    false,
		},
		{
			name: "case insensitive why",
			answers: []string{
				`{"why": "SAFE", "reason": "escapes"}`,
			},
			input:      DescribeInput{Source: "function esc($x) { return htmlspecialchars($x); }", Comment: ""},
			wantSafe:   true,
			wantReason: "",
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fc := &purposeFakeChatter{answers: tt.answers}
			safe, reason, err := ConfirmPurpose(context.Background(), fc, tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ConfirmPurpose() error = %v, wantErr %v", err, tt.wantErr)
			}
			if safe != tt.wantSafe {
				t.Errorf("ConfirmPurpose() safe = %v, want %v", safe, tt.wantSafe)
			}
			if reason != tt.wantReason {
				t.Errorf("ConfirmPurpose() reason = %q, want %q", reason, tt.wantReason)
			}
		})
	}
}
