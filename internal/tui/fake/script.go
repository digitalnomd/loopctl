package fake

import (
	"time"

	"loopctl/internal/executor"
	"loopctl/internal/store"
)

// NewRunner returns an executor.Fake wired so the LoopActive loop plays
// out a ~10s scripted transcript on every iteration, matching the
// "goes RUNNING every ~20s emitting a scripted event stream over ~10s"
// requirement for --fake mode.
func NewRunner(st store.Store) *executor.Fake {
	f := executor.NewFake(st)
	f.Next = func(req executor.Request) executor.Script {
		if req.LoopID == LoopActive {
			return demoActiveScript()
		}
		return executor.DefaultScript("demo iteration", 0.02, 800)
	}
	return f
}

// demoActiveScript plays out over ~10s of wall-clock time so the TUI's
// RUNNING spinner and live-tailing run-detail view have something to
// show during a demo.
func demoActiveScript() executor.Script {
	return executor.Script{
		Events: []executor.ScriptedEvent{
			{Kind: store.EventKindText, Payload: map[string]any{
				"text": "Checking PR #42 for new activity...",
			}, Delay: 1 * time.Second},
			{Kind: store.EventKindToolUse, Payload: map[string]any{
				"name": "Bash", "input": map[string]any{"command": "gh pr checks 42"},
			}, Delay: 2 * time.Second},
			{Kind: store.EventKindToolResult, Payload: map[string]any{
				"content": "lint\tpass\ntest\tfail (1 failing: TestScoreCalculation)", "is_error": false,
			}, Delay: 2 * time.Second},
			{Kind: store.EventKindText, Payload: map[string]any{
				"text": "Found a failing test. It looks like an off-by-one in the scoring function; applying a fix.",
			}, Delay: 2 * time.Second},
			{Kind: store.EventKindDiff, Payload: map[string]any{
				"file": "internal/score/score.go",
				"diff": "@@ -22,7 +22,7 @@ func Calculate(a, b int) int {\n-\treturn a - b + 1\n+\treturn a - b\n }",
			}, Delay: 2 * time.Second},
			{Kind: store.EventKindCost, Payload: map[string]any{
				"total_cost_usd": 0.11, "duration_ms": 9800,
			}, Delay: 1 * time.Second},
		},
		Outcome: executor.FakeOutcome{
			Status: executor.StatusSucceeded, Summary: "fixed off-by-one bug in scoring function",
			CostUSD: 0.11, DurationMS: 9800,
		},
	}
}
