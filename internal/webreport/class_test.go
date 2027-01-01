/*
 * @file class_test.go
 * @brief Tests that every outcome lands in exactly one place of the report, judged by its purpose.
 * @author Santiago Caicedo
 */

package webreport

import (
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/pipeline"
)

// escapedAttack is the escaped form of the attack string as it must appear in the HTML.
var escapedAttack = "&lt;svg onload=alert(1)&gt;"

// brokenPlace builds one verdict that an attack broke.
func brokenPlace(place string) facts.PlaceVerdict {
	return facts.PlaceVerdict{
		Place: place, Resists: false, Inputs: 10, Broken: 1,
		BrokenBy: "<svg onload=alert(1)>", Output: "<svg onload=alert(1)>", Used: true,
	}
}

// purposeOutcome returns an html-escaper outcome that breaks in a purpose place.
func purposeOutcome(brokenPlaceName string, status string) pipeline.Outcome {
	o := pipeline.Outcome{
		Function: "limpiar", Path: "lib.php", StartLine: 3, EndLine: 9,
		Status: status,
		Places: []facts.PlaceVerdict{
			{Place: "html-body", Resists: true, Inputs: 23543, Used: true},
			{Place: "attr-double", Resists: true, Inputs: 23543, Used: true},
			{Place: "attr-single", Resists: true, Inputs: 23543, Used: true},
		},
	}
	o.Description.Class = "html-escaper"
	for i, p := range o.Places {
		// One that breaks in the body alone does its work in the attributes.
		if p.Place == brokenPlaceName || brokenPlaceName == "html-body" && p.Place == "attr-single" {
			o.Places[i] = brokenPlace(p.Place)
		}
	}
	return o
}

func TestEveryOutcomeAppearsExactlyOnce(t *testing.T) {
	t.Parallel()
	statuses := []string{"resists", "broken", pipeline.StatusUnplaced, pipeline.StatusWritesMarkup, "not-run", "not-a-defence", "insufficient", "needs-state"}
	classes := []string{"html-escaper", "js-escaper", "none", "sql-escaper", "untold", ""}
	var outcomes []pipeline.Outcome
	names := map[string]bool{}
	for _, st := range statuses {
		for _, cl := range classes {
			var o pipeline.Outcome
			if st == "resists" {
				o = holdsOutcome()
			} else {
				o = purposeOutcome("attr-single", st)
			}
			o = setClass(o, cl)
			o.Function = st + "-" + cl
			o.Path = "x.php"
			if !names[o.Function] {
				names[o.Function] = true
				outcomes = append(outcomes, o)
			}
		}
	}
	data := buildPage(pipeline.Result{Outcomes: outcomes}, "tienda", fixedWhen)

	seen := map[string]int{}
	for _, c := range data.Broken {
		seen[c.Name]++
	}
	for _, r := range data.Resists {
		seen[r.Name]++
	}
	for _, n := range data.Other {
		seen[strings.TrimSuffix(n, " (x.php)")]++
	}
	for _, g := range data.Untested {
		for _, n := range g.Functions {
			seen[strings.TrimSuffix(n, " (x.php)")]++
		}
	}
	for name := range names {
		if seen[name] != 1 {
			t.Errorf("outcome %s appears %d times, want exactly once", name, seen[name])
		}
	}
}

func TestResistsTableNeedsHoldsPurpose(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		outcome   pipeline.Outcome
		wantCards int
		wantRows  int
	}{
		{
			name:     "holds and resists goes to the table",
			outcome:  holdsOutcome(),
			wantRows: 1,
		},
		{
			name:      "holds but broken still gets a card",
			outcome:   setClass(brokenOutcome(), "html-escaper"),
			wantCards: 1,
		},
		{
			name:     "holds in an unknown place goes to the table",
			outcome:  purposeOutcome("", pipeline.StatusUnplaced),
			wantRows: 1,
		},
		{
			name: "returns every attack intact is not a failed defence",
			outcome: func() pipeline.Outcome {
				o := purposeOutcome("html-body", "broken")
				o.Untouched = true
				return o
			}(),
		},
		{
			name:      "partial purpose gets a card",
			outcome:   purposeOutcome("attr-single", "resists"),
			wantCards: 1,
		},
		{
			name:      "fails purpose gets a card",
			outcome:   setClass(purposeOutcome("html-body", "resists"), "html-escaper"),
			wantCards: 1,
		},
		{
			name: "other class goes nowhere but the other list",
			outcome: func() pipeline.Outcome {
				o := holdsOutcome()
				o.Function = "otra"
				return setClass(o, "sql-escaper")
			}(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := buildPage(pipeline.Result{Outcomes: []pipeline.Outcome{tc.outcome}}, "tienda", fixedWhen)
			if len(data.Broken) != tc.wantCards {
				t.Errorf("got %d cards, want %d", len(data.Broken), tc.wantCards)
			}
			if len(data.Resists) != tc.wantRows {
				t.Errorf("got %d resisting rows, want %d", len(data.Resists), tc.wantRows)
			}
		})
	}
}

