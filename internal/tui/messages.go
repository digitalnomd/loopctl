package tui

import "loopctl/internal/store"

type tickMsg struct{}

type loopsLoadedMsg struct {
	loops        []store.LoopSummary
	pendingCount int
	err          error
}

type runsLoadedMsg struct {
	loopID string
	runs   []store.Run
	err    error
}

type eventsLoadedMsg struct {
	runID  string
	events []store.Event
	err    error
}

type approvalsLoadedMsg struct {
	approvals []store.Approval
	loopNames map[string]string
	err       error
}

// actionDoneMsg acknowledges a fire-and-forget scheduler/store mutation
// (pause, resume, trigger, resolve). The model reacts by immediately
// re-polling so the change is reflected without waiting for the next
// 1s tick.
type actionDoneMsg struct {
	label string
	err   error
}
