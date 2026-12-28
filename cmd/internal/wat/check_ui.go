package wat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) checkBooks() {
	ui.checkBooksAt(1)
}

func (ui *terminal) checkBooksAt(row int) {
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
	var findings auditFindings
	if errors.As(err, &findings) {
		ui.auditList(findings, row)
		return
	}
	ui.checkText("Check failed", err.Error(), ui.menu)
}

func (ui *terminal) auditList(findings auditFindings, row int) {
	table := themedTable().SetFixed(1, 0).SetSelectable(true, false).SetEvaluateAllRows(true)
	table.SetBorder(true).SetTitle(fmt.Sprintf(" Accrual and receipt exceptions (%d) ", len(findings)))
	for col, label := range []string{"Date", "Transaction / account", "Finding"} {
		table.SetCell(0, col, tview.NewTableCell(label).SetSelectable(false).SetAttributes(tcell.AttrBold))
	}
	for i, f := range findings {
		description := f.subject
		if f.tx != nil {
			description = f.tx.Description
		}
		table.SetCell(i+1, 0, tview.NewTableCell(f.date))
		table.SetCell(i+1, 1, tview.NewTableCell(tview.Escape(description)).SetMaxWidth(32))
		table.SetCell(i+1, 2, tview.NewTableCell(tview.Escape(f.reason)).SetExpansion(1))
	}
	detail := tview.NewTextView().SetWordWrap(true)
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(table, 0, 1, true).AddItem(detail, 4, 0, false)
	update := func(row, _ int) {
		if row > 0 && row <= len(findings) {
			detail.SetText(findings[row-1].String()).ScrollToBeginning()
		}
	}
	row = min(row, len(findings))
	table.SetSelectionChangedFunc(update).Select(row, 0)
	update(row, 0)
	controls := "Enter Open | F7 Receipts | D Details | R Recheck | Esc Menu"
	if ui.books.Config.Shortcuts == laptopShortcuts {
		controls = "Enter Edit | F7 Attach | D Details | R Recheck | Esc Menu"
	}
	show := func() {
		ui.screen("Check books", body, controls+"\nUp/Down Select | PgUp/PgDn Scroll | Entries the form cannot preserve open for receipt edits only.", listAttach)
	}
	open := func(row int, receipts bool) {
		if row < 1 || row > len(findings) {
			return
		}
		f := findings[row-1]
		if f.tx == nil {
			ui.checkText("Missing monthly expense", f.String()+"\n\nThere is no transaction to edit. Record the charge in its expense month, then recheck.", show)
			return
		}
		refresh := func() { ui.checkBooksAt(row) }
		if _, err := editableEntry(*f.tx); receipts || err != nil {
			ui.checkReceipts(f, receipts, show, refresh)
			return
		}
		draft, entry, err := ui.books.EditDraft(transactionTag(*f.tx, "id"))
		if err != nil {
			ui.message(" Cannot revise entry ", err.Error(), show)
			return
		}
		ui.entryForm(draft, entry, refresh, 0)
	}
	table.SetSelectedFunc(func(row, _ int) { open(row, false) })
	table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		row, _ := table.GetSelection()
		switch {
		case event.Key() == tcell.KeyEscape || event.Rune() == 'q':
			ui.menu()
		case event.Rune() == 'r' || event.Rune() == 'R':
			ui.checkBooksAt(row)
		case event.Key() == tcell.KeyF7:
			open(row, true)
		case event.Rune() == 'd' || event.Rune() == 'D':
			if row > 0 && row <= len(findings) {
				ui.checkText("Finding", findings[row-1].String(), show)
			}
		default:
			return event
		}
		return nil
	})
	show()
}

func (ui *terminal) checkReceipts(f auditFinding, pick bool, back, refresh func()) {
	draft, err := ui.books.receiptDraft(f.tx)
	if err != nil {
		ui.message(" Cannot revise receipts ", err.Error(), back)
		return
	}
	entry := Entry{Date: f.date, Payee: f.subject, receipts: f.tx.receipts}
	var show func()
	choose := func(cancel func()) {
		ui.attachReceipts(draft, &entry, show, cancel)
	}
	show = func() {
		text, err := draft.previewReceipts(entry.receipts)
		if err != nil {
			ui.message(" Cannot revise receipts ", err.Error(), back)
			return
		}
		view := tview.NewTextView().SetWrap(true).SetWordWrap(true).SetText(text)
		title := "Transaction | Receipts only"
		keys := "F7 Receipts | Esc Back"
		if draft.text != "" {
			title += " | UNSAVED"
			keys = "F2 Save | F7 Receipts | Esc Discard"
		}
		view.SetBorder(true).SetTitle(" " + title + " ")
		view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			switch event.Key() {
			case tcell.KeyEscape:
				back()
			case tcell.KeyF7:
				choose(show)
			case tcell.KeyF2:
				if draft.text != "" {
					ui.entryBack = refresh
					ui.save(draft, show)
				}
			default:
				return event
			}
			return nil
		})
		body := tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(tview.NewTextView().SetWordWrap(true).SetText(f.String()), 4, 0, false).
			AddItem(view, 0, 1, true)
		ui.screen("Check books | Receipts", body, keys+"\nPgUp/PgDn Scroll | Only receipt comments can change here.", listSave, listAttach)
	}
	if pick {
		choose(back)
	} else {
		show()
	}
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
