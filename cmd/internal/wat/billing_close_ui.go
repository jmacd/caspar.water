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
	ui.formScreen("Billing close", form, fmt.Sprintf("F2 Preview | Esc Back\nFixed pool of %d shares. Eligible connections get one share unless billing_shares sets a different count by the cutoff.", billingShareCount), formSave)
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

func (p *billingClosePlan) roundedShare() int64 {
	per, rem := p.pool/billingShareCount, p.pool%billingShareCount
	const half = (billingShareCount + 1) / 2
	if rem >= half {
		per++
	} else if rem <= -half {
		per--
	}
	return per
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
		case share.move != nil && service == "":
			allocation = "Final already posted"
			service = share.move.final.service.ID
		case share.move != nil:
			allocation = "Prorated from " + share.service.ServiceFrom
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
	withIntro := func(text string, view tview.Primitive) tview.Primitive {
		if text == "" {
			return view
		}
		heading, detail, more := strings.Cut(text, "\n")
		styled := "[::b]" + tview.Escape(heading) + "[::-]"
		if more {
			styled += "\n" + tview.Escape(detail)
		}
		return tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(tview.NewTextView().SetDynamicColors(true).SetWrap(false).SetText(styled), strings.Count(text, "\n")+2, 0, false).
			AddItem(view, 0, 1, true)
	}
	var notices []string
	if !p.readiness.ready() {
		notices = append(notices, "Posting blocked. See billing checks (4).")
		if hint := p.readiness.cutoffHint(); hint != "" {
			notices = append(notices, hint)
		}
	} else if p.readiness != nil {
		notices = append(notices, "Billing checks passed.")
	}
	if p.warnings != "" {
		notices = append(notices, "Review warnings in the journal (3).")
	}
	summary := p.assessmentSummary()
	if len(notices) > 0 {
		summary += "\n\n" + strings.Join(notices, "\n")
	}
	journal := tview.NewTextView().SetWrap(false).SetText(p.journal)
	journal.SetBorder(true).SetTitle(" Proposed journal ")
	pages := tview.NewPages().
		AddPage("1", withIntro(summary, table), true, true).
		AddPage("2", withIntro("All posted expenses: "+closeUSD(p.expenses.posted), closeExpenseTable(p)), true, false).
		AddPage("3", journal, true, false)
	var show func()
	if p.readiness != nil {
		checks := ui.readinessTable(p.readiness, func() { show() })
		var detail []string
		var covered, months int
		for _, c := range p.readiness.Checks {
			if strings.HasSuffix(c.Key, "/coverage") {
				months++
				if c.regularCharges > 0 {
					covered++
				}
			}
		}
		if months > 0 {
			detail = append(detail, fmt.Sprintf("By cutoff: operator expense in %d/%d months", covered, months))
		}
		if hint := p.readiness.cutoffHint(); hint != "" {
			detail = append(detail, hint)
		}
		pages.AddPage("4", withIntro(strings.Join(detail, "\n"), checks), true, false)
	}
	pages.SwitchToPage(page)
	title := fmt.Sprintf("Billing assessment | %s through %s | NOT POSTED", p.span.first, p.span.last)
	show = func() {
		hint := "1 Allocations | 2 Expenses | 3 Journal"
		if p.readiness != nil {
			hint += " | 4 Checks"
		}
		hint += " | P Post | Esc Edit"
		if front, _ := pages.GetFrontPage(); front == "4" {
			pagesHint := hint
			hint = "Enter Evidence | V Show/hide passed | Esc Edit\n" + pagesHint + "\nUp/Down Select | D Draft accrual"
			if ui.books.Config.BillingChecks != nil && ui.books.Config.BillingChecks.Operator != nil {
				hint += " | A Optional AI advice"
			}
		}
		ui.screen(title, pages, hint)
	}
	refresh := func() {
		next, err := ui.books.previewBillingClose(p.dates, p.options)
		if err != nil {
			ui.message(" Refresh billing checks ", err.Error(), edit)
			return
		}
		ui.closePeriodPreviewAt(next, edit, done, "4")
	}
	pages.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		page, _ := pages.GetFrontPage()
		switch {
		case event.Key() == tcell.KeyEscape:
			edit()
		case event.Rune() >= '1' && event.Rune() <= '3':
			pages.SwitchToPage(string(event.Rune()))
			show()
		case event.Rune() == '4' && p.readiness != nil:
			pages.SwitchToPage("4")
			show()
		case page == "4" && (event.Rune() == 'a' || event.Rune() == 'A') && ui.books.Config.BillingChecks != nil && ui.books.Config.BillingChecks.Operator != nil:
			ui.readinessAI(p, show)
		case page == "4" && (event.Rune() == 'd' || event.Rune() == 'D'):
			ui.readinessAccrual(p, show, refresh)
		case event.Rune() == 'p' || event.Rune() == 'P':
			if !p.readiness.ready() {
				pages.SwitchToPage("4")
				show()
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
