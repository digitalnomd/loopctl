package views

import (
	"strings"

	"loopctl/internal/store"
)

// runsColWidths, in display order: STARTED, TRIGGER, STATUS, DURATION,
// COST, SUMMARY.
var runsColWidths = []int{12, 9, 15, 9, 8, 34}

// RenderRuns renders the per-loop runs list.
func RenderRuns(loopName string, runs []store.Run, selected int, width int) string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("Runs: " + loopName))
	b.WriteString("\n\n")

	headers := []string{"STARTED", "TRIGGER", "STATUS", "DURATION", "COST", "SUMMARY"}
	b.WriteString("   ")
	b.WriteString(ColHeader.Render(rowCells(headers, runsColWidths)))
	b.WriteString("\n")

	if len(runs) == 0 {
		b.WriteString(DimStyle.Render("  (no runs yet)"))
		return b.String()
	}

	for i, r := range runs {
		started := "-"
		if r.StartedAt != nil {
			started = HumanizeAgo(*r.StartedAt)
		}
		summary := r.Summary
		if r.Status == store.RunStatusFailed || r.Status == store.RunStatusTimeout || r.Status == store.RunStatusBudgetExceeded {
			if r.Error != "" {
				summary = r.Error
			}
		}
		cells := []string{
			started,
			r.Trigger,
			StateStyle(r.Status).Render(r.Status),
			FormatDurationMS(r.DurationMS),
			FormatCost(r.CostUSD),
			truncateVisible(summary, runsColWidths[5]),
		}
		prefix := "  "
		if i == selected {
			prefix = HelpKey.Render("▸ ")
		}
		b.WriteString(prefix)
		b.WriteString(rowCells(cells, runsColWidths))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
