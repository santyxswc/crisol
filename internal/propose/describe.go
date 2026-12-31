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
	Class   string
	Call    string
	Prelude string
	Reason  string
	// Dropped says why the prelude that the model gave is not used. The
	// function is then run without it.
	Dropped string
}

// DescribeInput carries the data the model needs to describe a function.
type DescribeInput struct {
	Function string
	Source   string
	// Usage is the source line where the project uses the result.
	Usage string
	// Param is the parameter index (0-based, -1 for receiver) where untrusted data enters.
	Param int
	// Error is the error message from running the function alone (empty if it ran).
	Error string
}

// descriptionJSON is the wire format the model is asked to produce.
type descriptionJSON struct {
	Class   string `json:"class"`
	Call    string `json:"call"`
	Prelude string `json:"prelude"`
	Reason  string `json:"reason"`
}

// Describe asks the model to classify the function and returns a sanitized
// Description. An answer whose class is not in the list, or whose call does
// not contain $x or does not name the function, becomes Class
// "insufficient" with the reason.
func Describe(ctx context.Context, c llm.Chatter, in DescribeInput) (Description, error) {
	prompt := describePrompt(in)
	raw, err := c.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}})
	if err != nil {
		return Description{}, fmt.Errorf("propose: describe: %w", err)
	}
	d, err := parseDescription(raw)
	if err != nil {
		return Description{}, err
	}
	return sanitizeDescription(d, in.Function, in.Param, in.Error), nil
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

	errorInfo := ""
	if strings.TrimSpace(in.Error) != "" {
		errorInfo = fmt.Sprintf("\n\nWhen the function was run alone, it produced this error:\n%s\n\nThe prelude you provide may help make the function runnable. The prelude may contain ONLY:\n- define(...) calls\n- Assignments to variables ($name = value)\n- Assignments to $GLOBALS['...'] (plain values)\n\nThe prelude MUST NOT contain:\n- function, class, interface, trait, enum declarations\n- eval, include, require, new\n- Backticks (`)\n\nIf the function calls other project functions, you do NOT need to provide them; they will be added automatically.", in.Error)
	}

	return fmt.Sprintf(`A PHP project calls this function of its own on data that comes from the request, and writes the result into a page:

%s

The result is used in this statement:%s

%s%s

Say what the author of the function meant it for. Do not judge whether it works: that is tested separately, by running the function on attack strings, and your opinion on that is not used. A function that tries to clean text and fails is still an escaper.

Answer with one JSON object and nothing else, with these keys:
- "class": what the function is meant to do with that argument. One of:
  "html-escaper": make text safe to write into an HTML page, by escaping, stripping tags or filtering markup, whether or not it succeeds.
  "js-escaper": make text safe inside JavaScript.
  "sql-escaper", "shell-escaper", "path-check", "url-check": the same for a SQL query, a shell command, a file path, a URL.
  "number": turn the value into a number.
  "none": the function has another purpose, such as formatting, translating, looking something up, cutting a part out of a name or building a URL or a tag. It is not a defence.
  "insufficient": the code shown does not let you tell what the function is for or how to call it.
- "call": a PHP expression that calls the function on the variable $x, for example `+"`%s($x)`"+`. The argument at the position of the untrusted value must be exactly $x, and $x must not appear anywhere else in the call. Give the other arguments the values that the statement above uses, or plain defaults.
- "prelude": PHP code without the opening tag that the function needs in order to run alone: only define(...) calls and assignments of plain values to variables and to $GLOBALS[...]. Never declare a function or a class in it: the other functions of the project that this one calls are loaded from the project itself. Leave it empty when nothing is needed.
- "reason": one sentence.

Answer with the JSON object only.`, in.Source, in.Usage, paramDesc, errorInfo, in.Function)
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
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end == -1 || end < start {
		return descriptionJSON{}, fmt.Errorf("propose: describe answer contains no JSON object: %q", truncateRunes(raw, 200))
	}
	var d descriptionJSON
	if err := json.Unmarshal([]byte(raw[start:end+1]), &d); err != nil {
		return descriptionJSON{}, fmt.Errorf("propose: decode describe answer: %w", err)
	}
	return d, nil
}

// sanitizeDescription enforces the class list and the call shape, rewriting
// bad answers to Class "insufficient" with an explanatory reason.
func sanitizeDescription(d descriptionJSON, function string, param int, errorMsg string) Description {
	class := strings.ToLower(strings.TrimSpace(d.Class))
	call := strings.TrimSpace(d.Call)
	// Trim one trailing semicolon if present
	call = strings.TrimSuffix(call, ";")
	call = strings.TrimSpace(call)
	prelude := strings.TrimSpace(d.Prelude)
	reason := d.Reason

	if !slices.Contains(validClasses, class) {
		return Description{
			Class:  "insufficient",
			Reason: fmt.Sprintf("model returned class %q which is not in the list", d.Class),
		}
	}

	// Validate prelude if present
	// A prelude with anything but plain values is never run. The function
	// is still tested, without it: what it needs of the project is loaded
	// from the project, and what is missing shows as an error of the run.
	dropped := ""
	if prelude != "" {
		if rejectReason := validatePrelude(prelude); rejectReason != "" {
			dropped = rejectReason
			prelude = ""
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
		Class:   class,
		Call:    call,
		Prelude: prelude,
		Reason:  reason,
		Dropped: dropped,
	}
}

// validatePrelude checks that the prelude contains only allowed constructs.
// Returns empty string if valid, or a rejection reason.
func validatePrelude(prelude string) string {
	// Remove comments and string literals
	cleaned := removeCommentsAndStrings(prelude)
	// Check for forbidden words
	forbidden := []string{"function", "class", "interface", "trait", "enum", "eval", "include", "require", "new"}
	for _, word := range forbidden {
		if strings.Contains(strings.ToLower(cleaned), word) {
			return fmt.Sprintf("prelude contains forbidden word %q", word)
		}
	}
	// Check for backticks
	if strings.Contains(cleaned, "`") {
		return "prelude contains backtick"
	}
	return ""
}

// removeCommentsAndStrings removes PHP comments and string literals from source.
func removeCommentsAndStrings(src string) string {
	var result strings.Builder
	i := 0
	for i < len(src) {
		ch := src[i]
		// Single-line comment //
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		// Multi-line comment /* */
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			continue
		}
		// Hash comment #
		if ch == '#' {
			i++
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		// String literals
		if ch == '"' || ch == '\'' {
			quote := ch
			i++
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
			continue
		}
		// Heredoc/nowdoc <<<
		if ch == '<' && i+2 < len(src) && src[i+1] == '<' && src[i+2] == '<' {
			i += 3
			// Skip heredoc identifier and content until ending marker
			for i < len(src) && src[i] != '\n' {
				i++
			}
			for i < len(src) {
				if src[i] == '\n' {
					// Check if next line is the ending marker
					lineStart := i + 1
					lineEnd := lineStart
					for lineEnd < len(src) && src[lineEnd] != '\n' && src[lineEnd] != ';' {
						lineEnd++
					}
					// Simplified: just skip to next semicolon or end
					for i < len(src) && src[i] != ';' {
						i++
					}
					if i < len(src) && src[i] == ';' {
						i++
					}
					break
				}
				i++
			}
			continue
		}
		result.WriteByte(ch)
		i++
	}
	return result.String()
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
