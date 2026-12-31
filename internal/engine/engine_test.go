/*
 * @file engine_test.go
 * @brief Tests for the candidates report, the fake scanner binary and source extraction.
 * @author Santiago Caicedo
 */

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// readFixture loads the candidates report stored under testdata.
func readFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "candidates.json"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return string(data)
}

// writeFakeBin writes a shell script into a temporary directory and returns
// its path. The script prints scriptBody on standard output, prints stderrBody
// on standard error and exits with exitCode. The payloads are stored in
// files next to the script so any bytes survive the shell.
func writeFakeBin(t *testing.T, scriptBody, stderrBody string, exitCode int) string {
	t.Helper()
	dir := t.TempDir()
	bodyFile := filepath.Join(dir, "body")
	stderrFile := filepath.Join(dir, "stderr")
	if err := os.WriteFile(bodyFile, []byte(scriptBody), 0o644); err != nil {
		t.Fatalf("writing fake binary body: %v", err)
	}
	if err := os.WriteFile(stderrFile, []byte(stderrBody), 0o644); err != nil {
		t.Fatalf("writing fake binary stderr: %v", err)
	}
	script := fmt.Sprintf("#!/bin/sh\ncat '%s'\ncat '%s' >&2\nexit %d\n", bodyFile, stderrFile, exitCode)
	path := filepath.Join(dir, "sink-php")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake binary: %v", err)
	}
	return path
}

// TestReportUnmarshal checks that the fixture report decodes into Report
// with every field mapped.
func TestReportUnmarshal(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "candidates.json"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("unmarshaling fixture: %v", err)
	}
	tests := []struct {
		name string
		got  any
		want any
	}{
		{"version", report.Version, 1},
		{"findings", report.Findings, 123},
		{"candidate count", len(report.Candidates), 2},
		{"function", report.Candidates[0].Function, "clean_input"},
		{"declared path", report.Candidates[0].Declared.Path, "lib.php"},
		{"declared start", report.Candidates[0].Declared.StartLine, 2},
		{"declared end", report.Candidates[0].Declared.EndLine, 6},
		{"finding rule", report.Candidates[0].Findings[0].RuleID, "php/reflected-xss"},
		{"finding path", report.Candidates[0].Findings[0].Path, "page.php"},
		{"finding line", report.Candidates[0].Findings[0].Line, 5},
		{"finding column", report.Candidates[0].Findings[0].Column, 33},
		{"finding snippet", report.Candidates[0].Findings[0].Snippet, "echo clean_input($_GET['x']);"},
		{"finding fingerprint", report.Candidates[0].Findings[0].Fingerprint, "0123456789abcdef"},
		{"finding params", sliceEqual(report.Candidates[0].Findings[0].Params, []int{1}), true},
		{"absolute declared path", report.Candidates[1].Declared.Path, "/abs/path/helper.php"},
		{"second candidate findings", len(report.Candidates[1].Findings), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %v, want %v", tt.got, tt.want)
			}
		})
	}
}

// TestScanExitStatus covers the exit statuses the scanner may return and
// the payload each one produces.
func TestScanExitStatus(t *testing.T) {
	fixture := readFixture(t)
	tests := []struct {
		name       string
		body       string
		stderr     string
		exitCode   int
		wantErr    bool
		wantStderr string
	}{
		{"exit 0 parses the report", fixture, "", 0, false, ""},
		{"exit 1 parses the report", fixture, "", 1, false, ""},
		{"exit 2 carries stderr", "", "boom: cannot scan", 2, true, "boom: cannot scan"},
		{"exit 3 carries stderr", "", "another failure", 3, true, "another failure"},
		{"invalid JSON is an error", "not json", "", 0, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bin := writeFakeBin(t, tt.body, tt.stderr, tt.exitCode)
			report, err := Scan(context.Background(), bin, t.TempDir(), nil)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got none")
				}
				if tt.wantStderr != "" && !strings.Contains(err.Error(), tt.wantStderr) {
					t.Errorf("error %q does not carry stderr %q", err.Error(), tt.wantStderr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if report.Version != 1 || len(report.Candidates) != 2 {
				t.Errorf("unexpected report: %+v", report)
			}
		})
	}
}

