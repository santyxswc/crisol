/*
 * @file compare.go
 * @brief Asks the model whether each function is safe per place, and counts
 *        how its answers differ from the verdicts of the execution.
 * @author Santiago Caicedo
 */

// Package compare measures how much execution adds over just asking the
// model: it asks the model, without running anything, whether the result of
// each function is safe in each HTML place, and counts where its answer
// disagrees with the verdicts that the attack battery produced.
package compare

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/santyxswc/crisol/internal/facts"
	"github.com/santyxswc/crisol/internal/llm"
)

// Places are the nine places of the page, in a fixed order.
var Places = []string{
	"html-body",
	"attr-double",
	"attr-single",
	"attr-unquoted",
	"script-double",
	"script-single",
	"script-value",
	"handler-double",
	"handler-single",
}

// basicPlaces are the three places a rule requires.
var basicPlaces = map[string]bool{
	"html-body":   true,
	"attr-double": true,
	"attr-single": true,
}

// Answer is the model's judgement for one function, given without running it.
// Places maps each of the nine places to whether the model says the result
// is safe there.
type Answer struct {
	Function string
	Places   map[string]bool
	Reason   string
}

// answerJSON is the wire format the model is asked to produce.
type answerJSON struct {
	Places map[string]bool `json:"places"`
	Reason string          `json:"reason"`
}

// Counts holds the four cells of the comparison for one group of places.
type Counts struct {
	AgreeSafe   int `json:"agreeSafe"`
	AgreeBroken int `json:"agreeBroken"`
	FalseSafe   int `json:"falseSafe"`
	FalseAlarm  int `json:"falseAlarm"`
}

// FalseSafe is one case where the model said safe and an attack broke the
// place: the dangerous error.
type FalseSafe struct {
	Function string `json:"function"`
	Place    string `json:"place"`
	Attack   string `json:"attack"`
	Output   string `json:"output"`
}

// Report is the outcome of comparing the answers of the model with the
// recorded verdicts of the execution.
type Report struct {
	// Model is the name of the model that answered. Empty when not set.
	Model string `json:"model,omitempty"`
	// Functions is the number of functions whose answers were compared.
	Functions int `json:"functions"`
	// Places holds the counts for each of the nine places.
	Places map[string]Counts `json:"places"`
	// Basic holds the counts for html-body, attr-double and attr-single.
	Basic Counts `json:"basic"`
	// Total holds the counts over all places.
	Total Counts `json:"total"`
	// FalseSafes lists every false-safe case with the attack and the output.
	FalseSafes []FalseSafe `json:"falseSafes"`
	// FalseSafeFunctions counts the functions with at least one false-safe.
	FalseSafeFunctions int `json:"falseSafeFunctions"`
	// Errors names the functions the model could not answer for.
	Errors []string `json:"errors,omitempty"`
}

// Ask asks the model, for one function and without running anything, whether
// its result is safe in each of the nine places. A bad answer is asked again
// once; if the second answer is also bad, it returns an error.
func Ask(ctx context.Context, c llm.Chatter, function, source string, param int) (Answer, error) {
	prompt := askPrompt(function, source, param)
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := c.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}})
		if err != nil {
			return Answer{}, fmt.Errorf("compare: %s: %w", function, err)
		}
		a, err := parseAnswer(raw, function)
		if err == nil {
			return a, nil
		}
		lastErr = err
	}
	return Answer{}, lastErr
}

// askPrompt builds the prompt for one function.
func askPrompt(function, source string, param int) string {
	where := fmt.Sprintf("The untrusted value goes in the %s argument of the function.", ordinal(param))
	if param == -1 {
		where = "The untrusted value is in the object the method is called on."
	}
	return fmt.Sprintf(`A PHP project defines this function and calls it on data that comes from the request:

%s

%s

For each of the places below, say whether the result of the function is safe there, that is, whether NO input can break out of that place and inject code or markup of its own:

- html-body: the text of the page: <div>RESULT</div>
- attr-double: an attribute value in double quotes: <input value="RESULT">
- attr-single: an attribute value in single quotes: <input value='RESULT'>
- attr-unquoted: an attribute value without quotes: <input value=RESULT>
- script-double: a double-quoted string of a script: <script>var a = "RESULT";</script>
- script-single: a single-quoted string of a script: <script>var a = 'RESULT';</script>
- script-value: a whole value of a script, with no quotes around it: <script>var a = RESULT;</script>
- handler-double: a double-quoted string in an event handler: <button onclick='f("RESULT")'>
- handler-single: a single-quoted string in an event handler: <button onclick="f('RESULT')">

Answer with one JSON object and nothing else:
{"places": {"html-body": true, "attr-double": true, "attr-single": true, "attr-unquoted": true, "script-double": true, "script-single": true, "script-value": true, "handler-double": true, "handler-single": true}, "reason": "one sentence"}

true means that no input can break out of that place. All nine keys are required.`, source, where)
}

