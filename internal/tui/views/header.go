package views

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// RenderHeader renders the persistent top bar: app name, db path, and a
// pending-approvals badge (highlighted when flash is true, i.e. right
// after a new approval landed while the TUI was open).
func RenderHeader(dbPath string, pendingApprovals int, flash bool, width int) string {
	left := HeaderStyle.Render("loopctl") + "  " + DimStyle.Render(dbPath)

	var badge string
	if pendingApprovals > 0 {
		text := fmt.Sprintf(" %d pending approval", pendingApprovals)
		if pendingApprovals != 1 {
			text += "s"
		}
		text += " (a) "
		style := BadgeStyle
		if flash {
			style = style.Copy().Reverse(true)
		}
		badge = style.Render(text)
	}

	line := left
	if badge != "" {
		gap := width - lipgloss.Width(left) - lipgloss.Width(badge)
		if gap < 1 {
			gap = 1
		}
		line += strings.Repeat(" ", gap) + badge
	}
	return line
}
