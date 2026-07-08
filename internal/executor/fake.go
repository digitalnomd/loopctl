package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"loopctl/internal/store"
)

// ScriptedEvent is one entry in a Fake's scripted transcript.
type ScriptedEvent struct {
	Kind    string
	Payload map[string]any
	// Delay is how long to wait before appending this event, simulating
	// realistic streaming latency.
	Delay time.Duration
}

// FakeOutcome describes how a Fake run should conclude.
type FakeOutcome struct {
	Status     string
	Summary    string
	CostUSD    float64
	DurationMS int64
}

// Script bundles a sequence of events with its terminal outcome. Callers
// build a Script per scenario (happy path, failure, budget overrun, ...).
type Script struct {
	Events  []ScriptedEvent
	Outcome FakeOutcome
}

// DefaultScript returns a realistic scripted transcript: assistant text,
// a bash tool_use/tool_result pair, a diff, then a cost/result event.
// This is what the TUI and scheduler are driven with in --fake mode.
func DefaultScript(summary string, costUSD float64, durationMS int64) Script {
	return Script{
		Events: []ScriptedEvent{
			{Kind: store.EventKindText, Payload: map[string]any{"text": "Looking at the current state of the PR..."}, Delay: 200 * time.Millisecond},
			{Kind: store.EventKindToolUse, Payload: map[string]any{"name": "Bash", "input": map[string]any{"command": "gh pr checks 42"}}, Delay: 300 * time.Millisecond},
			{Kind: store.EventKindToolResult, Payload: map[string]any{"content": "lint: pass\ntests: fail", "is_error": false}, Delay: 400 * time.Millisecond},
			{Kind: store.EventKindText, Payload: map[string]any{"text": "Found a failing test, applying a fix."}, Delay: 300 * time.Millisecond},
			{Kind: store.EventKindDiff, Payload: map[string]any{
				"file": "main.go",
				"diff": "@@ -10,7 +10,7 @@\n-  return a - b + 1\n+  return a - b\n",
			}, Delay: 400 * time.Millisecond},
			{Kind: store.EventKindCost, Payload: map[string]any{"total_cost_usd": costUSD, "duration_ms": durationMS}, Delay: 200 * time.Millisecond},
		},
		Outcome: FakeOutcome{Status: StatusSucceeded, Summary: summary, CostUSD: costUSD, DurationMS: durationMS},
	}
}

// Fake implements the same Run signature as Executor without shelling out
// to `claude`. It emits a scripted sequence of events (with configurable
// per-event delays) and finishes with a configured outcome. This is what
// makes the scheduler and TUI fully drivable before the `claude`/`gh`
// integration is trusted, and it's how `loopctl run --fake` powers demo
// rehearsal without burning API spend.
type Fake struct {
	st store.Store

	// Next returns the script to run for a given request. If nil,
	// DefaultScript is used.
	Next func(req Request) Script
}

// NewFake builds a Fake executor backed by st.
func NewFake(st store.Store) *Fake {
	return &Fake{st: st}
}

// Run executes req's scripted transcript, honoring ctx cancellation,
// req.Timeout, and req.MaxCostUSD exactly like the real Executor.
func (f *Fake) Run(ctx context.Context, req Request) (Result, error) {
	script := DefaultScript("fake iteration completed", 0.05, 1200)
	if f.Next != nil {
		script = f.Next(req)
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if req.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	res := Result{Status: script.Outcome.Status, Summary: script.Outcome.Summary, CostUSD: script.Outcome.CostUSD, DurationMS: script.Outcome.DurationMS}

	for _, se := range script.Events {
		if se.Delay > 0 {
			select {
			case <-time.After(se.Delay):
			case <-runCtx.Done():
				return f.abort(ctx, req, runCtx, StatusTimeout)
			}
		}
		if runCtx.Err() != nil {
			return f.abort(ctx, req, runCtx, StatusTimeout)
		}

		payload, _ := json.Marshal(se.Payload)
		if err := f.st.AppendEvent(ctx, store.Event{RunID: req.RunID, Kind: se.Kind, Payload: string(payload)}); err != nil {
			return Result{}, fmt.Errorf("fake executor: append event: %w", err)
		}

		if se.Kind == store.EventKindCost {
			if cost, ok := se.Payload["total_cost_usd"].(float64); ok && req.MaxCostUSD > 0 && cost > req.MaxCostUSD {
				return f.abort(ctx, req, runCtx, StatusBudgetExceeded)
			}
		}
	}

	errMsg := ""
	if res.Status != StatusSucceeded {
		errMsg = res.Summary
	}
	f.finish(ctx, req.RunID, res, errMsg)

	var retErr error
	if res.Status != StatusSucceeded {
		retErr = fmt.Errorf("fake executor: run %s", res.Status)
	}
	return res, retErr
}

func (f *Fake) abort(ctx context.Context, req Request, runCtx context.Context, status string) (Result, error) {
	res := Result{Status: status, Summary: status}
	f.finish(ctx, req.RunID, res, status)
	return res, fmt.Errorf("fake executor: run %s", status)
}

func (f *Fake) finish(ctx context.Context, runID string, res Result, errMsg string) {
	payload, _ := json.Marshal(map[string]any{
		"final_status": res.Status,
		"cost_usd":     res.CostUSD,
		"duration_ms":  res.DurationMS,
	})
	_ = f.st.AppendEvent(ctx, store.Event{RunID: runID, Kind: store.EventKindSystem, Payload: string(payload)})
	_ = f.st.UpdateRunStatus(ctx, runID, res.Status, res.Summary, errMsg, res.CostUSD, res.DurationMS)
}
