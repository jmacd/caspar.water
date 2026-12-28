package wat

import (
	"fmt"
	"os"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) spreadPosting(id string, number int, back, afterSave func()) {
	s, err := ui.books.recognitionSource(id)
	if err != nil {
		ui.message(" Cannot spread posting ", err.Error(), back)
		return
	}
	if number > 0 {
		if number > len(s.tx.Postings) {
			ui.message(" Source changed ", "Reopen the saved entry and select its posting again.", afterSave)
			return
		}
		ui.spreadForm(s, number, back, afterSave)
		return
	}
	list := themedList()
	for i, p := range s.tx.Postings {
		if _, ok := ui.books.Config.recognitionRule(p.Account); !ok {
			continue
		}
		n, err := recognitionCents(s.tx, i)
		if err != nil {
			ui.message(" Cannot read posting ", err.Error(), back)
			return
		}
		if n > 0 {
			list.AddItem(fmt.Sprintf("#%d  %s  $%s", i+1, p.Account, formatCents(n)), "", 0, func() {
				ui.spreadForm(s, i+1, back, afterSave)
			})
		}
	}
	if list.GetItemCount() == 0 {
		ui.message(" Amortize posting ", "This entry has no supported asset debit.", back)
		return
	}
	list.ShowSecondaryText(false).SetBorder(true).SetTitle(" Select the asset posting (not the whole entry) ")
	list.SetDoneFunc(back)
	ui.screen("Amortize prepaid posting", list, "Enter Choose | Esc Back")
}

func (ui *terminal) spreadForm(s *recognitionSource, number int, back, afterSave func()) {
	r, ok := ui.books.Config.recognitionRule(s.tx.Postings[number-1].Account)
	if !ok {
		ui.message(" Amortize posting ", "Select the prepaid insurance or plant property-tax asset posting.", back)
		return
	}
	form := themedForm().SetItemPadding(0).SetCancelFunc(back)
	form.SetBorder(true).SetBorderPadding(0, 0, 1, 1).SetTitle(" Amortization schedule - no new bank payment ")
	coverage := themedInputField().SetFieldWidth(10)
	form.AddFormItem(coverage)
	if r.isPlantTax() {
		half := "H1"
		if s.tx.Date[5:7] > "06" {
			half = "H2"
		}
		coverage.SetLabel("Tax coverage (YYYY-H1 or YYYY-H2)").SetText(s.tx.Date[:4] + "-" + half)
	} else {
		coverage.SetLabel("Policy effective month (YYYY-MM)")
	}

	color := os.Getenv("NO_COLOR") == ""
	view := tview.NewTextView().SetWrap(true).SetWordWrap(true).SetDynamicColors(color)
	view.SetBorder(true).SetTitle(" Review amortization schedule ")
	body := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(form, 6, 0, true).AddItem(view, 0, 1, false)
	var plan *recognitionPlan
	var problem string
	details := false
	render := func() {
		message := problem
		title := " Review amortization schedule "
		if plan != nil {
			if details {
				title, message = " Full posting details ", plan.preview
			} else {
				message = plan.scheduleSummary(r)
			}
		}
		view.SetTitle(title)
		view.SetText(recognitionPreviewText(message, color)).ScrollToBeginning()
	}
	ack := tview.NewCheckbox().SetLabel("Reviewed warnings; no duplicate expense")
	form.AddButton("Back", back).AddButton("Apply schedule", func() {
		if plan == nil || plan.existing || (plan.warnings && !ack.IsChecked()) {
			return
		}
		backup, err := plan.apply(plan.token, ack.IsChecked())
		if err != nil {
			ui.message(" Schedule not confirmed ", err.Error(), afterSave)
			return
		}
		ui.message(" Schedule applied ", "Monthly entries saved to "+plan.snapshot.target+".\nRecovery copy: "+backup, afterSave)
	})
	apply := form.GetButton(1)
	ack.SetChangedFunc(func(yes bool) { apply.SetDisabled(!yes) })
	refresh := func() {
		ack.SetChecked(false)
		p, err := s.plan(number, coverage.GetText(), "")
		plan = p
		problem = ""
		if err != nil {
			problem = "Cannot preview: " + err.Error()
		} else if p.existing {
			form.Clear(true).AddButton("Back", back)
		}
		needsAck := p != nil && !p.existing && p.warnings
		index := form.GetFormItemIndex(ack.GetLabel())
		if needsAck && index < 0 {
			form.AddFormItem(ack)
		} else if !needsAck && index >= 0 {
			form.RemoveFormItem(index)
		}
		apply.SetDisabled(p == nil || p.existing || needsAck)
		body.ResizeItem(form, form.GetFormItemCount()+4, 0)
		render()
	}
	coverage.SetChangedFunc(func(string) { refresh() })
	refresh()
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyF4:
			details = !details
			render()
			return nil
		case tcell.KeyEscape:
			back()
			return nil
		case tcell.KeyPgUp, tcell.KeyPgDn:
			view.InputHandler()(event, func(tview.Primitive) {})
			return nil
		}
		return event
	})
	ui.formScreen("Spread saved posting", body, "F4 Summary/details | Tab Choose | PgUp/PgDn Scroll | Esc Back\nPreview updates as you edit.", formEditor)
}

