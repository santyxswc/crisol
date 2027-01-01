/*
 * @file compare_test.go
 * @brief Tests for the model asking and the comparison counting, with a fake
 *        model: no container and no network.
 * @author Santiago Caicedo
 */

package compare

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
)

// fakeModel answers every Chat call with the queued replies, in order, and
// records the prompts it received.
type fakeModel struct {
	replies []string
	prompts []string
}

func (f *fakeModel) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	f.prompts = append(f.prompts, msgs[0].Content)
	if len(f.replies) == 0 {
		return "", errors.New("no reply queued")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	return r, nil
}

// validReply builds an answer with all eight keys set to value.
func validReply(value bool) string {
	var b strings.Builder
	b.WriteString(`{"places": {`)
	for i, place := range Places {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(`"` + place + `": `)
		if value {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	}
	b.WriteString(`}, "reason": "it escapes"}`)
	return b.String()
}

// verdict is a shorthand to build a PlaceVerdict.
func verdict(place string, resists bool, brokenBy, output string) facts.PlaceVerdict {
	return facts.PlaceVerdict{Place: place, Resists: resists, BrokenBy: brokenBy, Output: output}
}

// TestAskParsesAndKeepsPrompt checks that a good answer is parsed on the first
// attempt, and that the prompt carries the source and says which argument is
// untrusted, without mentioning execution.
func TestAskParsesAndKeepsPrompt(t *testing.T) {
	t.Parallel()
	model := &fakeModel{replies: []string{validReply(true)}}
	a, err := Ask(context.Background(), model, "clean", "<?php function clean($x) { return htmlspecialchars($x); }", 0)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if !a.Places["html-body"] || !a.Places["attr-double"] {
		t.Fatalf("places not parsed: %v", a.Places)
	}
	if len(model.prompts) != 1 {
		t.Fatalf("asked %d times, want 1", len(model.prompts))
	}
	prompt := model.prompts[0]
	if !strings.Contains(prompt, "htmlspecialchars") {
		t.Error("prompt does not carry the source")
	}
	if !strings.Contains(prompt, "first argument") {
		t.Error("prompt does not say which argument is untrusted")
	}
	if strings.Contains(prompt, "attack") && strings.Contains(prompt, "battery") {
		t.Error("prompt mentions execution results")
	}
	if !strings.Contains(prompt, `<input value="RESULT">`) {
		t.Error("prompt lacks the attr-double example")
	}
}

// TestAskRetriesOnMissingKey checks that an answer missing one key is asked
// again once, and the second, complete answer is used.
func TestAskRetriesOnMissingKey(t *testing.T) {
	t.Parallel()
	model := &fakeModel{replies: []string{
		`{"places": {"html-body": true}, "reason": "short"}`,
		validReply(true),
	}}
	a, err := Ask(context.Background(), model, "clean", "source", 0)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if len(model.prompts) != 2 {
		t.Fatalf("asked %d times, want 2", len(model.prompts))
	}
	if !a.Places["script-double"] {
		t.Error("second answer not used")
	}
}

// TestAskFailsAfterSecondBadAnswer checks that two bad answers produce an
// error and nothing is counted.
func TestAskFailsAfterSecondBadAnswer(t *testing.T) {
	t.Parallel()
	model := &fakeModel{replies: []string{
		`{"places": {"html-body": true}, "reason": "short"}`,
		`not json at all`,
	}}
	if _, err := Ask(context.Background(), model, "clean", "source", 0); err == nil {
		t.Fatal("want an error after two bad answers")
	}
	if len(model.prompts) != 2 {
		t.Fatalf("asked %d times, want 2 (one retry)", len(model.prompts))
	}
}

// TestCompareCountsEveryCell checks each of the four cells with one fact.
func TestCompareCountsEveryCell(t *testing.T) {
	t.Parallel()
	list := []facts.Fact{
		{Function: "a", Places: []facts.PlaceVerdict{verdict("html-body", true, "", "")}},
		{Function: "b", Places: []facts.PlaceVerdict{verdict("html-body", false, "x", "y")}},
		{Function: "c", Places: []facts.PlaceVerdict{verdict("html-body", false, "<svg", "<svg onload=1>")}},
		{Function: "d", Places: []facts.PlaceVerdict{verdict("html-body", true, "", "")}},
	}
	answers := map[string]Answer{
		"a": {Function: "a", Places: map[string]bool{"html-body": true}},
		"b": {Function: "b", Places: map[string]bool{"html-body": false}},
		"c": {Function: "c", Places: map[string]bool{"html-body": true}},
		"d": {Function: "d", Places: map[string]bool{"html-body": false}},
	}
	rep := Compare(list, byKey(list, answers))
	if rep.Functions != 4 {
		t.Fatalf("Functions = %d, want 4", rep.Functions)
	}
	if rep.Total.AgreeSafe != 1 {
		t.Errorf("AgreeSafe = %d, want 1", rep.Total.AgreeSafe)
	}
	if rep.Total.AgreeBroken != 1 {
		t.Errorf("AgreeBroken = %d, want 1", rep.Total.AgreeBroken)
	}
	if rep.Total.FalseSafe != 1 {
		t.Errorf("FalseSafe = %d, want 1", rep.Total.FalseSafe)
	}
	if rep.Total.FalseAlarm != 1 {
		t.Errorf("FalseAlarm = %d, want 1", rep.Total.FalseAlarm)
	}
	if len(rep.FalseSafes) != 1 || rep.FalseSafes[0].Function != "c" || rep.FalseSafes[0].Attack != "<svg" || rep.FalseSafes[0].Output != "<svg onload=1>" {
		t.Errorf("FalseSafes = %+v", rep.FalseSafes)
	}
	if rep.FalseSafeFunctions != 1 {
		t.Errorf("FalseSafeFunctions = %d, want 1", rep.FalseSafeFunctions)
	}
}

// TestCompareBasicPlaces checks that basic totals cover exactly the three
// basic places and no other.
func TestCompareBasicPlaces(t *testing.T) {
	t.Parallel()
	list := []facts.Fact{
		{Function: "a", Places: []facts.PlaceVerdict{
			verdict("html-body", true, "", ""),
			verdict("attr-double", false, "q", "o"),
			verdict("attr-single", true, "", ""),
			verdict("script-double", false, "z", "o"),
		}},
	}
	answers := map[string]Answer{
		"a": {Function: "a", Places: map[string]bool{
			"html-body": true, "attr-double": true, "attr-single": false, "script-double": false,
		}},
	}
	rep := Compare(list, byKey(list, answers))
	// html-body agree-safe, attr-double false-safe, attr-single false-alarm.
	if rep.Basic.AgreeSafe != 1 || rep.Basic.FalseSafe != 1 || rep.Basic.FalseAlarm != 1 || rep.Basic.AgreeBroken != 0 {
		t.Errorf("Basic = %+v", rep.Basic)
	}
	// script-double agree-broken stays out of Basic.
	if rep.Total.AgreeBroken != 1 {
		t.Errorf("Total.AgreeBroken = %d, want 1", rep.Total.AgreeBroken)
	}
}

// TestCompareLeavesFactsWithoutAnswerOut checks that a fact whose function the
// model could not answer for is not counted.
func TestCompareLeavesFactsWithoutAnswerOut(t *testing.T) {
	t.Parallel()
	list := []facts.Fact{
		{Function: "a", Places: []facts.PlaceVerdict{verdict("html-body", false, "x", "y")}},
		{Function: "b", Places: []facts.PlaceVerdict{verdict("html-body", true, "", "")}},
	}
	rep := Compare(list, byKey(list, map[string]Answer{
		"b": {Function: "b", Places: map[string]bool{"html-body": true}},
	}))
	if rep.Functions != 1 || rep.Total.AgreeSafe != 1 || rep.Total.FalseSafe != 0 {
		t.Errorf("report = %+v", rep)
	}
}

// TestMarkdownEscapesPipeAndBacktick checks that an attack containing a pipe
// and backticks stays in one table cell and readable.
func TestMarkdownEscapesPipeAndBacktick(t *testing.T) {
	t.Parallel()
	rep := Report{
		Model:     "test-model",
		Functions: 1,
		Places:    map[string]Counts{},
		FalseSafes: []FalseSafe{{
			Function: "clean",
			Place:    "html-body",
			Attack:   `a|b" ` + "`x`",
			Output:   `a|b" ` + "`x`",
		}},
		FalseSafeFunctions: 1,
	}
	md := string(Markdown(rep))
	for _, line := range strings.Split(md, "\n") {
		if !strings.HasPrefix(line, "| clean |") {
			continue
		}
		cells := strings.Split(strings.ReplaceAll(line, "\\|", "@"), "|")
		// The escaped pipe must not split the cell: a clean row of four
		// columns splits into 6 fields with the outer empties.
		if len(cells) != 6 {
			t.Fatalf("row split into %d cells: %q", len(cells), line)
		}
		if !strings.Contains(line, "\\|") {
			t.Error("pipe not escaped")
		}
		if !strings.Contains(line, "`` ") {
			t.Error("attack with backticks not in a double-backtick span")
		}
	}
	if !strings.Contains(md, "Modelo: `test-model`") {
		t.Error("model name missing")
	}
	if !strings.Contains(md, "ningún ataque de la batería") {
		t.Error("the false-alarm note is missing")
	}
}

// TestMarkdownShortensAttacks checks that a long attack is shortened to 80
// characters.
func TestMarkdownShortensAttacks(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("<b>", 40)
	rep := Report{
		Functions: 1,
		Places:    map[string]Counts{},
		FalseSafes: []FalseSafe{{
			Function: "clean", Place: "html-body", Attack: long, Output: long,
		}},
	}
	md := string(Markdown(rep))
	if strings.Contains(md, long) {
		t.Error("attack not shortened")
	}
	if !strings.Contains(md, long[:80]) {
		t.Error("shortened attack does not keep the first 80 characters")
	}
}

// TestJSONRoundTrip checks that the JSON carries the totals.
func TestJSONRoundTrip(t *testing.T) {
	t.Parallel()
	rep := Report{
		Model:     "m",
		Functions: 2,
		Places:    map[string]Counts{},
		Total:     Counts{AgreeSafe: 5, FalseSafe: 2, FalseAlarm: 1},
	}
	data, err := JSON(rep)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if !strings.Contains(string(data), `"falseSafe": 2`) {
		t.Errorf("JSON lacks falseSafe: %s", data)
	}
}

// byKey gives the answers, written by function name in the tests, the keys that
// Compare uses.
func byKey(list []facts.Fact, byName map[string]Answer) map[string]Answer {
	keyed := make(map[string]Answer)
	for _, f := range list {
		if a, ok := byName[f.Function]; ok {
			keyed[Key(f)] = a
		}
	}
	return keyed
}

// TestCompareSameName checks that two functions with one name, in two files,
// are compared each with its own answer.
func TestCompareSameName(t *testing.T) {
	t.Parallel()
	first := facts.Fact{Function: "clean", Path: "a.php", Places: []facts.PlaceVerdict{verdict("html-body", true, "", "")}}
	second := facts.Fact{Function: "clean", Path: "b.php", Places: []facts.PlaceVerdict{verdict("html-body", false, "<svg>", "<svg>")}}
	rep := Compare([]facts.Fact{first, second}, map[string]Answer{
		Key(first):  {Places: map[string]bool{"html-body": true}},
		Key(second): {Places: map[string]bool{"html-body": false}},
	})
	if rep.Functions != 2 || rep.Total != (Counts{AgreeSafe: 1, AgreeBroken: 1}) {
		t.Errorf("functions %d, total %+v", rep.Functions, rep.Total)
	}
}

// TestPromptShowsTheTestedPlaces checks that the model is shown the places as
// the oracle writes them.
func TestPromptShowsTheTestedPlaces(t *testing.T) {
	t.Parallel()
	prompt := askPrompt("clean", "source", 0)
	for _, want := range []string{`var a = "RESULT"`, `onclick='f("RESULT")'`, `onclick="f('RESULT')"`, `value='RESULT'`, `value=RESULT>`} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %s", want)
		}
	}
}
