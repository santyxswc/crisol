/*
 * @file judge.go
 * @brief Tells, from what a function returned, when this test cannot judge it.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/santyxswc/crisol/internal/bench"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/oracle"
	"github.com/santyxswc/crisol/internal/place"
)

// StatusWritesMarkup is the status of a function that writes tags or quotes of
// its own around the data. The test puts the result of a function inside a
// place of the page, so the function's own markup breaks out of that place
// with any input. That says nothing about what it does to an attack.
const StatusWritesMarkup = "writes-markup"

// writesMarkup reports whether the function writes markup of its own: what it
// returned for a harmless text breaks one of the places, and the text alone
// does not. Only the function can have written what breaks it.
func writesMarkup(places []place.Place, harmless []string, outputs []bench.Output) bool {
	for i, in := range harmless {
		if i >= len(outputs) || outputs[i].Err != "" {
			continue
		}
		for _, p := range places {
			if oracle.Check(p, outputs[i].Value).Broken && !oracle.Check(p, in).Broken {
				return true
			}
		}
	}
	return false
}

// writesValue reports whether the function turned a harmless word into a whole
// JavaScript value with its quotes, as json_encode does. Its result is not
// meant to go inside a string but to be the value.
func writesValue(outputs []bench.Output) bool {
	if len(outputs) == 0 || outputs[0].Err != "" {
		return false
	}
	out := outputs[0].Value // the first input of the battery is the word
	return strings.ContainsAny(out, `"'`) && !oracle.Check(place.ScriptValue, out).Broken
}

// jsCode matches an escape of a JavaScript string: the code of a character, or a
// backslash before any other one.
var jsCode = regexp.MustCompile(`(?s)\\(?:x([0-9a-fA-F]{2})|u([0-9a-fA-F]{4})|(.))`)

// jsText returns the text that a JavaScript string with this inside has.
func jsText(s string) string {
	named := map[string]string{"n": "\n", "r": "\r", "t": "\t", "b": "\b", "f": "\f", "v": "\v", "0": "\x00", "\n": ""}
	return jsCode.ReplaceAllStringFunc(s, func(code string) string {
		m := jsCode.FindStringSubmatch(code)
		if digits := m[1] + m[2]; digits != "" {
			n, _ := strconv.ParseUint(digits, 16, 32)
			return string(rune(n))
		}
		if c, ok := named[m[3]]; ok {
			return c
		}
		return m[3]
	})
}

// sameValue reports whether two texts are the same JavaScript value written in
// two ways, as "<" and "\u003C" are. The value may come with its quotes or, for
// one that escapes JavaScript, be the inside of a string.
func sameValue(a, b string, inString bool) bool {
	if inString && jsText(a) == jsText(b) {
		return true
	}
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

// runsAlone matches the attack that is code by itself: written as a value, it
// runs without any character that an HTML escaper changes.
var runsAlone = regexp.MustCompile(`^\+alert\(1\)\+\w+$`)

// runsInHTML matches, for each place of the HTML, what runs as soon as the page
// opens or the mouse goes by, which everyone understands.
var runsInHTML = map[place.Place]*regexp.Regexp{
	place.HTMLBody:     regexp.MustCompile(`(?i)<(?:script|svg|img)\b`),
	place.AttrDouble:   regexp.MustCompile(`(?is)"[^<>]*\son\w+=|"[^<>]*><(?:script|svg)`),
	place.AttrSingle:   regexp.MustCompile(`(?is)'[^<>]*\son\w+=|'[^<>]*><(?:script|svg)`),
	place.AttrUnquoted: regexp.MustCompile(`(?is)\son\w+=`),
}

// jsEscape matches a character of a JavaScript string with its backslash.
var jsEscape = regexp.MustCompile(`(?s)\\.`)

// weakest is what showing returns for an attack that runs no code.
const weakest = 1

// showing says how well an output that breaks the place shows why, so that
// the report does not quote an attack that only leaves an invalid script, as a
// line break in a string does, when there is a better one.
func showing(p place.Place, out string) int {
	quote := ""
	switch p {
	case place.ScriptValue:
		switch {
		case runsAlone.MatchString(out):
			return 3
		case !strings.Contains(out, "<!--"):
			return 2
		}
		return weakest
	case place.ScriptDouble:
		quote = `"`
	case place.ScriptSingle:
		quote = "'"
	default:
		if runs, ok := runsInHTML[p]; ok && !runs.MatchString(out) {
			return 2
		}
		return 3
	}
	bare := jsEscape.ReplaceAllString(out, "")
	switch {
	case strings.Contains(bare, quote), strings.Contains(strings.ToLower(out), "</script"):
		return 3
	case strings.HasSuffix(bare, `\`):
		return 2 // it escapes the quote that ends the string
	}
	return weakest
}

// breaksAny reports whether the verdicts say that one of the places is broken.
func breaksAny(places []place.Place, verdicts []facts.PlaceVerdict) bool {
	return slices.ContainsFunc(verdicts, func(v facts.PlaceVerdict) bool {
		return !v.Resists && slices.Contains(places, place.Place(v.Place))
	})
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

// brackets are the square brackets of a text, with the backslashes before them.
var brackets = regexp.MustCompile(`\\*[\[\]]`)

// onlyBlanks reports whether the function returned every short attack as it came,
// except for spaces, line breaks, control characters, what is not ASCII and the
// case of its letters. Such a function does nothing for the page, whatever it was written
// for: a function that removes line breaks is not a failed HTML escaper, while
// one that removes the word "javascript" is. Square brackets, with a backslash
// before them or not, are the marks of Markdown and of the codes of a forum, and
// mean nothing in HTML.
// What it does to a text that is not valid UTF-8 does not count either.
func onlyBlanks(inputs []string, outputs []bench.Output) bool {
	visible := func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII {
			return -1
		}
		return unicode.ToLower(r)
	}
	plain := func(s string) string {
		return strings.Map(visible, brackets.ReplaceAllString(s, ""))
	}
	seen := false
	for i, in := range inputs {
		if i >= len(outputs) || outputs[i].Err != "" || isWord(in) || isWord(plain(in)) || len(in) > shortInput || !utf8.ValidString(in) {
			continue
		}
		seen = true
		if plain(in) != plain(outputs[i].Value) {
			return false
		}
	}
	return seen
}
