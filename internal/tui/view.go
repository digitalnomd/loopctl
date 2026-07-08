package tui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"

	"loopctl/internal/tui/views"
)

func (m *rootModel) View() string {
	header := views.RenderHeader(m.cfg.DBPath, m.pendingApprovalCount, m.approvalFlash, m.width)

	var body string
	switch m.top() {
	case screenLoops:
		body = views.RenderLoops(m.loops, m.selectedLoop, m.spinner.View(), m.width)
	case screenRuns:
		body = views.RenderRuns(m.currentLoopName, m.runs, m.selectedRun, m.width)
	case screenRunDetail:
		body = m.detailVP.View()
	}

	footer := m.footerLine()

	full := lipgloss.JoinVertical(lipgloss.Left, header, "", body, "", footer)

	if m.showApprovals {
		modal := views.RenderApprovalsModal(m.approvals, m.approvalLoopNames, m.selectedApproval, m.width)
		return lipgloss.JoinVertical(lipgloss.Left, header, "",
			lipgloss.Place(m.width, maxInt(m.height-3, 5), lipgloss.Center, lipgloss.Center, modal))
	}
	if m.showHelp {
		modal := views.RenderHelp(m.width)
		return lipgloss.JoinVertical(lipgloss.Left, header, "",
			lipgloss.Place(m.width, maxInt(m.height-3, 5), lipgloss.Center, lipgloss.Center, modal))
	}

	return full
}

func (m *rootModel) footerLine() string {
	var hint string
	switch m.top() {
	case screenLoops:
		hint = "enter=runs  p=pause/resume  t=trigger  a=approvals  ?=help  q=quit"
	case screenRuns:
		hint = "enter=detail  esc=back  r=replay  a=approvals  ?=help  q=quit"
	case screenRunDetail:
		followState := "off"
		if m.follow {
			followState = "on"
		}
		hint = fmt.Sprintf("esc=back  f=follow(%s)  enter=expand/collapse  ?=help  q=quit", followState)
	}
	line := views.DimStyle.Render(hint)
	if m.err != nil {
		line += "   " + views.ErrorStyle.Render("error: "+m.err.Error())
	}
	if m.statusMsg != "" {
		line += "   " + views.ErrorStyle.Render(m.statusMsg)
	}
	return line
}