// TestScanStderrCarried checks that a non-zero, non-one status surfaces the
// stderr output inside a ScanError.
func TestScanStderrCarried(t *testing.T) {
	bin := writeFakeBin(t, "", "parse explosion", 2)
	_, err := Scan(context.Background(), bin, t.TempDir(), nil)
	var scanErr *ScanError
	if !errors.As(err, &scanErr) {
		t.Fatalf("expected *ScanError, got %T (%v)", err, err)
	}
	if !strings.Contains(scanErr.Stderr, "parse explosion") {
		t.Errorf("ScanError.Stderr = %q, want it to contain %q", scanErr.Stderr, "parse explosion")
	}
	if scanErr.ExitCode != 2 {
		t.Errorf("ScanError.ExitCode = %d, want 2", scanErr.ExitCode)
	}
}

// TestScanMissingBinary checks that a binary that cannot be started is an
// error and not a panic.
func TestScanMissingBinary(t *testing.T) {
	_, err := Scan(context.Background(), filepath.Join(t.TempDir(), "no-such-binary"), t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected an error, got none")
	}
}

// TestScanArguments checks the command line the scanner is invoked with,
// including one --rules flag per rule directory.
func TestScanArguments(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	bodyFile := filepath.Join(dir, "body")
	bin := filepath.Join(dir, "sink-php")
	if err := os.WriteFile(bodyFile, []byte(readFixture(t)), 0o644); err != nil {
		t.Fatalf("writing fake binary body: %v", err)
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > '%s'\ncat '%s'\n", argsFile, bodyFile)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake binary: %v", err)
	}
	if _, err := Scan(context.Background(), bin, t.TempDir(), []string{"/rules/a", "/rules/b"}); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("reading args file: %v", err)
	}
	args := strings.Fields(string(data))
	want := []string{"scan", ".", "--format", "candidates", "--rules", "/rules/a", "--rules", "/rules/b"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("arg %d = %q, want %q (all args: %v)", i, args[i], want[i], args)
		}
	}
}

// TestSource covers the line extraction of Source, both roots and the
// resolution of relative paths.
func TestSource(t *testing.T) {
	root := t.TempDir()
	content := "<?php\nfunction clean_input($x) {\n    $x = trim($x);\n    return $x;\n}\n"
	if err := os.WriteFile(filepath.Join(root, "lib.php"), []byte(content), 0o644); err != nil {
		t.Fatalf("writing fixture file: %v", err)
	}
	abs := filepath.Join(root, "lib.php")
	tests := []struct {
		name    string
		root    string
		decl    Declared
		want    string
		wantErr bool
	}{
		{"relative path resolved against root", root, Declared{Path: "lib.php", StartLine: 2, EndLine: 4}, "function clean_input($x) {\n    $x = trim($x);\n    return $x;", false},
		{"absolute path ignores root", "/nonexistent", Declared{Path: abs, StartLine: 1, EndLine: 1}, "<?php", false},
		{"single line", root, Declared{Path: "lib.php", StartLine: 3, EndLine: 3}, "    $x = trim($x);", false},
		{"whole file", root, Declared{Path: "lib.php", StartLine: 1, EndLine: 5}, "<?php\nfunction clean_input($x) {\n    $x = trim($x);\n    return $x;\n}", false},
		{"startLine before the first line", root, Declared{Path: "lib.php", StartLine: 0, EndLine: 2}, "", true},
		{"endLine before startLine", root, Declared{Path: "lib.php", StartLine: 4, EndLine: 2}, "", true},
		{"endLine past the end of the file", root, Declared{Path: "lib.php", StartLine: 1, EndLine: 6}, "", true},
		{"missing file", root, Declared{Path: "gone.php", StartLine: 1, EndLine: 1}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Source(tt.root, tt.decl)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// sliceEqual compares two int slices for equality.
func sliceEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
