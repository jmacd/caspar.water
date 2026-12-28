package wat

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type entryControl struct {
	primitive tview.Primitive
	row, col  int
	input     bool
	browsing  *bool
}

type entryGrid struct {
	*tview.Flex
	controls []entryControl
	balance  *tview.TextView
}

type entryInputGrid struct {
	*tview.Grid
}

type entryInputScreen struct {
	tcell.Screen
	bottom int
}

func (screen entryInputScreen) Size() (int, int) {
	width, _ := screen.Screen.Size()
	return width, screen.bottom
}

func (grid *entryInputGrid) Draw(screen tcell.Screen) {
	_, y, _, height := grid.GetInnerRect()
	// Autocomplete must fit above the pinned balance and action bar.
	grid.Grid.Draw(entryInputScreen{Screen: screen, bottom: y + height})
}

func newEntryGrid(app *tview.Application, entry *Entry, draft *Draft, focus *int, add, remove, save, discard func()) *entryGrid {
	return buildEntryGrid(app, entry, gridOptions{
		accounts: draft.completionAccounts(), search: draft.accountSearch,
		history: draft.history, statement: draft.statement, shortcuts: draft.books.Config.Shortcuts,
		declared: func(name string) bool {
			if draft.revision == nil {
				name = draft.books.canonicalPayee(name)
			}
			return draft.requirePayee(name) == nil
		},
	}, focus, add, remove, save, discard)
}

type EntryField struct {
	Label string
	Value *string
}

type gridOptions struct {
	shortcuts shortcutLayout
	accounts  []string
	search    map[string]string
	history   completionHistory
	statement *statementDraft
	declared  func(string) bool
	extra     []EntryField
}

