package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"loopctl/internal/store"
)

func (m *rootModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if key == "ctrl+c" {
		return m, tea.Quit
	}

	if m.showHelp {
		m.showHelp = false
		return m, nil
	}

	if m.showApprovals {
		return m.handleApprovalsKey(key)
	}

	switch key {
	case "?":
		m.showHelp = true
		return m, nil
	case "a":
		m.showApprovals = true
		m.approvalFlash = false
		return m, m.pollApprovalsCmd()
	case "q":
		return m, tea.Quit
	}

	switch m.top() {
	case screenLoops:
		return m.handleLoopsKey(key)
	case screenRuns:
		return m.handleRunsKey(key)
	case screenRunDetail:
		return m.handleRunDetailKey(msg)
	}
	return m, nil
}

func (m *rootModel) handleApprovalsKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.showApprovals = false
	case "up", "k":
		if m.selectedApproval > 0 {
			m.selectedApproval--
		}
	case "down", "j":
		if m.selectedApproval < len(m.approvals)-1 {
			m.selectedApproval++
		}
	case "y":
		if len(m.approvals) > 0 {
			id := m.approvals[m.selectedApproval].ID
			return m, m.resolveApprovalCmd(id, store.ApprovalApproved)
		}
	case "n":
		if len(m.approvals) > 0 {
			id := m.approvals[m.selectedApproval].ID
			return m, m.resolveApprovalCmd(id, store.ApprovalRejected)
		}
	}
	return m, nil
}

func (m *rootModel) handleLoopsKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.selectedLoop > 0 {
			m.selectedLoop--
		}
	case "down", "j":
		if m.selectedLoop < len(m.loops)-1 {
			m.selectedLoop++
		}
	case "enter":
		if len(m.loops) == 0 {
			return m, nil
		}
		l := m.loops[m.selectedLoop]
		m.currentLoopID = l.ID
		m.currentLoopName = l.Name
		m.runs = nil
		m.selectedRun = 0
		m.pushScreen(screenRuns)
		return m, m.pollRunsCmd(l.ID)
	case "p":
		if len(m.loops) == 0 {
			return m, nil
		}
		l := m.loops[m.selectedLoop]
		if l.Paused {
			return m, m.resumeCmd(l.ID)
		}
		return m, m.pauseCmd(l.ID)
	case "t":
		if len(m.loops) == 0 {
			return m, nil
		}
		return m, m.triggerNowCmd(m.loops[m.selectedLoop].ID)
	}
	return m, nil
}

func (m *rootModel) handleRunsKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.selectedRun > 0 {
			m.selectedRun--
		}
	case "down", "j":
		if m.selectedRun < len(m.runs)-1 {
			m.selectedRun++
		}
	case "esc":
		m.popScreen()
	case "enter":
		if len(m.runs) == 0 {
			return m, nil
		}
		r := m.runs[m.selectedRun]
		m.currentRunID = r.ID
		m.currentRun = r
		m.events = nil
		m.lastEventID = 0
		m.selectedEvent = 0
		m.expanded = map[int64]bool{}
		m.follow = true
		m.pushScreen(screenRunDetail)
		cmd := m.pollEventsCmd(r.ID, 0)
		m.refreshDetailContent()
		return m, cmd
	case "r":
		if m.currentLoopID == "" {
			return m, nil
		}
		return m, m.triggerReplayCmd(m.currentLoopID)
	}
	return m, nil
}

func (m *rootModel) handleRunDetailKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.popScreen()
		return m, nil
	case "f":
		m.follow = !m.follow
		if m.follow {
			m.detailVP.GotoBottom()
		}
		return m, nil
	case "enter":
		if len(m.events) > 0 {
			id := m.events[m.selectedEvent].ID
			m.expanded[id] = !m.expanded[id]
			m.refreshDetailContent()
		}
		return m, nil
	case "up", "k":
		if m.selectedEvent > 0 {
			m.selectedEvent--
			m.refreshDetailContent()
			m.scrollToSelected()
		}
		return m, nil
	case "down", "j":
		if m.selectedEvent < len(m.events)-1 {
			m.selectedEvent++
			m.refreshDetailContent()
			m.scrollToSelected()
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.detailVP, cmd = m.detailVP.Update(msg)
	return m, cmd
}
