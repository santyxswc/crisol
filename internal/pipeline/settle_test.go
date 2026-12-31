/*
 * @file settle_test.go
 * @brief Tests of the check that every silenced alarm was silenced by a
 *        function that resists in its place.
 * @author Santiago Caicedo
 */

package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/engine"
	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/place"
)

// basicPlaces are the places where every function with a rule resists.
var basicPlaces = []place.Place{place.HTMLBody, place.AttrDouble, place.AttrSingle}

// routedScanner is an analyzer made of a table. Each alarm has routes, and
// each route names the functions that the data goes through. A route is
// clean when one of its functions has a rule in the rules given; an alarm
// is silent when all its routes are clean.
type routedScanner struct {
	alarms []routedAlarm
	scans  int
}

// routedAlarm is one alarm of a routedScanner.
type routedAlarm struct {
	finding engine.Finding
	routes  [][]string
}

// Scan lists the alarms that the rules in ruleDirs leave.
func (s *routedScanner) Scan(_ context.Context, _ string, ruleDirs []string) (engine.Report, error) {
	s.scans++
	rules := ""
	for _, dir := range ruleDirs {
		data, err := os.ReadFile(filepath.Join(dir, "crisol.yaml"))
		if err != nil {
			return engine.Report{}, err
		}
		rules += string(data)
	}
	var report engine.Report
	for _, a := range s.alarms {
		silent := true
		for _, route := range a.routes {
			clean := false
			for _, fn := range route {
				if strings.Contains(rules, "function: "+fn+"\n") {
					clean = true
				}
			}
			if !clean {
				silent = false
			}
		}
		if silent {
			continue
		}
		report.Findings++
		report.Candidates = append(report.Candidates, engine.Candidate{
			Function: a.routes[0][0],
			Findings: []engine.Finding{a.finding},
		})
	}
	return report, nil
}

