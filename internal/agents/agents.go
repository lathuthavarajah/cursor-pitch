// Package agents implements the two debate participants. Each agent owns its
// prompt strategy and output parsing; the orchestrator only sees typed values.
package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lathu/agent-debate-harness/internal/llm"
	"github.com/lathu/agent-debate-harness/internal/protocol"
)

// --- Generator ---

type Generator struct {
	Provider llm.Provider
}

const generatorSystem = `You are a senior Go engineer. You write minimal, correct,
production-grade code. Output ONLY a single Go code fence containing the complete
file. No prose before or after. Rules:
- package main unless told otherwise
- standard library only unless the task explicitly permits imports
- no goto, no dead code, no speculative abstraction
- handle the edge cases the task implies, not hypothetical ones`

// Generate produces the first candidate for a task.
func (g *Generator) Generate(ctx context.Context, task protocol.Task) (string, time.Duration, error) {
	prompt := fmt.Sprintf("Task: %s\n\nHard constraints:\n%s",
		task.Prompt, bulleted(task.Constraints))
	return g.complete(ctx, []llm.Message{{Role: "user", Content: prompt}})
}

// Revise produces the next candidate given the Adversary's critique and the
// sandbox's execution evidence. The full prior code is included so the model
// edits rather than regenerates from memory.
func (g *Generator) Revise(ctx context.Context, task protocol.Task, prev protocol.Round) (string, time.Duration, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Task: %s\n\nHard constraints:\n%s\n\n", task.Prompt, bulleted(task.Constraints))
	fmt.Fprintf(&b, "Your previous attempt:\n```go\n%s\n```\n\n", prev.Code)
	if !prev.Exec.Passed {
		fmt.Fprintf(&b, "Test execution output:\n```\n%s\n```\n\n", truncate(prev.Exec.Output, 3000))
	}
	b.WriteString("A strict reviewer rejected it for these reasons:\n")
	for _, v := range prev.Critique.Violations {
		fmt.Fprintf(&b, "- [%s, severity %d] %s\n", v.Class, v.Severity, v.Detail)
	}
	b.WriteString("\nFix every blocking issue. Output the complete corrected file in one Go code fence.")
	return g.complete(ctx, []llm.Message{{Role: "user", Content: b.String()}})
}

func (g *Generator) complete(ctx context.Context, msgs []llm.Message) (string, time.Duration, error) {
	start := time.Now()
	raw, err := g.Provider.Complete(ctx, llm.Request{System: generatorSystem, Messages: msgs})
	elapsed := time.Since(start)
	if err != nil {
		return "", elapsed, err
	}
	code := ExtractFence(raw)
	if code == "" {
		return "", elapsed, fmt.Errorf("generator returned no code fence")
	}
	return code, elapsed, nil
}

// --- Adversary ---

type Adversary struct {
	Provider llm.Provider
}

const adversarySystem = `You are an adversarial code reviewer with uncompromising
engineering taste. You are reviewing Go code against a task and hard constraints.
Hunt specifically for:
1. LOGIC: bugs, off-by-ones, unhandled edge cases (empty input, overflow, nil).
2. DEPENDENCY: any import not strictly required; flag stdlib use where the task
   demands a custom low-level implementation.
3. CONTROL_FLOW: goto, labels, needless indirection, dead branches, fluff.
4. CONSTRAINT: any direct breach of the listed hard constraints.

You are strict but honest: do NOT invent violations. If the code is genuinely
clean, approve it. Severity: 3 = incorrect or constraint breach, 2 = real defect,
1 = nit (never blocks).

Respond with ONLY a JSON object, no prose, no markdown fence:
{"verdict":"APPROVE"|"REVISE","violations":[{"class":"LOGIC"|"DEPENDENCY"|"CONTROL_FLOW"|"CONSTRAINT","detail":"...","severity":1|2|3}]}
Verdict must be REVISE if any violation has severity >= 2.`

// Critique reviews a candidate. Execution evidence is passed in so the
// Adversary argues from ground truth, not vibes.
func (a *Adversary) Critique(ctx context.Context, task protocol.Task, code string, exec protocol.ExecResult) (protocol.Critique, time.Duration, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Task: %s\n\nHard constraints:\n%s\n\n", task.Prompt, bulleted(task.Constraints))
	fmt.Fprintf(&b, "Candidate code:\n```go\n%s\n```\n\n", code)
	fmt.Fprintf(&b, "Sandbox evidence: compiled=%v tests_passed=%v\n", exec.Compiled, exec.Passed)
	if !exec.Passed {
		fmt.Fprintf(&b, "Sandbox output:\n```\n%s\n```\n", truncate(exec.Output, 3000))
	}

	start := time.Now()
	raw, err := a.Provider.Complete(ctx, llm.Request{
		System:   adversarySystem,
		Messages: []llm.Message{{Role: "user", Content: b.String()}},
	})
	elapsed := time.Since(start)
	if err != nil {
		return protocol.Critique{}, elapsed, err
	}

	critique, err := parseCritique(raw)
	if err != nil {
		return protocol.Critique{}, elapsed, fmt.Errorf("adversary returned unparseable critique: %w", err)
	}
	// Enforce the protocol invariant regardless of what the model claimed.
	if critique.Blocking() {
		critique.Verdict = protocol.VerdictRevise
	}
	return critique, elapsed, nil
}

func parseCritique(raw string) (protocol.Critique, error) {
	raw = strings.TrimSpace(raw)
	// Tolerate a fenced response even though the prompt forbids it.
	if f := ExtractFence(raw); f != "" {
		raw = f
	}
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end <= start {
		return protocol.Critique{}, fmt.Errorf("no JSON object found")
	}
	var c protocol.Critique
	if err := json.Unmarshal([]byte(raw[start:end+1]), &c); err != nil {
		return protocol.Critique{}, err
	}
	if c.Verdict != protocol.VerdictApprove && c.Verdict != protocol.VerdictRevise {
		return protocol.Critique{}, fmt.Errorf("invalid verdict %q", c.Verdict)
	}
	return c, nil
}

// --- shared helpers ---

// ExtractFence returns the body of the first ``` fence in s, or "" if none.
func ExtractFence(s string) string {
	open := strings.Index(s, "```")
	if open == -1 {
		return ""
	}
	rest := s[open+3:]
	if nl := strings.Index(rest, "\n"); nl != -1 {
		rest = rest[nl+1:] // drop the language tag line
	}
	close := strings.Index(rest, "```")
	if close == -1 {
		return ""
	}
	return strings.TrimSpace(rest[:close])
}

func bulleted(items []string) string {
	if len(items) == 0 {
		return "- (none)"
	}
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "- %s\n", it)
	}
	return b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n... [truncated]"
}
