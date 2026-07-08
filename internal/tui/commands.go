package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const pollTimeout = 3 * time.Second

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *rootModel) pollLoopsCmd() tea.Cmd {
	st := m.st
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, pollTimeout)
		defer cancel()
		loops, err := st.ListLoops(ctx)
		if err != nil {
			return loopsLoadedMsg{err: err}
		}
		pending, err := st.ListPendingApprovals(ctx)
		if err != nil {
			return loopsLoadedMsg{loops: loops, err: err}
		}
		return loopsLoadedMsg{loops: loops, pendingCount: len(pending)}
	}
}

func (m *rootModel) pollRunsCmd(loopID string) tea.Cmd {
	st := m.st
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, pollTimeout)
		defer cancel()
		runs, err := st.ListRuns(ctx, loopID, 200)
		return runsLoadedMsg{loopID: loopID, runs: runs, err: err}
	}
}

func (m *rootModel) pollEventsCmd(runID string, afterID int64) tea.Cmd {
	st := m.st
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, pollTimeout)
		defer cancel()
		events, err := st.ListEvents(ctx, runID, afterID)
		return eventsLoadedMsg{runID: runID, events: events, err: err}
	}
}

func (m *rootModel) pollApprovalsCmd() tea.Cmd {
	st := m.st
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, pollTimeout)
		defer cancel()
		approvals, err := st.ListPendingApprovals(ctx)
		if err != nil {
			return approvalsLoadedMsg{err: err}
		}
		loops, err := st.ListLoops(ctx)
		if err != nil {
			return approvalsLoadedMsg{approvals: approvals, err: err}
		}
		names := make(map[string]string, len(loops))
		for _, l := range loops {
			names[l.ID] = l.Name
		}
		return approvalsLoadedMsg{approvals: approvals, loopNames: names}
	}
}

func (m *rootModel) pauseCmd(loopID string) tea.Cmd {
	sched := m.sched
	return func() tea.Msg {
		return actionDoneMsg{label: "pause", err: sched.Pause(loopID)}
	}
}

func (m *rootModel) resumeCmd(loopID string) tea.Cmd {
	sched := m.sched
	return func() tea.Msg {
		return actionDoneMsg{label: "resume", err: sched.Resume(loopID)}
	}
}

func (m *rootModel) triggerNowCmd(loopID string) tea.Cmd {
	sched := m.sched
	return func() tea.Msg {
		return actionDoneMsg{label: "trigger", err: sched.TriggerNow(loopID)}
	}
}

func (m *rootModel) triggerReplayCmd(loopID string) tea.Cmd {
	sched := m.sched
	return func() tea.Msg {
		return actionDoneMsg{label: "replay", err: sched.TriggerReplay(loopID)}
	}
}

func (m *rootModel) resolveApprovalCmd(id, status string) tea.Cmd {
	st := m.st
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, pollTimeout)
		defer cancel()
		return actionDoneMsg{label: "resolve", err: st.ResolveApproval(ctx, id, status)}
	}
}
