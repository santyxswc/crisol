/*
 * @file judge.go
 * @brief Tells, from what a function returned, when this test cannot judge it.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"strings"
	"unicode"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/oracle"
	"github.com/santyxswc/crisol/internal/place"
)

// StatusWritesMarkup is the status of a function that writes tags or quotes of
// its own around the data. The test puts the result of a function inside a
// place of the page, so the function's own markup breaks out of that place
// with any input. That says nothing about what it does to an attack.
const StatusWritesMarkup = "writes-markup"

// writesMarkup reports whether a harmless input, made only of letters and
// digits, already breaks out of one of the places. Only the function itself
// can have written what breaks it.
func writesMarkup(places []place.Place, inputs []string, outputs []bench.Output) bool {
	for i, in := range inputs {
		if i >= len(outputs) || outputs[i].Err != "" || !isWord(in) {
			continue
		}
		for _, p := range places {
			if oracle.Check(p, outputs[i].Value).Broken {
				return true
			}
		}
	}
	return false
}

// isWord reports whether s is made only of ASCII letters and digits.
func isWord(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	}) < 0
}

// shortInput is the length up to which an input tells what a function does to
// its text: what changes only in longer ones is that the text is cut.
const shortInput = 100

// onlyBlanks reports whether the function returned every short attack as it came,
// except for spaces, line breaks, control characters and the case of its
// letters. Such a function does nothing for the page, whatever it was written
// for: a function that removes line breaks is not a failed HTML escaper, while
// one that removes the word "javascript" is.
func onlyBlanks(inputs []string, outputs []bench.Output) bool {
	visible := func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return -1
		}
		return unicode.ToLower(r)
	}
	seen := false
	for i, in := range inputs {
		if i >= len(outputs) || outputs[i].Err != "" || isWord(in) || len(in) > shortInput {
			continue
		}
		seen = true
		if strings.Map(visible, in) != strings.Map(visible, outputs[i].Value) {
			return false
		}
	}
	return seen
}
