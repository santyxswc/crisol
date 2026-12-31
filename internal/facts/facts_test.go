/*
 * @file facts_test.go
 * @brief Tests for the fact types, the Holds predicate and staleness checks.
 * @author Santiago Caicedo
 */

package facts

import (
	"strings"
	"testing"
)

// breakingCall is an example input that breaks a sanitizer in a test fact.
const breakingCall = "<script>alert(1)</script>"

// TestHolds covers the predicate that decides whether a fact may feed a rule.
func TestHolds(t *testing.T) {
	resists := PlaceVerdict{Place: "html-body", Resists: true, Inputs: 12, Used: true}
	broken := PlaceVerdict{Place: "html-body", Resists: false, Inputs: 12, BrokenBy: breakingCall, Output: breakingCall, Used: true}
	resistsNotUsed := PlaceVerdict{Place: "attr-double", Resists: true, Inputs: 12, Used: false}
	brokenNotUsed := PlaceVerdict{Place: "attr-double", Resists: false, Inputs: 12, BrokenBy: breakingCall, Output: breakingCall, Used: false}
	tests := []struct {
		name   string
		places []PlaceVerdict
		want   bool
	}{
		{"no places tested", nil, false},
		{"one used place resists", []PlaceVerdict{resists}, true},
		{"two used places resist", []PlaceVerdict{resists, {Place: "attr-double", Resists: true, Inputs: 8, Used: true}}, true},
		{"one used place broken", []PlaceVerdict{resists, broken}, false},
		{"only used place broken", []PlaceVerdict{broken}, false},
		{"required place (html-body) resists even if not used", []PlaceVerdict{resistsNotUsed}, true},
		{"required place (html-body) broken even if not used", []PlaceVerdict{brokenNotUsed}, false},
		{"non-required place broken but not used - holds", []PlaceVerdict{{Place: "script-double", Resists: false, Inputs: 10, BrokenBy: breakingCall, Output: breakingCall, Used: false}}, true},
		{"a use in an unknown place", []PlaceVerdict{resists, {Place: "unknown", Resists: false, Inputs: 12, Used: true}}, false},
		{"a use in an unknown place, whatever its verdict", []PlaceVerdict{resists, {Place: "unknown", Resists: true, Inputs: 12, Used: true}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := Fact{Function: "clean_input", Places: tt.places}
			if got := f.Holds(); got != tt.want {
				t.Errorf("Holds() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestStale covers the comparison between the recorded hash and the current
// source.
func TestStale(t *testing.T) {
	source := "function clean_input($x) {\n    return $x;\n}\n"
	tests := []struct {
		name   string
		hash   string
		source string
		want   bool
	}{
		{"unchanged source", HashSource(source), source, false},
		{"changed source", HashSource(source), "function clean_input($x) { return $x; }\n", true},
		{"uppercase hex of the same sum is not stale", strings.ToUpper(HashSource(source)), source, false},
		{"empty hash is stale", "", source, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := Fact{SourceHash: tt.hash}
			if got := Stale(f, tt.source); got != tt.want {
				t.Errorf("Stale() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestHashSource checks that HashSource produces the hex SHA-256 of the input.
func TestHashSource(t *testing.T) {
	got := HashSource("abc")
	want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got != want {
		t.Errorf("HashSource(abc) = %q, want %q", got, want)
	}
}
