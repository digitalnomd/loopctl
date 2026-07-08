// Package views renders loopctl's TUI screens (loops list, runs list, run
// detail transcript, approvals modal) to plain strings. Rendering is kept
// separate from the root Bubble Tea model so each screen can be unit
// tested without spinning up a program.
package views

import "github.com/charmbracelet/lipgloss"

var (
	ColorIdle       = lipgloss.Color("240") // dim gray
	ColorRunning    = lipgloss.Color("51")  // cyan
	ColorNeedsHuman = lipgloss.Color("220") // bold yellow
	ColorPaused     = lipgloss.Color("244") // gray
	ColorError      = lipgloss.Color("196") // red
	ColorAdded      = lipgloss.Color("42")  // green
	ColorRemoved    = lipgloss.Color("203") // red-ish

	HeaderStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Background(lipgloss.Color("57")).Padding(0, 1)
	BadgeStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("220")).Padding(0, 1)
	DimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
	TitleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255"))
	ColHeader   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	Selected    = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("255"))
	ErrorStyle  = lipgloss.NewStyle().Foreground(ColorError)
	ModalBorder = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("57")).Padding(1, 2)
	HelpKey     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220"))
)

// StateStyle returns the color-coded style for a loop/run state string.
func StateStyle(state string) lipgloss.Style {
	switch state {
	case "RUNNING":
		return lipgloss.NewStyle().Bold(true).Foreground(ColorRunning)
	case "NEEDS_HUMAN":
		return lipgloss.NewStyle().Bold(true).Foreground(ColorNeedsHuman)
	case "PAUSED":
		return lipgloss.NewStyle().Foreground(ColorPaused)
	case "FAILED", "TIMEOUT", "BUDGET_EXCEEDED":
		return lipgloss.NewStyle().Foreground(ColorError)
	case "SUCCEEDED":
		return lipgloss.NewStyle().Foreground(ColorAdded)
	case "SKIPPED":
		return DimStyle
	default: // IDLE, PENDING, CANCELED
		return DimStyle
	}
}
