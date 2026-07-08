package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func newTestStore(t *testing.T) Store {
	t.Helper()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestOpenAndMigrateIdempotent(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Re-applying migrations against the same live connection must not error.
	sq := st.(*sqliteStore)
	if _, err := sq.db.ExecContext(context.Background(), schema); err != nil {
		t.Fatalf("re-applying schema failed: %v", err)
	}

	if _, err := st.ListLoops(context.Background()); err != nil {
		t.Fatalf("ListLoops after re-migrate: %v", err)
	}
}

func TestOpenFilePathIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := fmt.Sprintf("%s/loopctl.db", dir)

	st1, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := st1.UpsertLoop(context.Background(), Loop{
		ID: "l1", Name: "Loop 1", Kind: "k", IntervalSecs: 60,
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := st1.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	st2, err := Open(path)
	if err != nil {
		t.Fatalf("second open (re-migrate): %v", err)
	}
	defer st2.Close()

	l, err := st2.GetLoop(context.Background(), "l1")
	if err != nil {
		t.Fatalf("get loop after reopen: %v", err)
	}
	if l.Name != "Loop 1" {
		t.Errorf("expected persisted loop, got %+v", l)
	}
}

func TestLoopCRUD(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	l := Loop{ID: "loop-1", Name: "Test Loop", Kind: "pr_babysitter", ConfigJSON: `{"repo":"a/b"}`, IntervalSecs: 300}
	if err := st.UpsertLoop(ctx, l); err != nil {
		t.Fatalf("UpsertLoop: %v", err)
	}

	got, err := st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if got.Name != l.Name || got.Kind != l.Kind || got.ConfigJSON != l.ConfigJSON || got.IntervalSecs != l.IntervalSecs {
		t.Errorf("round-trip mismatch: got %+v, want fields from %+v", got, l)
	}
	if got.State != LoopStateIdle {
		t.Errorf("expected default state IDLE, got %s", got.State)
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Errorf("expected timestamps to be set, got %+v", got)
	}

	// Update via upsert.
	l.Name = "Renamed Loop"
	l.IntervalSecs = 600
	if err := st.UpsertLoop(ctx, l); err != nil {
		t.Fatalf("UpsertLoop update: %v", err)
	}
	got2, err := st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop after update: %v", err)
	}
	if got2.Name != "Renamed Loop" || got2.IntervalSecs != 600 {
		t.Errorf("update not applied: %+v", got2)
	}
	if !got2.CreatedAt.Equal(got.CreatedAt) {
		t.Errorf("created_at should be preserved across upsert: got %v want %v", got2.CreatedAt, got.CreatedAt)
	}

	if err := st.SetLoopState(ctx, "loop-1", LoopStateRunning); err != nil {
		t.Fatalf("SetLoopState: %v", err)
	}
	got3, _ := st.GetLoop(ctx, "loop-1")
	if got3.State != LoopStateRunning {
		t.Errorf("expected RUNNING, got %s", got3.State)
	}

	if err := st.SetLoopPaused(ctx, "loop-1", true); err != nil {
		t.Fatalf("SetLoopPaused: %v", err)
	}
	got4, _ := st.GetLoop(ctx, "loop-1")
	if !got4.Paused {
		t.Errorf("expected paused=true")
	}

	if _, err := st.GetLoop(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	if err := st.SetLoopState(ctx, "does-not-exist", LoopStateIdle); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound on missing loop state update, got %v", err)
	}
}

func TestRunAndEventCRUD(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := st.UpsertLoop(ctx, Loop{ID: "loop-1", Name: "L", Kind: "k", IntervalSecs: 60}); err != nil {
		t.Fatalf("UpsertLoop: %v", err)
	}

	runID := uuid.NewString()
	started := time.Now().UTC()
	run := Run{
		ID: runID, LoopID: "loop-1", Trigger: TriggerTick, Status: RunStatusRunning,
		StartedAt: &started, Workdir: "/tmp/x",
	}
	if err := st.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	got, err := st.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.Status != RunStatusRunning || got.Trigger != TriggerTick || got.Workdir != "/tmp/x" {
		t.Errorf("round-trip mismatch: %+v", got)
	}
	if got.StartedAt == nil {
		t.Errorf("expected started_at to be set")
	}
	if got.FinishedAt != nil {
		t.Errorf("expected finished_at to be nil before completion")
	}

	// Append events.
	if err := st.AppendEvent(ctx, Event{RunID: runID, Kind: EventKindText, Payload: `{"text":"hello"}`}); err != nil {
		t.Fatalf("AppendEvent 1: %v", err)
	}
	if err := st.AppendEvent(ctx, Event{RunID: runID, Kind: EventKindToolUse, Payload: `{"name":"bash"}`}); err != nil {
		t.Fatalf("AppendEvent 2: %v", err)
	}
	if err := st.AppendEvent(ctx, Event{RunID: runID, Kind: EventKindCost, Payload: `{"cost_usd":0.01}`}); err != nil {
		t.Fatalf("AppendEvent 3: %v", err)
	}

	all, err := st.ListEvents(ctx, runID, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 events, got %d", len(all))
	}
	if all[0].Kind != EventKindText || all[1].Kind != EventKindToolUse || all[2].Kind != EventKindCost {
		t.Errorf("unexpected event order/kinds: %+v", all)
	}

	// Tail-polling: fetch strictly after the first event's ID.
	tail, err := st.ListEvents(ctx, runID, all[0].ID)
	if err != nil {
		t.Fatalf("ListEvents tail: %v", err)
	}
	if len(tail) != 2 {
		t.Fatalf("expected 2 events after first id, got %d", len(tail))
	}
	if tail[0].ID != all[1].ID || tail[1].ID != all[2].ID {
		t.Errorf("tail poll returned wrong events: %+v", tail)
	}

	// Tail-polling from the last known id yields nothing new.
	empty, err := st.ListEvents(ctx, runID, all[2].ID)
	if err != nil {
		t.Fatalf("ListEvents empty tail: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("expected no new events, got %d", len(empty))
	}

	// Complete the run.
	if err := st.UpdateRunStatus(ctx, runID, RunStatusSucceeded, "did a thing", "", 0.01, 1500); err != nil {
		t.Fatalf("UpdateRunStatus: %v", err)
	}
	finished, err := st.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun after update: %v", err)
	}
	if finished.Status != RunStatusSucceeded || finished.Summary != "did a thing" || finished.CostUSD != 0.01 || finished.DurationMS != 1500 {
		t.Errorf("update not applied: %+v", finished)
	}
	if finished.FinishedAt == nil {
		t.Errorf("expected finished_at to be set after terminal update")
	}

	if err := st.UpdateRunStatus(ctx, "does-not-exist", RunStatusFailed, "", "boom", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	if _, err := st.GetRun(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	// ListRuns
	runs, err := st.ListRuns(ctx, "loop-1", 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].ID != runID {
		t.Errorf("unexpected ListRuns result: %+v", runs)
	}
}

func TestListLoopsAggregate(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := st.UpsertLoop(ctx, Loop{ID: "loop-a", Name: "A", Kind: "k", IntervalSecs: 60}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertLoop(ctx, Loop{ID: "loop-b", Name: "B", Kind: "k", IntervalSecs: 60}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	old := now.Add(-48 * time.Hour)

	mkRun := func(loopID string, started time.Time, status string, cost float64) {
		id := uuid.NewString()
		s := started
		if err := st.CreateRun(ctx, Run{ID: id, LoopID: loopID, Trigger: TriggerTick, Status: RunStatusRunning, StartedAt: &s}); err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
		if err := st.UpdateRunStatus(ctx, id, status, "ok", "", cost, 100); err != nil {
			t.Fatalf("UpdateRunStatus: %v", err)
		}
	}

	mkRun("loop-a", old, RunStatusSucceeded, 1.0)
	mkRun("loop-a", now.Add(-time.Hour), RunStatusFailed, 0.5)
	mkRun("loop-a", now.Add(-time.Minute), RunStatusSucceeded, 0.25)
	mkRun("loop-b", now.Add(-time.Minute), RunStatusSkipped, 0)

	summaries, err := st.ListLoops(ctx)
	if err != nil {
		t.Fatalf("ListLoops: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("expected 2 loop summaries, got %d", len(summaries))
	}

	byID := map[string]LoopSummary{}
	for _, s := range summaries {
		byID[s.ID] = s
	}

	a := byID["loop-a"]
	if a.TotalRuns != 3 {
		t.Errorf("loop-a: expected 3 total runs, got %d", a.TotalRuns)
	}
	if a.RunsLast24h != 2 {
		t.Errorf("loop-a: expected 2 runs in last 24h, got %d", a.RunsLast24h)
	}
	if a.TotalCostUSD != 1.75 {
		t.Errorf("loop-a: expected total cost 1.75, got %v", a.TotalCostUSD)
	}
	if a.CostLast24hUSD != 0.75 {
		t.Errorf("loop-a: expected 24h cost 0.75, got %v", a.CostLast24hUSD)
	}
	if a.LastRunStatus != RunStatusSucceeded {
		t.Errorf("loop-a: expected last run status SUCCEEDED, got %s", a.LastRunStatus)
	}
	if a.LastRunAt == nil {
		t.Errorf("loop-a: expected last run at to be set")
	}

	b := byID["loop-b"]
	if b.TotalRuns != 1 || b.RunsLast24h != 1 {
		t.Errorf("loop-b: unexpected counts: %+v", b)
	}
}

func TestApprovalsFlow(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := st.UpsertLoop(ctx, Loop{ID: "loop-1", Name: "L", Kind: "k", IntervalSecs: 60}); err != nil {
		t.Fatal(err)
	}
	runID := uuid.NewString()
	if err := st.CreateRun(ctx, Run{ID: runID, LoopID: "loop-1", Trigger: TriggerTick, Status: RunStatusRunning}); err != nil {
		t.Fatal(err)
	}

	pending, err := st.ListPendingApprovals(ctx)
	if err != nil {
		t.Fatalf("ListPendingApprovals (empty): %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected no pending approvals, got %d", len(pending))
	}

	appID := uuid.NewString()
	if err := st.CreateApproval(ctx, Approval{
		ID: appID, RunID: runID, LoopID: "loop-1", Kind: "post_comment_reply", Payload: `{"body":"lgtm"}`,
	}); err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}

	pending, err = st.ListPendingApprovals(ctx)
	if err != nil {
		t.Fatalf("ListPendingApprovals: %v", err)
	}
	if len(pending) != 1 || pending[0].Status != ApprovalPending {
		t.Fatalf("unexpected pending approvals: %+v", pending)
	}

	if err := st.ResolveApproval(ctx, appID, ApprovalApproved); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}

	pending, err = st.ListPendingApprovals(ctx)
	if err != nil {
		t.Fatalf("ListPendingApprovals after resolve: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected 0 pending after resolve, got %d", len(pending))
	}

	if err := st.ResolveApproval(ctx, "nope", ApprovalRejected); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

// TestConcurrentEventAppends exercises concurrent writer safety. Run with
// -race to catch data races in the store implementation.
func TestConcurrentEventAppends(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := st.UpsertLoop(ctx, Loop{ID: "loop-1", Name: "L", Kind: "k", IntervalSecs: 60}); err != nil {
		t.Fatal(err)
	}
	runID := uuid.NewString()
	if err := st.CreateRun(ctx, Run{ID: runID, LoopID: "loop-1", Trigger: TriggerTick, Status: RunStatusRunning}); err != nil {
		t.Fatal(err)
	}

	const goroutines = 2
	const perGoroutine = 50
	var wg sync.WaitGroup
	errCh := make(chan error, goroutines)

	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				if err := st.AppendEvent(ctx, Event{
					RunID:   runID,
					Kind:    EventKindText,
					Payload: fmt.Sprintf(`{"g":%d,"i":%d}`, id, i),
				}); err != nil {
					errCh <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent AppendEvent failed: %v", err)
	}

	events, err := st.ListEvents(ctx, runID, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != goroutines*perGoroutine {
		t.Fatalf("expected %d events, got %d", goroutines*perGoroutine, len(events))
	}

	// IDs must be strictly increasing (append-only, no gaps required, but
	// no duplicates and monotonic).
	for i := 1; i < len(events); i++ {
		if events[i].ID <= events[i-1].ID {
			t.Fatalf("event IDs not monotonic increasing at index %d: %d <= %d", i, events[i].ID, events[i-1].ID)
		}
	}
}
