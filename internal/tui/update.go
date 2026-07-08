package tui

import (
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"loopctl/internal/store"
	"loopctl/internal/tui/views"
)

// anyLoopRunning reports whether any known loop is currently RUNNING.
// Used to gate the spinner ticker so the whole screen doesn't get
// redrawn ~10x/second forever when nothing is animating.
func (m *rootModel) anyLoopRunning() bool {
	for _, l := range m.loops {
		if l.State == store.LoopStateRunning {
			return true
		}
	}
	return false
}

func (m *rootModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.width < 20 {
			m.width = 20
		}
		if m.height < 6 {
			m.height = 6
		}
		m.detailVP.Width = m.width - 2
		m.detailVP.Height = m.contentHeight()
		m.refreshDetailContent()
		return m, nil

	case tickMsg:
		cmds := []tea.Cmd{tickCmd(), m.pollApprovalsCmd()}
		switch m.top() {
		case screenLoops:
			cmds = append(cmds, m.pollLoopsCmd())
		case screenRuns:
			cmds = append(cmds, m.pollRunsCmd(m.currentLoopID))
		case screenRunDetail:
			cmds = append(cmds, m.pollEventsCmd(m.currentRunID, m.lastEventID), m.pollRunsCmd(m.currentLoopID))
		}
		return m, tea.Batch(cmds...)

	case spinner.TickMsg:
		if !m.anyLoopRunning() {
			// Nothing to animate: stop re-arming the tick instead of
			// redrawing the whole screen ~10x/second forever. It gets
			// restarted from loopsLoadedMsg once a loop goes RUNNING.
			m.spinnerActive = false
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case loopsLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.loops = msg.loops
		m.selectedLoop = clampIndex(m.selectedLoop, len(m.loops))
		var cmd tea.Cmd
		if !m.spinnerActive && m.anyLoopRunning() {
			m.spinnerActive = true
			cmd = m.spinner.Tick
		}
		return m, cmd

	case runsLoadedMsg:
		if msg.loopID != m.currentLoopID {
			return m, nil // stale response from a screen we've since left
		}
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.runs = msg.runs
		m.selectedRun = clampIndex(m.selectedRun, len(m.runs))
		for _, r := range m.runs {
			if r.ID == m.currentRunID {
				m.currentRun = r
			}
		}
		return m, nil

	case eventsLoadedMsg:
		if msg.runID != m.currentRunID {
			return m, nil
		}
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		if len(msg.events) > 0 {
			m.events = append(m.events, msg.events...)
			m.lastEventID = msg.events[len(msg.events)-1].ID
			m.refreshDetailContent()
			if m.follow {
				m.detailVP.GotoBottom()
			}
		}
		return m, nil

	case approvalsLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.approvals = msg.approvals
		m.approvalLoopNames = msg.loopNames
		newCount := len(msg.approvals)
		if newCount > m.pendingApprovalCount {
			m.approvalFlash = true
		}
		m.pendingApprovalCount = newCount
		m.selectedApproval = clampIndex(m.selectedApproval, len(m.approvals))
		return m, nil

	case actionDoneMsg:
		if msg.err != nil {
			m.statusMsg = msg.label + " failed: " + msg.err.Error()
		} else {
			m.statusMsg = ""
		}
		cmds := []tea.Cmd{m.pollLoopsCmd(), m.pollApprovalsCmd()}
		if m.currentLoopID != "" {
			cmds = append(cmds, m.pollRunsCmd(m.currentLoopID))
		}
		return m, tea.Batch(cmds...)

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func clampIndex(idx, length int) int {
	if length == 0 {
		return 0
	}
	if idx >= length {
		return length - 1
	}
	if idx < 0 {
		return 0
	}
	return idx
}

// refreshDetailContent re-renders the run-detail viewport content from
// current model state. Call after selection/expansion changes or when
// new events arrive.
func (m *rootModel) refreshDetailContent() {
	content, offsets := views.RenderRunDetail(m.currentRun, m.events, m.selectedEvent, m.expanded, maxInt(m.detailVP.Width, 20))
	m.detailVP.SetContent(content)
	m.eventOffsets = offsets
}

func (m *rootModel) scrollToSelected() {
	if m.selectedEvent < 0 || m.selectedEvent >= len(m.eventOffsets) {
		return
	}
	target := m.eventOffsets[m.selectedEvent]
	if target < m.detailVP.YOffset {
		m.detailVP.SetYOffset(target)
	} else if h := m.detailVP.Height; h > 0 && target > m.detailVP.YOffset+h-1 {
		m.detailVP.SetYOffset(target - h + 1)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
