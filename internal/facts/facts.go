/*
 * @file facts.go
 * @brief Core fact types recorded for candidate sanitizer functions.
 * @author Santiago Caicedo
 */

// Package facts stores the outcome of testing candidate sanitizer functions
// and renders the sink-php rule pack that the surviving checks justify.
package facts

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// PlaceVerdict says whether a function survived the attack strings thrown at
// it in one place where its result is written.
type PlaceVerdict struct {
	Place    string `json:"place"`
	Resists  bool   `json:"resists"`
	Inputs   int    `json:"inputs"`
	Broken   int    `json:"broken"`   // How many inputs broke this place
	BrokenBy string `json:"brokenBy"` // First input that broke it
	Output   string `json:"output"`   // Output for the first breaking input
	Reason   string `json:"reason"`
	Used     bool   `json:"used"` // Whether the project uses the function in this place
}

// Fact is the recorded outcome of checking one function declaration as a
// sanitizer for one class of weakness, for a specific parameter.
type Fact struct {
	Function   string         `json:"function"`
	Path       string         `json:"path"`
	StartLine  int            `json:"startLine"`
	EndLine    int            `json:"endLine"`
	SourceHash string         `json:"sourceHash"`
	Class      string         `json:"class"`
	Call       string         `json:"call"`
	Param      int            `json:"param"` // Parameter index tested (0-based, -1 for receiver)
	Places     []PlaceVerdict `json:"places"`
	Checked    time.Time      `json:"checked"`
}

// unknownPlace is the Place of the verdict on the uses whose place in the page
// could not be determined.
const unknownPlace = "unknown"

// Holds reports whether the fact meets the bar for writing a rule:
// resists in every used place, and in html-body, attr-double and attr-single
// whether used or not. A use in a place that could not be determined never
// meets it, whatever its verdict says.
func (f Fact) Holds() bool {
	if len(f.Places) == 0 {
		return false
	}
	requiredPlaces := map[string]bool{
		"html-body":   true,
		"attr-double": true,
		"attr-single": true,
	}
	for _, place := range f.Places {
		if place.Place == unknownPlace {
			return false
		}
		if !place.Resists {
			// Broken in a used place or a required place
			if place.Used || requiredPlaces[place.Place] {
				return false
			}
		}
	}
	return true
}

// Stale reports whether the source of the function no longer matches the
// hash that was recorded when the fact was checked.
func Stale(f Fact, source string) bool {
	sum := sha256.Sum256([]byte(source))
	return !strings.EqualFold(f.SourceHash, hex.EncodeToString(sum[:]))
}

// HashSource returns the hex-encoded SHA-256 of source, the value that
// Fact.SourceHash holds.
func HashSource(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}
