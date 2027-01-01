/*
 * @file purpose.go
 * @brief Asks a second question to confirm whether a function was written to make text safe.
 * @author Santiago Caicedo
 */
package propose

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/santyxswc/crisol/internal/llm"
)

// PurposeAnswer is the answer to the second question about the function's purpose.
type PurposeAnswer struct {
	Why    string // "safe" | "document" | "format" | "convert" | "check" | "other"
	Reason string
}

// ConfirmPurpose asks a second question to confirm whether the function was
// written to make visitor text safe to write into a page. It shows the comment
// and the code and asks for {"why": "safe"|"format"|"convert"|"check"|"other", "reason": "..."}.
// Returns (true, "", nil) only for "safe". Returns (false, reason, nil) for other answers.
// Returns (false, "", error) when the answer cannot be read after two attempts.
func ConfirmPurpose(ctx context.Context, c llm.Chatter, in DescribeInput) (bool, string, error) {
	prompt := confirmPrompt(in)
	msgs := []llm.Message{{Role: "user", Content: prompt}}
	raw, err := c.Chat(ctx, msgs)
	if err != nil {
		return false, "", fmt.Errorf("propose: confirm purpose: %w", err)
	}
	ans, err := parsePurposeAnswer(raw)
	if err != nil {
		// Ask once more
		msgs = append(msgs, llm.Message{Role: "assistant", Content: truncateRunes(raw, 2000)},
			llm.Message{Role: "user", Content: "That answer could not be read. Answer again with the JSON object only, and no other text."})
		if raw, err = c.Chat(ctx, msgs); err != nil {
			return false, "", fmt.Errorf("propose: confirm purpose: %w", err)
		}
		ans, err = parsePurposeAnswer(raw)
		if err != nil {
			return false, "", err
		}
	}
	if ans.Why == "safe" {
		return true, "", nil
	}
	return false, ans.Reason, nil
}

// confirmPrompt builds the prompt for the second question.
func confirmPrompt(in DescribeInput) string {
	commentSection := ""
	if strings.TrimSpace(in.Comment) != "" {
		commentSection = fmt.Sprintf("\nThe author wrote this comment above it:\n%s\n", in.Comment)
	}

	return fmt.Sprintf(`A PHP project has this function:

%s
%s
Say why its author wrote it. Whether it works is not the question. The code says more than the comment: when it escapes, strips tags or removes what it takes for dangerous, that is why it was written, whatever else it does.

Answer with one JSON object and nothing else, with these keys:
- "why": one of "safe", "document", "format", "convert", "check", "other"
  "safe" = its author wanted that text from a visitor could be written in a page without becoming markup or code (by escaping, stripping tags or removing dangerous parts), even if it fails.
  "document" = its text goes in something that is not a web page: XML, a feed, a CDATA section, Markdown, CSV, an e-mail, a log or the terminal.
  "format" = it gives the text another look.
  "convert" = it changes the kind of the text (HTML to plain text, decoding, encodings, names, ids).
  "check" = it validates or repairs a value.
  "other" = something else.
- "reason": one sentence explaining your choice.

Answer with the JSON object only.`, in.Source, commentSection)
}

// parsePurposeAnswer extracts the JSON object from the raw answer.
func parsePurposeAnswer(raw string) (PurposeAnswer, error) {
	err := fmt.Errorf("propose: confirm purpose answer contains no JSON object: %q", truncateRunes(raw, 200))
	for at := range raw {
		if raw[at] != '{' {
			continue
		}
		var ans PurposeAnswer
		decodeErr := json.NewDecoder(strings.NewReader(raw[at:])).Decode(&ans)
		if decodeErr == nil && (ans.Why != "" || ans.Reason != "") {
			// Normalize why
			ans.Why = strings.ToLower(strings.TrimSpace(ans.Why))
			valid := map[string]bool{"safe": true, "document": true, "format": true, "convert": true, "check": true, "other": true}
			if !valid[ans.Why] {
				return PurposeAnswer{}, fmt.Errorf("invalid why value: %q", ans.Why)
			}
			ans.Reason = strings.TrimSpace(ans.Reason)
			return ans, nil
		}
		if decodeErr != nil {
			err = fmt.Errorf("propose: decode confirm purpose answer: %w", decodeErr)
		}
	}
	return PurposeAnswer{}, err
}
