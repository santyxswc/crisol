/*
 * @file encoded_test.go
 * @brief Tests of the encoded attacks.
 * @author Santiago Caicedo
 */

package attack

import (
	"encoding/base64"
	"encoding/hex"
	"html"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestEncodedDecodesBack checks that each encoding, undone, gives the attack
// again: an encoding written wrong would be a test that is not made.
func TestEncodedDecodesBack(t *testing.T) {
	t.Parallel()
	const attack = `"><svg onload='a(1)'>&\`
	unquote := func(s string) (string, error) { return strconv.Unquote(`"` + s + `"`) }
	entity := func(s string) (string, error) { return html.UnescapeString(s), nil }
	twice := func(f func(string) (string, error)) func(string) (string, error) {
		return func(s string) (string, error) {
			once, err := f(s)
			if err != nil {
				return "", err
			}
			return f(once)
		}
	}
	decoders := []func(string) (string, error){
		url.PathUnescape, twice(url.PathUnescape), entity, twice(entity), entity, entity,
		unquote, unquote, unquote,
		func(s string) (string, error) {
			return strings.Map(func(r rune) rune {
				if r >= '！' && r <= '～' {
					return r - '！' + '!'
				}
				return r
			}, s), nil
		},
		func(s string) (string, error) { b, err := base64.StdEncoding.DecodeString(s); return string(b), err },
		func(s string) (string, error) { b, err := hex.DecodeString(s); return string(b), err },
	}
	got := encoded(attack)
	if len(got) != len(decoders) {
		t.Fatalf("%d encodings, %d decoders", len(got), len(decoders))
	}
	for i, decode := range decoders {
		if back, err := decode(got[i]); err != nil || back != attack || got[i] == attack {
			t.Errorf("encoding %d: %q gives %q, %v", i, got[i], back, err)
		}
	}
}

// TestBatteryHasEncodedAttacks checks that the battery catches a function
// that escapes first and decodes afterwards, for each encoding.
func TestBatteryHasEncodedAttacks(t *testing.T) {
	t.Parallel()
	battery := Battery()
	for _, seed := range Seeds()[1:] {
		for i, want := range encoded(seed) {
			if !slices.Contains(battery, want) {
				t.Fatalf("encoding %d of %q is missing", i, seed)
			}
		}
	}
}
