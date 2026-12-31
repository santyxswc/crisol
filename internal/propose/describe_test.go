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
		Error:    "",
	}
}

// TestDescribe checks parsing and sanitizing of describe answers table-driven.
func TestDescribe(t *testing.T) {
	tests := []struct {
		name        string
		reply       string
		chatterErr  error
		wantClass   string
		wantCall    string
		wantPrelude string
		wantErr     string
	}{
		{
			name:        "well-formed answer",
			reply:       `{"class":"html-escaper","call":"clean_input($x)","prelude":"define('X', 1);","reason":"uses htmlspecialchars"}`,
			wantClass:   "html-escaper",
			wantCall:    "clean_input($x)",
			wantPrelude: "define('X', 1);",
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
			if tt.wantPrelude != "" && got.Prelude != tt.wantPrelude {
				t.Errorf("Prelude = %q, want %q", got.Prelude, tt.wantPrelude)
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

// TestDescribePreludeValidation tests validation of prelude for forbidden words.
func TestDescribePreludeValidation(t *testing.T) {
	tests := []struct {
		name               string
		prelude            string
		wantClass          string
		wantReasonContains string
	}{
		{
			name:      "valid prelude with define",
			prelude:   "define('X', 1);",
			wantClass: "html-escaper",
		},
		{
			name:      "valid prelude with variable assignment",
			prelude:   "$x = 1;",
			wantClass: "html-escaper",
		},
		{
			name:      "valid prelude with GLOBALS assignment",
			prelude:   "$GLOBALS['X'] = 1;",
			wantClass: "html-escaper",
		},
		{
			name:               "prelude with function declaration rejected",
			prelude:            "function helper() { return 1; }",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"function\"",
		},
		{
			name:               "prelude with class declaration rejected",
			prelude:            "class Helper {}",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"class\"",
		},
		{
			name:               "prelude with eval rejected",
			prelude:            "eval('code');",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"eval\"",
		},
		{
			name:               "prelude with include rejected",
			prelude:            "include 'file.php';",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"include\"",
		},
		{
			name:               "prelude with require rejected",
			prelude:            "require 'file.php';",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"require\"",
		},
		{
			name:               "prelude with new rejected",
			prelude:            "new Foo();",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"new\"",
		},
		{
			name:               "prelude with backtick rejected",
			prelude:            "`ls`;",
			wantClass:          "html-escaper",
			wantReasonContains: "backtick",
		},
		{
			name:               "prelude with interface rejected",
			prelude:            "interface I {}",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"interface\"",
		},
		{
			name:               "prelude with trait rejected",
			prelude:            "trait T {}",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"trait\"",
		},
		{
			name:               "prelude with enum rejected",
			prelude:            "enum E {}",
			wantClass:          "html-escaper",
			wantReasonContains: "forbidden word \"enum\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeChatter{reply: `{"class":"html-escaper","call":"clean_input($x)","prelude":"` + tt.prelude + `","reason":"r"}`}
			got, err := Describe(context.Background(), c, describeInput())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Class != tt.wantClass {
				t.Errorf("Class = %q, want %q (reason: %q)", got.Class, tt.wantClass, got.Reason)
			}
			if tt.wantReasonContains == "" {
				if got.Prelude != tt.prelude || got.Dropped != "" {
					t.Errorf("Prelude = %q, Dropped = %q; want the prelude kept", got.Prelude, got.Dropped)
				}
				return
			}
			// A prelude that is not allowed is dropped, and the function
			// is still described.
			if got.Prelude != "" || !strings.Contains(got.Dropped, tt.wantReasonContains) {
				t.Errorf("Prelude = %q, Dropped = %q; want no prelude and a reason with %q", got.Prelude, got.Dropped, tt.wantReasonContains)
			}
		})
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
