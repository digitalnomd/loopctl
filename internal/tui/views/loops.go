package views

import (
	"strconv"
	"strings"

	"loopctl/internal/store"
)

// loopsColWidths, in display order: NAME, KIND, STATE, LAST RUN, LAST
// STATUS, RUNS(24h), COST(24h), INTERVAL.
var loopsColWidths = []int{18, 10, 11, 10, 11, 9, 9, 8}

// RenderLoops renders the home view: the loops table. selected is the
// index of the highlighted row (-1 for none). spinnerFrame is shown next
// to any loop currently in the RUNNING state.
func RenderLoops(loops []store.LoopSummary, selected int, spinnerFrame string, width int) string {
	var b strings.Builder

	headers := []string{"NAME", "KIND", "STATE", "LAST RUN", "LAST STATUS", "RUNS(24h)", "COST(24h)", "INTERVAL"}
	b.WriteString("   ")
	b.WriteString(ColHeader.Render(rowCells(headers, loopsColWidths)))
	b.WriteString("\n")

	if len(loops) == 0 {
		b.WriteString(DimStyle.Render("  (no loops yet — see `loopctl loop add`)"))
		return b.String()
	}

	for i, l := range loops {
		lastRun := "-"
		if l.LastRunAt != nil {
			lastRun = HumanizeAgo(*l.LastRunAt)
		}
		lastStatus := l.LastRunStatus
		if lastStatus == "" {
			lastStatus = "-"
		}
		stateText := l.State
		if l.State == "RUNNING" && spinnerFrame != "" {
			stateText = l.State + " " + spinnerFrame
		}
		cells := []string{
			truncateVisible(l.Name, loopsColWidths[0]),
			truncateVisible(l.Kind, loopsColWidths[1]),
			StateStyle(l.State).Render(stateText),
			lastRun,
			StateStyle(lastStatus).Render(lastStatus),
			strconv.Itoa(l.RunsLast24h),
			FormatCost(l.CostLast24hUSD),
			FormatInterval(l.IntervalSecs),
		}
		prefix := "  "
		if i == selected {
			prefix = HelpKey.Render("▸ ")
		}
		b.WriteString(prefix)
		b.WriteString(rowCells(cells, loopsColWidths))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func rowCells(cells []string, widths []int) string {
	parts := make([]string, len(cells))
	for i, c := range cells {
		w := 0
		if i < len(widths) {
			w = widths[i]
		}
		parts[i] = padCell(c, w)
	}
	return row(parts...)
}
