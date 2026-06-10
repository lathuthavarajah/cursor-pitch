// Package protocol defines the shared data structures that flow between the
// orchestrator, agents, sandbox, and scorer. It is dependency-free by design:
// every other package imports protocol, never the reverse.
package protocol

import "time"

// Task is a single eval unit: a prompt, the constraints the Adversary
// enforces, and an executable test harness for ground truth.
type Task struct {
	ID          string   `json:"id"`
	Prompt      string   `json:"prompt"`
	Language    string   `json:"language"` // "go" is the only supported runtime today
	Constraints []string `json:"constraints"`
	// TestFile is appended to the generated code's package and run with `go test`.
	TestFile string `json:"test_file"`
	// MaxRounds caps the resolution loop. Zero means the harness default.
	MaxRounds int `json:"max_rounds,omitempty"`
}

// Verdict is the Adversary's binary decision. There is deliberately no
// "maybe": a debate round either converges or iterates.
type Verdict string

const (
	VerdictApprove Verdict = "APPROVE"
	VerdictRevise  Verdict = "REVISE"
)

// ViolationClass buckets critiques so the scorer can weight them.
type ViolationClass string

const (
	ViolationLogic      ViolationClass = "LOGIC"        // bugs, unhandled edge cases
	ViolationDependency ViolationClass = "DEPENDENCY"   // bloated or forbidden imports
	ViolationControl    ViolationClass = "CONTROL_FLOW" // goto, needless indirection, fluff
	ViolationConstraint ViolationClass = "CONSTRAINT"   // direct task-constraint breach
)

// Violation is one concrete defect the Adversary identified.
type Violation struct {
	Class    ViolationClass `json:"class"`
	Detail   string         `json:"detail"`
	Severity int            `json:"severity"` // 1 (nit) .. 3 (blocking)
}

// Critique is the Adversary's full structured response for a round.
type Critique struct {
	Verdict    Verdict     `json:"verdict"`
	Violations []Violation `json:"violations"`
}

// Blocking reports whether any violation is severe enough to force a revision.
func (c Critique) Blocking() bool {
	for _, v := range c.Violations {
		if v.Severity >= 2 {
			return true
		}
	}
	return false
}

// ExecResult is the sandbox's report for one candidate.
type ExecResult struct {
	Compiled bool          `json:"compiled"`
	Passed   bool          `json:"passed"`
	Output   string        `json:"output"`
	Duration time.Duration `json:"duration"`
}

// Round captures one full Generate -> Execute -> Critique cycle.
type Round struct {
	Index       int           `json:"index"`
	Code        string        `json:"code"`
	Exec        ExecResult    `json:"exec"`
	Critique    Critique      `json:"critique"`
	GenLatency  time.Duration `json:"gen_latency"`
	CritLatency time.Duration `json:"crit_latency"`
}

// Status is the terminal state of an eval.
type Status string

const (
	StatusConverged Status = "CONVERGED" // Adversary approved and tests pass
	StatusExhausted Status = "EXHAUSTED" // hit MaxRounds without approval
	StatusTimedOut  Status = "TIMED_OUT"
	StatusError     Status = "ERROR"
)

// Score is the final weighted evaluation. All components are 0..1.
type Score struct {
	Correctness float64 `json:"correctness"` // did tests pass
	Adherence   float64 `json:"adherence"`   // constraint violations, severity-weighted
	Convergence float64 `json:"convergence"` // fewer rounds is better
	Latency     float64 `json:"latency"`     // wall-clock efficiency
	Total       float64 `json:"total"`
}

// EvalState is the single source of truth the orchestrator mutates as the
// loop runs. It is fully serializable so an eval can be inspected or replayed.
type EvalState struct {
	Task     Task          `json:"task"`
	Rounds   []Round       `json:"rounds"`
	Status   Status        `json:"status"`
	Score    Score         `json:"score"`
	Started  time.Time     `json:"started"`
	Elapsed  time.Duration `json:"elapsed"`
	ErrorMsg string        `json:"error,omitempty"`
}

// FinalCode returns the last generated candidate, or "" if none exist.
func (s *EvalState) FinalCode() string {
	if len(s.Rounds) == 0 {
		return ""
	}
	return s.Rounds[len(s.Rounds)-1].Code
}
