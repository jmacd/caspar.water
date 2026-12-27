package wat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) checkBooks() {
	err := ui.books.Check()
	if err == nil {
		ui.message(" Check books ", "The books pass hledger strict/payee, CPUC account, accrual and receipt checks.\nThis does not establish bank reconciliation or completeness.", ui.menu)
		return
	}
	var payees *payeeCheckError
	if errors.As(err, &payees) {
		ui.undeclaredPayees(payees)
		return
	}
	ui.checkText("Check failed", err.Error(), ui.menu)
}

func (ui *terminal) checkText(title, text string, back func()) {
	view := tview.NewTextView().SetWrap(true).SetWordWrap(true).SetText(text)
	view.SetBorder(true).SetTitle(" " + title + " ")
	view.SetDoneFunc(func(tcell.Key) { back() })
	ui.screen("Check books", view, "Esc Back | PgUp/PgDn Scroll | Home Start | End Bottom")
}

func (ui *terminal) undeclaredPayees(missing *payeeCheckError) {
	names := missing.names
	table := themedTable().SetFixed(1, 0).SetSelectable(true, false).SetEvaluateAllRows(true)
	table.SetBorder(true).SetTitle(fmt.Sprintf(" Undeclared payees (%d) ", len(names)))
	for col, label := range []string{"Payee", "Uses", "First entry (date and source)"} {
		table.SetCell(0, col, tview.NewTableCell(label).SetSelectable(false).SetAttributes(tcell.AttrBold))
	}
	for i, name := range names {
		entries := missing.entries[name]
		table.SetCell(i+1, 0, tview.NewTableCell(tview.Escape(name)).SetMaxWidth(45))
		table.SetCell(i+1, 1, tview.NewTableCell(fmt.Sprint(len(entries))).SetAlign(tview.AlignRight))
		table.SetCell(i+1, 2, tview.NewTableCell(tview.Escape(entries[0])).SetExpansion(1))
	}
	table.Select(1, 0)
	hint := "Quit Wat and run 'wat check' to print this list.\n" + missing.hint
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tview.NewTextView().SetText(hint), 2, 0, false).
		AddItem(table, 0, 1, true)
	show := func() {
		ui.screen("Check books | Failed", body, "Enter All uses | D hledger error | Esc Menu | PgUp/PgDn Scroll\n"+hint)
	}
	table.SetSelectedFunc(func(row, _ int) {
		if row > 0 && row <= len(names) {
			name := names[row-1]
			ui.checkText("Undeclared payee", name+"\n\n"+strings.Join(missing.entries[name], "\n"), show)
		}
	})
	table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyEscape || event.Rune() == 'q':
			ui.menu()
		case event.Rune() == 'd' || event.Rune() == 'D':
			ui.checkText("Original hledger error", missing.Error(), show)
		default:
			return event
		}
		return nil
	})
	show()
}
