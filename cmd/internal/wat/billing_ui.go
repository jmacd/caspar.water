package wat

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (b *Books) BrowseBillingReview(d BillingDates, policyPath string, allExpenses bool) error {
	list, notices, err := b.loadBillingReview(d, policyPath, allExpenses)
	if err != nil {
		return err
	}
	app := tview.NewApplication()
	list.showPager(app, notices, os.Getenv("NO_COLOR") == "")
	return app.Run()
}

func billingAmountCell(cents int64, color bool) *tview.TableCell {
	text := formatCents(cents)
	cell := tview.NewTableCell(text).SetAlign(tview.AlignRight)
	switch {
	case cents > 0:
		cell.SetText(text + " Dr")
		if color {
			cell.SetTextColor(tcell.ColorLightSkyBlue)
		}
	case cents < 0:
		cell.SetText(strings.TrimPrefix(text, "-") + " Cr")
		if color {
			cell.SetTextColor(tcell.ColorOrange)
		}
	}
	return cell
}

func billingTable(title string, headers ...string) *tview.Table {
	table := tview.NewTable().SetFixed(1, 0).SetEvaluateAllRows(true)
	table.SetBorder(true).SetTitle(" " + title + " ")
	for i, h := range headers {
		table.SetCell(0, i, tview.NewTableCell(h).SetAttributes(tcell.AttrBold))
	}
	return table
}

func (list *billingListing) showPager(app *tview.Application, notices string, color bool) {
	expenses := billingTable("Expenses", "Period", "Account / subtotal", "Net USD", "#Dr", "#Cr", "Policy")
	balances := billingTable("Nonbank assets and liabilities", "Account", "Opening USD", "Change USD", "Closing USD", "#Dr", "#Cr", "Policy")
	text := func(s string) *tview.TableCell { return tview.NewTableCell(tview.Escape(s)) }
	counts := func(t *tview.Table, row, col int, r billingReviewRow) {
		t.SetCell(row, col, text(strconv.Itoa(r.debits)).SetAlign(tview.AlignRight))
		t.SetCell(row, col+1, text(strconv.Itoa(r.credits)).SetAlign(tview.AlignRight))
		t.SetCell(row, col+2, text(string(r.role)))
	}
	for _, section := range list.expenses {
		period := section.month
		if period == "" {
			period = "TOTAL"
		} else {
			subtotal := func(name string, cents int64) {
				row := expenses.GetRowCount()
				expenses.SetCell(row, 0, text(period).SetAttributes(tcell.AttrBold))
				expenses.SetCell(row, 1, text(name).SetAttributes(tcell.AttrBold))
				expenses.SetCell(row, 2, billingAmountCell(cents, color).SetAttributes(tcell.AttrBold))
			}
			if !list.selectedOnly {
				if section.noPostings {
					subtotal("No expense postings", 0)
				} else {
					subtotal("All posted expenses", section.net)
				}
			}
			if list.policy != nil {
				subtotal(list.policy.subtotalLabel(), section.billable)
			}
		}
		for _, r := range section.rows {
			row := expenses.GetRowCount()
			expenses.SetCell(row, 0, text(period))
			expenses.SetCell(row, 1, text(r.account))
			expenses.SetCell(row, 2, billingAmountCell(r.movement, color))
			counts(expenses, row, 3, r)
		}
	}
	var notes strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(notices), "\n") {
		fmt.Fprintln(&notes, strings.TrimPrefix(line, "; "))
	}
	warnings := strings.Count(notices, "; WARNING:")
	if list.policy != nil {
		fmt.Fprintf(&notes, "\n%s\n", list.policy.reviewNote())
	}
	for _, r := range list.balances {
		row := balances.GetRowCount()
		balances.SetCell(row, 0, text(r.account))
		balances.SetCell(row, 1, billingAmountCell(r.opening, color))
		balances.SetCell(row, 2, billingAmountCell(r.movement, color))
		balances.SetCell(row, 3, billingAmountCell(r.closing, color))
		counts(balances, row, 4, r)
		if r.debitLiability() {
			fmt.Fprintf(&notes, "\nReview: %s has a debit balance at cutoff.\n", r.account)
			warnings++
		}
	}
	if len(list.balances) == 0 {
		balances.SetCell(1, 0, text("No balances to show."))
	}
	notes.WriteString("\nDr = debit; Cr = credit. #Dr and #Cr count postings.\nReview missing accruals and prepayments before allocating. No accruals are inferred.")
	noteView := tview.NewTextView().SetText(notes.String()).SetWordWrap(true)
	noteView.SetBorder(true).SetTitle(" Review notes ")

	pages := tview.NewPages().
		AddPage("1", expenses, true, true).
		AddPage("2", balances, true, false).
		AddPage("3", noteView, true, false)
	header := tview.NewTextView().SetText(fmt.Sprintf(" Billing review | %s through %s | USD | Read-only", list.first, list.last))
	hint := " 1 Expenses   2 Balances   3 Notes"
	if warnings > 0 {
		hint += fmt.Sprintf(" (%d to review)", warnings)
	}
	footer := tview.NewTextView().SetText(hint + "   q/Esc Quit\n Up/Down: line   PgUp/PgDn: page   Home/End: first/last   Left/Right: columns")
	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(header, 1, 0, false).AddItem(pages, 0, 1, true).AddItem(footer, 2, 0, false)
	app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch {
		case event.Key() == tcell.KeyEscape || event.Key() == tcell.KeyCtrlC || event.Rune() == 'q':
			app.Stop()
			return nil
		case event.Rune() >= '1' && event.Rune() <= '3':
			pages.SwitchToPage(string(event.Rune()))
			return nil
		}
		return event
	})
	app.SetRoot(root, true).SetFocus(pages)
}