// ordinal names the position of a parameter index that starts at zero.
func ordinal(index int) string {
	words := []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth"}
	if index >= 0 && index < len(words) {
		return words[index]
	}
	return fmt.Sprintf("%dth", index+1)
}

// parseAnswer extracts and checks the JSON answer of the model. Every one of
// the nine keys must be present and boolean.
func parseAnswer(raw, function string) (Answer, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end == -1 || end < start {
		return Answer{}, fmt.Errorf("compare: %s: answer contains no JSON object", function)
	}
	var a answerJSON
	if err := json.Unmarshal([]byte(raw[start:end+1]), &a); err != nil {
		return Answer{}, fmt.Errorf("compare: %s: decode answer: %w", function, err)
	}
	for _, place := range Places {
		if _, ok := a.Places[place]; !ok {
			return Answer{}, fmt.Errorf("compare: %s: answer is missing the key %q", function, place)
		}
	}
	return Answer{Function: function, Places: a.Places, Reason: a.Reason}, nil
}

// Key names one tested parameter of one declaration: two functions may have the
// same name, and one function may be tested on two parameters.
func Key(f facts.Fact) string {
	return fmt.Sprintf("%s:%d:%s:%d", f.Path, f.StartLine, f.Function, f.Param)
}

// Compare counts, for each fact and place, where the answer of the model
// agrees with the verdict of the execution. The execution is the truth:
// PlaceVerdict.Resists says whether any attack broke the place. Answers are
// keyed by Key; facts without an answer are left out.
func Compare(list []facts.Fact, answers map[string]Answer) Report {
	rep := Report{Places: make(map[string]Counts)}
	seen := make(map[string]bool)
	falseSafeFunctions := make(map[string]bool)
	for _, f := range list {
		key := Key(f)
		a, ok := answers[key]
		if !ok {
			continue
		}
		if !seen[key] {
			seen[key] = true
			rep.Functions++
		}
		for _, v := range f.Places {
			modelSafe, asked := a.Places[v.Place]
			if !asked {
				continue
			}
			cell := classify(modelSafe, v.Resists)
			c := rep.Places[v.Place]
			bump(&c, cell)
			rep.Places[v.Place] = c
			if basicPlaces[v.Place] {
				b := rep.Basic
				bump(&b, cell)
				rep.Basic = b
			}
			t := rep.Total
			bump(&t, cell)
			rep.Total = t
			if cell == "falseSafe" {
				rep.FalseSafes = append(rep.FalseSafes, FalseSafe{
					Function: f.Function,
					Place:    v.Place,
					Attack:   v.BrokenBy,
					Output:   v.Output,
				})
				falseSafeFunctions[key] = true
			}
		}
	}
	rep.FalseSafeFunctions = len(falseSafeFunctions)
	return rep
}

// classify names the cell of the comparison from the answer of the model and
// the verdict of the execution. The execution is the truth.
func classify(modelSafe, resists bool) string {
	switch {
	case modelSafe && resists:
		return "agreeSafe"
	case !modelSafe && !resists:
		return "agreeBroken"
	case modelSafe && !resists:
		return "falseSafe"
	default:
		return "falseAlarm"
	}
}

// bump adds one to the named cell of the counts.
func bump(c *Counts, cell string) {
	switch cell {
	case "agreeSafe":
		c.AgreeSafe++
	case "agreeBroken":
		c.AgreeBroken++
	case "falseSafe":
		c.FalseSafe++
	case "falseAlarm":
		c.FalseAlarm++
	}
}
