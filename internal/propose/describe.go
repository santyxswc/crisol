/*
 * @file describe.go
 * @brief Asks the model what a PHP function does and parses the answer.
 * @author Santiago Caicedo
 */
package propose

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/llm"
)

// validClasses lists the description classes the bench understands. "none"
// means the function is not a defence; "insufficient" means the code shown
// is not enough to tell.
var validClasses = []string{
	"html-escaper",
	"js-escaper",
	"sql-escaper",
	"shell-escaper",
	"path-check",
	"url-check",
	"number",
	"none",
	"insufficient",
}

// Description is the model's proposal about what a function does. It is a
// proposal only; the test bench decides by running the function.
type Description struct {
	Class    string
	Call     string
	Reason   string
	Evidence string // words of the comment or the code that show what it was written for, or "" when they are not there
}

// DescribeInput carries the data the model needs to describe a function.
type DescribeInput struct {
	Function string
	Source   string
	// Usage is the source line where the project uses the result.
	Usage string
	// Param is the parameter index (0-based, -1 for receiver) where untrusted data enters.
	Param int
	// Comment is the comment block that sits right above the declaration,
	// without the comment marks and leading *.
	Comment string
}

// descriptionJSON is the wire format the model is asked to produce.
type descriptionJSON struct {
	Class    string `json:"class"`
	Call     string `json:"call"`
	Reason   string `json:"reason"`
	Evidence string `json:"evidence"`
}

// Describe asks the model to classify the function and returns a sanitized
// Description. An answer whose class is not in the list, or whose call does
// not contain $x or does not name the function, becomes Class
// "insufficient" with the reason.
func Describe(ctx context.Context, c llm.Chatter, in DescribeInput) (Description, error) {
	msgs := []llm.Message{{Role: "user", Content: describePrompt(in)}}
	raw, err := c.Chat(ctx, msgs)
	if err != nil {
		return Description{}, fmt.Errorf("propose: describe: %w", err)
	}
	d, err := parseDescription(raw)
	if err != nil {
		// An answer that cannot be read is asked for once more.
		msgs = append(msgs, llm.Message{Role: "assistant", Content: truncateRunes(raw, 2000)},
			llm.Message{Role: "user", Content: "That answer could not be read. Answer again with the JSON object only, and no other text."})
		if raw, err = c.Chat(ctx, msgs); err != nil {
			return Description{}, fmt.Errorf("propose: describe: %w", err)
		}
		d, err = parseDescription(raw)
	}
	if err != nil {
		return Description{}, err
	}
	out := sanitizeDescription(d, in.Function, in.Param)
	if out.Class == "none" || out.Class == "insufficient" {
		out.Evidence = ""
	}
	out.Evidence = checkedEvidence(out.Evidence, in.Comment, in.Source)
	return out, nil
}

// describePrompt builds the single-message prompt for the describe call.
func describePrompt(in DescribeInput) string {
	paramDesc := ""
	if in.Param == -1 {
		paramDesc = "The untrusted value is in the object the method is called on."
	} else {
		named := ""
		if name := paramName(in.Source, in.Param); name != "" {
			named = ", the parameter " + name
		}
		paramDesc = fmt.Sprintf("The untrusted value goes in the %s argument of the function%s. In your call, $x must be the %s argument.",
			ordinal(in.Param), named, ordinal(in.Param))
	}

	commentSection := ""
	if strings.TrimSpace(in.Comment) != "" {
		commentSection = fmt.Sprintf("\n\nThe author wrote this comment above it:\n%s\n", in.Comment)
	}

	return fmt.Sprintf(`A PHP project calls this function of its own on data that comes from the request, and writes the result into a page:

%s

The result is used in this statement:%s

%s%s

Say what the author of the function meant it for. Do not judge whether it works: that is tested separately, by running the function on attack strings, and your opinion on that is not used. A function that tries to clean text and fails is still an escaper. The code says more than the comment: a function that calls htmlspecialchars or strip_tags, that replaces < or quotes by entities, or that keeps only a list of allowed characters is a defence even when its comment only speaks of a format or a length.

Answer with one JSON object and nothing else, with these keys:
- "class": what the function is meant to do with that argument. One of:
  "html-escaper": make text safe to write into an HTML page, by escaping, stripping tags or filtering markup, whether or not it succeeds.
  "js-escaper": make text safe inside JavaScript.
  "sql-escaper", "shell-escaper", "path-check", "url-check": the same for a SQL query, a shell command, a file path, a URL.
  "number": turn the value into a number, also when it is then written with decimals.
  "none": the function has another purpose, such as formatting, translating, looking something up, cutting a part out of a name or building a URL or a tag. It is not a defence. Also checking or repairing an encoding, turning HTML into plain text for a mail or a text box, decoding entities, replacing links, shortcodes or smileys, adding line breaks, preparing a date format, building an element id or a CSS class.
  "insufficient": the code shown does not let you tell what the function is for or how to call it.
- "call": a PHP expression that calls the function on the variable $x, for example `+"`%s($x)`"+`. The argument at the position of the untrusted value must be exactly $x, and $x must not appear anywhere else in the call. Give the other arguments the values that the statement above uses, or plain defaults. Write every other argument as a literal or a constant built into PHP: no variable or constant of the program exists where the call is run.
- "reason": one sentence.
- "evidence": the words, copied exactly from the comment, the name or the code, that show that the author meant it to make text safe; empty when class is "none" or "insufficient".

Answer with the JSON object only.`, in.Source, in.Usage, paramDesc, commentSection, in.Function)
}

