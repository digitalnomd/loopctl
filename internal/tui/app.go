// Package tui implements the k9s-idiom terminal UI for loopctl: a home
// view listing loops, a per-loop runs list, a run-detail transcript
// viewer, and an approvals modal. Everything is driven by polling
// store.Store, so --fake mode (backed by internal/tui/fake) runs
// identical code paths to the real thing.
package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"loopctl/internal/scheduler"
	"loopctl/internal/store"
)

// Config configures the running TUI instance.
type Config struct {
	DBPath string
	Fake   bool
}

// Run blocks until the user quits the TUI (or ctx is canceled). It never
// leaks goroutines: all polling commands are tied to the Bubble Tea
// program lifecycle.
func Run(ctx context.Context, st store.Store, sched *scheduler.Scheduler, cfg Config) error {
	m := newRootModel(ctx, st, sched, cfg)
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx))
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("tui: %w", err)
	}
	return nil
}
