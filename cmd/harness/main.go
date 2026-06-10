// Command harness runs the multi-agent debate eval over a task file.
//
//	harness -task tasks/atoi.json                 # live, needs ANTHROPIC_API_KEY
//	harness -task tasks/atoi.json -demo           # offline scripted demo
//	harness -task tasks/atoi.json -out result.json
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/lathu/agent-debate-harness/internal/agents"
	"github.com/lathu/agent-debate-harness/internal/demo"
	"github.com/lathu/agent-debate-harness/internal/llm"
	"github.com/lathu/agent-debate-harness/internal/orchestrator"
	"github.com/lathu/agent-debate-harness/internal/protocol"
	"github.com/lathu/agent-debate-harness/internal/sandbox"
)

func main() {
	taskPath := flag.String("task", "", "path to task JSON file (required)")
	model := flag.String("model", "claude-sonnet-4-6", "Anthropic model id")
	outPath := flag.String("out", "", "write full eval transcript JSON to this path")
	timeout := flag.Duration("timeout", 5*time.Minute, "overall eval timeout")
	demoMode := flag.Bool("demo", false, "run offline with scripted agents (no API key)")
	flag.Parse()

	if *taskPath == "" {
		flag.Usage()
		os.Exit(2)
	}

	task, err := loadTask(*taskPath)
	if err != nil {
		fatal(err)
	}

	var genProvider, advProvider llm.Provider
	if *demoMode {
		genProvider, advProvider = demo.Providers()
	} else {
		key := os.Getenv("ANTHROPIC_API_KEY")
		if key == "" {
			fatal(fmt.Errorf("ANTHROPIC_API_KEY not set (or use -demo for offline mode)"))
		}
		p := llm.NewAnthropic(key, *model)
		genProvider, advProvider = p, p
	}

	orch := &orchestrator.Orchestrator{
		Generator: &agents.Generator{Provider: genProvider},
		Adversary: &agents.Adversary{Provider: advProvider},
		Sandbox:   sandbox.New(),
		Timeout:   *timeout,
		Log:       os.Stderr,
	}

	state := orch.RunTask(context.Background(), task)
	printSummary(state)

	if *outPath != "" {
		data, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			fatal(err)
		}
		if err := os.WriteFile(*outPath, data, 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("transcript: %s\n", *outPath)
	}

	if state.Status != protocol.StatusConverged {
		os.Exit(1)
	}
}

func loadTask(path string) (protocol.Task, error) {
	var t protocol.Task
	data, err := os.ReadFile(path)
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return t, fmt.Errorf("parsing %s: %w", path, err)
	}
	if t.ID == "" || t.Prompt == "" {
		return t, fmt.Errorf("%s: task must have id and prompt", path)
	}
	return t, nil
}

func printSummary(s *protocol.EvalState) {
	fmt.Printf("\n=== %s ===\n", s.Task.ID)
	fmt.Printf("status:      %s\n", s.Status)
	if s.ErrorMsg != "" {
		fmt.Printf("error:       %s\n", s.ErrorMsg)
	}
	fmt.Printf("rounds:      %d\n", len(s.Rounds))
	fmt.Printf("elapsed:     %s\n", s.Elapsed.Round(time.Millisecond))
	fmt.Printf("score:       %.3f  (correctness %.2f | adherence %.2f | convergence %.2f | latency %.2f)\n",
		s.Score.Total, s.Score.Correctness, s.Score.Adherence, s.Score.Convergence, s.Score.Latency)
	for _, r := range s.Rounds {
		fmt.Printf("  round %d: verdict=%-7s compiled=%-5v passed=%-5v violations=%d\n",
			r.Index+1, r.Critique.Verdict, r.Exec.Compiled, r.Exec.Passed, len(r.Critique.Violations))
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "harness:", err)
	os.Exit(1)
}
