/*
 * @file describe_test.go
 * @brief Tests for the describe call against a fake Chatter.
 * @author Santiago Caicedo
 */

package propose

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/santyxswc/crisol/internal/llm"
)

// fakeChatter returns a canned reply and records the messages it got.
type fakeChatter struct {
	reply string
	err   error
	got   []llm.Message
}

// Chat implements llm.Chatter.
func (f *fakeChatter) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	f.got = msgs
	return f.reply, f.err
}

// describeInput returns a sample input used across tests.
func describeInput() DescribeInput {
	return DescribeInput{
		Function: "clean_input",
		Source:   "function clean_input($value)\n{\n    return $value;\n}",
		Usage:    "echo clean_input($_GET['q']);",
		Param:    0,
	}
}

// TestDescribe checks parsing and sanitizing of describe answers table-driven.
func TestDescribe(t *testing.T) {
	tests := []struct {
		name       string
		reply      string
		chatterErr error
		wantClass  string
		wantCall   string
		wantErr    string
	}{
		{
			name:      "well-formed answer",
			reply:     `{"class":"html-escaper","call":"clean_input($x)","reason":"uses htmlspecialchars"}`,
			wantClass: "html-escaper",
			wantCall:  "clean_input($x)",
		},
		{
			name:      "fenced answer",
			reply:     "```json\n{\"class\":\"sql-escaper\",\"call\":\"clean_input($x)\",\"prelude\":\"\",\"reason\":\"escapes quotes\"}\n```",
			wantClass: "sql-escaper",
			wantCall:  "clean_input($x)",
		},
		{
			name:      "prose around the object",
			reply:     "Sure! Here you go:\n{\"class\":\"number\",\"call\":\"clean_input($x)\",\"prelude\":\"\",\"reason\":\"casts to int\"}\nHope this helps.",
			wantClass: "number",
			wantCall:  "clean_input($x)",
		},
		{
			name:      "class with different case is accepted",
			reply:     `{"class":"HTML-Escaper","call":"clean_input($x)","prelude":"","reason":"r"}`,
			wantClass: "html-escaper",
			wantCall:  "clean_input($x)",
		},
		{
			name:      "wrong class becomes insufficient",
			reply:     `{"class":"magic","call":"clean_input($x)","prelude":"","reason":"r"}`,
			wantClass: "insufficient",
		},
		{
			name:      "call without $x becomes insufficient",
			reply:     `{"class":"html-escaper","call":"clean_input($v)","prelude":"","reason":"r"}`,
			wantClass: "insufficient",
		},
		{
			name:      "call that does not name the function becomes insufficient",
			reply:     `{"class":"html-escaper","call":"other_fn($x)","prelude":"","reason":"r"}`,
			wantClass: "insufficient",
		},
		{
			name:      "insufficient answer needs no call",
			reply:     `{"class":"insufficient","call":"","prelude":"","reason":"cannot tell"}`,
			wantClass: "insufficient",
		},
		{
			name:      "call with $x at wrong param position becomes insufficient",
			reply:     `{"class":"html-escaper","call":"clean_input($y, $x)","prelude":"","reason":"r"}`,
			wantClass: "insufficient",
		},
		{
			name:      "call with $x appearing twice becomes insufficient",
			reply:     `{"class":"html-escaper","call":"clean_input($x, $x)","prelude":"","reason":"r"}`,
			wantClass: "insufficient",
		},
		{
			name:    "no json object in the answer",
			reply:   "I have no idea.",
			wantErr: "no JSON object",
		},
		{
			name:    "unparseable json object",
			reply:   "{not json}",
			wantErr: "decode",
		},
		{
			name:       "chatter error is wrapped",
			chatterErr: errors.New("boom"),
			wantErr:    "boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: tt.reply, err: tt.chatterErr}
			got, err := Describe(context.Background(), c, describeInput())
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Class != tt.wantClass {
				t.Errorf("Class = %q, want %q (reason: %q)", got.Class, tt.wantClass, got.Reason)
			}
			if tt.wantCall != "" && got.Call != tt.wantCall {
				t.Errorf("Call = %q, want %q", got.Call, tt.wantCall)
			}
			if tt.wantClass == "insufficient" && got.Reason == "" {
				t.Errorf("insufficient answer has no reason")
			}
		})
	}
}