func (p *recognitionPlan) scheduleSummary(r recognitionRule) string {
	expense, prepaid, payable := "Insurance", "Prepaid insurance", "Insurance payable"
	if r.isPlantTax() {
		expense, prepaid, payable = "Plant property tax", "Prepaid tax", "Taxes payable"
	}
	var out strings.Builder
	if p.existing {
		out.WriteString("Already recorded; no new entries.\n\n")
	}
	fmt.Fprintf(&out, "%s  |  %s from the %s entry\nCoverage: %s to %s (%d months)\n",
		expense, closeUSD(p.cents), p.source.Date, p.span.first, p.span.last, r.months)
	if p.marker.number != 0 {
		fmt.Fprintf(&out, "Apply marks the prepaid posting in %s and posts the schedule. %s shows the marker.\n",
			p.snapshot.books.transactionLocation(p.source), p.snapshot.books.Config.Shortcuts.label(formEditor))
	}
	if p.warnings {
		out.WriteString("\n" + p.warningText)
	}
	fmt.Fprintf(&out, "\n%-10s  %13s  %s\n", "Month end", "Expense (USD)", "Credit to")
	for _, line := range p.lines {
		if line.debit != r.expense {
			continue
		}
		credit := prepaid
		if line.credit == r.liability {
			credit = payable
		}
		fmt.Fprintf(&out, "%-10s  %13s  %s\n", line.date, formatCents(line.cents), credit)
	}
	for _, line := range p.lines {
		if line.debit == r.liability {
			fmt.Fprintf(&out, "\nPayable clearing (not an expense)\n%s  %s\nDebit %s; credit %s.\n", line.date, closeUSD(line.cents), strings.ToLower(payable), strings.ToLower(prepaid))
		}
	}
	return out.String()
}

// Keep terminal styling out of the plain CLI preview and its review token.
func recognitionPreviewText(preview string, color bool) string {
	if !color {
		return preview
	}
	lines := strings.Split(preview, "\n")
	for i, line := range lines {
		literal := tview.Escape(line)
		switch {
		case strings.HasPrefix(line, "WARNING:") || strings.HasPrefix(line, "Cannot preview:"):
			lines[i] = "[yellow::b]" + literal + "[-::-]"
		case strings.HasPrefix(line, "Month end  ") || line == "Payable clearing (not an expense)":
			lines[i] = "[::b]" + literal + "[-::-]"
		case len(line) > 10 && strings.HasPrefix(line[10:], "  Dr "):
			lines[i] = "[lightgreen]" + literal + "[-]"
		default:
			lines[i] = literal
		}
	}
	return strings.Join(lines, "\n")
}
