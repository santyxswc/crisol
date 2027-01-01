/*
 * @file evidence_test.go
 * @brief Tests of the words that the model quotes to show what a function is for.
 * @author Santiago Caicedo
 */

package propose

import "testing"

// TestCheckedEvidence: only words that are in the comment or the code stay.
func TestCheckedEvidence(t *testing.T) {
	t.Parallel()
	const comment, source = "Sanitize a name\nto prevent XSS.", "function clean($s) { return strip_tags($s); }"
	for given, want := range map[string]string{
		"to prevent xss":      "to prevent xss",
		"name  to  prevent":   "name to prevent",
		"strip_tags($s)":      "strip_tags($s)",
		"escapes every quote": "",
		"XSS":                 "",
		"  ":                  "",
	} {
		if got := checkedEvidence(given, comment, source); got != want {
			t.Errorf("checkedEvidence(%q) = %q, want %q", given, got, want)
		}
	}
}
