package wat

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func RunBillingCloseTerminal(b *Books) error {
	applyTUITheme()
	ui := &terminal{app: tview.NewApplication(), books: b}
	ui.captureGlobalInput()
	ui.startBillingClose(ui.app.Stop)
	return ui.app.Run()
}

type closeFormValues struct {
	dates  BillingDates
	margin string
}

func (ui *terminal) startBillingClose(back func()) {
	if _, err := ui.books.ReadAccountRegistry(); err != nil {
		ui.message(" Billing close ", err.Error(), back)
		return
	}
	txs, err := ui.books.transactions(ui.books.Config.Journal)
	if err != nil {
		ui.message(" Billing close ", err.Error(), back)
		return
	}
	spans, err := appliedBillingSpans(txs, ui.books.Config.EvidenceVersion)
	if err != nil {
		ui.message(" Billing close ", err.Error(), back)
		return
	}
	v := &closeFormValues{}
	if len(spans) > 0 {
		v.dates.From = billingDay(spans[len(spans)-1].last, 1)
	}
	ui.closePeriodForm(v, back)
}

func (ui *terminal) closePeriodForm(v *closeFormValues, back func()) {
	form := themedForm().SetItemPadding(0).SetCancelFunc(back)
	form.SetBorder(true).SetTitle(" Billing terms | workspace policy ")
	for _, field := range []struct {
		label string
		value *string
	}{
		{"From (first unbilled day)", &v.dates.From}, {"Through (inclusive)", &v.dates.Through},
		{"Markup on costs (%)", &v.margin},
	} {
		form.AddInputField(field.label, *field.value, 16, nil, func(text string) {
			*field.value = strings.TrimSpace(text)
		})
	}
	resume := func() { ui.closePeriodForm(v, back) }
	preview := func() {
		plan, err := ui.books.previewBillingClose(v.dates, BillingOptions{MarginPercent: v.margin})
		if err != nil {
			ui.message(" Cannot preview billing ", err.Error(), resume)
			return
		}
		ui.closePeriodPreview(plan, resume, back)
	}
	form.AddButton("Preview charges", preview).AddButton("Back", back)
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyF2 {
			preview()
			return nil
		}
		return formNavigation(event)
	})
	ui.screen("Billing close", form, fmt.Sprintf("F2 Preview | Esc Back\n Fixed %d shares. A connection's billing start on or before the cutoff qualifies it for one full share.", billingShareCount))
}

func closeUSD(cents int64) string {
	s := formatCents(cents)
	sign := "$"
	if strings.HasPrefix(s, "-") {
		sign, s = "-$", s[1:]
	}
	for i := len(s) - 6; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return sign + s
}

func closeExpenseTable(p *billingClosePlan) *tview.Table {
	table := billingTable("Expense comparison | before markup", "Included in the bill", "Amount", "Outside the bill", "Amount")
	addSide := func(col int, rows []closeExpense, total int64) {
		for i, r := range rows {
			table.SetCell(i+1, col, tview.NewTableCell(tview.Escape(strings.TrimPrefix(r.account, "Expense:"))))
			table.SetCell(i+1, col+1, tview.NewTableCell(closeUSD(r.cents)).SetAlign(tview.AlignRight))
		}
		row := max(len(p.expenses.included), len(p.expenses.outside)) + 1
		table.SetCell(row, col, tview.NewTableCell("Total").SetAttributes(tcell.AttrBold))
		table.SetCell(row, col+1, tview.NewTableCell(closeUSD(total)).SetAlign(tview.AlignRight).SetAttributes(tcell.AttrBold))
	}
	addSide(0, p.expenses.included, p.cost)
	addSide(2, p.expenses.outside, p.expenses.outsideCost)
	return table
}

func (p *billingClosePlan) shareSummary() string {
	if len(p.shares) == 0 {
		return "Before billing began; no charges allocated."
	}
	n := p.billedShares()
	per, rem := p.pool/billingShareCount, p.pool%billingShareCount
	const half = (billingShareCount + 1) / 2
	if rem >= half {
		per++
	} else if rem <= -half {
		per--
	}
	return fmt.Sprintf("Shares: %d billed + %d unbilled = %d total   |   About %s per share", n, billingShareCount-n, billingShareCount, closeUSD(per))
}

func (ui *terminal) closePeriodPreview(p *billingClosePlan, edit, done func()) {
	ui.closePeriodPreviewAt(p, edit, done, "1")
}

