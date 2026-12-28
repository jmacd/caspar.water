package wat

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) chooseCustomerHistory(back func()) {
	registry, err := ui.books.ReadAccountRegistry()
	if err != nil {
		ui.message(" Customer history ", err.Error(), back)
		return
	}
	slices.SortStableFunc(registry.Accounts, func(a, b Account) int {
		return strings.Compare(payeeKey(a.Payee), payeeKey(b.Payee))
	})
	table := themedTable().SetSelectable(true, false).SetFixed(1, 0)
	table.SetBorder(true).SetTitle(" Customers ")
	var show func()
	refresh := func(query string) {
		table.Clear()
		for col, title := range []string{"Customer", "Account", "Billing address"} {
			table.SetCell(0, col, tview.NewTableCell(title).SetAttributes(tcell.AttrBold).SetSelectable(false))
		}
		for _, a := range registry.Accounts {
			if !strings.Contains(payeeKey(a.Payee+" "+a.ID), payeeKey(query)) {
				continue
			}
			r := table.GetRowCount()
			table.SetCell(r, 0, tview.NewTableCell(tview.Escape(a.Payee)).SetReference(a.ID))
			table.SetCell(r, 1, tview.NewTableCell(a.ID))
			table.SetCell(r, 2, tview.NewTableCell(tview.Escape(strings.Join(a.BillingAddress.Lines, ", "))))
		}
		if table.GetRowCount() == 1 {
			table.SetCell(1, 0, tview.NewTableCell("No matching customers").SetSelectable(false))
		}
		table.ScrollToBeginning().Select(1, 0)
	}
	refresh("")
	search := themedInputField().SetLabel("Customer: ").SetChangedFunc(refresh)
	table.SetSelectedFunc(func(row, _ int) {
		if id, ok := table.GetCell(row, 0).GetReference().(string); ok {
			ui.customerHistory(id, show)
		}
	})
	search.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEscape {
			back()
			return
		}
		ui.app.SetFocus(table)
	})
	body := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(search, 1, 0, false).AddItem(table, 0, 1, true)
	body.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
		switch {
		case e.Key() == tcell.KeyEscape:
			back()
		case e.Key() == tcell.KeyEnter || e.Key() == tcell.KeyUp || e.Key() == tcell.KeyDown:
			table.InputHandler()(e, func(p tview.Primitive) { ui.app.SetFocus(p) })
		case e.Key() == tcell.KeyRune || e.Key() == tcell.KeyBackspace || e.Key() == tcell.KeyBackspace2:
			ui.app.SetFocus(search)
			return e
		default:
			return e
		}
		return nil
	})
	show = func() { ui.formScreen("Customer history", body, "Type Filter by name | Enter History | Esc Back") }
	show()
}

func (ui *terminal) customerHistory(id string, back func()) {
	h, err := ui.books.customerHistory(id, "", "")
	if err != nil {
		ui.message(" Customer history ", err.Error(), back)
		return
	}
	title := "Customer history | " + h.account.Payee + " | Read-only"
	if len(h.rows) == 0 {
		ui.message(" Customer history ", h.account.Payee+"\nNo posted activity.", back)
		return
	}
	table := themedTable().SetSelectable(true, false).SetFixed(1, 0).SetEvaluateAllRows(true)
	table.SetBorder(true).SetTitle(" " + directoryBalances(h.closing) + " ")
	for col, text := range []string{"Date", "Connection", "Role", "Change", "Balance", "Journal entry"} {
		cell := tview.NewTableCell(text).SetAttributes(tcell.AttrBold).SetSelectable(false)
		if col == 3 || col == 4 {
			cell.SetAlign(tview.AlignRight)
		}
		table.SetCell(0, col, cell)
	}
	for i, row := range h.rows {
		table.SetCell(i+1, 0, tview.NewTableCell(row.tx.Date))
		table.SetCell(i+1, 1, tview.NewTableCell(tview.Escape(row.connection)).SetMaxWidth(26))
		table.SetCell(i+1, 2, tview.NewTableCell(row.role))
		table.SetCell(i+1, 3, tview.NewTableCell(closeUSD(row.change)).SetAlign(tview.AlignRight))
		table.SetCell(i+1, 4, tview.NewTableCell(closeUSD(row.balance)).SetAlign(tview.AlignRight))
		table.SetCell(i+1, 5, tview.NewTableCell(tview.Escape(row.tx.Description)).SetExpansion(1))
	}
	table.Select(len(h.rows), 0)
	show := func() {
		ui.screen(title, table, "Enter Journal entry | Home First | End Latest | Esc Back\nBalances run separately by role across all services, including closed services.")
	}
	table.SetSelectedFunc(func(row, _ int) {
		if row < 1 || row > len(h.rows) {
			return
		}
		p := h.rows[row-1]
		data := h.files[ui.books.transactionFile(p.tx)].data
		start, end, err := entryOffsets(p.tx, data)
		if err != nil {
			ui.message(" Cannot show entry ", err.Error(), show)
			return
		}
		view := tview.NewTextView().SetText(fmt.Sprintf("%s  |  %s  |  %s change %s\n\n%s",
			p.connection, p.service, p.role, closeUSD(p.change), data[start:end]))
		view.SetBorder(true).SetTitle(" " + tview.Escape(p.location) + " ")
		view.SetDoneFunc(func(tcell.Key) { show() })
		ui.screen(title, view, "PgUp/PgDn Scroll | Esc History")
	})
	table.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
		if e.Key() == tcell.KeyEscape || e.Rune() == 'q' {
			back()
			return nil
		}
		return e
	})
	show()
}
