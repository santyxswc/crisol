/*
 * @file engine.go
 * @brief Types and helpers for running the sink-php scanner in candidates mode.
 * @author Santiago Caicedo
 */

// Package engine reads the candidate report that sink-php writes in
// candidates mode and extracts the source lines of the declared functions.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Declared locates the declaration of a candidate function in its file.
// Paths are kept exactly as the scanner reported them: relative to the
// scanned directory or absolute.
type Declared struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

// Finding is one report of a rule against a call to a candidate function.
type Finding struct {
	RuleID      string `json:"ruleId"`
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Column      int    `json:"column"`
	Snippet     string `json:"snippet"`
	Fingerprint string `json:"fingerprint"`
	Params      []int  `json:"params"` // Parameter indexes (0-based, -1 for receiver)
}

// Candidate is a function that sink-php suspects of being a home-made
// sanitizer, together with the findings that point at it.
type Candidate struct {
	Function string    `json:"function"`
	Declared Declared  `json:"declared"`
	Findings []Finding `json:"findings"`
}

// Report is the JSON document that `sink-php scan <dir> --format candidates`
// writes.
type Report struct {
	Version    int         `json:"version"`
	Findings   int         `json:"findings"`
	Candidates []Candidate `json:"candidates"`
}

// ScanError reports a scan that ended with a status other than 0 or 1. It
// carries the standard error of the process so callers can see why the
// scan failed.
type ScanError struct {
	Bin      string
	Args     []string
	ExitCode int
	Stderr   string
}

// Error returns a message that includes the stderr output of the process.
func (e *ScanError) Error() string {
	stderr := strings.TrimSpace(e.Stderr)
	if stderr == "" {
		return fmt.Sprintf("%s %s: exit status %d", e.Bin, strings.Join(e.Args, " "), e.ExitCode)
	}
	return fmt.Sprintf("%s %s: exit status %d: %s", e.Bin, strings.Join(e.Args, " "), e.ExitCode, stderr)
}

// Scan runs bin as `scan <dir> --format candidates`, adding one
// `--rules <d>` flag per rule directory, and parses the report it writes to
// standard output. Exit status 0 (nothing found) and 1 (there are findings)
// are both success. Any other status is an error that carries standard
// error. The scanner runs inside dir, so the paths of the report are
// relative to it whatever the directory this program was started in.
func Scan(ctx context.Context, bin, dir string, ruleDirs []string) (Report, error) {
	args := []string{"scan", ".", "--format", "candidates"}
	for _, ruleDir := range ruleDirs {
		abs, err := filepath.Abs(ruleDir)
		if err != nil {
			return Report{}, fmt.Errorf("rule directory %s: %w", ruleDir, err)
		}
		args = append(args, "--rules", abs)
	}
	if found, err := exec.LookPath(bin); err == nil {
		if abs, err := filepath.Abs(found); err == nil {
			bin = abs // a relative path would be looked up inside dir
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if runErr == nil || exitCode(runErr) == 1 {
		var report Report
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
			return Report{}, fmt.Errorf("parsing candidates report from %s: %w", bin, err)
		}
		return report, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return Report{}, &ScanError{Bin: bin, Args: args, ExitCode: exitErr.ExitCode(), Stderr: stderr.String()}
	}
	return Report{}, &ScanError{Bin: bin, Args: args, ExitCode: -1, Stderr: runErr.Error() + "\n" + stderr.String()}
}

// exitCode extracts the exit status of a process, or -1 when the process
// did not run to an exit status.
func exitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// Source returns the lines from d.StartLine to d.EndLine (1-based,
// inclusive) of the file named by d.Path. A relative d.Path is resolved
// against root; an absolute one is used as given. It is an error when the
// file cannot be read or when the requested lines do not exist.
func Source(root string, d Declared) (string, error) {
	path := d.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	text := strings.TrimSuffix(string(data), "\n")
	var lines []string
	if text != "" {
		lines = strings.Split(text, "\n")
	}
	if d.StartLine < 1 {
		return "", fmt.Errorf("startLine %d is before the first line of %s", d.StartLine, path)
	}
	if d.EndLine < d.StartLine {
		return "", fmt.Errorf("endLine %d is before startLine %d in %s", d.EndLine, d.StartLine, path)
	}
	if d.EndLine > len(lines) {
		return "", fmt.Errorf("endLine %d is past the end of %s (%d lines)", d.EndLine, path, len(lines))
	}
	return strings.Join(lines[d.StartLine-1:d.EndLine], "\n"), nil
}
