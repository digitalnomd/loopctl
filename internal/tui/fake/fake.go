// Package fake generates a self-contained synthetic dataset for
// `loopctl run --fake`: three loops in mixed states, historical runs with
// realistic summaries/costs, one loop that keeps actively cycling with a
// live scripted event stream, and one pending approval that appears
// partway through the session. This is what makes `run --fake` a
// standalone demo-rehearsal mode with zero API spend and zero GitHub
// dependency.
package fake

import (
	"context"
	"time"

	"github.com/google/uuid"

	"loopctl/internal/executor"
	"loopctl/internal/scheduler"
	"loopctl/internal/store"
)

// Loop IDs and kinds used by the synthetic dataset.
const (
	LoopIdle   = "demo-idle"
	LoopPaused = "demo-paused"
	LoopActive = "demo-active"

	KindResting = "fake_resting"
	KindActive  = "fake_active"
)

// Seed populates st with the synthetic dataset and registers BuildRequest
// handlers with sched so the "active" loop keeps cycling for as long as
// the process runs. It also schedules one pending approval to appear
// ~30s after Seed is called (attached to the active loop's most recent
// run), demonstrating the approval workflow live.
func Seed(ctx context.Context, st store.Store, sched *scheduler.Scheduler) error {
	now := time.Now().UTC()

	if err := st.UpsertLoop(ctx, store.Loop{
		ID: LoopIdle, Name: "Nightly Digest", Kind: KindResting,
		IntervalSecs: 3600, CreatedAt: now.Add(-72 * time.Hour),
	}); err != nil {
		return err
	}
	if err := seedHistory(ctx, st, LoopIdle, "nightly digest", 18); err != nil {
		return err
	}

	if err := st.UpsertLoop(ctx, store.Loop{
		ID: LoopPaused, Name: "Stale Branch Cleanup", Kind: KindResting,
		IntervalSecs: 3600, Paused: true, CreatedAt: now.Add(-48 * time.Hour),
	}); err != nil {
		return err
	}
	if err := st.SetLoopPaused(ctx, LoopPaused, true); err != nil {
		return err
	}
	if err := seedHistory(ctx, st, LoopPaused, "branch cleanup", 12); err != nil {
		return err
	}

	if err := st.UpsertLoop(ctx, store.Loop{
		ID: LoopActive, Name: "PR Babysitter (demo)", Kind: KindActive,
		IntervalSecs: 20, CreatedAt: now.Add(-24 * time.Hour),
	}); err != nil {
		return err
	}
	if err := seedHistory(ctx, st, LoopActive, "pr babysitter pass", 8); err != nil {
		return err
	}

	sched.RegisterKind(KindResting, restingBuildRequest)
	sched.RegisterKind(KindActive, activeBuildRequest)

	go raiseApprovalAfterDelay(ctx, st, 30*time.Second)

	return nil
}

func restingBuildRequest(_ context.Context, _ store.Loop, _ string) (executor.Request, bool, string, error) {
	return executor.Request{}, true, "demo loop: not actively scheduled", nil
}

func activeBuildRequest(_ context.Context, loop store.Loop, _ string) (executor.Request, bool, string, error) {
	return executor.Request{
		Prompt:  "(fake mode) look at the demo PR and take the next appropriate action",
		Timeout: 60 * time.Second,
	}, false, "", nil
}

// raiseApprovalAfterDelay waits, then attaches a pending approval to the
// active loop's most recent run (polling briefly until one exists). The
// scheduler will notice it at the end of the active loop's current or
// next run and transition it to NEEDS_HUMAN on its own, exactly as it
// would for a real loop.
func raiseApprovalAfterDelay(ctx context.Context, st store.Store, delay time.Duration) {
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		return
	}

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		runs, err := st.ListRuns(ctx, LoopActive, 1)
		if err == nil && len(runs) > 0 {
			_ = st.CreateApproval(ctx, store.Approval{
				ID:      uuid.NewString(),
				RunID:   runs[0].ID,
				LoopID:  LoopActive,
				Kind:    "post_comment_reply",
				Payload: `{"body":"The failing test looks flaky (timing-dependent). Suggest re-running CI before merging."}`,
			})
			return
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}
