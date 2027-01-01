/*
 * @file state.go
 * @brief Finds the functions that read values of the running program.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"regexp"
	"slices"
	"strings"

	"github.com/santyxswc/crisol/internal/deps"
)

// StatusNeedsState is the status of a function that reads by itself values
// of the program, such as its configuration or the data of the request. The
// test does not have them, so running the function would test something else.
const StatusNeedsState = "needs-state"

// StateRead is one value of the program that the code under test reads.
type StateRead struct {
	What string // what is read, such as "$_SERVER" or "ini_get()"
	In   string // the added function that reads it, "" for the function itself
}

// notMember matches what may stand before a name that is not a variable, a
// property or a member of a class.
const notMember = `(?:^|[^$\w>:]|(?:^|[^-])>|(?:^|[^:]):)`

var (
	// statePatterns find the reads of state in PHP code. The group "what"
	// is what the report names.
	statePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)` + notMember + `(?P<what>global)\s+[$&]`),
		regexp.MustCompile(`(?P<what>\$GLOBALS)\b`),
		regexp.MustCompile(`(?P<what>\$_(?:GET|POST|REQUEST|COOKIE|SESSION|SERVER|FILES|ENV))\b`),
		regexp.MustCompile(`(?i)\b(?P<what>(?:static|self)\s*::\s*\$)`),
		regexp.MustCompile(`(?i)` + notMember + `(?P<what>ini_get|getenv|constant|defined)\s*\(`),
	}
	// declaredName matches the declaration of a function with one of the
	// names of the calls above, which is not a call.
	declaredName = regexp.MustCompile(`(?i)\bfunction\s+&?\s*(?:ini_get|getenv|constant|defined)\s*\(`)
)

// stateReads returns the values of the program that source reads, each named
// once. In names the added function that source belongs to.
func stateReads(source, in string) []StateRead {
	code := declaredName.ReplaceAllString(deps.CodeOnly(source), "function declared(")
	var reads []StateRead
	for _, pattern := range statePatterns {
		group := pattern.SubexpIndex("what")
		for _, m := range pattern.FindAllStringSubmatch(code, -1) {
			what := m[group]
			switch lower := strings.ToLower(what); {
			case lower == "global":
				what = lower
			case strings.HasSuffix(lower, "$") && strings.Contains(lower, "::"):
				what = strings.Join(strings.Fields(lower), "")
			case !strings.HasPrefix(what, "$"):
				what = lower + "()"
			}
			if read := (StateRead{What: what, In: in}); !slices.Contains(reads, read) {
				reads = append(reads, read)
			}
		}
	}
	for _, what := range thisReads(code) {
		if read := (StateRead{What: what, In: in}); !slices.Contains(reads, read) {
			reads = append(reads, read)
		}
	}
	return reads
}

// thisReads returns the uses of the object's own data in PHP code, in order
// of appearance and without deduplication. A property read or write, with a
// plain or a variable name, is reported with its text; a call of a method is
// not state; the object alone as a value is reported as "$this".
func thisReads(code string) []string {
	var reads []string
	pattern := regexp.MustCompile(`\$this\s*(\??->\s*(\$?\w+)\s*(\()?)?`)
	for _, m := range pattern.FindAllStringSubmatch(code, -1) {
		if m[1] == "" {
			reads = append(reads, "$this")
		} else if m[3] != "" {
			continue // method call, not state
		} else {
			reads = append(reads, "$this->"+m[2])
		}
	}
	return reads
}

// needsState returns the halt of a candidate that reads state.
func needsState(reads []StateRead) *halt {
	names := make([]string, len(reads))
	for i, r := range reads {
		names[i] = r.What
		if r.In != "" {
			names[i] += " in " + r.In
		}
	}
	return &halt{
		status: StatusNeedsState,
		code:   StatusNeedsState,
		reason: "depends on values of the program that the test does not have: " + strings.Join(names, ", "),
		state:  reads,
	}
}
