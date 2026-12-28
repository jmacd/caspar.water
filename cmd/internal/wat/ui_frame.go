package wat

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type shortcutLayout string

const laptopShortcuts shortcutLayout = "laptop"

// Only bind actions offered by the current screen. Letters are for lists;
// forms use control keys so typing never invokes an action.
type shortcut struct {
	fn, ctrl tcell.Key
	letter   rune
}

var (
	listHelp     = shortcut{fn: tcell.KeyF1, letter: '?'}
	listSave     = shortcut{fn: tcell.KeyF2, letter: 's'}
	listEditor   = shortcut{fn: tcell.KeyF4, letter: 'e'}
	listAmortize = shortcut{fn: tcell.KeyF5, letter: 'a'}
	listAttach   = shortcut{fn: tcell.KeyF7, letter: 'a'}
	formHelp     = shortcut{fn: tcell.KeyF1, ctrl: tcell.KeyCtrlG}
	formSave     = shortcut{fn: tcell.KeyF2, ctrl: tcell.KeyCtrlO}
	formChoose   = shortcut{fn: tcell.KeyF3, ctrl: tcell.KeyCtrlF}
	formEditor   = shortcut{fn: tcell.KeyF4, ctrl: tcell.KeyCtrlJ}
	formAmortize = shortcut{fn: tcell.KeyF5, ctrl: tcell.KeyCtrlT}
	formSplit    = shortcut{fn: tcell.KeyF6, ctrl: tcell.KeyCtrlT}
	formReceipts = shortcut{fn: tcell.KeyF7, ctrl: tcell.KeyCtrlR}
)

func (layout shortcutLayout) label(k shortcut) string {
	if layout != laptopShortcuts {
		return tcell.KeyNames[k.fn]
	}
	if k.letter != 0 {
		return string(unicode.ToUpper(k.letter))
	}
	return tcell.KeyNames[k.ctrl]
}

type screenShortcuts []shortcut

func (layout shortcutLayout) bindings(help shortcut, actions ...shortcut) screenShortcuts {
	if layout != laptopShortcuts {
		return nil
	}
	return append(screenShortcuts{help}, actions...)
}

func (keys screenShortcuts) translate(e *tcell.EventKey) *tcell.EventKey {
	for _, k := range keys {
		if k.letter != 0 {
			if e.Key() != tcell.KeyRune || unicode.ToLower(e.Rune()) != k.letter || e.Modifiers()&^tcell.ModShift != 0 {
				continue
			}
		} else if e.Key() != k.ctrl {
			continue
		}
		return tcell.NewEventKey(k.fn, 0, tcell.ModNone)
	}
	return e
}

func (keys screenShortcuts) labels(controls string) string {
	if len(keys) == 0 {
		return controls
	}
	lines := strings.Split(controls, "\n")
	for i, line := range lines {
		parts := strings.Split(line, " | ")
		for j, part := range parts {
			name, action, ok := strings.Cut(part, " ")
			for _, k := range keys {
				if ok && name == tcell.KeyNames[k.fn] {
					parts[j] = laptopShortcuts.label(k) + " " + action
					break
				}
			}
		}
		lines[i] = strings.Join(parts, " | ")
	}
	return strings.Join(lines, "\n")
}

func keycap(text string, color tcell.Color) string {
	return fmt.Sprintf("[#%06x:#%06x:b]%s[-:-:-]", tuiBackground.Hex(), color.Hex(), tview.Escape(text))
}

func progressPanel() *tview.TextView {
	view := tview.NewTextView()
	view.SetBorder(true).SetBorderColor(tuiAccent).SetBorderPadding(1, 0, 2, 1)
	return view
}

// The first line holds primary "key action" pairs. Subsequent lines are help
// only. At narrow widths, show whole actions; Help always comes first.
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

func (ui *terminal) screen(title string, body tview.Primitive, controls string, actions ...shortcut) {
	cfg := ui.books.Config
	cfg.Shortcuts.bindings(listHelp, actions...).show(ui.app, title+"  |  "+cfg.Name, cfg.Journal, body, controls)
}

func (ui *terminal) formScreen(title string, body tview.Primitive, controls string, actions ...shortcut) {
	cfg := ui.books.Config
	cfg.Shortcuts.bindings(formHelp, actions...).show(ui.app, title+"  |  "+cfg.Name, cfg.Journal, body, controls)
}

func showWatScreen(app *tview.Application, title, journal string, body tview.Primitive, controls string) {
	screenShortcuts(nil).show(app, title, journal, body, controls)
}

func (keys screenShortcuts) show(app *tview.Application, title, journal string, body tview.Primitive, controls string) {
	primary, detail, _ := strings.Cut(keys.labels(controls), "\n")
	header := tview.NewTextView().SetWrap(false).SetTextStyle(tcell.StyleDefault.Foreground(tuiText).Background(tuiBanner).Bold(true)).SetText("  " + title)
	header.SetBackgroundColor(tuiBanner)
	frame := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(header, 1, 0, false).AddItem(body, 0, 1, true).
		AddItem(actionBar(keys.labels("F1 Help")+" | "+primary), 1, 0, false)
	frame.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
		e = keys.translate(e)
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
			AddItem(view, 0, 1, true).AddItem(actionBar(keys.labels("Esc Back | F1 Back | PgUp/PgDn Scroll")), 1, 0, false)
		help.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
			switch keys.translate(e).Key() {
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