// TestDescribeSanitizedAnswersAreInsufficientForBadAnswers checks bad answers become insufficient with a reason.
func TestDescribeSanitizedAnswersAreInsufficientForBadAnswers(t *testing.T) {
	tests := []struct {
		name  string
		reply string
	}{
		{name: "wrong class", reply: `{"class":"made-up","call":"clean_input($x)","prelude":"p","reason":"r"}`},
		{name: "missing $x", reply: `{"class":"none","call":"clean_input($value)","prelude":"p","reason":"r"}`},
		{name: "missing function name", reply: `{"class":"none","call":"foo($x)","prelude":"p","reason":"r"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: tt.reply}
			got, err := Describe(context.Background(), c, describeInput())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Class != "insufficient" {
				t.Fatalf("Class = %q, want insufficient", got.Class)
			}
			if got.Reason == "" {
				t.Fatal("Reason is empty")
			}
		})
	}
}

// TestDescribePromptAsksForOneJSONObjectAndInsufficient checks the prompt contract.
func TestDescribePromptAsksForOneJSONObjectAndInsufficient(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T, prompt string)
	}{
		{
			name: "contains source and usage",
			check: func(t *testing.T, prompt string) {
				if !strings.Contains(prompt, "function clean_input($value)") {
					t.Error("prompt does not contain the source")
				}
				if !strings.Contains(prompt, "echo clean_input($_GET['q']);") {
					t.Error("prompt does not contain the usage")
				}
			},
		},
		{
			name: "asks for one JSON object and nothing else",
			check: func(t *testing.T, prompt string) {
				if !strings.Contains(prompt, "one JSON object and nothing else") {
					t.Error("prompt does not ask for one JSON object and nothing else")
				}
			},
		},
		{
			name: "says not to judge whether it works",
			check: func(t *testing.T, prompt string) {
				if !strings.Contains(prompt, "Do not judge whether it works") {
					t.Error("prompt does not say not to judge whether it works")
				}
			},
		},
		{
			name: "lists every valid class",
			check: func(t *testing.T, prompt string) {
				for _, class := range validClasses {
					if !strings.Contains(prompt, `"`+class+`"`) {
						t.Errorf("prompt does not list class %q", class)
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: `{"class":"none","call":"clean_input($x)","prelude":"","reason":"r"}`}
			if _, err := Describe(context.Background(), c, describeInput()); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(c.got) != 1 || c.got[0].Role != "user" {
				t.Fatalf("got %+v, want a single user message", c.got)
			}
			tt.check(t, c.got[0].Content)
		})
	}
}

// TestDescribeParamValidation tests validation of call argument at param position.
func TestDescribeParamValidation(t *testing.T) {
	tests := []struct {
		name               string
		param              int
		reply              string
		wantClass          string
		wantReasonContains string
	}{
		{
			name:      "param 0 with $x at position 0",
			param:     0,
			reply:     `{"class":"html-escaper","call":"clean_input($x)","prelude":"","reason":"r"}`,
			wantClass: "html-escaper",
		},
		{
			name:      "param 1 with $x at position 1",
			param:     1,
			reply:     `{"class":"html-escaper","call":"clean_input($y, $x)","prelude":"","reason":"r"}`,
			wantClass: "html-escaper",
		},
		{
			name:               "param 1 but $x at position 0",
			param:              1,
			reply:              `{"class":"html-escaper","call":"clean_input($x, $y)","prelude":"","reason":"r"}`,
			wantClass:          "insufficient",
			wantReasonContains: "argument at parameter 1",
		},
		{
			name:               "param 0 but $x appears twice",
			param:              0,
			reply:              `{"class":"html-escaper","call":"clean_input($x, $x)","prelude":"","reason":"r"}`,
			wantClass:          "insufficient",
			wantReasonContains: "appears",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: tt.reply}
			in := describeInput()
			in.Param = tt.param
			got, err := Describe(context.Background(), c, in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Class != tt.wantClass {
				t.Errorf("Class = %q, want %q (reason: %q)", got.Class, tt.wantClass, got.Reason)
			}
			if tt.wantReasonContains != "" && !strings.Contains(got.Reason, tt.wantReasonContains) {
				t.Errorf("Reason = %q, want to contain %q", got.Reason, tt.wantReasonContains)
			}
		})
	}
}

// TestDescribeIgnoresPrelude: PHP code that an answer carries is not asked
// for and not read; the rest of the answer counts.
func TestDescribeIgnoresPrelude(t *testing.T) {
	c := &fakeChatter{reply: `{"class":"html-escaper","call":"clean_input($x)","prelude":"define('X', 1);","reason":"r"}`}
	got, err := Describe(context.Background(), c, describeInput())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := (Description{Class: "html-escaper", Call: "clean_input($x)", Reason: "r"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if prompt := c.got[0].Content; strings.Contains(prompt, "prelude") {
		t.Errorf("the prompt asks for a prelude:\n%s", prompt)
	}
}

// TestSplitTopLevelArgs tests the argument splitting function.
func TestSplitTopLevelArgs(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "simple args",
			input: "$x, $y, $z",
			want:  []string{"$x", "$y", "$z"},
		},
		{
			name:  "nested parentheses",
			input: "foo($x, bar($y)), $z",
			want:  []string{"foo($x, bar($y))", "$z"},
		},
		{
			name:  "brackets",
			input: "[$x, $y], $z",
			want:  []string{"[$x, $y]", "$z"},
		},
		{
			name:  "braces",
			input: "{$x, $y}, $z",
			want:  []string{"{$x, $y}", "$z"},
		},
		{
			name:  "quoted strings with commas",
			input: "'a,b', $x",
			want:  []string{"'a,b'", "$x"},
		},
		{
			name:  "double quoted strings with commas",
			input: "\"a,b\", $x",
			want:  []string{"\"a,b\"", "$x"},
		},
		{
			name:  "escaped quotes in strings",
			input: "'a\\'b', $x",
			want:  []string{"'a\\'b'", "$x"},
		},
		{
			name:  "nested function calls",
			input: "clean_input($x, htmlspecialchars($y, ENT_QUOTES))",
			want:  []string{"clean_input($x, htmlspecialchars($y, ENT_QUOTES))"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitTopLevelArgs(tt.input)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d args, want %d: %v", len(got), len(tt.want), got)
			}
			for i := range got {
				if strings.TrimSpace(got[i]) != strings.TrimSpace(tt.want[i]) {
					t.Errorf("arg %d = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// TestParamName reads the name of a parameter from a declaration.
func TestParamName(t *testing.T) {
	source := "public static function show(string $name, array $elements = ['a', 'b'], ?int &$count = null, ...$rest)\n{\n    return f($name, $x);\n}"
	for index, want := range []string{"$name", "$elements", "$count", "$rest", ""} {
		if got := paramName(source, index); got != want {
			t.Errorf("parameter %d: got %q, want %q", index, got, want)
		}
	}
	if got := paramName("no declaration here", 0); got != "" {
		t.Errorf("without a declaration: got %q, want nothing", got)
	}
}

// TestDescribePromptNamesTheArgument checks that the prompt says which
// argument carries the data in words, and by the name of the parameter.
func TestDescribePromptNamesTheArgument(t *testing.T) {
	prompt := describePrompt(DescribeInput{Function: "label", Source: "function label($prefix, $name)\n{\n    return $prefix . $name;\n}", Param: 1})
	for _, want := range []string{"second argument of the function, the parameter $name", "$x must be the second argument"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}

// TestParseDescriptionReadsTheFirstObject checks that the text some models
// write around the object does not spoil the answer.
func TestParseDescriptionReadsTheFirstObject(t *testing.T) {
	const object = `{"class":"html-escaper","call":"f($x)","reason":"uses } and {"}`
	for _, raw := range []string{object, "```json\n" + object + "\n```", object + "\nNote: {x} is not used. }", object + "\n" + `{"class":"none"}`,
		"The body {I think} uses {} and then\n" + object} {
		d, err := parseDescription(raw)
		if err != nil || d.Class != "html-escaper" || d.Call != "f($x)" {
			t.Errorf("%q: %+v, %v", raw, d, err)
		}
	}
	for _, raw := range []string{"", "no object", `{"class":`} {
		if _, err := parseDescription(raw); err == nil {
			t.Errorf("%q: want an error", raw)
		}
	}
}

// answers gives one prepared answer to each question, in order.
type answers struct {
	texts []string
	asked [][]llm.Message
}

// Chat returns the next answer.
func (a *answers) Chat(_ context.Context, msgs []llm.Message) (string, error) {
	a.asked = append(a.asked, msgs)
	if len(a.asked) > len(a.texts) {
		return "", errors.New("one question too many")
	}
	return a.texts[len(a.asked)-1], nil
}

// TestDescribeAsksOnceMore checks that an answer that cannot be read is asked
// for again, and only once.
func TestDescribeAsksOnceMore(t *testing.T) {
	t.Parallel()
	in := DescribeInput{Function: "f", Source: "function f($x) { return $x; }"}
	good := `{"class":"html-escaper","call":"f($x)","reason":"r"}`
	model := &answers{texts: []string{"It escapes HTML.", good}}
	if d, err := Describe(context.Background(), model, in); err != nil || d.Class != "html-escaper" || len(model.asked) != 2 {
		t.Errorf("%+v, %v, %d questions", d, err, len(model.asked))
	}
	model = &answers{texts: []string{"no", "no", good}}
	if _, err := Describe(context.Background(), model, in); err == nil || len(model.asked) != 2 {
		t.Errorf("error = %v after %d questions, want an error after 2", err, len(model.asked))
	}
}
