package views

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"loopctl/internal/store"
)

// RenderRunDetail renders a run's transcript. expanded controls which
// tool_use/tool_result events show their full payload vs. a one-line
// preview. It also returns, for each event (in order), the 0-based line
// number within the returned content where that event's block begins —
// callers use this to keep the selected event visible when scrolling a
// viewport.
func RenderRunDetail(run store.Run, events []store.Event, selectedIdx int, expanded map[int64]bool, width int) (string, []int) {
	var b strings.Builder
	title := fmt.Sprintf("Run %s — %s", shortID(run.ID), run.Status)
	b.WriteString(TitleStyle.Render(title))
	if run.Summary != "" {
		b.WriteString("  ")
		b.WriteString(DimStyle.Render(run.Summary))
	}
	b.WriteString("\n\n")

	if len(events) == 0 {
		b.WriteString(DimStyle.Render("(no events yet)"))
		return b.String(), nil
	}

	headerLines := 2
	offsets := make([]int, len(events))
	lineNo := headerLines
	for i, e := range events {
		offsets[i] = lineNo
		block := renderEvent(e, expanded[e.ID], width)
		lines := strings.Split(block, "\n")
		for li, l := range lines {
			if li == 0 {
				if i == selectedIdx {
					b.WriteString(HelpKey.Render("▸ "))
				} else {
					b.WriteString("  ")
				}
			} else {
				b.WriteString("  ")
			}
			b.WriteString(l)
			b.WriteString("\n")
			lineNo++
		}
	}
	return strings.TrimRight(b.String(), "\n"), offsets
}

func renderEvent(e store.Event, expanded bool, width int) string {
	var payload map[string]any
	_ = json.Unmarshal([]byte(e.Payload), &payload)
	ts := DimStyle.Render(e.TS.Format("15:04:05.000"))

	switch e.Kind {
	case store.EventKindText:
		text, _ := payload["text"].(string)
		return ts + "  " + wrapText(text, maxInt(width-16, 20))

	case store.EventKindToolUse:
		name, _ := payload["name"].(string)
		head := fmt.Sprintf("▶ %s: %s", name, previewJSON(payload["input"], 70))
		if !expanded {
			return ts + "  " + truncateVisible(head, maxInt(width-16, 20))
		}
		full, _ := json.MarshalIndent(payload["input"], "", "  ")
		return ts + "  " + head + "\n" + indentLines(string(full), "    ")

	case store.EventKindToolResult:
		isErr, _ := payload["is_error"].(bool)
		style := DimStyle
		if isErr {
			style = ErrorStyle
		}
		content := stringifyContent(payload["content"])
		if !expanded {
			return ts + "  " + style.Render("◀ result: "+truncateVisible(firstLineOf(content), maxInt(width-26, 10)))
		}
		return ts + "  " + style.Render("◀ result:") + "\n" + indentLines(content, "    ")

	case store.EventKindDiff:
		file, _ := payload["file"].(string)
		diff, _ := payload["diff"].(string)
		head := fmt.Sprintf("± diff: %s", file)
		return ts + "  " + head + "\n" + renderDiff(diff)

	case store.EventKindDecision:
		return ts + "  " + HelpKey.Render("◆ decision: "+previewJSON(payload, 80))

	case store.EventKindError:
		msg := stringifyContent(payload["error"])
		if msg == "" {
			msg = e.Payload
		}
		return ErrorStyle.Render(fmt.Sprintf("%s  ✖ %s", ts, msg))

	case store.EventKindCost:
		cost, _ := payload["total_cost_usd"].(float64)
		durMS, _ := payload["duration_ms"].(float64)
		return DimStyle.Render(fmt.Sprintf("%s  $ cost so far: %s (%s)", stripANSI(ts), FormatCost(cost), FormatDurationMS(int64(durMS))))

	case store.EventKindSystem:
		return DimStyle.Render(fmt.Sprintf("%s  · %s", stripANSI(ts), previewJSON(payload, 90)))

	default:
		return DimStyle.Render(fmt.Sprintf("%s  %s: %s", stripANSI(ts), e.Kind, previewJSON(payload, 90)))
	}
}

func renderDiff(diff string) string {
	lines := strings.Split(diff, "\n")
	added := lipgloss.NewStyle().Foreground(ColorAdded)
	removed := lipgloss.NewStyle().Foreground(ColorRemoved)
	var out []string
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			out = append(out, added.Render("    "+l))
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
			out = append(out, removed.Render("    "+l))
		default:
			out = append(out, DimStyle.Render("    "+l))
		}
	}
	return strings.Join(out, "\n")
}

func wrapText(s string, width int) string {
	if width <= 0 {
		width = 20
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return ""
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		if lipgloss.Width(cur)+1+len(w) > width {
			lines = append(lines, cur)
			cur = w
			continue
		}
		cur += " " + w
	}
	lines = append(lines, cur)
	return strings.Join(lines, "\n")
}

func indentLines(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func stringifyContent(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

func previewJSON(v any, max int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	s := string(b)
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// stripANSI removes SGR escape sequences. Used when a value produced by
// an already-styled Render() needs to be embedded inside a fmt.Sprintf
// that will itself be re-styled, to avoid nested-reset artifacts.
func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
