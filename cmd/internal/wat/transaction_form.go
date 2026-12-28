package wat

import (
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// TransactionForm shares the posting grid and keyboard behavior without
// requiring a v1 workspace, statement row, or save policy.
type TransactionForm struct {
	Title, Journal string
	Entry          *Entry
	Accounts       []string
	Payees         []string
	Fields         []EntryField
	Save, Back     func()
	Source         func()
	Focus          int
}

func NewApplication() *tview.Application {
	applyTUITheme()
	return tview.NewApplication()
}

func NewList() *tview.List { return themedList().SetUseStyleTags(false, false) }

func NewForm() *tview.Form { return themedForm() }

func ShowScreen(app *tview.Application, title, journal string, body tview.Primitive, controls string) {
	showWatScreen(app, title, journal, body, controls)
}

func (f *TransactionForm) Show(app *tview.Application) {
	entry := f.Entry
	add := func() {
		f.Focus = 5 + len(f.Fields) + 2*len(entry.Postings)
		entry.Postings = append(entry.Postings, Posting{})
		f.Show(app)
	}
	remove := func() {
		if len(entry.Postings) > 2 {
			entry.Postings = entry.Postings[:len(entry.Postings)-1]
			f.Focus = 5 + len(f.Fields) + 2*(len(entry.Postings)-1)
			f.Show(app)
		}
	}
	opts := gridOptions{
		accounts: f.Accounts, history: completionHistory{payees: f.Payees}, extra: f.Fields,
		declared: func(name string) bool { return slices.Contains(f.Payees, name) },
	}
	grid := buildEntryGrid(app, entry, opts, &f.Focus, add, remove, f.Save, f.Back)
	grid.SetTitle(" " + tview.Escape(f.Title) + " - UNSAVED ")
	navigate := grid.GetInputCapture()
	grid.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyF2:
			f.Save()
		case tcell.KeyF3:
			f.Source()
		case tcell.KeyEscape:
			f.Back()
		default:
			return navigate(event)
		}
		return nil
	})
	focus := f.Focus
	showWatScreen(app, "Record invoice", f.Journal, grid,
		"F2 Review | F3 Source | Esc Back\nDate Recognize the cost within the service month | Tab/Shift-Tab Next/previous field | Up/Down Move | Ctrl-N/P Suggest | Enter Accept or browse accounts")
	app.SetFocus(grid.controls[focus].primitive)
}
