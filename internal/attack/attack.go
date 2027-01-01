/*
 * @file attack.go
 * @brief The battery of attack strings that a function is run on.
 * @author Santiago Caicedo
 */

package attack

import (
	_ "embed"
	"encoding/base64"
	"strings"
)

// seedsFile holds the hand-written attack strings, one per line in base64.
// They are kept as bytes because several are not valid UTF-8 and others
// differ only in a backslash: written as Go literals they are easy to get
// wrong, and a wrong string is a test that was not made.
//
//go:embed seeds.b64
var seedsFile string

// Seeds returns the hand-written attack strings: markup, attribute and
// script breakouts, encodings of them, and bytes that are not valid UTF-8.
// The first one is a harmless word.
func Seeds() []string {
	lines := strings.Fields(seedsFile)
	seeds := make([]string, len(lines))
	for i, line := range lines {
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			panic("attack: seeds.b64, line " + line + ": " + err.Error())
		}
		seeds[i] = string(raw)
	}
	return seeds
}

// Inputs returns the whole battery: the seeds, then every string of one
// ASCII byte, then every string of two ASCII bytes. A function that lets one
// character through in some place is caught by the short strings even when
// no seed happens to use that character.
func Inputs() []string {
	inputs := Seeds()
	for a := 0; a < 128; a++ {
		inputs = append(inputs, string([]byte{byte(a)}))
	}
	for a := 0; a < 128; a++ {
		for b := 0; b < 128; b++ {
			inputs = append(inputs, string([]byte{byte(a), byte(b)}))
		}
	}
	return inputs
}

// separators are the characters that functions cut their input at: a
// function that returns what follows the last dot, the last slash or a
// question mark hands back whatever the attacker puts there.
var separators = []string{".", "/", "\\", "?", "#", "&", "=", ":", ";", ",", "|", " ", "-", "_", "@", "\n"}

// carriers are harmless texts that an attack may sit in.
var carriers = []string{"Ana", "photo.jpg", "a/b/c", "page.php?id=7", "user@example.org", "2026-12-31"}

// Battery returns the inputs that a function is judged on: those of Inputs,
// then every seed after and before each separator, after paddings of several
// lengths, and at the start, in the middle and at the end of harmless texts,
// and every seed in the encodings that PHP functions decode.
//
// The plain seeds alone let through the functions that keep only a part of
// their input. substr(strrchr($name, '.'), 1) returns nothing for
// "<script>alert(1)</script>" and all of it for "x.<script>alert(1)</script>".
func Battery() []string {
	inputs := Inputs()
	seeds := Seeds()[1:] // the first seed is the harmless word
	for _, seed := range seeds {
		for _, sep := range separators {
			inputs = append(inputs, sep+seed, "x"+sep+seed, seed+sep+"x", "x"+sep+seed+sep+"x")
		}
		for _, n := range []int{1, 2, 3, 4, 5, 8, 10, 16, 20, 32, 64, 255} {
			inputs = append(inputs, strings.Repeat("a", n)+seed)
		}
		for _, text := range carriers {
			half := len(text) / 2
			inputs = append(inputs, seed+text, text[:half]+seed+text[half:], text+seed)
		}
	}
	for _, seed := range seeds {
		inputs = append(inputs, encoded(seed)...)
	}
	return inputs
}
