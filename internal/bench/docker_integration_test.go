/*
 * @file docker_integration_test.go
 * @brief Integration test for Docker runner (requires CRISOL_DOCKER_IMAGE).
 * @author Santiago Caicedo
 */

package bench

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDockerIntegration(t *testing.T) {
	image := os.Getenv("CRISOL_DOCKER_IMAGE")
	if image == "" {
		t.Skip("CRISOL_DOCKER_IMAGE not set, skipping integration test")
	}

	docker := &Docker{
		Image:      image,
		Memory:     "512m",
		Timeout:    30 * time.Second,
		Entrypoint: "php",
	}

	ctx := context.Background()

	t.Run("htmlspecialchars", func(t *testing.T) {
		job := Job{
			Source: "",
			Call:   "htmlspecialchars($x, ENT_QUOTES, 'UTF-8')",
			Inputs: []string{
				"<script>alert(1)</script>",
				"hello world",
				"&quot;",
				"&#39;",
				"<>&\"'",
			},
		}
		result, err := docker.Run(ctx, job)
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if result.Fatal != "" {
			t.Fatalf("Fatal: %s", result.Fatal)
		}
		if len(result.Outputs) != 5 {
			t.Fatalf("expected 5 outputs, got %d", len(result.Outputs))
		}
		// Check a few expected results
		if result.Outputs[0].Value != "&lt;script&gt;alert(1)&lt;/script&gt;" {
			t.Errorf("output[0] = %q, want escaped script", result.Outputs[0].Value)
		}
		if result.Outputs[1].Value != "hello world" {
			t.Errorf("output[1] = %q, want 'hello world'", result.Outputs[1].Value)
		}
		if result.Outputs[2].Value != "&amp;quot;" {
			t.Errorf("output[2] = %q, want '&amp;quot;'", result.Outputs[2].Value)
		}
	})

	t.Run("function that throws", func(t *testing.T) {
		job := Job{
			Source: "function throws($x) { throw new Exception('boom: ' . $x); }",
			Call:   "throws($x)",
			Inputs: []string{"test1", "test2"},
		}
		result, err := docker.Run(ctx, job)
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if result.Fatal != "" {
			t.Fatalf("Fatal: %s", result.Fatal)
		}
		if len(result.Outputs) != 2 {
			t.Fatalf("expected 2 outputs, got %d", len(result.Outputs))
		}
		for i, out := range result.Outputs {
			if out.Value != "" {
				t.Errorf("output[%d].Value = %q, want empty", i, out.Value)
			}
			if out.Err == "" {
				t.Errorf("output[%d].Err empty, want exception message", i)
			}
			if out.Err != "boom: test1" && out.Err != "boom: test2" {
				t.Errorf("output[%d].Err = %q, want 'boom: test1' or 'boom: test2'", i, out.Err)
			}
		}
	})

	t.Run("function that returns array", func(t *testing.T) {
		job := Job{
			Source: "function returnsArray($x) { return [$x, 'foo']; }",
			Call:   "returnsArray($x)",
			Inputs: []string{"abc"},
		}
		result, err := docker.Run(ctx, job)
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if result.Fatal != "" {
			t.Fatalf("Fatal: %s", result.Fatal)
		}
		if len(result.Outputs) != 1 {
			t.Fatalf("expected 1 output, got %d", len(result.Outputs))
		}
		if result.Outputs[0].Err != "non-string result" {
			t.Errorf("output[0].Err = %q, want 'non-string result'", result.Outputs[0].Err)
		}
		if result.Outputs[0].Value != "" {
			t.Errorf("output[0].Value = %q, want empty", result.Outputs[0].Value)
		}
	})

	t.Run("bytes that are not UTF-8", func(t *testing.T) {
		result, err := docker.Run(ctx, Job{Call: "bin2hex($x)", Inputs: []string{"\xbf'", "\xff", "\u2028"}})
		if err != nil || result.Fatal != "" {
			t.Fatalf("Run: %v %s", err, result.Fatal)
		}
		for i, want := range []string{"bf27", "ff", "e280a8"} {
			if got := result.Outputs[i].Value; got != want {
				t.Errorf("input %d arrived as %s, want %s", i, got, want)
			}
		}
	})

	t.Run("function that calls exit", func(t *testing.T) {
		job := Job{
			Source: "function exits($x) { if ($x === 'die') { exit('exiting'); } return $x; }",
			Call:   "exits($x)",
			Inputs: []string{"live", "die", "never reached"},
		}
		result, err := docker.Run(ctx, job)
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		// exit() triggers shutdown function, so we expect a fatal
		if result.Fatal == "" {
			t.Fatal("expected Fatal to be set due to exit()")
		}
		if len(result.Outputs) != 3 {
			t.Fatalf("expected 3 outputs, got %d", len(result.Outputs))
		}
		// First input should succeed
		if result.Outputs[0].Value != "live" {
			t.Errorf("output[0].Value = %q, want 'live'", result.Outputs[0].Value)
		}
		if result.Outputs[0].Err != "" {
			t.Errorf("output[0].Err = %q, want empty", result.Outputs[0].Err)
		}
		// Second input triggers exit - should have fatal error
		if result.Outputs[1].Err == "" {
			t.Errorf("output[1].Err empty, want error from exit")
		}
		// Third input should be "not run"
		if result.Outputs[2].Err != "not run" {
			t.Errorf("output[2].Err = %q, want 'not run'", result.Outputs[2].Err)
		}
	})

	// The results past the limit of length are errors, the others are not.
	t.Run("result too long", func(t *testing.T) {
		result, err := docker.Run(ctx, Job{
			Source: "function grow($x) { return str_repeat('a', (int) $x); }",
			Call:   "grow($x)",
			Inputs: []string{"1048576", "1048577"},
		})
		if err != nil || result.Fatal != "" {
			t.Fatalf("Run: %v %s", err, result.Fatal)
		}
		if got := result.Outputs[0]; got.Err != "" || len(got.Value) != 1<<20 {
			t.Errorf("a result of 1 MiB: error %q, length %d", got.Err, len(got.Value))
		}
		if got := result.Outputs[1]; got.Err != "result too long" || got.Value != "" {
			t.Errorf("a longer result: error %q, length %d", got.Err, len(got.Value))
		}
	})

	t.Run("output past the limit of the runner", func(t *testing.T) {
		small := *docker
		small.MaxOutput = 64 << 10
		_, err := small.Run(ctx, Job{
			Source: "function grow($x) { return str_repeat($x, 100000); }",
			Call:   "grow($x)",
			Inputs: []string{"a", "b", "c"},
		})
		if err == nil || !strings.Contains(err.Error(), "passed the limit") {
			t.Errorf("Run error = %v, want the limit", err)
		}
	})

	t.Run("run that ends without finishing", func(t *testing.T) {
		result, err := docker.Run(ctx, Job{Source: "exit(0);", Call: "strrev($x)", Inputs: []string{"a"}})
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if result.Fatal != fatalUnfinished {
			t.Errorf("Fatal = %q, want %q", result.Fatal, fatalUnfinished)
		}
	})

	t.Run("call that passes its time limit", func(t *testing.T) {
		result, err := docker.Run(ctx, Job{
			Source: "function spin($x) { while ($x === 'spin') {} return $x; }",
			Call:   "spin($x)",
			Inputs: []string{"ok", "spin"},
		})
		if err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if result.Outputs[0].Value != "ok" || !strings.Contains(result.Fatal, "Maximum execution time") {
			t.Errorf("first output %+v, Fatal %q; want the time limit", result.Outputs[0], result.Fatal)
		}
	})

	t.Run("what the code reads and is not there", func(t *testing.T) {
		source := `class Box { public $a; }
function reads($x) {
    switch ($x) {
    case 'variable': return $nothing . $x;
    case 'key': $a = []; return $a['k'] . $x;
    case 'offset': $a = []; return $a[3] . $x;
    case 'global': return $GLOBALS['nothing'] . $x;
    case 'property': return (new Box())->b . $x;
    case 'constant': return NOTHING . $x;
    case 'class': return Nothing::make($x);
    case 'caught': try { return NOTHING; } catch (\Throwable $e) { return $x; }
    case 'warning': $a = [1]; return $a . $x;
    case 'own': throw new Exception('not for me');
    }
    return $x;
}`
		cases := []struct{ input, value, err string }{
			{"variable", "", "missing: Undefined variable $nothing"},
			{"key", "", `missing: Undefined array key "k"`},
			{"offset", "", "missing: Undefined array key 3"},
			{"global", "", "missing: Undefined global variable $nothing"},
			{"property", "", "missing: Undefined property: Box::$b"},
			{"constant", "", `missing: Undefined constant "NOTHING"`},
			{"class", "", `Class "Nothing" not found`},
			{"warning", "Arraywarning", ""},
			{"own", "", "not for me"},
			{"plain", "plain", ""},
		}
		job := Job{Source: source, Call: "reads($x)"}
		for _, c := range cases {
			job.Inputs = append(job.Inputs, c.input)
		}
		result, err := docker.Run(ctx, job)
		if err != nil || result.Fatal != "" {
			t.Fatalf("Run: %v %s", err, result.Fatal)
		}
		for i, c := range cases {
			if got := result.Outputs[i]; got.Value != c.value || got.Err != c.err {
				t.Errorf("%s: got value %q, error %q; want %q, %q", c.input, got.Value, got.Err, c.value, c.err)
			}
		}
	})
}