func TestCardShowsLabelAndPurposeVerdict(t *testing.T) {
	t.Parallel()
	unknownPlaceText := "No se sabe en qué lugar de la página se escribe su resultado: que falle no prueba que una página sea vulnerable."
	cases := []struct {
		name      string
		outcome   pipeline.Outcome
		wantLabel string
		wantText  string
		notText   string
	}{
		{
			name:      "fails says no cumple",
			outcome:   setClass(purposeOutcome("html-body", "resists"), "html-escaper"),
			wantLabel: "no cumple",
			wantText:  escapedAttack,
		},
		{
			name:      "partial says cumple a medias",
			outcome:   purposeOutcome("attr-single", "resists"),
			wantLabel: "cumple a medias",
			wantText:  escapedAttack,
		},
		{
			name: "unplaced says the place is unknown and shows no attack",
			outcome: setClass(func() pipeline.Outcome {
				o := holdsOutcome()
				o.Status = pipeline.StatusUnplaced
				return o
			}(), ""),
			wantText: unknownPlaceText,
			notText:  escapedAttack,
		},
		{
			name:      "broken without a class still gets a card without a label",
			outcome:   brokenOutcome(),
			wantLabel: "",
			wantText:  escapedAttack,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			page := string(mustRender(t, pipeline.Result{Outcomes: []pipeline.Outcome{tc.outcome}}))
			card := buildPage(pipeline.Result{Outcomes: []pipeline.Outcome{tc.outcome}}, "tienda", fixedWhen).Broken[0]
			if card.Label != tc.wantLabel {
				t.Errorf("card label = %q, want %q", card.Label, tc.wantLabel)
			}
			if !strings.Contains(page, tc.wantText) {
				t.Errorf("report lacks %q", tc.wantText)
			}
			if tc.notText != "" && strings.Contains(page, tc.notText) {
				t.Errorf("report must not contain %q", tc.notText)
			}
		})
	}
}

func TestOtherPurposeList(t *testing.T) {
	t.Parallel()
	o := holdsOutcome()
	o = setClass(o, "sql-escaper")
	data := buildPage(pipeline.Result{Outcomes: []pipeline.Outcome{o}}, "tienda", fixedWhen)
	if len(data.Other) != 1 || !strings.Contains(data.Other[0], "limpiar") {
		t.Errorf("Other = %v, want the function listed once", data.Other)
	}
	page := string(mustRender(t, pipeline.Result{Outcomes: []pipeline.Outcome{o}}))
	if !strings.Contains(page, "Escritas para otra cosa") {
		t.Error("report lacks the 'Escritas para otra cosa' section")
	}
}

func TestFiguresComeFromSummarize(t *testing.T) {
	t.Parallel()
	res := pipeline.Result{Outcomes: []pipeline.Outcome{
		holdsOutcome(),
		purposeOutcome("attr-single", "broken"),
		setClass(holdsOutcome(), "sql-escaper"),
	}}
	page := string(mustRender(t, res))
	for _, want := range []string{
		"defensas probadas", "cumplen", "cumplen a medias", "no cumplen",
		"con arreglo comprobado", "ataques por defensa",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report lacks the figure %q", want)
		}
	}
	sum := pipeline.Summarize(res)
	if sum.DefensasProbadas != 3 || sum.Cumplen != 1 || sum.Parciales != 1 || sum.OtroProposito != 1 {
		t.Errorf("Summarize() = %+v, want 3 tested, 1 holds, 1 partial, 1 other", sum)
	}
}
