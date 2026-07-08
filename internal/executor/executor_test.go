package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"loopctl/internal/store"
)

func newTestStoreAndLoop(t *testing.T) (store.Store, string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	if err := st.UpsertLoop(context.Background(), store.Loop{ID: "loop-1", Name: "L", Kind: "k", IntervalSecs: 60}); err != nil {
		t.Fatalf("upsert loop: %v", err)
	}
	return st, "loop-1"
}

// writeStubScript writes an executable shell script to a temp dir and
// returns its path. Stub scripts ignore CLI args (loopctl always invokes
// them with `-p <prompt> --output-format stream-json --verbose ...`).
func writeStubScript(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "claude-stub.sh")
	script := "#!/bin/sh\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub script: %v", err)
	}
	return path
}

func TestExecutorRunSucceedsAgainstCapturedSample(t *testing.T) {
	st, loopID := newTestStoreAndLoop(t)
	ctx := context.Background()

	fixture, err := filepath.Abs("../../testdata/stream_sample.jsonl")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	stub := writeStubScript(t, fmt.Sprintf("cat %q\n", fixture))

	runID := "run-happy"
	started := time.Now().UTC()
	if err := st.CreateRun(ctx, store.Run{ID: runID, LoopID: loopID, Trigger: store.TriggerManual, Status: store.RunStatusRunning, StartedAt: &started}); err != nil {
		t.Fatalf("create run: %v", err)
	}

	exec := New(st, WithClaudeBinary(stub))
	res, err := exec.Run(ctx, Request{LoopID: loopID, RunID: runID, Prompt: "irrelevant", Workdir: t.TempDir()})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Status != StatusSucceeded {
		t.Fatalf("expected SUCCEEDED, got %s", res.Status)
	}
	if res.CostUSD != 0.09943375 {
		t.Errorf("expected cost 0.09943375, got %v", res.CostUSD)
	}
	if res.Summary == "" {
		t.Errorf("expected non-empty summary")
	}

	events, err := st.ListEvents(ctx, runID, 0)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	// 7 fixture lines' worth of events (system, hook, text, tool_use,
	// tool_result, text, cost, unknown-system) plus our own terminal
	// system event.
	if len(events) < 8 {
		t.Errorf("expected at least 8 events, got %d", len(events))
	}

	run, err := st.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != StatusSucceeded {
		t.Errorf("expected persisted run status SUCCEEDED, got %s", run.Status)
	}
	if run.FinishedAt == nil {
		t.Errorf("expected finished_at to be set")
	}
}

func TestExecutorTimeout(t *testing.T) {
	st, loopID := newTestStoreAndLoop(t)
	ctx := context.Background()

	// Ignores SIGTERM args entirely; plain `sleep` terminates immediately
	// on SIGTERM (default disposition), so this also exercises the
	// Cancel/WaitDelay wiring without waiting out the full grace period.
	stub := writeStubScript(t, "sleep 30\n")

	runID := "run-timeout"
	if err := st.CreateRun(ctx, store.Run{ID: runID, LoopID: loopID, Trigger: store.TriggerManual, Status: store.RunStatusRunning}); err != nil {
		t.Fatalf("create run: %v", err)
	}

	exec := New(st, WithClaudeBinary(stub), WithKillGrace(500*time.Millisecond))

	start := time.Now()
	res, err := exec.Run(ctx, Request{
		LoopID: loopID, RunID: runID, Prompt: "irrelevant", Workdir: t.TempDir(),
		Timeout: 200 * time.Millisecond,
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error for timed-out run")
	}
	if res.Status != StatusTimeout {
		t.Fatalf("expected TIMEOUT, got %s", res.Status)
	}
	if elapsed > 5*time.Second {
		t.Errorf("expected timeout+grace to resolve quickly, took %v", elapsed)
	}

	run, err := st.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != StatusTimeout {
		t.Errorf("expected persisted status TIMEOUT, got %s", run.Status)
	}
}

func TestFakeExecutorHappyPath(t *testing.T) {
	st, loopID := newTestStoreAndLoop(t)
	ctx := context.Background()

	runID := "run-fake-happy"
	if err := st.CreateRun(ctx, store.Run{ID: runID, LoopID: loopID, Trigger: store.TriggerTick, Status: store.RunStatusRunning}); err != nil {
		t.Fatalf("create run: %v", err)
	}

	f := NewFake(st)
	f.Next = func(req Request) Script {
		s := DefaultScript("did a small fix", 0.03, 500)
		// Zero out delays so the test runs fast.
		for i := range s.Events {
			s.Events[i].Delay = 0
		}
		return s
	}

	res, err := f.Run(ctx, Request{LoopID: loopID, RunID: runID})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != StatusSucceeded {
		t.Fatalf("expected SUCCEEDED, got %s", res.Status)
	}

	events, err := st.ListEvents(ctx, runID, 0)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(events) == 0 {
		t.Errorf("expected fake executor to append events")
	}
	sawDiff := false
	for _, e := range events {
		if e.Kind == store.EventKindDiff {
			sawDiff = true
		}
	}
	if !sawDiff {
		t.Errorf("expected DefaultScript to include a diff event")
	}
}

func TestFakeExecutorBudgetExceeded(t *testing.T) {
	st, loopID := newTestStoreAndLoop(t)
	ctx := context.Background()

	runID := "run-fake-budget"
	if err := st.CreateRun(ctx, store.Run{ID: runID, LoopID: loopID, Trigger: store.TriggerTick, Status: store.RunStatusRunning}); err != nil {
		t.Fatalf("create run: %v", err)
	}

	f := NewFake(st)
	f.Next = func(req Request) Script {
		s := DefaultScript("should not finish", 5.00, 500)
		for i := range s.Events {
			s.Events[i].Delay = 0
		}
		return s
	}

	res, err := f.Run(ctx, Request{LoopID: loopID, RunID: runID, MaxCostUSD: 1.00})
	if err == nil {
		t.Fatal("expected error for budget-exceeded run")
	}
	if res.Status != StatusBudgetExceeded {
		t.Fatalf("expected BUDGET_EXCEEDED, got %s", res.Status)
	}

	run, err := st.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != StatusBudgetExceeded {
		t.Errorf("expected persisted status BUDGET_EXCEEDED, got %s", run.Status)
	}
}
