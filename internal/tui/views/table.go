package views

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// padCell pads s with spaces up to width, measuring visible width so
// ANSI styling doesn't throw off column alignment.
func padCell(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return truncateVisible(s, width)
	}
	return s + strings.Repeat(" ", width-w)
}

// truncateVisible truncates s to at most width visible columns. Falls
// back to a plain rune-based truncation if s carries ANSI styling (rare
// in this codebase's usage, since truncation only happens on already
// plain text like names/summaries).
func truncateVisible(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	r := []rune(s)
	if width <= 1 || len(r) <= width {
		if len(r) > width {
			return string(r[:width])
		}
		return s
	}
	return string(r[:width-1]) + "…"
}

// row joins cells with two spaces of separation, matching the general
// look of the table headers below.
func row(cells ...string) string {
	return strings.Join(cells, "  ")
}
