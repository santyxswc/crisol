/*
 * @file docker_test.go
 * @brief Tests of the Docker runner against a stand-in for the docker command.
 * @author Santiago Caicedo
 */

package bench

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeDocker puts first in the path a docker command that runs the given
// shell script for "run" and does nothing for the rest.
func fakeDocker(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\n[ \"$1\" = run ] || exit 0\ncat >/dev/null\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestDockerKeepsStreamsApart: a line of the error output that looks like a
// result is not read as one.
func TestDockerKeepsStreamsApart(t *testing.T) {
	// aGk= is "hi".
	fakeDocker(t, `printf '0\taGk=\t\n#done 1\n'; printf '0\t\tYm9vbQ==\n' >&2`)
	result, err := (&Docker{Image: "x"}).Run(context.Background(), Job{Call: "$x", Inputs: []string{"hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Outputs[0]; got.Value != "hi" || got.Err != "" {
		t.Errorf("output = %+v, want the line of standard output", got)
	}
}

// TestDockerErrorCarriesStderr: a failed run says what the error output
// said, cut to its limit.
func TestDockerErrorCarriesStderr(t *testing.T) {
	fakeDocker(t, `echo 'no such image' >&2; head -c 100000 /dev/zero | tr '\0' e >&2; exit 125`)
	_, err := (&Docker{Image: "x"}).Run(context.Background(), Job{Call: "$x", Inputs: []string{"a"}})
	if err == nil || !strings.Contains(err.Error(), "no such image") {
		t.Fatalf("error = %v, want the error output", err)
	}
	if len(err.Error()) > maxStderr+200 {
		t.Errorf("the error has %d bytes, want the error output cut", len(err.Error()))
	}
}

// TestDockerOutputLimit: a run that writes more than the limit is an error.
func TestDockerOutputLimit(t *testing.T) {
	fakeDocker(t, `head -c 100000 /dev/zero; printf '\n#done 1\n'`)
	_, err := (&Docker{Image: "x", MaxOutput: 1024}).Run(context.Background(), Job{Call: "$x", Inputs: []string{"a"}})
	if err == nil || !strings.Contains(err.Error(), "passed the limit of 1024 bytes") {
		t.Errorf("error = %v, want the limit", err)
	}
}

// TestDockerFatalWithFailingStatus: PHP ends with a failing status after a
// fatal error, and what the script reported is kept.
func TestDockerFatalWithFailingStatus(t *testing.T) {
	// dG9vIHNsb3c= is "too slow".
	fakeDocker(t, `printf '#fatal 0\tdG9vIHNsb3c=\n'; exit 255`)
	result, err := (&Docker{Image: "x"}).Run(context.Background(), Job{Call: "$x", Inputs: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Fatal != "script died at input 0: too slow" {
		t.Errorf("Fatal = %q", result.Fatal)
	}
}

// TestCappedBuffer keeps the first bytes and says once that it dropped some.
func TestCappedBuffer(t *testing.T) {
	calls := 0
	buf := &cappedBuffer{max: 5, onOver: func() { calls++ }}
	for _, part := range []string{"abc", "defg", "h"} {
		if n, err := buf.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", part, n, err)
		}
	}
	if buf.buf.String() != "abcde" || !buf.over || calls != 1 {
		t.Errorf("kept %q, over %v, calls %d", buf.buf.String(), buf.over, calls)
	}
}

// TestRunArgsGiveNoSwap: the limit of memory and swap is the limit of memory.
func TestRunArgsGiveNoSwap(t *testing.T) {
	args := runArgs("n", "img", "256m", "php")
	at := slices.Index(args, "--memory-swap")
	if at < 0 || args[at+1] != "256m" {
		t.Errorf("args = %v, want --memory-swap 256m", args)
	}
}
