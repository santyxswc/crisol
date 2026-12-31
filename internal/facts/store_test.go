/*
 * @file store_test.go
 * @brief Tests for loading, saving and updating the fact store.
 * @author Santiago Caicedo
 */

package facts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sampleFact builds a fact for tests with a fixed check time.
func sampleFact(function, path string, startLine int) Fact {
	return Fact{
		Function:   function,
		Path:       path,
		StartLine:  startLine,
		EndLine:    startLine + 4,
		SourceHash: HashSource("line source"),
		Class:      "html-escaper",
		Call:       function,
		Param:      0,
		Places:     []PlaceVerdict{{Place: "echo", Resists: true, Inputs: 10}},
		Checked:    time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC),
	}
}

// TestPutReplace checks that Put replaces the fact of the same function
// declaration and keeps other facts untouched.
func TestPutReplace(t *testing.T) {
	tests := []struct {
		name  string
		facts []Fact
		put   Fact
		want  int
	}{
		{
			"same declaration is replaced",
			[]Fact{sampleFact("clean_input", "lib.php", 2)},
			sampleFact("clean_input", "lib.php", 2),
			1,
		},
		{
			"same function in another file is kept",
			[]Fact{sampleFact("clean_input", "lib.php", 2)},
			sampleFact("clean_input", "other.php", 2),
			2,
		},
		{
			"same function in another line is kept",
			[]Fact{sampleFact("clean_input", "lib.php", 2)},
			sampleFact("clean_input", "lib.php", 20),
			2,
		},
		{
			"other function in the same declaration is kept",
			[]Fact{sampleFact("clean_input", "lib.php", 2)},
			sampleFact("other_input", "lib.php", 2),
			2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Store{Facts: tt.facts}
			updated := tt.put
			updated.Class = "replaced-class"
			s.Put(updated)
			if len(s.Facts) != tt.want {
				t.Fatalf("store has %d facts, want %d", len(s.Facts), tt.want)
			}
			for _, f := range s.Facts {
				if f.Function == updated.Function && f.Path == updated.Path && f.StartLine == updated.StartLine {
					if f.Class != "replaced-class" {
						t.Errorf("fact was not replaced: class %q", f.Class)
					}
				}
			}
		})
	}
}

// TestSaveSortsAndRoundTrips checks that Save writes indented JSON with the
// facts sorted by path then line, and that Load reads it back.
func TestSaveSortsAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "facts.json")
	s := &Store{Facts: []Fact{
		sampleFact("zulu", "b.php", 3),
		sampleFact("alpha", "a.php", 30),
		sampleFact("mike", "a.php", 10),
	}}
	if err := s.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading saved store: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "\n  \"facts\"") {
		t.Errorf("saved store is not indented with two spaces:\n%s", text)
	}
	if !strings.HasSuffix(text, "\n") {
		t.Errorf("saved store does not end with a newline")
	}
	var decoded storeFile
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("saved store does not parse: %v", err)
	}
	gotOrder := make([]string, 0, len(decoded.Facts))
	for _, f := range decoded.Facts {
		gotOrder = append(gotOrder, f.Function)
	}
	wantOrder := []string{"mike", "alpha", "zulu"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("fact order = %v, want %v", gotOrder, wantOrder)
		}
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(reloaded.Facts) != 3 {
		t.Fatalf("reloaded store has %d facts, want 3", len(reloaded.Facts))
	}
	for i, f := range reloaded.Facts {
		if !f.Checked.Equal(s.Facts[i].Checked) {
			t.Errorf("fact %d checked time changed across round trip: %v != %v", i, f.Checked, s.Facts[i].Checked)
		}
	}
}

// TestLoadMissingFile checks that Load on a path that does not exist returns
// an empty store and no error.
func TestLoadMissingFile(t *testing.T) {
	store, err := Load(filepath.Join(t.TempDir(), "no-such-store.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(store.Facts) != 0 {
		t.Errorf("missing store has %d facts, want 0", len(store.Facts))
	}
}

// TestLoadInvalidJSON checks that Load reports a file that exists but does
// not parse.
func TestLoadInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facts.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("writing store: %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected an error, got none")
	}
}
