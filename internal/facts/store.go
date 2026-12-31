/*
 * @file store.go
 * @brief A JSON file that holds the facts of many function declarations.
 * @author Santiago Caicedo
 */

package facts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// storeFile is the on-disk layout of the store. A top-level object keeps the
// format extensible without changing the meaning of existing files.
type storeFile struct {
	Facts []Fact `json:"facts"`
}

// Store is the set of facts kept between runs. Facts are kept in memory and
// written to disk with Save.
type Store struct {
	Facts []Fact `json:"facts"`
}

// Load reads the store at path. A missing file yields an empty store and no
// error; a file that exists but cannot be parsed is an error.
func Load(path string) (*Store, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &Store{}, nil
		}
		return nil, fmt.Errorf("reading fact store %s: %w", path, err)
	}
	if len(data) == 0 {
		return &Store{}, nil
	}
	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parsing fact store %s: %w", path, err)
	}
	return &Store{Facts: file.Facts}, nil
}

// Save writes the store to path as indented JSON. The facts are sorted by
// path and then by line before writing, so the file stays stable under
// version control. The store on disk ends with a newline.
func (s *Store) Save(path string) error {
	slices.SortStableFunc(s.Facts, byPathThenLine)
	data, err := json.MarshalIndent(storeFile{Facts: s.Facts}, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding fact store %s: %w", path, err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("writing fact store %s: %w", path, err)
	}
	return nil
}

// Put records f, replacing the fact of the same function declaration and parameter
// (same function, path, start line, and param) if one exists.
func (s *Store) Put(f Fact) {
	for i, existing := range s.Facts {
		if existing.Function == f.Function && existing.Path == f.Path && existing.StartLine == f.StartLine && existing.Param == f.Param {
			s.Facts[i] = f
			return
		}
	}
	s.Facts = append(s.Facts, f)
}

// byPathThenLine orders facts by path, then by line, then by param, with the function name
// as the final tie-breaker, so equal inputs always produce the same order.
func byPathThenLine(a, b Fact) int {
	if c := strings.Compare(a.Path, b.Path); c != 0 {
		return c
	}
	if a.StartLine != b.StartLine {
		return a.StartLine - b.StartLine
	}
	if a.Param != b.Param {
		return a.Param - b.Param
	}
	return strings.Compare(a.Function, b.Function)
}

// sortFacts orders a copy of facts by path and then by line. It is used when
// rendering a pack from a fact slice the caller may reuse.
func sortFacts(facts []Fact) []Fact {
	sorted := slices.Clone(facts)
	slices.SortStableFunc(sorted, byPathThenLine)
	return sorted
}
