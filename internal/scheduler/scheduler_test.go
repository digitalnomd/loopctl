package scheduler

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"loopctl/internal/executor"
	"loopctl/internal/store"
)

// tickSync collects tick outcomes on a channel so tests can synchronize
// on scheduler activity instead of sleeping.
type tickSync struct {
	ch chan tickEvent
}

type tickEvent struct {
	loopID, trigger, outcome string
}

func newTickSync() *tickSync {
	return &tickSync{ch: make(chan tickEvent, 256)}
}

func (t *tickSync) observer() TickObserver {
	return func(loopID, trigger, outcome string) {
		t.ch <- tickEvent{loopID, trigger, outcome}
	}
}

func (t *tickSync) waitFor(tb testing.TB, timeout time.Duration, pred func(tickEvent) bool) tickEvent {
	tb.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-t.ch:
			if pred(ev) {
				return ev
			}
		case <-deadline:
			tb.Fatalf("timed out waiting for matching tick event")
			return tickEvent{}
		}
	}
}

func (t *tickSync) drain() {
	for {
		select {
		case <-t.ch:
		default:
			return
		}
	}
}

// countingRunner is a Runner that records invocations and lets tests
// control how long each Run call blocks and what it returns.
type countingRunner struct {
	mu    sync.Mutex
	calls int32

	// hold, if non-nil, is read from before returning (lets tests force
	// overlap windows deterministically).
	hold chan struct{}

	// onRun, if non-nil, is invoked once the run row already exists (so
	// it may safely create approvals/events referencing req.RunID).
	onRun func(req executor.Request)

	result executor.Result
	err    error

	st store.Store
}

func (r *countingRunner) Run(ctx context.Context, req executor.Request) (executor.Result, error) {
	atomic.AddInt32(&r.calls, 1)
	if r.onRun != nil {
		r.onRun(req)
	}
	if r.hold != nil {
		select {
		case <-r.hold:
		case <-ctx.Done():
		}
	}
	res := r.result
	if res.Status == "" {
		res = executor.Result{Status: executor.StatusSucceeded, Summary: "ok"}
	}
	if r.st != nil {
		_ = r.st.UpdateRunStatus(ctx, req.RunID, res.Status, res.Summary, "", res.CostUSD, res.DurationMS)
	}
	return res, r.err
}

func (r *countingRunner) callCount() int32 {
	return atomic.LoadInt32(&r.calls)
}

func setupLoop(t *testing.T, st store.Store, id, kind string, intervalSecs int) {
	t.Helper()
	if err := st.UpsertLoop(context.Background(), store.Loop{
		ID: id, Name: id, Kind: kind, IntervalSecs: intervalSecs,
	}); err != nil {
		t.Fatalf("upsert loop: %v", err)
	}
}

func alwaysRunBuildRequest(req *executor.Request) BuildRequest {
	return func(ctx context.Context, loop store.Loop, runID string) (executor.Request, bool, string, error) {
		r := executor.Request{}
		if req != nil {
			r = *req
		}
		return r, false, "", nil
	}
}

func TestTickHappyPath(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	setupLoop(t, st, "loop-1", "demo", 20*1000) // effectively "never" ticks on its own within test window (20000s)

	runner := &countingRunner{st: st}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))
	ts := newTickSync()
	sched.SetTickObserver(ts.observer())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.loopID == "loop-1" && e.outcome == OutcomeRan })

	if runner.callCount() != 1 {
		t.Errorf("expected exactly 1 run, got %d", runner.callCount())
	}

	loop, err := st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStateIdle {
		t.Errorf("expected loop to return to IDLE after run, got %s", loop.State)
	}

	runs, err := st.ListRuns(ctx, "loop-1", 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].Status != store.RunStatusSucceeded {
		t.Fatalf("expected one SUCCEEDED run, got %+v", runs)
	}
}

