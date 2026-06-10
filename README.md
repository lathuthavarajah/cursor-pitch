# Agent Debate Harness

I built this as a pitch for the Agent Harness team at Cursor: a multi-agent debate
eval framework in Go. Two LLM agents — a **Generator** and an **Adversary** —
iterate on a coding task inside a deterministic orchestration loop, with a real
execution sandbox as ground truth. The output is a weighted score measuring
correctness, constraint adherence, convergence speed, and latency.

Zero third-party dependencies. The Anthropic client is ~100 lines of `net/http`.

## Where this came from

This project grew out of [Consensus](https://github.com/JKLTCreations/consensus),
a policy deliberator I built that placed **third at the Anthropic hackathon**.
Consensus put multiple agents in structured debate to surface stronger positions
than any single agent produced alone. The obvious next question was: what happens
when you point that adversarial structure at code instead of policy, and give the
debate a ground truth to argue against? This harness is that answer — debate as a
*guardrail*, where an adversary with strict engineering taste blocks convergence
until the code earns it.

## The research direction

I'm actively working on a research paper that takes the multi-agent question
further: **at a fixed dollar cost, when does a swarm of cheap models beat a single
frontier model?** Most swarm papers ask "do more agents help?" — the underexplored
question is where the cost-matched crossover sits.

The design: sweep agent count (N ∈ {1, 3, 5, 7, 11}), communication topology
(independent ensemble / debate / aggregator-moderator), debate rounds, and model
tier, then measure accuracy, total cost, latency, and consensus dynamics — does
convergence correlate with correctness, or just confidence? Benchmarks are chosen
for free, verifiable grading (GSM8K/MATH, MMLU/GPQA subsets, HumanEval/MBPP graded
by running tests), so no budget is burned on judge models. The headline deliverable
is a cost-accuracy Pareto frontier per task type with the crossover marked: the
dollar threshold above which one frontier call wins and below which the cheap swarm
wins. My expectation is that it's task-dependent — swarms win where self-consistency
is checkable, monoliths win on hard single-shot reasoning. Planned ablations cover
Byzantine fault tolerance (inject confidently-wrong agents), topology variation,
and heterogeneous swarms.

This harness is the substrate for that work: the orchestrator, sandbox-as-grader,
and deterministic scoring here are exactly the pieces a cost-matched swarm study
needs.

## What I built

```
                ┌──────────────────────────────────────────┐
                │           Orchestrator (harness)         │
                │   deterministic state machine, owns      │
                │   EvalState, round budget, deadline      │
                └──────┬──────────────┬─────────────┬──────┘
                       │              │             │
              ┌────────▼───────┐ ┌────▼─────┐ ┌─────▼──────┐
              │   Generator    │ │ Sandbox  │ │  Adversary │
              │ writes/revises │ │ isolated │ │ structured │
              │   candidates   │ │ worktree │ │  critique  │
              └────────┬───────┘ │ go test  │ └─────┬──────┘
                       │         └────┬─────┘       │
                       └──────────────┴─────────────┘
                                LLM Provider
                       (Anthropic via raw HTTP, or Scripted)
```

One round: **Generate → Execute → Critique**. The loop converges only when the
Adversary returns `APPROVE` **and** the sandbox's tests pass — the Adversary's
opinion never outranks ground truth, and the harness enforces the inverse too:
any severity ≥ 2 violation forces `REVISE` regardless of the model's claimed verdict.

| Package | Responsibility |
|---|---|
| `internal/protocol` | Shared types (`Task`, `Round`, `Critique`, `EvalState`). Dependency-free root. |
| `internal/orchestrator` | The state machine. Folds all failures into terminal state — never panics mid-eval. |
| `internal/agents` | Prompt strategy + output parsing for both agents. The orchestrator only sees typed values. |
| `internal/sandbox` | Fresh temp module per round, `GOPROXY=off`, build/test separation, hard timeout. |
| `internal/eval` | Deterministic scoring: same transcript → same score. |
| `internal/llm` | `Provider` interface: Anthropic (raw HTTP, bounded retry) and `Scripted` (offline). |
| `internal/demo` | Scripted debate transcript so the full pipeline runs with no API key. |

### The Adversary's prompt strategy

The Adversary gets the candidate **plus sandbox evidence** (compile status, test
output), so it argues from facts. It hunts four violation classes:

- `LOGIC` — bugs, off-by-ones, unhandled edge cases
- `DEPENDENCY` — any import not strictly required (e.g. flagging `strconv` when the task demands a hand-rolled parser)
- `CONTROL_FLOW` — `goto`, labels, dead branches, speculative abstraction
- `CONSTRAINT` — direct breach of task constraints

It responds in strict JSON and is explicitly told *not to invent violations* — an
adversary that never approves is as useless as one that always does. Severity 1
nits are recorded (they cost score) but never block convergence.

### Scoring

`total = 0.45·correctness + 0.30·adherence + 0.15·convergence + 0.10·latency`

- **correctness**: tests pass (1.0), compiles but fails (0.25), else 0
- **adherence**: 1.0 minus severity-weighted violations in the final critique
- **convergence**: linear in rounds used vs. budget
- **latency**: linear against a 5-minute wall-clock budget

## How it was built

The build order was bottom-up from the type system: `protocol` first as a
dependency-free root every other package imports, then the `Provider` seam so the
whole pipeline could run against a `Scripted` backend before a single API call was
made. The orchestrator was test-driven against scripted debates — including the
nasty cases: an Adversary that approves failing code (ground truth must win), a
model that claims APPROVE while listing a blocking violation (harness overrides
the verdict), and a Generator that returns no code at all (folded into a typed
error state, never a crash). The sandbox runs each candidate in a fresh temp
module with the network off, separating "doesn't compile" from "fails tests" so
the Adversary critiques from accurate evidence.

Design decisions I'd defend:

- **Ground truth beats debate.** The sandbox result gates convergence; the agents
  debate taste, the harness verifies facts.
- **Typed seams.** Agents parse model output into protocol types at the boundary;
  the orchestrator never touches raw strings.
- **Determinism where it's free.** Scoring, round budgets, verdict-override rules,
  and retries are all deterministic. The only nondeterminism is the models themselves.
- **Zero dependencies.** The framework that flags bloated imports shouldn't have any.

## Run it

```sh
# Offline demo — full pipeline incl. real sandbox execution, no API key:
go run ./cmd/harness -task tasks/atoi.json -demo -out result.json

# Live, against Anthropic:
export ANTHROPIC_API_KEY=...
go run ./cmd/harness -task tasks/lru.json -model claude-sonnet-4-6

# Tests (orchestrator loop, verdict overrides, failure folding):
go test ./...
```

Demo output:

```
=== atoi-custom ===
status:      CONVERGED
rounds:      2
score:       0.947  (correctness 1.00 | adherence 0.95 | convergence 0.75 | latency 1.00)
  round 1: verdict=REVISE  compiled=true  passed=true  violations=2   ← used strconv
  round 2: verdict=APPROVE compiled=true  passed=true  violations=1   ← hand-rolled parser
```

Exit code is 0 only on convergence, so the binary drops straight into CI as a
guardrail. `-out` writes the full serialized `EvalState` — every candidate,
critique, and sandbox transcript — for replay and inspection.
