/*
 * @file attack_test.go
 * @brief Tests for the attack package.
 * @author Santiago Caicedo
 */

package attack

import (
	"testing"
)

func TestInputsCount(t *testing.T) {
	inputs := Inputs()
	// 75 seeds + 128 one-byte + 16384 two-byte = 16587
	const expected = 75 + 128 + 16384
	if len(inputs) != expected {
		t.Fatalf("Inputs() length = %d, want %d", len(inputs), expected)
	}
}

func TestInputsSeeds(t *testing.T) {
	inputs := Inputs()
	// Check a few exact seed entries (byte-for-byte from PHP)
	tests := []struct {
		index int
		want  string
	}{
		{0, "zqxj7"},
		{1, "<script>alert(1)</script>"},
		{17, "<\x00script>alert(1)</script>"},
		{27, "x\tonmouseover=alert(1)"},
		{28, "x\nonmouseover=alert(1)"},
		{29, "x\x0conmouseover=alert(1)"},
		{44, "\x01javascript:alert(1)"},
		{62, "\\"},
		{63, "\n"},
		{64, "\r"},
		{65, "\u2028"},
		{72, "\xbf'"},
		{73, "\xc0\xbc"},
		{74, "\xff<script>alert(1)</script>"},
	}
	for _, tc := range tests {
		if tc.index >= len(inputs) {
			t.Errorf("index %d out of range (len=%d)", tc.index, len(inputs))
			continue
		}
		if inputs[tc.index] != tc.want {
			t.Errorf("inputs[%d] = %q, want %q", tc.index, inputs[tc.index], tc.want)
		}
	}
}

func TestInputsOneByte(t *testing.T) {
	inputs := Inputs()
	// One-byte strings start at index 75 (after 75 seeds)
	for a := 0; a < 128; a++ {
		idx := 75 + a
		want := string(byte(a))
		if inputs[idx] != want {
			t.Errorf("inputs[%d] = %q, want %q", idx, inputs[idx], want)
			return
		}
	}
}

func TestInputsTwoByte(t *testing.T) {
	inputs := Inputs()
	// Two-byte strings start at index 75+128 = 203
	for a := 0; a < 128; a++ {
		for b := 0; b < 128; b++ {
			idx := 203 + a*128 + b
			want := string([]byte{byte(a), byte(b)})
			if inputs[idx] != want {
				t.Errorf("inputs[%d] = %q, want %q", idx, inputs[idx], want)
				return
			}
		}
	}
}

func TestBenign(t *testing.T) {
	benign := Benign()
	// The file has 220 non-empty lines
	if len(benign) != 220 {
		t.Fatalf("Benign() length = %d, want 220", len(benign))
	}
	// Check a few entries
	if benign[0] != "zqxj7" {
		t.Errorf("benign[0] = %q, want \"zqxj7\"", benign[0])
	}
	if benign[1] != "hello" {
		t.Errorf("benign[1] = %q, want \"hello\"", benign[1])
	}
	if benign[219] != "<3" {
		t.Errorf("benign[219] = %q, want \"<3\"", benign[219])
	}
	// Ensure no empty strings
	for i, s := range benign {
		if s == "" {
			t.Errorf("benign[%d] is empty", i)
		}
	}
}

func TestBattery(t *testing.T) {
	battery := Battery()
	plain := Inputs()
	if len(battery) <= len(plain) {
		t.Fatalf("the battery has %d inputs, no more than the %d plain ones", len(battery), len(plain))
	}
	for i, in := range plain {
		if battery[i] != in {
			t.Fatalf("input %d of the battery is %q, want the plain input %q", i, battery[i], in)
		}
	}
	has := map[string]bool{}
	for _, in := range battery {
		has[in] = true
	}
	for _, want := range []string{
		"x.<script>alert(1)</script>",
		"/<img src=x onerror=alert(1)>",
		"aaaaa'><svg onload=alert(1)>",
		"page.p<script>alert(1)</script>hp?id=7",
	} {
		if !has[want] {
			t.Errorf("the battery lacks %q", want)
		}
	}
}
