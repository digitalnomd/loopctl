// Package scheduler drives the per-loop ticker + state machine. It is
// deliberately dumb: prompt construction and policy belong to registered
// BuildRequest functions (hackathon-day loop logic), not here.
package scheduler

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"github.com/google/uuid"

	"loopctl/internal/executor"
	"loopctl/internal/store"
)

// Runner is satisfied by executor.Executor and executor.Fake.
type Runner interface {
	Run(ctx context.Context, req executor.Request) (executor.Result, error)
}

// BuildRequest lets the hackathon-day loop logic own prompt construction.
// The scheduler calls it each tick; returning skip=true records a
// SKIPPED run cheaply (no executor invocation).
type BuildRequest func(ctx context.Context, loop store.Loop, runID string) (req executor.Request, skip bool, skipReason string, err error)

// TickObserver is an optional hook invoked after every tick decision
// (run started+finished, skipped, or suppressed-by-overlap). It exists
// so tests can synchronize on scheduler activity instead of sleeping;
// production callers can leave it nil.
type TickObserver func(loopID, trigger, outcome string)

// Outcome values passed to TickObserver.
const (
	OutcomeRan             = "ran"
	OutcomeSkippedBuild    = "skipped_build"
	OutcomeSkippedApproval = "skipped_awaiting_approval"
	OutcomeSuppressed      = "suppressed_overlap"
	OutcomeSuppressedPause = "suppressed_paused"
)

type worker struct {
	loopID     string
	mu         sync.Mutex
	paused     bool
	running    bool
	triggerCh  chan string // carries the trigger label ("manual" | "replay")
	intervalFn func() time.Duration
}

// Scheduler drives one ticker goroutine per loop.
type Scheduler struct {
	st     store.Store
	runner Runner

	kindsMu sync.RWMutex
	kinds   map[string]BuildRequest

	workersMu sync.Mutex
	workers   map[string]*worker

	observer TickObserver

	rngMu sync.Mutex
	rng   *rand.Rand
}

