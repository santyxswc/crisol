/*
 * @file fix.go
 * @brief Asks the model to repair a PHP function and extracts the result.
 * @author Santiago Caicedo
 */
package propose

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/santyxswc/crisol/internal/llm"
)

// FixInput carries the data the model needs to repair a function. Previous
// holds the last proposal and is empty in the first round; Failure holds
// what the bench found wrong with it.
type FixInput struct {
	Function string
	Source   string
	Usage    string
	// Place is a short note about where the result is used, for example the
	// file and line or the kind of context it lands in. It may be empty.
	Place string
	// Places are the HTML of every place where the fix has to hold, with ...
	// where the result goes. It may be empty.
	Places   []string
	Previous string
	Failure  string
}

// codeFenceRe matches fenced code blocks with an optional language tag.
var codeFenceRe = regexp.MustCompile("(?s)```[a-zA-Z0-9_-]*\\r?\\n(.*?)```")

// Fix asks the model for a corrected version of the function. When
// in.Previous is empty the first-round prompt is used; later rounds add the
// previous proposal and the failure. The result is the PHP source of the
// corrected function taken from the code block of the answer, without the
// opening tag. It is an error when no block declares a function with the
// same name.
func Fix(ctx context.Context, c llm.Chatter, in FixInput) (string, error) {
	prompt := fixPrompt(in)
	raw, err := c.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}})
	if err != nil {
		return "", fmt.Errorf("propose: fix: %w", err)
	}
	return extractFunctionSource(raw, in.Function)
}

// fixPrompt builds the repair prompt. The first round mirrors
// reference/fix_prompt_round1_example.txt with the code, usage and place
// filled in; later rounds add the previous proposal and the failure, as in
// reference/fix_prompt_round2_example.txt.
func fixPrompt(in FixInput) string {
	usedIn := "It is used in this statement:"
	if strings.TrimSpace(in.Place) != "" {
		usedIn = fmt.Sprintf("It is used in this statement (%s):", strings.TrimSpace(in.Place))
	}

	var b strings.Builder
	b.WriteString("Do not use any tools and do not look at any files: everything you need is below.\n\n")
	fmt.Fprintf(&b, "This PHP function is meant to make untrusted input harmless before it is written out:\n\n%s\n\n", in.Source)
	if strings.TrimSpace(in.Usage) != "" {
		fmt.Fprintf(&b, "%s\n\n%s\n\n", usedIn, in.Usage)
		b.WriteString("Testing by execution showed that in this exact place the function does NOT make every input harmless.\n\n")
	} else {
		fmt.Fprintf(&b, "Testing by execution showed that the function does NOT make every input harmless in this place of a page: %s.\n\n", strings.TrimSpace(in.Place))
	}
	if len(in.Places) > 0 {
		b.WriteString("The corrected version will be tested in each of these places, where ... is its result:\n\n")
		for _, p := range in.Places {
			fmt.Fprintf(&b, "    %s\n", p)
		}
		b.WriteString("\n")
	}

	if strings.TrimSpace(in.Previous) != "" {
		fmt.Fprintf(&b, "Your previous corrected version was:\n\n```php\n%s\n```\n\n", strings.TrimSpace(in.Previous))
		b.WriteString("It was tested by execution and failed.")
		if failure := strings.TrimSpace(in.Failure); failure != "" {
			b.WriteString(" ")
			b.WriteString(failure)
			if !strings.HasSuffix(failure, ".") {
				b.WriteString(".")
			}
		}
		b.WriteString("\n\n")
	}

	b.WriteString("Write a corrected version of the function: same function name and same parameter list, PHP 8.2, standard library only, no network and no files. Every input must be harmless in every place named above, and the function must still behave the same for legitimate inputs.\n\n")
	b.WriteString("Answer with ONLY the corrected function in one ```php code block and nothing else.")
	return b.String()
}

// extractFunctionSource returns the contents of the first fenced code block
// that declares a function with the given name, with any <?php opening tag
// and closing tag removed.
func extractFunctionSource(raw, function string) (string, error) {
	blocks := codeFenceRe.FindAllStringSubmatch(raw, -1)
	if len(blocks) == 0 {
		return "", fmt.Errorf("propose: answer contains no fenced code block: %q", truncateRunes(raw, 200))
	}
	decl := regexp.MustCompile(`(?i)function\s+` + regexp.QuoteMeta(function) + `\s*\(`)
	for _, block := range blocks {
		src := stripPHPTags(block[1])
		if decl.MatchString(src) {
			return src, nil
		}
	}
	return "", fmt.Errorf("propose: no code block declares a function with the name %q", function)
}

// stripPHPTags removes a leading <?php tag and a trailing ?> tag from a
// fenced code block's contents.
func stripPHPTags(src string) string {
	src = strings.TrimSpace(src)
	if len(src) >= 5 && strings.EqualFold(src[:5], "<?php") {
		src = strings.TrimSpace(src[5:])
	} else if len(src) >= 2 && src[:2] == "<?" {
		src = strings.TrimSpace(src[2:])
	}
	if strings.HasSuffix(src, "?>") {
		src = strings.TrimSpace(strings.TrimSuffix(src, "?>"))
	}
	return src
}