func (ui *terminal) closePeriodPreviewAt(p *billingClosePlan, edit, done func(), page string) {
	table := billingTable("Proposed allocations | USD", "Connection", "Shares", "Amount", "Allocation", "Billing start", "Service", "Account", "Class", "Connection name")
	for i, share := range p.shares {
		service := share.service.ID
		allocation := "Assessed"
		switch {
		case share.skip != "":
			allocation = share.skip
		case service == "":
			allocation = "Left unbilled"
		case share.cents == 0:
			allocation = "Zero amount"
		}
		for col, value := range []string{share.key, strconv.FormatInt(share.units, 10), closeUSD(share.cents), allocation, share.start, service, share.service.Account, share.class, share.name} {
			cell := tview.NewTableCell(tview.Escape(value))
			if col == 1 || col == 2 {
				cell.SetAlign(tview.AlignRight)
			}
			table.SetCell(i+1, col, cell)
		}
	}
	summary := fmt.Sprintf("Posted expenses: %s   |   Included: %s   Outside the bill: %s\nBillable cost: %s   Markup (%s%%): %s   Pool: %s\n%s\nAssessed: %s   Left unbilled from pool: %s   Entries: %d",
		closeUSD(p.expenses.posted), closeUSD(p.cost), closeUSD(p.expenses.outsideCost),
		closeUSD(p.cost), formatCents(p.marginBPS), closeUSD(p.markup), closeUSD(p.pool),
		p.shareSummary(), closeUSD(p.assessed), closeUSD(p.pool-p.assessed), p.count)
	if p.earlyThrough != "" {
		summary += fmt.Sprintf("\nOutside expenses include %s in selected costs through %s, before billing began.", closeUSD(p.earlyCost), p.earlyThrough)
	}
	if p.warnings > 0 {
		summary += fmt.Sprintf("\n%d item(s) to review in the worksheet (3).", p.warnings)
	}
	journal := tview.NewTextView().SetWrap(false).SetText(p.journal)
	journal.SetBorder(true).SetTitle(" Full worksheet and proposed journal | NOT POSTED ")
	pages := tview.NewPages().AddPage("1", table, true, true).
		AddPage("2", closeExpenseTable(p), true, false).AddPage("3", journal, true, false)
	var show func()
	if p.readiness != nil {
		checks := ui.readinessTable(p.readiness, func() { show() })
		pages.AddPage("4", checks, true, false)
		pages.SwitchToPage(page)
		if p.readiness.ready() {
			summary += "\nReady to bill: Yes (4)"
		} else {
			summary += "\nPosting blocked: review billing checks (4)."
		}
		var tagged, months int
		for _, c := range p.readiness.Checks {
			if strings.HasSuffix(c.Key, "/coverage") {
				months++
				if c.regularCharges == 1 {
					tagged++
				}
			}
		}
		if months > 0 {
			summary += fmt.Sprintf(" | By cutoff: one operator charge in %d/%d months", tagged, months)
		}
		if hint := p.readiness.cutoffHint(); hint != "" {
			summary += "\n" + hint
		}
	}
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tview.NewTextView().SetText(summary), strings.Count(summary, "\n")+1, 0, false).AddItem(pages, 0, 1, true)
	title := fmt.Sprintf("Billing preview: %s through %s | NOT POSTED", p.span.first, p.span.last)
	show = func() {
		hint := "1 Allocations | 2 Included vs outside | 3 Worksheet & journal | PgUp/PgDn Scroll | Esc Edit terms | P Post..."
		if p.readiness != nil {
			hint = "1 Allocations | 2 Expenses | 3 Journal | 4 Ready to bill | P Post | Esc Edit terms\n On 4: Up/Down Select | Enter Evidence | V Show/hide passed | A Optional AI advice | D Draft accrual"
		}
		ui.screen(title, body, hint)
	}
	refresh := func() {
		next, err := ui.books.previewBillingClose(p.dates, p.options)
		if err != nil {
			ui.message(" Refresh billing checks ", err.Error(), edit)
			return
		}
		ui.closePeriodPreviewAt(next, edit, done, "4")
	}
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		page, _ := pages.GetFrontPage()
		switch {
		case event.Key() == tcell.KeyEscape:
			edit()
		case event.Rune() >= '1' && event.Rune() <= '3':
			pages.SwitchToPage(string(event.Rune()))
		case event.Rune() == '4' && p.readiness != nil:
			pages.SwitchToPage("4")
		case page == "4" && (event.Rune() == 'a' || event.Rune() == 'A') && ui.books.Config.BillingChecks != nil && ui.books.Config.BillingChecks.Operator != nil:
			ui.readinessAI(p, show)
		case page == "4" && (event.Rune() == 'd' || event.Rune() == 'D'):
			ui.readinessAccrual(p, show, refresh)
		case event.Rune() == 'p' || event.Rune() == 'P':
			if !p.readiness.ready() {
				pages.SwitchToPage("4")
				return nil
			}
			modal := themedModal().SetText(tview.Escape(fmt.Sprintf(
				"Post %d assessment entries totaling $%s and record the cutoff through %s?\n\n%s\n\nThis writes to the journal. It does not send invoices or record payments.",
				p.count, formatCents(p.assessed), p.span.last, p.snapshot.target))).
				AddButtons([]string{"Cancel", "Post reviewed charges"})
			modal.SetDoneFunc(func(i int, _ string) {
				if i != 1 {
					show()
					return
				}
				result, err := p.apply(p.token)
				if err != nil {
					ui.message(" Billing close result ", err.Error(), edit)
					return
				}
				ui.message(" Billing posted ", result, done)
			})
			ui.app.SetRoot(modal, true).SetFocus(modal)
		default:
			return event
		}
		return nil
	})
	show()
}