func buildEntryGrid(app *tview.Application, entry *Entry, opts gridOptions, focus *int, add, remove, save, discard func()) *entryGrid {
	grid := &entryGrid{
		Flex:    tview.NewFlex().SetDirection(tview.FlexRow),
		balance: tview.NewTextView(),
	}
	inputs := &entryInputGrid{Grid: tview.NewGrid().SetColumns(4, -1, 24).SetGap(0, 1)}
	updateBalance := func() { grid.balance.SetText(entry.balanceStatus()) }
	updateBalance()
	grid.SetBorder(true).SetTitle(" New transaction - UNSAVED ")
	rows := make([]int, 7+len(opts.extra)+len(entry.Postings))
	for i := range rows {
		rows[i] = 1
	}
	inputs.SetRows(rows...)
	register := func(primitive tview.Primitive, box *tview.Box, row, col int, input bool, browsing *bool) {
		index := len(grid.controls)
		grid.controls = append(grid.controls, entryControl{primitive, row, col, input, browsing})
		box.SetFocusFunc(func() {
			*focus = index
			if field, ok := primitive.(*tview.InputField); ok {
				field.SetFieldStyle(highlightStyle())
				field.SetPlaceholderStyle(highlightStyle())
				field.Autocomplete()
			}
		})
		if field, ok := primitive.(*tview.InputField); ok {
			normal, placeholder := field.GetFieldStyle(), field.GetPlaceholderStyle()
			box.SetBlurFunc(func() { field.SetFieldStyle(normal).SetPlaceholderStyle(placeholder) })
		}
	}
	receiptLabel := "Add receipt"
	if len(entry.receipts) != 0 {
		receiptLabel = fmt.Sprintf("Add receipt (%d)", len(entry.receipts))
	}
	metadata := []EntryField{
		{"Date (YYYY-MM-DD)", &entry.Date},
		{"Payee", &entry.Payee},
		{"Description", &entry.Description},
		{"Memo", &entry.Memo},
		{receiptLabel, &entry.Source},
	}
	if len(opts.extra) > 0 {
		metadata[3].Label, metadata[4].Label = "Reference", "Source reference"
	}
	metadata = append(metadata, opts.extra...)
	for row, item := range metadata {
		field := themedInputField().SetLabel(item.Label).SetLabelWidth(20).
			SetText(*item.Value).SetChangedFunc(func(text string) { *item.Value = text })
		switch row {
		case 1:
			updatePayee := func(text string) {
				entry.Payee = text
				name := strings.TrimSpace(text)
				label := "Payee"
				if name != "" && opts.declared != nil && !opts.declared(name) {
					label = "Payee (undeclared)"
				}
				field.SetLabel(label)
			}
			updatePayee(entry.Payee)
			field.SetChangedFunc(updatePayee)
			completeInput(field, opts.history.matchingPayees)
		case 2:
			completeInput(field, func(query string) []string { return matchingText(opts.history.descriptions, query) })
		}
		register(field, field.Box, row, 0, true, nil)
		inputs.AddItem(field, row, 0, 1, 3, 0, 0, row == 0)
	}
	header := len(metadata) + 1
	inputs.AddItem(tview.NewTextView().SetText("#"), header, 0, 1, 1, 0, 0, false)
	inputs.AddItem(tview.NewTextView().SetText("Account"), header, 1, 1, 1, 0, 0, false)
	inputs.AddItem(tview.NewTextView().SetText("USD (+ debit / - credit)"), header, 2, 1, 1, 0, 0, false)
	for i := range entry.Postings {
		posting := &entry.Postings[i]
		row := header + 1 + i
		account := themedInputField().SetText(posting.Account).
			SetPlaceholder("Account code or name").
			SetChangedFunc(func(text string) { posting.Account = text })
		browsing := completeAccountInput(account, opts.accounts, opts.search)
		amount := themedInputField().SetText(posting.Amount).
			SetPlaceholder("0.00 or -0.00").
			SetChangedFunc(func(text string) {
				posting.Amount = text
				updateBalance()
			})
		inputs.AddItem(tview.NewTextView().SetText(fmt.Sprint(i+1)), row, 0, 1, 1, 0, 0, false)
		inputs.AddItem(account, row, 1, 1, 1, 0, 0, false)
		inputs.AddItem(amount, row, 2, 1, 1, 0, 0, false)
		register(account, account.Box, row, 0, true, browsing)
		register(amount, amount.Box, row, 1, true, nil)
	}
	buttons := tview.NewFlex()
	for _, action := range []struct {
		label string
		run   func()
	}{
		{"Save (" + opts.shortcuts.label(formSave) + ")", save},
		{"Add posting", add},
		{"Remove last posting", remove},
		{"Back (Esc)", discard},
	} {
		button := themedButton(action.label).SetSelectedFunc(action.run)
		button.SetDisabled(action.label == "Remove last posting" && len(entry.Postings) <= 2)
		buttons.AddItem(button, 0, 1, false)
		register(button, button.Box, len(rows)+1, 0, false, nil)
	}
	if st := opts.statement; st != nil {
		if st.accountNotice != "" {
			grid.AddItem(tview.NewTextView().SetTextColor(tuiHighlight).SetText(st.accountNotice), 3, 0, false)
		} else if st.accountSuggestion.Account != "" {
			grid.AddItem(tview.NewTextView().SetWrap(false).
				SetTextStyle(tcell.StyleDefault.Foreground(tuiText).Bold(true)).SetText("Account prefilled from history."), 1, 0, false)
		}
	}
	grid.AddItem(inputs, 0, 1, true).
		AddItem(grid.balance, 2, 0, false).
		AddItem(buttons, 1, 0, false)
	step := func(delta int) {
		for index := (*focus + delta + len(grid.controls)) % len(grid.controls); index != *focus; index = (index + delta + len(grid.controls)) % len(grid.controls) {
			control := grid.controls[index]
			if button, ok := control.primitive.(*tview.Button); ok && button.IsDisabled() {
				continue
			}
			app.SetFocus(control.primitive)
			return
		}
	}
	for _, control := range grid.controls {
		if field, ok := control.primitive.(*tview.InputField); ok {
			field.SetDoneFunc(func(key tcell.Key) {
				if key == tcell.KeyEnter {
					step(1)
				}
			})
		}
	}
	grid.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyTab:
			if current := grid.controls[*focus]; current.browsing != nil {
				*current.browsing = false
			}
			step(1)
		case tcell.KeyBacktab:
			if current := grid.controls[*focus]; current.browsing != nil {
				*current.browsing = false
			}
			step(-1)
		case tcell.KeyUp, tcell.KeyDown:
			current := grid.controls[*focus]
			if current.browsing != nil && *current.browsing {
				return event
			}
			target := -1
			for index, candidate := range grid.controls {
				if !candidate.input ||
					(event.Key() == tcell.KeyUp && candidate.row >= current.row) ||
					(event.Key() == tcell.KeyDown && candidate.row <= current.row) {
					continue
				}
				if target < 0 ||
					(event.Key() == tcell.KeyUp && candidate.row > grid.controls[target].row) ||
					(event.Key() == tcell.KeyDown && candidate.row < grid.controls[target].row) ||
					(candidate.row == grid.controls[target].row && candidate.col == current.col) {
					target = index
				}
			}
			if target >= 0 {
				app.SetFocus(grid.controls[target].primitive)
			}
		default:
			return event
		}
		return nil
	})
	return grid
}
