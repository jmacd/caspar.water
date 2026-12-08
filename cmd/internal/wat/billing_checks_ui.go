package wat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) readinessAI(p *billingClosePlan, back, refresh func()) {
	modal := themedModal().SetText(tview.Escape("Send the operator review to " + ui.books.Config.Statement.Model + "?\nOnly the relevant operator posting amounts, dates, accounts, memos, funding and questions are sent. No PDFs. This does not post or change any transaction.")).AddButtons([]string{"Cancel", "Run AI review"})
	modal.SetDoneFunc(func(index int, _ string) {
		if index != 1 {
			back()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		cancelled := false
		status := tview.NewTextView().SetText("Reviewing operator evidence. The journal is unchanged.")
		status.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
			if e.Key() == tcell.KeyEscape {
				cancelled = true
				cancel()
				back()
				return nil
			}
			return e
		})
		ui.screen("Billing checks", status, "Esc Cancel review")
		go func() {
			defer cancel()
			_, err := ui.books.BillingReadiness(ctx, BillingDates{From: p.span.first, Through: p.span.last}, true)
			ui.app.QueueUpdateDraw(func() {
				if cancelled {
					return
				}
				if err != nil {
					ui.message(" AI billing review failed ", err.Error(), back)
					return
				}
				refresh()
			})
		}()
	})
	ui.app.SetRoot(modal, true).SetFocus(modal)
}

func (p *billingClosePlan) operatorAccrual(month, amount, reference string) (*Draft, string, error) {
	if p.readiness == nil || !slices.Contains(p.readiness.missing, month) {
		return nil, "", fmt.Errorf("no unambiguously missing operator expense for %s; review the evidence first", month)
	}
	if err := p.snapshot.unchanged(); err != nil {
		return nil, "", err
	}
	b := p.snapshot.books
	d, err := b.NewDraft()
	if err != nil {
		return nil, "", err
	}
	if err := p.snapshot.unchanged(); err != nil {
		return nil, "", err
	}
	n, err := ParseCents(amount)
	if err != nil || n <= 0 || !validRegistryText(reference) || strings.ContainsAny(reference, ",;") {
		return nil, "", fmt.Errorf("enter a supported positive USD amount and a single-line invoice or review reference without commas or semicolons")
	}
	ms, err := monthSpan(month)
	if err != nil {
		return nil, "", err
	}
	o := b.Config.BillingChecks.Operator
	entry := Entry{Date: min(p.span.last, ms.last), Payee: o.Payee, Description: "Treatment operator accrual " + month, Reference: reference, comments: []string{"service-month: " + month},
		Postings: []Posting{{Account: o.Expense, Amount: formatCents(n)}, {Account: o.Payable, Amount: formatCents(-n)}}}
	text, err := d.Preview(entry)
	return d, text, err
}

func (ui *terminal) readinessAccrual(p *billingClosePlan, back, refresh func()) {
	if len(p.readiness.missing) == 0 {
		ui.message(" Operator accrual ", "No unambiguously missing service month; review existing postings instead.", back)
		return
	}
	month := p.readiness.missing[0]
	var amount, ref string
	form := themedForm().AddDropDown("Missing service month", p.readiness.missing, 0, func(s string, _ int) { month = s }).
		AddInputField("Amount supported by invoice ($)", "", 14, nil, func(s string) { amount = s }).
		AddInputField("Invoice / evidence reference", "", 50, nil, func(s string) { ref = s })
	form.SetBorder(true).SetTitle(" Draft operator accrual | NOT SAVED ")
	var show func()
	form.AddButton("Preview accrual", func() {
		d, text, err := p.operatorAccrual(month, amount, ref)
		if err != nil {
			ui.message(" Cannot draft accrual ", err.Error(), show)
			return
		}
		v := tview.NewTextView().SetText(text)
		buttons := themedForm().AddButton("Back", show).AddButton("Save this accrual", func() {
			backup, err := d.Save()
			if err != nil {
				ui.message(" Accrual save result ", err.Error(), refresh)
				return
			}
			ui.message(" Accrual saved ", "Expense and payable recorded; no bank payment or bill posted. Recovery copy: "+backup, refresh)
		}).SetCancelFunc(show)
		ui.screen("Review operator accrual", tview.NewFlex().SetDirection(tview.FlexRow).AddItem(v, 0, 1, false).AddItem(buttons, 3, 0, true), "Tab Select | Enter Confirm | Esc Back")
	}).AddButton("Cancel", back).SetCancelFunc(back)
	show = func() {
		ui.screen("Billing checks", form, "Use an actual invoice or other support; Wat never guesses a fee.")
	}
	show()
}
