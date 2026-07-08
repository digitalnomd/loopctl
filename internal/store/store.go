package store

import "context"

// Store is the persistence contract for loopctl. All implementations must
// be safe for concurrent use by multiple goroutines.
type Store interface {
	// Loops
	UpsertLoop(ctx context.Context, l Loop) error
	GetLoop(ctx context.Context, id string) (Loop, error)
	ListLoops(ctx context.Context) ([]LoopSummary, error)
	SetLoopState(ctx context.Context, id, state string) error
	SetLoopPaused(ctx context.Context, id string, paused bool) error

	// Runs
	CreateRun(ctx context.Context, r Run) error
	UpdateRunStatus(ctx context.Context, runID, status, summary, errMsg string, costUSD float64, durationMS int64) error
	ListRuns(ctx context.Context, loopID string, limit int) ([]Run, error)
	GetRun(ctx context.Context, runID string) (Run, error)

	// Events (append-only)
	AppendEvent(ctx context.Context, e Event) error
	ListEvents(ctx context.Context, runID string, afterID int64) ([]Event, error)

	// Approvals
	CreateApproval(ctx context.Context, a Approval) error
	ListPendingApprovals(ctx context.Context) ([]Approval, error)
	ResolveApproval(ctx context.Context, id, status string) error

	Close() error
}
