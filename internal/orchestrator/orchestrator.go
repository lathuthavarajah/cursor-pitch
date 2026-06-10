// Package orchestrator is the harness core: a deterministic state machine
// that drives Generate -> Execute -> Critique rounds until the Adversary
// approves, the round budget is exhausted, or the deadline fires.
package orchestrator

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lathu/agent-debate-harness/internal/agents"
	"github.com/lathu/agent-debate-harness/internal/eval"
	"github.com/lathu/agent-debate-harness/internal/protocol"
	"github.com/lathu/agent-debate-harness/internal/sandbox"
)

const defaultMaxRounds = 4

type Orchestrator struct {
	Generator *agents.Generator
	Adversary *agents.Adversary
	Sandbox   *sandbox.Sandbox
	// Timeout bounds the whole eval, not a single round.
	Timeout time.Duration
	// Log receives human-readable progress lines. Use io.Discard to silence.
	Log io.Writer
}

// RunTask executes the full resolution loop for one task and returns the
// terminal state. RunTask never returns a partial state and an error
// together: failures are folded into state.Status / state.ErrorMsg.
func (o *Orchestrator) RunTask(ctx context.Context, task protocol.Task) *protocol.EvalState {
	maxRounds := task.MaxRounds
	if maxRounds == 0 {
		maxRounds = defaultMaxRounds
	}
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}

	state := &protocol.EvalState{Task: task, Started: time.Now()}
	defer func() {
		state.Elapsed = time.Since(state.Started)
		state.Score = eval.Score(state, maxRounds)
	}()

	for i := 0; i < maxRounds; i++ {
		round, err := o.runRound(ctx, task, state, i)
		if err != nil {
			state.Status = failStatus(ctx)
			state.ErrorMsg = err.Error()
			return state
		}
		state.Rounds = append(state.Rounds, round)

		if round.Critique.Verdict == protocol.VerdictApprove && round.Exec.Passed {
			state.Status = protocol.StatusConverged
			return state
		}
		o.logf("round %d: verdict=%s passed=%v violations=%d",
			i+1, round.Critique.Verdict, round.Exec.Passed, len(round.Critique.Violations))
	}

	state.Status = protocol.StatusExhausted
	return state
}

// runRound executes one Generate/Revise -> sandbox -> Critique cycle.
func (o *Orchestrator) runRound(ctx context.Context, task protocol.Task, state *protocol.EvalState, i int) (protocol.Round, error) {
	round := protocol.Round{Index: i}

	var code string
	var genLatency time.Duration
	var err error
	if i == 0 {
		o.logf("round 1: generating initial candidate")
		code, genLatency, err = o.Generator.Generate(ctx, task)
	} else {
		o.logf("round %d: revising against critique", i+1)
		code, genLatency, err = o.Generator.Revise(ctx, task, state.Rounds[i-1])
	}
	if err != nil {
		return round, fmt.Errorf("generator (round %d): %w", i+1, err)
	}
	round.Code, round.GenLatency = code, genLatency

	round.Exec, err = o.Sandbox.Run(ctx, task, code)
	if err != nil {
		return round, fmt.Errorf("sandbox (round %d): %w", i+1, err)
	}

	round.Critique, round.CritLatency, err = o.Adversary.Critique(ctx, task, code, round.Exec)
	if err != nil {
		return round, fmt.Errorf("adversary (round %d): %w", i+1, err)
	}
	return round, nil
}

func failStatus(ctx context.Context) protocol.Status {
	if ctx.Err() != nil {
		return protocol.StatusTimedOut
	}
	return protocol.StatusError
}

func (o *Orchestrator) logf(format string, args ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, "[harness] "+format+"\n", args...)
	}
}
