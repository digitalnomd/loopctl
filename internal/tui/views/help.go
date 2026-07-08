package views

import "strings"

// RenderHelp renders the '?' help overlay.
func RenderHelp(width int) string {
	lines := []string{
		TitleStyle.Render("loopctl — key bindings"),
		"",
		HelpKey.Render("Loops list") + "   enter=runs  p=pause/resume  t=trigger now  a=approvals  ?=help  q=quit",
		HelpKey.Render("Runs list") + "    enter=detail  esc=back  r=replay",
		HelpKey.Render("Run detail") + "   esc=back  f=follow toggle  enter=expand/collapse  up/down=select",
		HelpKey.Render("Approvals") + "    y=approve  n=reject  esc=close",
		"",
		DimStyle.Render("press any key to close"),
	}
	content := strings.Join(lines, "\n")
	return ModalBorder.Width(clampWidth(width - 8)).Render(content)
}