func TestOverlapSuppression(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	setupLoop(t, st, "loop-1", "demo", 20*1000)

	hold := make(chan struct{})
	runner := &countingRunner{st: st, hold: hold}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))
	ts := newTickSync()
	sched.SetTickObserver(ts.observer())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow 1: %v", err)
	}
	// Wait until the run has actually started (loop state RUNNING) before
	// firing a second trigger, so we deterministically land inside the
	// overlap window.
	deadline := time.After(2 * time.Second)
	for {
		l, err := st.GetLoop(ctx, "loop-1")
		if err != nil {
			t.Fatalf("GetLoop: %v", err)
		}
		if l.State == store.LoopStateRunning {
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for loop to enter RUNNING")
		case <-time.After(2 * time.Millisecond):
		}
	}

	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow 2: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeSuppressed })

	close(hold)
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeRan })

	if runner.callCount() != 1 {
		t.Errorf("expected exactly 1 actual run despite 2 triggers, got %d", runner.callCount())
	}
	runs, err := st.ListRuns(ctx, "loop-1", 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Errorf("expected exactly 1 run row (overlap must not create a row), got %d", len(runs))
	}
}

func TestPauseResume(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	setupLoop(t, st, "loop-1", "demo", 20*1000)

	runner := &countingRunner{st: st}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))
	ts := newTickSync()
	sched.SetTickObserver(ts.observer())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := sched.Pause("loop-1"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	loop, err := st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStatePaused || !loop.Paused {
		t.Fatalf("expected PAUSED state and paused=true, got %+v", loop)
	}

	// Manual trigger must still work while paused (override).
	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow while paused: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeRan })
	if runner.callCount() != 1 {
		t.Errorf("expected manual trigger to run despite pause, got %d calls", runner.callCount())
	}

	// After the manual run finishes, the loop should settle back to PAUSED
	// (not IDLE), since it's still paused.
	loop, err = st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStatePaused {
		t.Errorf("expected loop to settle back to PAUSED after manual run, got %s", loop.State)
	}

	if err := sched.Resume("loop-1"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	loop, err = st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStateIdle || loop.Paused {
		t.Fatalf("expected IDLE and paused=false after resume, got %+v", loop)
	}
}

func TestNeedsHumanParkingAndUnparking(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	setupLoop(t, st, "loop-1", "demo", 20*1000)

	var approvalID string
	var firstRun int32 = 1
	runner := &countingRunner{st: st, onRun: func(req executor.Request) {
		// Simulate the loop raising an approval as a side effect of its
		// first run (in reality this would come from the hackathon-day
		// loop logic acting on tool output during the executor run; here
		// we create it directly, once the run row already exists).
		if atomic.CompareAndSwapInt32(&firstRun, 1, 0) {
			approvalID = "app-1"
			_ = st.CreateApproval(context.Background(), store.Approval{
				ID: approvalID, RunID: req.RunID, LoopID: req.LoopID, Kind: "post_comment_reply", Payload: "{}",
			})
		}
	}}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))
	ts := newTickSync()
	sched.SetTickObserver(ts.observer())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeRan })

	loop, err := st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStateNeedsHuman {
		t.Fatalf("expected NEEDS_HUMAN after run with pending approval, got %s", loop.State)
	}

	// While parked, further ticks must be recorded as SKIPPED with a run
	// row (unlike overlap suppression, which creates no row).
	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow while parked: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeSkippedApproval })

	runs, err := st.ListRuns(ctx, "loop-1", 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	foundSkipped := false
	for _, r := range runs {
		if r.Status == store.RunStatusSkipped && r.Summary == "awaiting approval" {
			foundSkipped = true
		}
	}
	if !foundSkipped {
		t.Fatalf("expected a SKIPPED run row with 'awaiting approval' summary, got %+v", runs)
	}
	if runner.callCount() != 1 {
		t.Errorf("expected runner not to be invoked while parked, calls=%d", runner.callCount())
	}

	// Resolve the approval; next tick should un-park and run for real.
	if err := st.ResolveApproval(ctx, approvalID, store.ApprovalApproved); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}
	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow after resolve: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeRan })

	loop, err = st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStateIdle {
		t.Fatalf("expected loop to un-park to IDLE, got %s", loop.State)
	}
	if runner.callCount() != 2 {
		t.Errorf("expected runner invoked twice total (before park, after unpark), got %d", runner.callCount())
	}
}

