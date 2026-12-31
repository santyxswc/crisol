/*
 * @file docker_integration_test.go
 * @brief Integration test for Docker runner (requires CRISOL_DOCKER_IMAGE).
 * @author Santiago Caicedo
 */

package bench

import (
	"context"
	"os"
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
}
