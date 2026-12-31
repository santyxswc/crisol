/*
 * @file docker.go
 * @brief Docker-based runner for bench jobs.
 * @author Santiago Caicedo
 */

package bench

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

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

	script := Script(job)

	// Create a unique container name
	containerName := fmt.Sprintf("crisol-bench-%d", time.Now().UnixNano())

	args := []string{
		"run", "--rm", "-i",
		"--name", containerName,
		"--network", "none",
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--memory", memory,
		"--cpus", "1",
		"--pids-limit", "64",
		"--user", "65534:65534",
		"--entrypoint", entrypoint,
		image,
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "docker", args...)
	cmd.Stdin = strings.NewReader(script)

	output, err := cmd.CombinedOutput()

	if runCtx.Err() == context.DeadlineExceeded {
		// Try to kill the container
		killCmd := exec.Command("docker", "kill", containerName)
		_ = killCmd.Run()
		return Result{}, fmt.Errorf("docker run timed out after %v, killed container %s", timeout, containerName)
	}

	if err != nil {
		return Result{}, fmt.Errorf("docker run failed: %w\noutput: %s", err, string(output))
	}

	return Parse(output, len(job.Inputs))
}