// ordinal returns the English ordinal of a parameter index that starts at
// zero: "first" for 0, "second" for 1.
func ordinal(index int) string {
	words := []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth"}
	if index >= 0 && index < len(words) {
		return words[index]
	}
	return fmt.Sprintf("%dth", index+1)
}

// paramName returns the name of the parameter at index in the declaration
// that source starts with, such as "$name", or "" when it cannot be read.
func paramName(source string, index int) string {
	open := strings.Index(source, "(")
	if open < 0 {
		return ""
	}
	depth, end := 0, -1
	for i := open; i < len(source) && end < 0; i++ {
		switch source[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
			if depth == 0 {
				end = i
			}
		}
	}
	if end < 0 {
		return ""
	}
	params := splitTopLevelArgs(source[open+1 : end])
	if index < 0 || index >= len(params) {
		return ""
	}
	param := params[index]
	if eq := strings.Index(param, "="); eq >= 0 {
		param = param[:eq]
	}
	dollar := strings.LastIndex(param, "$")
	if dollar < 0 {
		return ""
	}
	return strings.TrimSpace(param[dollar:])
}

// parseDescription extracts the JSON object from the raw answer, tolerating
// code fences and prose around the object.
func parseDescription(raw string) (descriptionJSON, error) {
	err := fmt.Errorf("propose: describe answer contains no JSON object: %q", truncateRunes(raw, 200))
	// The first object that reads well and says something is the answer: some
	// models write braces before it, and some go on writing after it.
	for at := range raw {
		if raw[at] != '{' {
			continue
		}
		var d descriptionJSON
		decodeErr := json.NewDecoder(strings.NewReader(raw[at:])).Decode(&d)
		if decodeErr == nil && d != (descriptionJSON{}) {
			return d, nil
		}
		if decodeErr != nil {
			err = fmt.Errorf("propose: decode describe answer: %w", decodeErr)
		}
	}
	return descriptionJSON{}, err
}

// sanitizeDescription enforces the class list and the call shape, rewriting
// bad answers to Class "insufficient" with an explanatory reason.
func sanitizeDescription(d descriptionJSON, function string, param int) Description {
	class := strings.ToLower(strings.TrimSpace(d.Class))
	call := strings.TrimSpace(d.Call)
	// Trim one trailing semicolon if present
	call = strings.TrimSuffix(call, ";")
	call = strings.TrimSpace(call)
	reason := d.Reason

	if !slices.Contains(validClasses, class) {
		return Description{
			Class:  "insufficient",
			Reason: fmt.Sprintf("model returned class %q which is not in the list", d.Class),
		}
	}

	if class != "insufficient" {
		if !strings.Contains(call, "$x") {
			return Description{
				Class:  "insufficient",
				Reason: fmt.Sprintf("call %q does not contain $x", d.Call),
			}
		}
		// For static methods, the function name from analyzer may be namespaced (Glpi\Toolbox\URL::sanitizeURL)
		// but the call uses the short name (URL::sanitizeURL). Check if the call contains the short name.
		callFunctionName := function
		if strings.Contains(function, "::") {
			// Use short class name for comparison
			parts := strings.Split(function, "::")
			if len(parts) == 2 {
				fullClass := parts[0]
				method := parts[1]
				if idx := strings.LastIndex(fullClass, "\\"); idx >= 0 {
					callFunctionName = fullClass[idx+1:] + "::" + method
				}
			}
		}
		call = staticForm(call, callFunctionName)
		if function != "" && !strings.Contains(strings.ToLower(call), strings.ToLower(callFunctionName)) {
			return Description{
				Class:  "insufficient",
				Reason: fmt.Sprintf("call %q does not name the function %q", d.Call, callFunctionName),
			}
		}
		// Validate that the argument at parameter position is exactly $x and $x appears nowhere else
		if rejectReason := validateCallArg(call, callFunctionName, param); rejectReason != "" {
			return Description{
				Class:  "insufficient",
				Reason: rejectReason,
			}
		}
	}

	return Description{
		Class:    class,
		Call:     call,
		Reason:   reason,
		Evidence: d.Evidence,
	}
}

