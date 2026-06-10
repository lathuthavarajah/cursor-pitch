// Package sandbox executes candidate code in an isolated temp workspace.
// Each round gets a fresh directory (the "worktree"); nothing leaks between
// rounds and a failed build can never corrupt harness state.
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/lathu/agent-debate-harness/internal/protocol"
)

type Sandbox struct {
	// ExecTimeout bounds a single `go vet` + `go test` run.
	ExecTimeout time.Duration
}

func New() *Sandbox {
	return &Sandbox{ExecTimeout: 60 * time.Second}
}

// Run writes the candidate and the task's test file into a fresh module and
// runs `go test`. The returned ExecResult is evidence for the Adversary.
func (s *Sandbox) Run(ctx context.Context, task protocol.Task, code string) (protocol.ExecResult, error) {
	dir, err := os.MkdirTemp("", "debate-"+task.ID+"-")
	if err != nil {
		return protocol.ExecResult{}, err
	}
	defer os.RemoveAll(dir)

	files := map[string]string{
		"go.mod":       "module candidate\n\ngo 1.22\n",
		"candidate.go": code,
	}
	if task.TestFile != "" {
		files["candidate_test.go"] = task.TestFile
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return protocol.ExecResult{}, err
		}
	}

	ctx, cancel := context.WithTimeout(ctx, s.ExecTimeout)
	defer cancel()

	start := time.Now()

	// Build first so we can distinguish "doesn't compile" from "fails tests".
	if out, err := s.goCmd(ctx, dir, "build", "./..."); err != nil {
		return protocol.ExecResult{
			Compiled: false,
			Passed:   false,
			Output:   out,
			Duration: time.Since(start),
		}, nil
	}

	out, err := s.goCmd(ctx, dir, "test", "-count=1", "./...")
	return protocol.ExecResult{
		Compiled: true,
		Passed:   err == nil,
		Output:   out,
		Duration: time.Since(start),
	}, nil
}

func (s *Sandbox) goCmd(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	// Minimal environment: no module proxy surprises, no network fetches.
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), fmt.Errorf("sandbox: execution timed out")
	}
	return string(out), err
}
