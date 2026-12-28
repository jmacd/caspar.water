package wat

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Selecting a name changes only the draft. Declaring one is a separate,
// explicitly confirmed metadata save, never a transaction or an alias.
func (ui *terminal) resolvePayee(draft *Draft, name string, choose func(string), back func()) {
	names, err := ui.books.preferredPayees()
	if err != nil {
		ui.message(" Cannot list payees ", err.Error(), back)
		return
	}
	note := fmt.Sprintf("Undeclared payee: %s", name)
	if s := draft.statement; s != nil {
		if suggestion, ok := s.statement.checkPayees[s.index]; ok {
			note += fmt.Sprintf("\nCheck image: %s (%.0f%%)", suggestion.Payee, 100*suggestion.Confidence)
		}
	}
	search := themedInputField().SetLabel("Find existing payee: ")
	table := themedTable().SetSelectable(true, false)
	table.SetBorder(true).SetTitle(" Declared payees ")
	filter := func(query string) {
		table.Clear()
		for _, candidate := range names {
			if strings.Contains(payeeKey(ui.books.payeeSearchText(candidate)), payeeKey(query)) {
				table.SetCell(table.GetRowCount(), 0, tview.NewTableCell(tview.Escape(candidate)).SetReference(candidate))
			}
		}
		if table.GetRowCount() == 0 {
			table.SetCell(0, 0, tview.NewTableCell("No matching payees").SetSelectable(false))
		}
		table.ScrollToBeginning().Select(0, 0)
	}
	filter("")
	search.SetChangedFunc(filter)
	table.SetSelectedFunc(func(row, _ int) {
		if selected, ok := table.GetCell(row, 0).GetReference().(string); ok {
			choose(selected)
		}
	})
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tview.NewTextView().SetText(note), 2, 0, false).
		AddItem(search, 1, 0, true).
		AddItem(table, 0, 1, false)
	show := func() {
		ui.formScreen("Resolve payee | Transaction not saved", body,
			"Enter Use selected | F2 Declare new | Esc Edit | Up/Down Select\nType to filter names and aliases. Declare new uses the undeclared name above, not the search text.", formSave)
	}
	confirm := func() {
		if !hasPayeeNameWords(name) || statementLabeledCheckNumber.MatchString(name) || statementCheckMetadata.MatchString(name) {
			ui.message(" Payee required ", "Enter a payee name, not a check number.", back)
			return
		}
		target := "books/payees.journal"
		if ui.books.Config.PayeeRegistry {
			target = "payees.yaml"
		}
		modal := themedModal().SetText(tview.Escape(fmt.Sprintf(
			"Declare %q in %s?\n\nThis saves the payee even if you later discard the transaction.", name, target))).
			AddButtons([]string{"Cancel", "Declare payee"})
		modal.SetDoneFunc(func(i int, _ string) {
			if i != 1 {
				show()
				return
			}
			backup, saved, err := draft.declarePayee(name)
			if err != nil {
				if saved {
					ui.message(" Payee saved, transaction not saved ", err.Error()+"\nRecovery copy: "+backup+"\nReopen the transaction.", ui.menu)
				} else {
					ui.message(" Cannot declare payee ", err.Error(), show)
				}
				return
			}
			choose(name)
		})
		ui.app.SetRoot(modal, true).SetFocus(modal)
	}
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEscape:
			back()
		case tcell.KeyF2:
			confirm()
		case tcell.KeyEnter, tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn:
			table.InputHandler()(event, func(tview.Primitive) {})
		default:
			return event
		}
		return nil
	})
	show()
}
