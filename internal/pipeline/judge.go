/*
 * @file judge.go
 * @brief Tells, from what a function returned, when this test cannot judge it.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"strings"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/oracle"
	"github.com/santyxswc/crisol/internal/place"
)

// StatusWritesMarkup is the status of a function that writes tags or quotes of
// its own around the data. The test puts the result of a function inside a
// place of the page, so the function's own markup breaks out of that place
// with any input. That says nothing about what it does to an attack.
const StatusWritesMarkup = "writes-markup"

// special are the characters that matter in HTML and JavaScript.
const special = "<>\"'&\\"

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

// leavesSpecials reports whether the function returned every attack with all
// the characters that matter in HTML and JavaScript that it came with. Such a
// function does nothing for the page, whatever it was written for: a function
// that removes line breaks is not a failed HTML escaper.
func leavesSpecials(inputs []string, outputs []bench.Output) bool {
	seen := false
	for i, in := range inputs {
		if i >= len(outputs) || outputs[i].Err != "" || !strings.ContainsAny(in, special) {
			continue
		}
		seen = true
		for _, c := range special {
			if strings.Count(outputs[i].Value, string(c)) != strings.Count(in, string(c)) {
				return false
			}
		}
	}
	return seen
}
