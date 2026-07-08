// Package store provides SQLite-backed persistence for loops, runs, run
// events, and human-approval requests. It is the single source of truth
// that every other loopctl component (executor, scheduler, TUI, CLI) reads
// from and writes to.
package store

import "time"

// Loop states.
const (
	LoopStateIdle       = "IDLE"
	LoopStateRunning    = "RUNNING"
	LoopStateNeedsHuman = "NEEDS_HUMAN"
	LoopStatePaused     = "PAUSED"
)

// Run statuses.
const (
	RunStatusPending        = "PENDING"
	RunStatusRunning        = "RUNNING"
	RunStatusSucceeded      = "SUCCEEDED"
	RunStatusFailed         = "FAILED"
	RunStatusSkipped        = "SKIPPED"
	RunStatusNeedsHuman     = "NEEDS_HUMAN"
	RunStatusCanceled       = "CANCELED"
	RunStatusTimeout        = "TIMEOUT"
	RunStatusBudgetExceeded = "BUDGET_EXCEEDED"
)

// Run triggers.
const (
	TriggerTick   = "tick"
	TriggerManual = "manual"
	TriggerReplay = "replay"
)

// Event kinds.
const (
	EventKindText       = "text"
	EventKindToolUse    = "tool_use"
	EventKindToolResult = "tool_result"
	EventKindDiff       = "diff"
	EventKindDecision   = "decision"
	EventKindCost       = "cost"
	EventKindError      = "error"
	EventKindSystem     = "system"
)

// Approval statuses.
const (
	ApprovalPending  = "PENDING"
	ApprovalApproved = "APPROVED"
	ApprovalRejected = "REJECTED"
	ApprovalExpired  = "EXPIRED"
)

// Loop is a recurring job definition.
type Loop struct {
	ID           string
	Name         string
	Kind         string
	ConfigJSON   string
	IntervalSecs int
	State        string
	Paused       bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// LoopSummary is the single-query aggregate view used by the TUI's home
// screen. It is polled every second, so it must never be built from N+1
// queries.
type LoopSummary struct {
	Loop
	LastRunAt      *time.Time
	LastRunStatus  string
	RunsLast24h    int
	CostLast24hUSD float64
	TotalRuns      int
	TotalCostUSD   float64
}

// Run is one iteration of a loop.
type Run struct {
	ID         string
	LoopID     string
	Trigger    string
	Status     string
	StartedAt  *time.Time
	FinishedAt *time.Time
	CostUSD    float64
	DurationMS int64
	Summary    string
	Error      string
	Workdir    string
}

// Event is one append-only entry in a run's transcript.
type Event struct {
	ID      int64
	RunID   string
	TS      time.Time
	Kind    string
	Payload string
}

// Approval is a human-in-the-loop gate raised by a run.
type Approval struct {
	ID         string
	RunID      string
	LoopID     string
	CreatedAt  time.Time
	Kind       string
	Payload    string
	Status     string
	ResolvedAt *time.Time
}