// staticForm writes a call that starts on a new object, as in
// "(new Short())->method($x)", in the form that the bench takes,
// "Short::method($x)": the bench makes the object itself when the method needs
// one. A constructor with arguments is left as it is, and so is any other call.
func staticForm(call, function string) string {
	class, method, ok := strings.Cut(function, "::")
	if !ok {
		return call
	}
	onNew := regexp.MustCompile(`(?i)^\(\s*new\s+\\?(?:\w+\\)*` + regexp.QuoteMeta(class) +
		`\s*(?:\(\s*\)\s*)?\)\s*->\s*` + regexp.QuoteMeta(method) + `\s*\(`)
	loc := onNew.FindStringIndex(call)
	if loc == nil {
		return call
	}
	return function + "(" + call[loc[1]:]
}

// validateCallArg checks that the argument at the parameter position is exactly $x
// and $x appears nowhere else in the call.
func validateCallArg(call, function string, param int) string {
	// Find the function name and the opening parenthesis
	// For static methods (Class::method), function contains "::"
	funcIdx := strings.Index(call, function)
	if funcIdx == -1 {
		return fmt.Sprintf("call %q does not contain function name %q", call, function)
	}
	parenIdx := strings.Index(call[funcIdx:], "(")
	if parenIdx == -1 {
		return fmt.Sprintf("call %q has no opening parenthesis", call)
	}
	parenIdx += funcIdx

	// Find matching closing parenthesis
	depth := 0
	closeIdx := -1
	for i := parenIdx; i < len(call); i++ {
		ch := call[i]
		if ch == '(' {
			depth++
		} else if ch == ')' {
			depth--
			if depth == 0 {
				closeIdx = i
				break
			}
		}
	}
	if closeIdx == -1 {
		return fmt.Sprintf("call %q has unmatched parentheses", call)
	}

	// Extract arguments
	argsStr := call[parenIdx+1 : closeIdx]
	args := splitTopLevelArgs(argsStr)

	if param == -1 {
		// Method call: $obj->method(...) or Class::method(...)
		// For -1, the receiver is before the function name
		// We can't easily validate this, so just check $x appears exactly once in the whole call
		count := strings.Count(call, "$x")
		if count != 1 {
			return fmt.Sprintf("for method receiver (param -1), $x must appear exactly once in call %q", call)
		}
		return ""
	}

	if param >= len(args) {
		return fmt.Sprintf("call %q has only %d arguments but param %d was requested", call, len(args), param)
	}

	arg := strings.TrimSpace(args[param])
	if arg != "$x" {
		return fmt.Sprintf("argument at parameter %d in call %q is %q, must be exactly $x", param, call, arg)
	}

	// Check $x appears nowhere else
	totalX := strings.Count(call, "$x")
	if totalX != 1 {
		return fmt.Sprintf("$x appears %d times in call %q, must appear exactly once (at parameter %d)", totalX, call, param)
	}

	return ""
}

// splitTopLevelArgs splits a comma-separated argument list at top level,
// respecting nested parentheses, brackets, braces, and quoted strings.
func splitTopLevelArgs(s string) []string {
	var args []string
	var current strings.Builder
	depthParen := 0
	depthBracket := 0
	depthBrace := 0
	inSingleQuote := false
	inDoubleQuote := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]

		if escaped {
			current.WriteByte(ch)
			escaped = false
			continue
		}

		if ch == '\\' && (inSingleQuote || inDoubleQuote) {
			current.WriteByte(ch)
			escaped = true
			continue
		}

		if ch == '\'' && !inDoubleQuote {
			inSingleQuote = !inSingleQuote
			current.WriteByte(ch)
			continue
		}

		if ch == '"' && !inSingleQuote {
			inDoubleQuote = !inDoubleQuote
			current.WriteByte(ch)
			continue
		}

		if inSingleQuote || inDoubleQuote {
			current.WriteByte(ch)
			continue
		}

		switch ch {
		case '(':
			depthParen++
		case ')':
			depthParen--
		case '[':
			depthBracket++
		case ']':
			depthBracket--
		case '{':
			depthBrace++
		case '}':
			depthBrace--
		case ',':
			if depthParen == 0 && depthBracket == 0 && depthBrace == 0 {
				args = append(args, current.String())
				current.Reset()
				continue
			}
		}

		current.WriteByte(ch)
	}

	args = append(args, current.String())
	return args
}

// truncateRunes keeps at most n runes of s.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// checkedEvidence returns the words that the model quotes when they are really
// in the comment or in the code, without regard to spaces and case, and ""
// when they are not or are too few to say anything.
func checkedEvidence(evidence, comment, source string) string {
	plain := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	words := plain(evidence)
	if len([]rune(words)) < 4 || !strings.Contains(plain(comment), words) && !strings.Contains(plain(source), words) {
		return ""
	}
	return strings.Join(strings.Fields(evidence), " ")
}