// page writes a PHP page into dir with one output per snippet, each on its
// own line, and returns one finding per snippet, placed on its `echo`.
func page(t *testing.T, dir string, snippets ...string) []engine.Finding {
	t.Helper()
	var findings []engine.Finding
	text := "<!doctype html>\n<html><body>\n"
	for i, snippet := range snippets {
		findings = append(findings, engine.Finding{
			RuleID:      "php/reflected-xss",
			Path:        "page.php",
			Line:        3 + i,
			Column:      strings.Index(snippet, "echo") + 1,
			Fingerprint: string(rune('a' + i)),
			Params:      []int{0},
		})
		text += snippet + "\n"
	}
	text += "</body></html>\n"
	if err := os.WriteFile(filepath.Join(dir, "page.php"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return findings
}

// tested returns the fact and the outcome of a function that has a rule
// and resists in the given places only.
func tested(name string, resists ...place.Place) (facts.Fact, Outcome) {
	var verdicts []facts.PlaceVerdict
	for _, p := range place.All() {
		if p == place.Unknown {
			continue
		}
		holds := false
		for _, r := range resists {
			if r == p {
				holds = true
			}
		}
		verdicts = append(verdicts, facts.PlaceVerdict{Place: string(p), Resists: holds, Used: p == place.HTMLBody})
	}
	fact := facts.Fact{Function: name, Path: "lib.php", StartLine: 1, EndLine: 3, Class: "html-escaper", Call: name, Places: verdicts}
	outcome := Outcome{Function: name, Path: "lib.php", StartLine: 1, EndLine: 3, Status: "resists", Rule: true, Places: verdicts}
	return fact, outcome
}

// everyPlace returns all the places that are known.
func everyPlace() []place.Place {
	var out []place.Place
	for _, p := range place.All() {
		if p != place.Unknown {
			out = append(out, p)
		}
	}
	return out
}

// runSettle calls settle on a project of two functions: `basic` resists in
// the three basic places and `strict` in every place.
func runSettle(t *testing.T, dir string, scanner *routedScanner) (outcomes []Outcome, after, silenced int) {
	t.Helper()
	basicFact, basicOutcome := tested("basic", basicPlaces...)
	strictFact, strictOutcome := tested("strict", everyPlace()...)
	outcomes = []Outcome{basicOutcome, strictOutcome}
	first, err := scanner.Scan(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Root: dir, Scanner: scanner}
	after, silenced, err = settle(context.Background(), cfg, []facts.Fact{basicFact, strictFact}, filepath.Join(dir, "out", "rules"), outcomes, first.Candidates)
	if err != nil {
		t.Fatal(err)
	}
	return outcomes, after, silenced
}

const (
	inBody     = `<p><?php echo f($_GET['a']); ?></p>`
	inUnquoted = `<a class=x-<?php echo f($_GET['a']); ?>>x</a>`
)

// TestSettleBasicPlaces: alarms in basic places are silenced by any rule,
// and nothing is withdrawn.
func TestSettleBasicPlaces(t *testing.T) {
	dir := t.TempDir()
	f := page(t, dir, inBody, inBody)
	scanner := &routedScanner{alarms: []routedAlarm{
		{f[0], [][]string{{"basic"}}},
		{f[1], [][]string{{"strict"}}},
	}}
	outcomes, after, silenced := runSettle(t, dir, scanner)
	if !outcomes[0].Rule || !outcomes[1].Rule || after != 0 || silenced != 2 {
		t.Errorf("rules %v %v, after %d, silenced %d; want both rules, 0 and 2", outcomes[0].Rule, outcomes[1].Rule, after, silenced)
	}
}

// TestSettleOtherPlaceThroughFunctionThatResists: an alarm in an attribute
// without quotes goes through the function that resists there. The rule of
// the other function, which does not, stays: it did not silence that alarm.
func TestSettleOtherPlaceThroughFunctionThatResists(t *testing.T) {
	dir := t.TempDir()
	f := page(t, dir, inBody, inUnquoted)
	if got := placeOf(dir, f[1]); got != place.AttrUnquoted {
		t.Fatalf("place of the second alarm: got %s, want %s", got, place.AttrUnquoted)
	}
	scanner := &routedScanner{alarms: []routedAlarm{
		{f[0], [][]string{{"basic"}}},
		{f[1], [][]string{{"strict"}}},
	}}
	outcomes, after, silenced := runSettle(t, dir, scanner)
	if !outcomes[0].Rule || !outcomes[1].Rule || after != 0 || silenced != 2 {
		t.Errorf("rules %v %v, after %d, silenced %d; want both rules, 0 and 2", outcomes[0].Rule, outcomes[1].Rule, after, silenced)
	}
}

// TestSettleWithdrawsRuleWhereFunctionDoesNotResist: the alarm in the
// attribute without quotes goes through the function that only resists in
// the basic places. Its rule is withdrawn, and with it the alarm that it
// silenced in the body comes back too.
func TestSettleWithdrawsRuleWhereFunctionDoesNotResist(t *testing.T) {
	dir := t.TempDir()
	f := page(t, dir, inBody, inUnquoted, inBody)
	scanner := &routedScanner{alarms: []routedAlarm{
		{f[0], [][]string{{"basic"}}},
		{f[1], [][]string{{"basic"}}},
		{f[2], [][]string{{"strict"}}},
	}}
	outcomes, after, silenced := runSettle(t, dir, scanner)
	if outcomes[0].Rule || outcomes[0].Withdrawn != string(place.AttrUnquoted) {
		t.Errorf("basic: rule %v, withdrawn %q; want no rule, withdrawn in %s", outcomes[0].Rule, outcomes[0].Withdrawn, place.AttrUnquoted)
	}
	if !outcomes[1].Rule || after != 2 || silenced != 1 {
		t.Errorf("strict rule %v, after %d, silenced %d; want rule, 2 and 1", outcomes[1].Rule, after, silenced)
	}
}

// TestSettleTwoRoutes: the data of one alarm reaches the attribute without
// quotes by two routes, one through each function. With only the rule of
// the function that resists there the alarm comes back, so the other rule
// is withdrawn.
func TestSettleTwoRoutes(t *testing.T) {
	dir := t.TempDir()
	f := page(t, dir, inUnquoted)
	scanner := &routedScanner{alarms: []routedAlarm{
		{f[0], [][]string{{"strict"}, {"basic"}}},
	}}
	outcomes, after, silenced := runSettle(t, dir, scanner)
	if outcomes[0].Rule || !outcomes[1].Rule || after != 1 || silenced != 0 {
		t.Errorf("rules %v %v, after %d, silenced %d; want only the strict rule, 1 and 0", outcomes[0].Rule, outcomes[1].Rule, after, silenced)
	}
}

// TestSettleUnknownPlace: in a place that cannot be determined only a
// function that resists everywhere may silence an alarm.
func TestSettleUnknownPlace(t *testing.T) {
	dir := t.TempDir()
	f := page(t, dir, inBody, inBody)
	f[0].Path, f[1].Path = "missing-a.php", "missing-b.php"
	scanner := &routedScanner{alarms: []routedAlarm{
		{f[0], [][]string{{"basic"}}},
		{f[1], [][]string{{"strict"}}},
	}}
	outcomes, after, silenced := runSettle(t, dir, scanner)
	if outcomes[0].Rule || outcomes[0].Withdrawn != string(place.Unknown) {
		t.Errorf("basic: rule %v, withdrawn %q; want no rule, withdrawn in %s", outcomes[0].Rule, outcomes[0].Withdrawn, place.Unknown)
	}
	if !outcomes[1].Rule || after != 1 || silenced != 1 {
		t.Errorf("strict rule %v, after %d, silenced %d; want rule, 1 and 1", outcomes[1].Rule, after, silenced)
	}
}

// TestInsertMethod: a method added to the class under test goes inside the
// class and is static.
func TestInsertMethod(t *testing.T) {
	wrapped := wrapMethodInClass("Texto", "a", "public static function a($v)\n{\n    return self::b($v);\n}")
	got := insertMethod(wrapped, "function b($v)\n{\n    return trim($v);\n}")
	want := "class Texto {\npublic static function a($v)\n{\n    return self::b($v);\n}\npublic static function b($v)\n{\n    return trim($v);\n}\n}"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
