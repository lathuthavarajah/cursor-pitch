package orchestrator

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/lathu/agent-debate-harness/internal/agents"
	"github.com/lathu/agent-debate-harness/internal/llm"
	"github.com/lathu/agent-debate-harness/internal/protocol"
	"github.com/lathu/agent-debate-harness/internal/sandbox"
)

const passingCode = "```go\npackage main\n\nfunc Add(a, b int) int { return a + b }\n\nfunc main() {}\n```"
const brokenCode = "```go\npackage main\n\nfunc Add(a, b int) int { return a - b }\n\nfunc main() {}\n```"

var addTask = protocol.Task{
	ID:        "add",
	Prompt:    "Implement Add(a, b int) int.",
	Language:  "go",
	MaxRounds: 3,
	TestFile: `package main

import "testing"

func TestAdd(t *testing.T) {
	if Add(2, 3) != 5 {
		t.Fatal("Add(2,3) != 5")
	}
}
`,
}

func newOrch(genScript, advScript []string) *Orchestrator {
	return &Orchestrator{
		Generator: &agents.Generator{Provider: &llm.Scripted{Responses: genScript}},
		Adversary: &agents.Adversary{Provider: &llm.Scripted{Responses: advScript}},
		Sandbox:   sandbox.New(),
		Timeout:   2 * time.Minute,
		Log:       io.Discard,
	}
}

func TestConvergesFirstRound(t *testing.T) {
	o := newOrch(
		[]string{passingCode},
		[]string{`{"verdict":"APPROVE","violations":[]}`},
	)
	state := o.RunTask(context.Background(), addTask)
	if state.Status != protocol.StatusConverged {
		t.Fatalf("status = %s (%s), want CONVERGED", state.Status, state.ErrorMsg)
	}
	if len(state.Rounds) != 1 {
		t.Fatalf("rounds = %d, want 1", len(state.Rounds))
	}
	if state.Score.Correctness != 1 || state.Score.Adherence != 1 {
		t.Fatalf("unexpected score: %+v", state.Score)
	}
}

func TestRevisesThenConverges(t *testing.T) {
	o := newOrch(
		[]string{brokenCode, passingCode},
		[]string{
			`{"verdict":"REVISE","violations":[{"class":"LOGIC","detail":"subtracts instead of adds","severity":3}]}`,
			`{"verdict":"APPROVE","violations":[]}`,
		},
	)
	state := o.RunTask(context.Background(), addTask)
	if state.Status != protocol.StatusConverged {
		t.Fatalf("status = %s (%s), want CONVERGED", state.Status, state.ErrorMsg)
	}
	if len(state.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(state.Rounds))
	}
	if state.Rounds[0].Exec.Passed {
		t.Fatal("round 1 should fail tests")
	}
}

// An APPROVE verdict cannot converge the loop if the sandbox disagrees:
// ground truth outranks the Adversary.
func TestApproveWithFailingTestsDoesNotConverge(t *testing.T) {
	o := newOrch(
		[]string{brokenCode, brokenCode, brokenCode},
		[]string{
			`{"verdict":"APPROVE","violations":[]}`,
			`{"verdict":"APPROVE","violations":[]}`,
			`{"verdict":"APPROVE","violations":[]}`,
		},
	)
	state := o.RunTask(context.Background(), addTask)
	if state.Status != protocol.StatusExhausted {
		t.Fatalf("status = %s, want EXHAUSTED", state.Status)
	}
}

// A blocking violation forces REVISE even if the model claimed APPROVE.
func TestBlockingViolationOverridesVerdict(t *testing.T) {
	o := newOrch(
		[]string{passingCode, passingCode},
		[]string{
			`{"verdict":"APPROVE","violations":[{"class":"DEPENDENCY","detail":"forbidden import","severity":3}]}`,
			`{"verdict":"APPROVE","violations":[]}`,
		},
	)
	state := o.RunTask(context.Background(), addTask)
	if len(state.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2 (blocking violation must force a second round)", len(state.Rounds))
	}
	if state.Rounds[0].Critique.Verdict != protocol.VerdictRevise {
		t.Fatalf("round 1 verdict = %s, want REVISE", state.Rounds[0].Critique.Verdict)
	}
}

func TestGeneratorFailureIsFolded(t *testing.T) {
	o := newOrch([]string{"no code here"}, nil)
	state := o.RunTask(context.Background(), addTask)
	if state.Status != protocol.StatusError {
		t.Fatalf("status = %s, want ERROR", state.Status)
	}
	if state.ErrorMsg == "" {
		t.Fatal("expected error message")
	}
}
