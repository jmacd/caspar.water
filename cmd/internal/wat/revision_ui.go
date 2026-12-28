package wat

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) journalEntries() {
	ui.journalEntryList("")
}

func (ui *terminal) journalEntryList(selectedID string) {
	entries, err := ui.books.JournalEntries()
	if err != nil {
		ui.message(" Journal review failed ", err.Error(), ui.menu)
		return
	}
	if len(entries) == 0 {
		list := themedList().ShowSecondaryText(true)
		list.AddItem("Back to menu", "No journal transactions have been recorded", 'q', ui.menu)
		list.SetBorder(true).SetTitle(" Journal | no transactions recorded ")
		list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if event.Key() == tcell.KeyEscape || event.Key() == tcell.KeyEnter || event.Rune() == 'q' {
				ui.menu()
				return nil
			}
			return event
		})
		ui.screen("Review / revise journal", list, "Enter/q Menu | Esc Menu")
		return
	}
	table := themedTable().SetSelectable(true, false).SetFixed(1, 0)
	headers := []struct {
		text      string
		align     int
		expansion int
	}{
		{"State", tview.AlignLeft, 0},
		{"Date", tview.AlignLeft, 0},
		{"Description", tview.AlignLeft, 1},
	}
	if len(ui.books.Config.BankAccounts) > 1 {
		headers = append(headers, struct {
			text      string
			align     int
			expansion int
		}{"Bank account", tview.AlignLeft, 0})
	}
	if len(ui.books.Config.BankAccounts) != 0 {
		headers = append(headers,
			struct {
				text      string
				align     int
				expansion int
			}{"Bank change", tview.AlignRight, 0},
			struct {
				text      string
				align     int
				expansion int
			}{"Bank balance", tview.AlignRight, 0},
		)
	}
	allEntries := entries
	refresh := func(query string) {
		entries = FilterJournalEntries(allEntries, query)
		table.Clear()
		for column, header := range headers {
			table.SetCell(0, column, tview.NewTableCell(header.text).
				SetAlign(header.align).SetExpansion(header.expansion).
				SetAttributes(tcell.AttrBold).SetSelectable(false))
		}
		selectedRow := 1
		for index, entry := range entries {
			state := "WORKING"
			if entry.ReadOnly != "" {
				state = "READ-ONLY"
			}
			row := index + 1
			table.SetCell(row, 0, tview.NewTableCell(state).SetReference(entry.ID))
			table.SetCell(row, 1, tview.NewTableCell(entry.Date))
			table.SetCell(row, 2, tview.NewTableCell(entry.Description).SetExpansion(1))
			column := 3
			if len(ui.books.Config.BankAccounts) > 1 {
				table.SetCell(row, column, tview.NewTableCell(entry.BankAccount))
				column++
			}
			if len(ui.books.Config.BankAccounts) != 0 {
				change, balance := "", ""
				if entry.BankValues {
					change, balance = formatCents(entry.BankChange), formatCents(entry.BankBalance)
				}
				table.SetCell(row, column, tview.NewTableCell(change).SetAlign(tview.AlignRight))
				table.SetCell(row, column+1, tview.NewTableCell(balance).SetAlign(tview.AlignRight))
			}
			if selectedID != "" && entry.ID == selectedID {
				selectedRow = row
			}
		}
		table.Select(selectedRow, 0)
	}
	refresh("")
	search := themedInputField().SetLabel("Search: ").SetChangedFunc(refresh)
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(search, 1, 0, false).AddItem(table, 0, 1, true)
	footer := "Enter Revise | / Search | F5 Amortize posting | Esc Menu\nUp/Down Select | q Menu"
	if len(ui.books.Config.BankAccounts) == 1 {
		footer += "\n Bank columns: " + ui.books.Config.BankAccounts[0].Account
	} else if len(ui.books.Config.BankAccounts) > 1 {
		footer += "\n Bank balances are tracked independently for each configured account"
	}
	show := func() { ui.screen("Review / revise journal", body, footer, listAmortize) }
	search.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEscape {
			search.SetText("")
		}
		show()
	})
	table.SetSelectedFunc(func(row, _ int) {
		if row < 1 || row > len(entries) {
			return
		}
		entry := entries[row-1]
		back := func() { ui.journalEntryList(entry.ID) }
		if entry.ReadOnly != "" {
			ui.message(" Read-only entry ", entry.ReadOnly, back)
			return
		}
		draft, value, err := ui.books.EditDraft(entry.ID)
		if err != nil {
			ui.message(" Cannot revise entry ", err.Error(), back)
			return
		}
		ui.entryForm(draft, value, back, 0)
	})
	table.SetBorder(true).SetTitle(" Journal | one row per transaction ")
	table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyF5 {
			row, _ := table.GetSelection()
			if row > 0 && row <= len(entries) {
				id := entries[row-1].ID
				back := func() { ui.journalEntryList(id) }
				ui.spreadPosting(id, 0, back, back)
			}
			return nil
		}
		if event.Rune() == '/' {
			ui.formScreen("Review / revise journal", body, "Enter Results | Esc Clear search")
			ui.app.SetFocus(search)
			return nil
		}
		if event.Key() == tcell.KeyEscape || event.Rune() == 'q' {
			ui.menu()
			return nil
		}
		return event
	})
	show()
}
