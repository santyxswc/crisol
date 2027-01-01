/*
 * @file docker.go
 * @brief Docker-based runner for bench jobs.
 * @author Santiago Caicedo
 */

package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// maxStdout is how much of the output of a run is kept. The code under
	// test decides how long its results are, and without a limit it could
	// fill the memory of the host.
	maxStdout = 256 << 20
	// maxStderr is how much of the error output is kept for the error text.
	maxStderr = 4 << 10
	// pipeWait is how long to wait for the pipes to close once the docker
	// client has ended or has been killed.
	pipeWait = 5 * time.Second
)

// runs counts the containers started, so that two names are never equal.
var runs atomic.Int64

// Docker runs bench jobs in a locked-down container.
type Docker struct {
	// Image is the Docker image to use (e.g., "php:8.3-cli").
	Image string
	// Memory is the memory limit (default "512m").
	Memory string
	// Timeout is the maximum execution time (default 60s).
	Timeout time.Duration
	// Entrypoint is the container entrypoint (default "php").
	Entrypoint string
	// MaxOutput is the largest standard output accepted, in bytes (default
	// 256 MiB). A run that writes more is an error.
	MaxOutput int
}

// cappedBuffer keeps the first max bytes written to it and drops the rest.
type cappedBuffer struct {
	buf bytes.Buffer
	max int
	// over is set once something was dropped.
	over bool
	// onOver, when not nil, is called the first time something is dropped.
	onOver func()
}

// Write implements io.Writer. It never fails: a failed write would close the
// pipe and leave the docker client to end in its own way.
func (c *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := c.max - c.buf.Len(); n > room {
		p = p[:room]
		if !c.over && c.onOver != nil {
			c.onOver()
		}
		c.over = true
	}
	c.buf.Write(p)
	return n, nil
}

// runArgs returns the arguments of the docker command for one run. The limit
// of memory and swap together equals the limit of memory, so that the
// container gets no swap.
func runArgs(name, image, memory, entrypoint string) []string {
	return []string{
		"run", "--rm", "-i",
		"--name", name,
		"--network", "none",
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--memory", memory,
		"--memory-swap", memory,
		"--cpus", "1",
		"--pids-limit", "64",
		"--user", "65534:65534",
		"--entrypoint", entrypoint,
		image,
	}
}

// Run executes the job in a Docker container.
func (d *Docker) Run(ctx context.Context, job Job) (Result, error) {
	image := d.Image
	if image == "" {
		return Result{}, errors.New("Docker.Image is required")
	}
	memory := d.Memory
	if memory == "" {
		memory = "512m"
	}
	timeout := d.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	entrypoint := d.Entrypoint
	if entrypoint == "" {
		entrypoint = "php"
	}
	maxOutput := d.MaxOutput
	if maxOutput == 0 {
		maxOutput = maxStdout
	}

	// Create a unique container name
	containerName := fmt.Sprintf("crisol-bench-%d-%d", time.Now().UnixNano(), runs.Add(1))

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "docker", runArgs(containerName, image, memory, entrypoint)...)
	cmd.Stdin = strings.NewReader(Script(job))
	// The two streams stay apart: the lines that Parse reads are only the
	// ones of standard output.
	stdout := &cappedBuffer{max: maxOutput, onOver: cancel}
	stderr := &cappedBuffer{max: maxStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = pipeWait

	err := cmd.Run()

	// Killing the client does not stop the container.
	if runCtx.Err() != nil || stdout.over {
		_ = exec.Command("docker", "kill", containerName).Run()
	}
	if stdout.over {
		return Result{}, fmt.Errorf("the output of the run passed the limit of %d bytes", maxOutput)
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return Result{}, fmt.Errorf("docker run timed out after %v, killed container %s", timeout, containerName)
	}
	if err != nil {
		// PHP ends with a failing status after a fatal error, such as the
		// time limit of an input. When the script reported it, the report
		// says more than the status.
		var exit *exec.ExitError
		if errors.As(err, &exit) && runCtx.Err() == nil {
			result, parseErr := Parse(stdout.buf.Bytes(), len(job.Inputs))
			if parseErr == nil && result.Fatal != "" && result.Fatal != fatalUnfinished {
				return result, nil
			}
		}
		return Result{}, fmt.Errorf("docker run failed: %w\nstderr: %s", err, stderr.buf.String())
	}

	return Parse(stdout.buf.Bytes(), len(job.Inputs))
}
