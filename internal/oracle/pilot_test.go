/*
 * @file pilot_test.go
 * @brief Runs the functions of the first measurements through the bench and the oracle and requires the counts that were measured then.
 * @author Santiago Caicedo
 */

package oracle_test

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/attack"
	"github.com/santyxswc/crisol/internal/oracle"
	"github.com/santyxswc/crisol/internal/place"
)

// pilotColumns are the columns of testdata/pilot_table.txt that have a place
// here, by position. The table has two more, for a link and for a bare value
// in a script, which are not places yet.
var pilotColumns = map[int]place.Place{
	0: place.HTMLBody,
	1: place.AttrDouble,
	2: place.AttrSingle,
	3: place.AttrUnquoted,
	5: place.ScriptDouble,
	7: place.HandlerSingle,
}

// TestPilotTable takes what every function of the table returns for the
// whole battery and compares how many inputs break each place with the number
// in the table. The outputs are in testdata/pilot_outputs.json.gz, by
// function: they were produced once by running testdata/pilot_functions.php
// in the bench with PHP 8.2, so that this test needs no container.
func TestPilotTable(t *testing.T) {
	t.Parallel()
	file, err := os.Open("testdata/pilot_outputs.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var outputs map[string][]string
	if err := json.NewDecoder(unzipped).Decode(&outputs); err != nil {
		t.Fatal(err)
	}
	table, err := os.ReadFile("testdata/pilot_table.txt")
	if err != nil {
		t.Fatal(err)
	}
	cell := regexp.MustCompile(`survived|REFUTED \d+/(\d+)`)
	inputs := attack.Inputs()

	for _, row := range strings.Split(strings.TrimSpace(string(table)), "\n")[1:] {
		name := strings.Fields(row)[1]
		if first := strings.Fields(row)[0]; first == "identity" || first == "hsc_default" {
			name = first
		}
		cells := cell.FindAllStringSubmatch(row, -1)
		if len(cells) != 8 {
			t.Fatalf("row %q has %d cells", row, len(cells))
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			results := outputs[name]
			if len(results) != len(inputs) {
				t.Fatalf("%d outputs for %d inputs", len(results), len(inputs))
			}
			for col, p := range pilotColumns {
				want := 0
				if cells[col][1] != "" {
					want, _ = strconv.Atoi(cells[col][1])
				}
				got := 0
				first := ""
				for i, out := range results {
					if oracle.Check(p, out).Broken {
						if got++; first == "" {
							first = strconv.Quote(inputs[i]) + " gives " + strconv.Quote(out)
						}
					}
				}
				if got != want {
					t.Errorf("%s: %d inputs break it, the table has %d (first: %s)", p, got, want, first)
				}
			}
		})
	}
}
