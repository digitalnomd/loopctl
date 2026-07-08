package views

import (
	"encoding/json"
	"fmt"
	"strings"

	"loopctl/internal/store"
)

// RenderApprovalsModal renders the pending-approvals overlay.
func RenderApprovalsModal(approvals []store.Approval, loopNames map[string]string, selected int, width int) string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("Pending Approvals"))
	b.WriteString("\n\n")

	if len(approvals) == 0 {
		b.WriteString(DimStyle.Render("No pending approvals."))
	} else {
		for i, a := range approvals {
			loopName := loopNames[a.LoopID]
			if loopName == "" {
				loopName = a.LoopID
			}
			preview := truncateVisible(previewJSON(rawPayload(a.Payload), 60), 60)
			line := fmt.Sprintf("%s  %s  %s", padCell(loopName, 20), padCell(a.Kind, 20), preview)
			prefix := "  "
			if i == selected {
				prefix = HelpKey.Render("▸ ")
			}
			b.WriteString(prefix)
			b.WriteString(line)
			b.WriteString("\n")
		}
	}

	b.WriteString("\n")
	b.WriteString(DimStyle.Render("y approve   n reject   esc close"))

	content := b.String()
	return ModalBorder.Width(clampWidth(width - 8)).Render(content)
}

func rawPayload(payload string) any {
	var v any
	if err := json.Unmarshal([]byte(payload), &v); err != nil {
		return payload
	}
	return v
}

func clampWidth(w int) int {
	if w < 20 {
		return 20
	}
	if w > 100 {
		return 100
	}
	return w
}