func TestOrphanRecoveryOnStart(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	setupLoop(t, st, "loop-1", "demo", 20*1000)

	ctx := context.Background()
	started := time.Now().UTC()
	if err := st.CreateRun(ctx, store.Run{
		ID: "orphan-1", LoopID: "loop-1", Trigger: store.TriggerTick, Status: store.RunStatusRunning, StartedAt: &started,
	}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	// Simulate a crash: loop state left as RUNNING from before.
	if err := st.SetLoopState(ctx, "loop-1", store.LoopStateRunning); err != nil {
		t.Fatalf("SetLoopState: %v", err)
	}

	runner := &countingRunner{st: st}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(runCtx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	run, err := st.GetRun(ctx, "orphan-1")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.Status != store.RunStatusFailed || run.Error != "orphaned by restart" {
		t.Fatalf("expected orphaned run to be marked FAILED, got %+v", run)
	}

	loop, err := st.GetLoop(ctx, "loop-1")
	if err != nil {
		t.Fatalf("GetLoop: %v", err)
	}
	if loop.State != store.LoopStateIdle {
		t.Fatalf("expected loop state reset to IDLE on restart, got %s", loop.State)
	}
}

func TestOrphanRecoveryRespectsPausedAndApprovals(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	setupLoop(t, st, "paused-loop", "demo", 20*1000)
	if err := st.SetLoopPaused(ctx, "paused-loop", true); err != nil {
		t.Fatalf("SetLoopPaused: %v", err)
	}

	setupLoop(t, st, "parked-loop", "demo", 20*1000)
	if err := st.CreateRun(ctx, store.Run{ID: "run-x", LoopID: "parked-loop", Trigger: store.TriggerTick, Status: store.RunStatusSucceeded}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := st.CreateApproval(ctx, store.Approval{ID: "app-x", RunID: "run-x", LoopID: "parked-loop", Kind: "merge", Payload: "{}"}); err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}

	runner := &countingRunner{st: st}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(runCtx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	pausedLoop, err := st.GetLoop(ctx, "paused-loop")
	if err != nil {
		t.Fatalf("GetLoop paused: %v", err)
	}
	if pausedLoop.State != store.LoopStatePaused {
		t.Errorf("expected paused-loop to remain PAUSED, got %s", pausedLoop.State)
	}

	parkedLoop, err := st.GetLoop(ctx, "parked-loop")
	if err != nil {
		t.Fatalf("GetLoop parked: %v", err)
	}
	if parkedLoop.State != store.LoopStateNeedsHuman {
		t.Errorf("expected parked-loop to recover into NEEDS_HUMAN, got %s", parkedLoop.State)
	}
}

func TestUnregisteredKindSkips(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	setupLoop(t, st, "loop-1", "pr_babysitter", 20*1000)

	runner := &countingRunner{st: st}
	sched := New(st, runner)
	ts := newTickSync()
	sched.SetTickObserver(ts.observer())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := sched.TriggerNow("loop-1"); err != nil {
		t.Fatalf("TriggerNow: %v", err)
	}
	ts.waitFor(t, 2*time.Second, func(e tickEvent) bool { return e.outcome == OutcomeSkippedBuild })

	if runner.callCount() != 0 {
		t.Errorf("expected runner not invoked for unregistered kind, got %d calls", runner.callCount())
	}
	runs, err := st.ListRuns(ctx, "loop-1", 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].Status != store.RunStatusSkipped {
		t.Fatalf("expected one SKIPPED run, got %+v", runs)
	}
}

func TestAutomaticTickingWithShortInterval(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	// The loops.interval_secs column is an integer number of seconds, so
	// 1s is the shortest interval the schema allows; we accommodate with
	// a slightly longer test deadline below rather than sub-second ticks.
	setupLoop(t, st, "loop-1", "demo", 1)

	runner := &countingRunner{st: st}
	sched := New(st, runner)
	sched.RegisterKind("demo", alwaysRunBuildRequest(nil))
	ts := newTickSync()
	sched.SetTickObserver(ts.observer())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Wait for at least 2 automatic ticks (~2s at 1s interval + jitter).
	seen := 0
	deadline := time.After(4 * time.Second)
	for seen < 2 {
		select {
		case ev := <-ts.ch:
			if ev.outcome == OutcomeRan && ev.trigger == store.TriggerTick {
				seen++
			}
		case <-deadline:
			t.Fatalf("timed out waiting for automatic ticks, saw %d", seen)
		}
	}
}