// New builds a Scheduler backed by st, invoking r.Run for each iteration.
func New(st store.Store, r Runner) *Scheduler {
	return &Scheduler{
		st:      st,
		runner:  r,
		kinds:   map[string]BuildRequest{},
		workers: map[string]*worker{},
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// RegisterKind associates a loop "kind" with the BuildRequest that knows
// how to construct that kind's executor.Request each tick.
func (s *Scheduler) RegisterKind(kind string, b BuildRequest) {
	s.kindsMu.Lock()
	defer s.kindsMu.Unlock()
	s.kinds[kind] = b
}

// SetTickObserver installs a hook called after each tick decision. Not
// part of the hackathon-facing surface; intended for tests.
func (s *Scheduler) SetTickObserver(o TickObserver) {
	s.observer = o
}

func (s *Scheduler) buildRequestFor(kind string) (BuildRequest, bool) {
	s.kindsMu.RLock()
	defer s.kindsMu.RUnlock()
	b, ok := s.kinds[kind]
	return b, ok
}

func (s *Scheduler) getOrCreateWorker(loopID string, interval time.Duration) *worker {
	s.workersMu.Lock()
	defer s.workersMu.Unlock()
	w, ok := s.workers[loopID]
	if !ok {
		w = &worker{loopID: loopID, triggerCh: make(chan string, 1)}
		s.workers[loopID] = w
	}
	w.intervalFn = func() time.Duration { return interval }
	return w
}

func (s *Scheduler) getWorker(loopID string) (*worker, bool) {
	s.workersMu.Lock()
	defer s.workersMu.Unlock()
	w, ok := s.workers[loopID]
	return w, ok
}

// Start loads all loops, recovers from a previous crash, and starts one
// goroutine per loop. It returns once recovery + initial state have been
// written; the per-loop tickers keep running in the background until ctx
// is canceled.
func (s *Scheduler) Start(ctx context.Context) error {
	loops, err := s.st.ListLoops(ctx)
	if err != nil {
		return fmt.Errorf("scheduler: list loops: %w", err)
	}

	for _, ls := range loops {
		if err := s.recoverOrphans(ctx, ls.ID); err != nil {
			return fmt.Errorf("scheduler: recover orphans for %s: %w", ls.ID, err)
		}

		interval := time.Duration(ls.IntervalSecs) * time.Second
		w := s.getOrCreateWorker(ls.ID, interval)
		w.mu.Lock()
		w.paused = ls.Paused
		w.mu.Unlock()

		newState, err := s.restingState(ctx, ls.ID, ls.Paused)
		if err != nil {
			return err
		}
		if err := s.st.SetLoopState(ctx, ls.ID, newState); err != nil {
			return fmt.Errorf("scheduler: reset loop state for %s: %w", ls.ID, err)
		}

		go s.runWorker(ctx, w)
	}
	return nil
}

// recoverOrphans marks any run left in RUNNING (from a previous process
// that died mid-run) as FAILED.
func (s *Scheduler) recoverOrphans(ctx context.Context, loopID string) error {
	runs, err := s.st.ListRuns(ctx, loopID, 0)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r.Status == store.RunStatusRunning {
			if err := s.st.UpdateRunStatus(ctx, r.ID, store.RunStatusFailed, "", "orphaned by restart", 0, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// restingState computes the state a loop should be in when it is not
// actively running: PAUSED if paused, NEEDS_HUMAN if it has unresolved
// approvals, IDLE otherwise.
func (s *Scheduler) restingState(ctx context.Context, loopID string, paused bool) (string, error) {
	if paused {
		return store.LoopStatePaused, nil
	}
	pending, err := s.pendingApprovalsForLoop(ctx, loopID)
	if err != nil {
		return "", fmt.Errorf("scheduler: list pending approvals: %w", err)
	}
	if len(pending) > 0 {
		return store.LoopStateNeedsHuman, nil
	}
	return store.LoopStateIdle, nil
}

func (s *Scheduler) pendingApprovalsForLoop(ctx context.Context, loopID string) ([]store.Approval, error) {
	all, err := s.st.ListPendingApprovals(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.Approval, 0, len(all))
	for _, a := range all {
		if a.LoopID == loopID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Scheduler) jitteredInterval(base time.Duration) time.Duration {
	if base <= 0 {
		return base
	}
	s.rngMu.Lock()
	jitter := time.Duration(s.rng.Int63n(int64(base)/10 + 1))
	s.rngMu.Unlock()
	return base + jitter
}

// runWorker is the per-loop ticker goroutine. It always listens for
// manual/replay triggers (even while paused, per spec: TriggerNow is a
// manual override) and only fires automatic ticks when not paused.
func (s *Scheduler) runWorker(ctx context.Context, w *worker) {
	timer := time.NewTimer(s.jitteredInterval(w.intervalFn()))
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case trig := <-w.triggerCh:
			// Dispatched in its own goroutine so this loop keeps servicing
			// the trigger channel and timer immediately; overlap detection
			// (max 1 run in flight) happens inside tick() itself via the
			// worker's running flag.
			go s.tick(ctx, w, trig)
		case <-timer.C:
			w.mu.Lock()
			paused := w.paused
			w.mu.Unlock()
			if paused {
				s.notify(w.loopID, store.TriggerTick, OutcomeSuppressedPause)
			} else {
				go s.tick(ctx, w, store.TriggerTick)
			}
			timer.Reset(s.jitteredInterval(w.intervalFn()))
		}
	}
}

func (s *Scheduler) notify(loopID, trigger, outcome string) {
	if s.observer != nil {
		s.observer(loopID, trigger, outcome)
	}
}

// tick performs one iteration attempt for a loop: overlap suppression,
// NEEDS_HUMAN parking, BuildRequest dispatch, executor invocation, and
// post-run state transition.
func (s *Scheduler) tick(ctx context.Context, w *worker, trigger string) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		s.notify(w.loopID, trigger, OutcomeSuppressed)
		return
	}
	w.running = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
	}()

	loopID := w.loopID
	loop, err := s.st.GetLoop(ctx, loopID)
	if err != nil {
		return
	}

	if loop.State == store.LoopStateNeedsHuman {
		pending, err := s.pendingApprovalsForLoop(ctx, loopID)
		if err == nil && len(pending) > 0 {
			s.recordSkipped(ctx, loopID, trigger, "awaiting approval")
			s.notify(loopID, trigger, OutcomeSkippedApproval)
			return
		}
		// All approvals resolved: un-park before attempting this tick.
		if err := s.st.SetLoopState(ctx, loopID, store.LoopStateIdle); err != nil {
			return
		}
		loop.State = store.LoopStateIdle
	}

	runID := uuid.NewString()
	build, ok := s.buildRequestFor(loop.Kind)
	var req executor.Request
	var skip bool
	var skipReason string
	if !ok {
		skip = true
		skipReason = fmt.Sprintf("no BuildRequest registered for kind %q", loop.Kind)
	} else {
		req, skip, skipReason, err = build(ctx, loop, runID)
		if err != nil {
			skip = true
			if skipReason == "" {
				skipReason = err.Error()
			}
		}
	}

	if skip {
		if skipReason == "" {
			skipReason = "skipped"
		}
		s.recordSkippedWithID(ctx, runID, loopID, trigger, skipReason)
		s.notify(loopID, trigger, OutcomeSkippedBuild)
		return
	}

	req.LoopID = loopID
	req.RunID = runID

	started := time.Now().UTC()
	if err := s.st.CreateRun(ctx, store.Run{
		ID: runID, LoopID: loopID, Trigger: trigger, Status: store.RunStatusRunning,
		StartedAt: &started, Workdir: req.Workdir,
	}); err != nil {
		return
	}
	if err := s.st.SetLoopState(ctx, loopID, store.LoopStateRunning); err != nil {
		return
	}

	_, _ = s.runner.Run(ctx, req) // the runner persists the run's terminal status itself

	pending, _ := s.pendingApprovalsForLoop(ctx, loopID)
	nextState := store.LoopStateIdle
	if len(pending) > 0 {
		nextState = store.LoopStateNeedsHuman
	}
	w.mu.Lock()
	if w.paused && nextState == store.LoopStateIdle {
		nextState = store.LoopStatePaused
	}
	w.mu.Unlock()
	_ = s.st.SetLoopState(ctx, loopID, nextState)

	s.notify(loopID, trigger, OutcomeRan)
}

func (s *Scheduler) recordSkipped(ctx context.Context, loopID, trigger, reason string) {
	s.recordSkippedWithID(ctx, uuid.NewString(), loopID, trigger, reason)
}

func (s *Scheduler) recordSkippedWithID(ctx context.Context, runID, loopID, trigger, reason string) {
	now := time.Now().UTC()
	_ = s.st.CreateRun(ctx, store.Run{
		ID: runID, LoopID: loopID, Trigger: trigger, Status: store.RunStatusSkipped,
		StartedAt: &now, FinishedAt: &now, Summary: reason,
	})
}

// TriggerNow requests an immediate manual run of loopID, bypassing the
// paused ticker (but still subject to the 1-run-in-flight limit and
// NEEDS_HUMAN parking). Used by the TUI's 't' keybinding.
func (s *Scheduler) TriggerNow(loopID string) error {
	return s.enqueueTrigger(loopID, store.TriggerManual)
}

// TriggerReplay requests an immediate re-run of loopID with trigger
// "replay". True replay-with-same-inputs semantics are out of scope for
// loopctl; this is a manual re-trigger with a distinct trigger label so
// the TUI's 'r' keybinding has real plumbing to call. Used by the TUI's
// runs-list 'r' keybinding.
func (s *Scheduler) TriggerReplay(loopID string) error {
	return s.enqueueTrigger(loopID, store.TriggerReplay)
}

func (s *Scheduler) enqueueTrigger(loopID, trigger string) error {
	w, ok := s.getWorker(loopID)
	if !ok {
		return fmt.Errorf("scheduler: unknown loop %q (not started)", loopID)
	}
	select {
	case w.triggerCh <- trigger:
		return nil
	default:
		return fmt.Errorf("scheduler: a trigger is already pending for loop %q", loopID)
	}
}

// Pause suspends loopID's automatic ticker. Any run currently in flight
// finishes normally; the loop transitions to PAUSED once idle. TriggerNow
// remains usable as a manual override while paused.
func (s *Scheduler) Pause(loopID string) error {
	w, ok := s.getWorker(loopID)
	if !ok {
		return fmt.Errorf("scheduler: unknown loop %q (not started)", loopID)
	}
	w.mu.Lock()
	w.paused = true
	running := w.running
	w.mu.Unlock()

	if err := s.st.SetLoopPaused(context.Background(), loopID, true); err != nil {
		return err
	}
	if !running {
		return s.st.SetLoopState(context.Background(), loopID, store.LoopStatePaused)
	}
	return nil
}

// Resume re-enables loopID's automatic ticker and immediately restores
// its resting state (IDLE or NEEDS_HUMAN, depending on pending approvals).
func (s *Scheduler) Resume(loopID string) error {
	w, ok := s.getWorker(loopID)
	if !ok {
		return fmt.Errorf("scheduler: unknown loop %q (not started)", loopID)
	}
	w.mu.Lock()
	w.paused = false
	running := w.running
	w.mu.Unlock()

	if err := s.st.SetLoopPaused(context.Background(), loopID, false); err != nil {
		return err
	}
	if running {
		return nil
	}
	state, err := s.restingState(context.Background(), loopID, false)
	if err != nil {
		return err
	}
	return s.st.SetLoopState(context.Background(), loopID, state)
}
