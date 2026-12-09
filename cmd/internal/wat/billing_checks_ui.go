package wat

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (c readinessCheck) localVerdict() string {
	if c.localStatus != "" {
		return c.localStatus
	}
	return c.Status
}

func (c readinessCheck) pendingAI() bool {
	return c.localStatus == checkYes && c.aiStatus == "" && c.Status == checkReview
}

func (c readinessCheck) finding() string {
	switch {
	case c.headline != "":
		return c.headline
	case c.pendingAI():
		return "Local checks passed. Press A for AI review."
	case c.aiStatus != "" && c.localVerdict() == checkYes && c.Status != checkYes:
		return "AI verdict: " + c.aiStatus + ". Enter shows the cited postings."
	default:
		return c.Detail
	}
}

func (c readinessCheck) priority() int {
	switch {
	case c.Status == checkNo:
		return 0
	case c.pendingAI():
		return 2
	case c.Status == checkReview:
		return 1
	default:
		return 3
	}
}

func readinessStatusCell(status string, color bool) *tview.TableCell {
	cell := tview.NewTableCell(status).SetAttributes(tcell.AttrBold)
	if color {
		switch status {
		case checkNo:
			cell.SetTextColor(tcell.ColorLightSalmon)
		case checkReview:
			cell.SetTextColor(tuiHighlight)
		case checkYes:
			cell.SetTextColor(tcell.ColorLightGreen)
		}
	}
	return cell
}

func (ui *terminal) readinessTable(r *billingReadiness, back func()) *tview.Table {
	table := tview.NewTable().SetFixed(1, 0).SetEvaluateAllRows(true).SetSelectable(true, false)
	table.SetBorder(true)
	ordered := slices.Clone(r.Checks)
	slices.SortStableFunc(ordered, func(a, b readinessCheck) int { return cmp.Compare(a.priority(), b.priority()) })
	counts := map[string]int{}
	for _, c := range ordered {
		counts[c.Status]++
	}
	color := os.Getenv("NO_COLOR") == ""
	showPassed := false
	fill := func() {
		table.Clear()
		for col, label := range []string{"Result", "Month", "Check", "Finding"} {
			table.SetCell(0, col, tview.NewTableCell(label).SetAttributes(tcell.AttrBold).SetSelectable(false))
		}
		mode := "passed hidden"
		if showPassed {
			mode = "all checks"
		}
		table.SetTitle(fmt.Sprintf(" Ready to bill? | %d No, %d Need review, %d Yes | %s ", counts[checkNo], counts[checkReview], counts[checkYes], mode))
		row := 1
		for i := range ordered {
			c := &ordered[i]
			if c.Status == checkYes && !showPassed {
				continue
			}
			month := c.Month
			if month == "" {
				month = "Period"
			}
			table.SetCell(row, 0, readinessStatusCell(c.Status, color).SetReference(c))
			table.SetCell(row, 1, tview.NewTableCell(month))
			table.SetCell(row, 2, tview.NewTableCell(tview.Escape(strings.TrimPrefix(c.Condition, "Expense:"))).SetMaxWidth(30))
			table.SetCell(row, 3, tview.NewTableCell(tview.Escape(c.finding())).SetExpansion(1))
			row++
		}
		if row == 1 {
			if r.ready() {
				table.SetCell(1, 0, readinessStatusCell(checkYes, color))
				table.SetCell(1, 3, tview.NewTableCell("All checks passed. Press V to inspect them."))
			} else {
				table.SetCell(1, 3, tview.NewTableCell("No configured checks to display."))
			}
		}
		table.ScrollToBeginning().Select(1, 0)
	}
	fill()
	table.SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey {
		if e.Rune() == 'v' || e.Rune() == 'V' {
			showPassed = !showPassed
			fill()
			return nil
		}
		return e
	})
	table.SetSelectedFunc(func(row, _ int) {
		if c, ok := table.GetCell(row, 0).GetReference().(*readinessCheck); ok {
			view := tview.NewTextView().SetWrap(true).SetWordWrap(true).SetText(r.checkDetail(*c))
			view.SetBorder(true).SetTitle(" Check evidence ")
			view.SetDoneFunc(func(_ tcell.Key) { back() })
			ui.screen("Billing check | "+c.Status+" | "+c.Condition, view, "PgUp/PgDn Scroll | Esc Back to checks")
		}
	})
	return table
}

func (r *billingReadiness) checkDetail(c readinessCheck) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Local check: %s\n", c.localVerdict())
	if c.Month != "" {
		fmt.Fprintf(&out, "Month: %s\n", c.Month)
	}
	fmt.Fprintf(&out, "%s\n", c.Detail)
	if c.aiStatus != "" {
		fmt.Fprintf(&out, "\nAI review: %s", c.aiStatus)
		if c.aiStatus == checkYes && c.localVerdict() != checkYes {
			out.WriteString(" (does not override the local finding)")
		}
		fmt.Fprintf(&out, "\nCitations: %s\n", c.citations)
	} else if r.aiPending && c.Operator {
		out.WriteString("\nAI review: not run for this evidence.\n")
	}
	if len(c.Refs) == 0 {
		return out.String()
	}
	out.WriteString("\nPostings (flagged entries first)\n")
	refs := slices.Clone(c.Refs)
	slices.SortStableFunc(refs, func(a, b int) int {
		left, right := r.Facts[a-1].Problem != "", r.Facts[b-1].Problem != ""
		if left == right {
			return 0
		}
		if left {
			return -1
		}
		return 1
	})
	for _, ref := range refs {
		f := r.Facts[ref-1]
		fmt.Fprintf(&out, "\nO%d  %s  %s  %s\n", ref, f.Date, f.Account, closeUSD(f.cents))
		if f.Month != "" {
			fmt.Fprintf(&out, "    Service month: %s\n", f.Month)
		}
		if f.Problem != "" {
			fmt.Fprintf(&out, "    Finding: %s\n", f.Problem)
		} else {
			fmt.Fprintf(&out, "    Funding: %s\n", f.Flow)
		}
		for _, line := range f.postings {
			fmt.Fprintf(&out, "    %s\n", line)
		}
		if f.Description != "" {
			fmt.Fprintf(&out, "    %s\n", f.Description)
		}
	}
	return out.String()
}

func (ui *terminal) readinessAI(p *billingClosePlan, back, refresh func()) {
	modal := themedModal().SetText(tview.Escape("Send the operator review to " + ui.books.Config.Statement.Model + "?\nOnly structured posting facts, tagged service months, payable balances and review questions are sent. No memos or PDFs. This does not post or change any transaction.")).AddButtons([]string{"Cancel", "Run AI review"})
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
