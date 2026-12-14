package wat

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func keycap(text string, color tcell.Color) string {
	return fmt.Sprintf("[#%06x:#%06x:b]%s[-:-:-]", tuiBackground.Hex(), color.Hex(), tview.Escape(text))
}

func progressPanel() *tview.TextView {
	view := tview.NewTextView()
	view.SetBorder(true).SetBorderColor(tuiAccent).SetBorderPadding(1, 0, 2, 1)
	return view
}

// The first line holds primary "key action" pairs. Subsequent lines are help
// only. At narrow widths, show whole actions; F1 always comes first.
func actionBar(actions string) *tview.Box {
	parts := strings.Split(actions, " | ")
	return tview.NewBox().SetBackgroundColor(tuiPanel).SetDrawFunc(func(s tcell.Screen, x, y, w, h int) (int, int, int, int) {
		offset := 1
		for _, action := range parts {
			key, label, ok := strings.Cut(action, " ")
			if !ok || h < 1 {
				continue
			}
			n := tview.TaggedStringWidth(tview.Escape(action))
			if offset+n > w {
				break
			}
			text := keycap(key, tuiAccent) + " " + tview.Escape(label)
			tview.Print(s, text, x+offset, y, n, tview.AlignLeft, tuiText)
			offset += n + 3
		}
		return x, y, w, h
	})
}

func (ui *terminal) screen(title string, body tview.Primitive, controls string) {
	showWatScreen(ui.app, title+"  |  "+ui.books.Config.Name, ui.books.Config.Journal, body, controls)
}

func showWatScreen(app *tview.Application, title, journal string, body tview.Primitive, controls string) {
	primary, detail, _ := strings.Cut(controls, "\n")
	header := tview.NewTextView().SetWrap(false).SetTextStyle(tcell.StyleDefault.Foreground(tuiText).Background(tuiBanner).Bold(true)).SetText("  " + title)
	header.SetBackgroundColor(tuiBanner)
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(header, 1, 0, false).AddItem(body, 0, 1, true).
		AddItem(actionBar("F1 Help | "+primary), 1, 0, false)
	frame.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
		if e.Key() != tcell.KeyF1 {
			return e
		}
		focus := app.GetFocus()
		text := strings.ReplaceAll(primary, " | ", "\n")
		if detail != "" {
			text += "\n\n" + strings.ReplaceAll(strings.TrimSpace(detail), " | ", "\n")
		}
		if journal != "" {
			text += "\n\nJournal\n" + journal
		}
		view := tview.NewTextView().SetWordWrap(true).SetText(text)
		view.SetBorder(true).SetTitle(" Shortcuts | " + tview.Escape(title) + " ")
		help := tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(view, 0, 1, true).AddItem(actionBar("Esc Back | F1 Back | PgUp/PgDn Scroll"), 1, 0, false)
		help.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
			switch e.Key() {
			case tcell.KeyEscape, tcell.KeyF1:
				app.SetRoot(frame, true).SetFocus(focus)
			case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd:
				return e
			}
			return nil
		})
		app.SetRoot(help, true)
		return nil
	})
	app.SetRoot(frame, true).SetFocus(body)
}
