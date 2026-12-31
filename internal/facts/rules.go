/*
 * @file rules.go
 * @brief Renders the sink-php rule pack that the surviving html-escaper facts justify.
 * @author Santiago Caicedo
 */

package facts

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// plainScalar matches the names that may appear in the pack as plain YAML
// scalars: PHP identifiers, namespaces and class separators minus the
// statement separator itself.
var plainScalar = regexp.MustCompile(`^[A-Za-z0-9_.\\-][A-Za-z0-9_.\\-]*$`)

// htmlKind is the taint kind the shipped packs use for cross-site scripting.
const htmlKind = "html"

// htmlEscaperClass is the Class of facts that describe a function verified to
// escape HTML. Facts of any other class produce no entry yet.
const htmlEscaperClass = "html-escaper"

// Rules renders a sink-php rule pack (YAML) with one sanitizer entry for
// each fact that Holds and whose Class is "html-escaper". Each entry removes
// the html kind from the result of a call to the function, following the
// format documented in reference/sink-php-rules.md. A Call of the form
// `Class::method` produces a static method matcher; anything else produces a
// function matcher. Entry ids are stable and derived from the call and parameter.
// Facts of classes "none", "insufficient", and "untold" are ignored, and two facts
// for the same call and parameter produce one entry. The result ends with a newline.
func Rules(facts []Fact) ([]byte, error) {
	var b strings.Builder
	b.WriteString("version: 1\n")

	var entries []string
	seen := make(map[string]struct{}, len(facts))
	for _, f := range sortFacts(facts) {
		if !f.Holds() {
			continue
		}
		// Skip classes that are not defences
		if f.Class == "none" || f.Class == "insufficient" || f.Class == "untold" {
			continue
		}
		entry, err := sanitizerEntry(f.Function, f.Param)
		if err != nil {
			return nil, err
		}
		id := entryID(f.Function, f.Param)
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		entries = append(entries, entry)
	}

	if len(entries) > 0 {
		b.WriteString("\nsanitizers:\n")
		for _, entry := range entries {
			b.WriteString(entry)
		}
	}
	return []byte(b.String()), nil
}

// sanitizerEntry renders one sanitizer entry for call and param. call is either a
// function name (`clean_input`, `App\helper`) or a static method
// (`Class::method`). param is the parameter index (0-based, -1 for receiver).
func sanitizerEntry(call string, param int) (string, error) {
	var b strings.Builder
	id := entryID(call, param)
	b.WriteString("  - id: " + id + "\n")
	if class, method, ok := splitStaticCall(call); ok {
		if err := checkName(class); err != nil {
			return "", fmt.Errorf("class in call %q: %w", call, err)
		}
		if err := checkName(method); err != nil {
			return "", fmt.Errorf("method in call %q: %w", call, err)
		}
		b.WriteString("    method: { class: " + class + ", name: " + method + " }\n")
	} else {
		if err := checkName(call); err != nil {
			return "", fmt.Errorf("call %q: %w", call, err)
		}
		b.WriteString("    function: " + call + "\n")
	}
	b.WriteString("    removes: [" + htmlKind + "]\n")
	if param >= 0 {
		b.WriteString(fmt.Sprintf("    from: arg[%d]\n", param))
	}
	b.WriteString("    declared: true\n")
	return b.String(), nil
}

// splitStaticCall splits `Class::method` into its class and method. It
// reports ok=false for a plain function name. A call with more than one
// separator, or with an empty side, is still reported as ok=true so the
// caller can reject it with checkName.
func splitStaticCall(call string) (class, method string, ok bool) {
	sep := strings.Index(call, "::")
	if sep < 0 {
		return "", "", false
	}
	return call[:sep], call[sep+2:], true
}

// checkName rejects names that the rule loader refuses: empty names, names
// with whitespace or control characters, names longer than 256 bytes and
// names that cannot be written as plain YAML scalars.
func checkName(name string) error {
	if name == "" {
		return errors.New("empty name")
	}
	if len(name) > 256 {
		return fmt.Errorf("name longer than 256 bytes (%d)", len(name))
	}
	for _, r := range name {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("name contains whitespace or a control character")
		}
	}
	if !plainScalar.MatchString(name) {
		return fmt.Errorf("name contains a character that is not allowed in a rule file")
	}
	return nil
}

// entryID derives the stable entry id for call and param: the call lowercased is not
// required; instead every run of characters that is not a letter, digit,
// underscore, dot or dash becomes a single dash, and the result is prefixed
// with "crisol." followed by the param suffix.
func entryID(call string, param int) string {
	var b strings.Builder
	b.WriteString("crisol.")
	lastDash := false
	for _, r := range call {
		if isIDRune(r) {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteRune('-')
			lastDash = true
		}
	}
	id := strings.TrimSuffix(b.String(), "-")
	if param >= 0 {
		id += fmt.Sprintf("-p%d", param)
	} else if param == -1 {
		id += "-p-1"
	}
	return id
}

// isIDRune reports whether r may appear in a derived entry id.
func isIDRune(r rune) bool {
	return r >= 'a' && r <= 'z' ||
		r >= 'A' && r <= 'Z' ||
		r >= '0' && r <= '9' ||
		r == '_' || r == '-' || r == '.'
}
