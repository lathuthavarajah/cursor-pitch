// Package eval turns a finished EvalState into a weighted Score.
// Scoring is deterministic: the same transcript always yields the same score.
package eval

import (
	"time"

	"github.com/lathu/agent-debate-harness/internal/protocol"
)

// Weights for the composite score. They sum to 1.0.
const (
	wCorrectness = 0.45
	wAdherence   = 0.30
	wConvergence = 0.15
	wLatency     = 0.10
)

// latencyBudget is the wall-clock time at which the latency component hits 0.
const latencyBudget = 5 * time.Minute

// Score computes the final evaluation for a completed state.
func Score(state *protocol.EvalState, maxRounds int) protocol.Score {
	var s protocol.Score
	if len(state.Rounds) == 0 {
		return s
	}
	final := state.Rounds[len(state.Rounds)-1]

	if final.Exec.Passed {
		s.Correctness = 1
	} else if final.Exec.Compiled {
		s.Correctness = 0.25
	}

	s.Adherence = adherence(final.Critique)
	s.Convergence = 1 - float64(len(state.Rounds)-1)/float64(maxRounds)
	if s.Convergence < 0 {
		s.Convergence = 0
	}
	s.Latency = 1 - float64(state.Elapsed)/float64(latencyBudget)
	if s.Latency < 0 {
		s.Latency = 0
	}

	s.Total = wCorrectness*s.Correctness +
		wAdherence*s.Adherence +
		wConvergence*s.Convergence +
		wLatency*s.Latency
	return s
}

// adherence maps the final critique's violations to 0..1.
// severity 3 = -0.5, severity 2 = -0.25, severity 1 (nit) = -0.05.
func adherence(c protocol.Critique) float64 {
	score := 1.0
	for _, v := range c.Violations {
		switch v.Severity {
		case 3:
			score -= 0.5
		case 2:
			score -= 0.25
		default:
			score -= 0.05
		}
	}
	if score < 0 {
		return 0
	}
	return score
}
