package wat

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type receiptPayer struct {
	unpaidPayer
	amount string
	cents  int64
	parts  []string
}

func receiptAmount(text string) (int64, error) {
	if strings.TrimSpace(text) == "" {
		return 0, nil
	}
	n, err := ParseCents(text)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("enter a nonnegative amount in dollars and cents")
	}
	return n, nil
}

func receiptPayerAmounts(payers []receiptPayer) ([]int64, int64, error) {
	amounts := make([]int64, len(payers))
	var total int64
	for i, p := range payers {
		n, err := receiptAmount(p.amount)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", p.name, err)
		}
		if total, err = addBillingCents(total, n); err != nil {
			return nil, 0, err
		}
		amounts[i] = n
	}
	return amounts, total, nil
}

func suggestReceiptParts(payers []receiptPayer, received int64) error {
	amounts, total, err := receiptPayerAmounts(payers)
	if err != nil {
		return err
	}
	if total != received {
		return fmt.Errorf("payer amounts add to %s; the bank deposit is %s", closeUSD(total), closeUSD(received))
	}
	for i, n := range amounts {
		p := &payers[i]
		if n != p.cents {
			p.cents = n
			p.parts = make([]string, len(p.addresses))
			count := int64(len(p.parts))
			for j := range p.parts {
				part := n / count
				if int64(j) < n%count {
					part++
				}
				p.parts[j] = formatCents(part)
			}
		}
	}
	return nil
}

func receiptCredits(payers []receiptPayer) ([]Posting, []string, error) {
	var postings []Posting
	var warnings []string
	for _, p := range payers {
		if p.cents == 0 {
			continue
		}
		var sum int64
		for i, a := range p.addresses {
			n, err := receiptAmount(p.parts[i])
			if err != nil {
				return nil, nil, fmt.Errorf("%s, %s: %w", p.name, a.address, err)
			}
			if sum, err = addBillingCents(sum, n); err != nil {
				return nil, nil, err
			}
			if n > 0 {
				postings = append(postings, Posting{Account: a.service.ReceivableAccount, Amount: formatCents(-n)})
			}
			if n > a.owed {
				warnings = append(warnings, fmt.Sprintf("%s, %s: %s more than owed", p.name, a.address, closeUSD(n-a.owed)))
			}
		}
		if sum != p.cents {
			return nil, nil, fmt.Errorf("%s: address amounts add to %s; this payer paid %s", p.name, closeUSD(sum), closeUSD(p.cents))
		}
	}
	return postings, warnings, nil
}

func (ui *terminal) splitStatementReceipt(d *Draft, entry Entry, use func([]Posting), back func()) {
	st := d.statement
	row := st.statement.Rows[st.index]
	const title = " Split deposit by payer "
	if len(entry.Postings) != 2 {
		ui.message(title, "This deposit already has split postings. Edit them in the transaction; no postings were replaced.", back)
		return
	}
	bank, counter := entry.Postings[0], entry.Postings[1]
	received, bankErr := ParseCents(bank.Amount)
	offset, counterErr := ParseCents(counter.Amount)
	if row.Cents <= 0 || bankErr != nil || counterErr != nil || received != row.Cents || offset != -received ||
		bank.Account != st.bankAccount || strings.HasPrefix(counter.Account, "Bank:") || entry.Date != row.Date {
		ui.message(title, "Use an unsplit deposit with its original date, bank amount, and one matching nonbank credit.", back)
		return
	}
	if err := d.unchanged(); err != nil {
		ui.message(title, err.Error(), back)
		return
	}
	// A saved receipt's old credit is being replaced, not paid a second time.
	excludeID := ""
	if d.revision != nil {
		excludeID = d.id
	}
	unpaid, err := ui.books.unpaidPayers(row.Date, excludeID)
	if err != nil {
		ui.message(title, err.Error(), back)
		return
	}
	if len(unpaid) == 0 {
		ui.message(title, "No unpaid service balances on "+row.Date+". No postings were changed.", back)
		return
	}
	payers := make([]receiptPayer, len(unpaid))
	for i, p := range unpaid {
		payers[i].unpaidPayer = p
	}
	show := func(form *tview.Form, nextLabel string, next, previous func(), hint string) {
		form.AddButton(nextLabel, next).AddButton("Back", previous).SetCancelFunc(previous)
		form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if event.Key() == tcell.KeyF2 {
				next()
				return nil
			}
			return formNavigation(event)
		})
		ui.screen("Split deposit by payer | Deposit: "+closeUSD(received)+" | "+row.Date+" | NOT SAVED", form, hint)
	}
	var totals, review func()
	totals = func() {
		// tview also uses the field foreground for payer names on the form background.
		form := themedForm().SetItemPadding(0).SetFieldBackgroundColor(tcell.ColorBlack)
		form.SetBorder(true)
		refresh := func() {
			_, entered, err := receiptPayerAmounts(payers)
			switch {
			case err != nil:
				form.SetTitle(" " + tview.Escape(err.Error()) + " ")
			case entered > received:
				form.SetTitle(" Entered: " + closeUSD(entered) + " | Over by: " + closeUSD(entered-received) + " ")
			default:
				form.SetTitle(" Entered: " + closeUSD(entered) + " | Left to assign: " + closeUSD(received-entered) + " ")
			}
		}
		for i := range payers {
			p := &payers[i]
			form.AddTextView("", tview.Escape(p.name), 0, 1, false, false)
			form.AddFormItem(themedInputField().SetLabel("Amount paid: $").SetFieldWidth(14).
				SetPlaceholder("Type amount").SetPlaceholderStyle(tcell.StyleDefault.Foreground(tuiText).Background(tcell.ColorBlack)).
				SetText(p.amount).SetChangedFunc(func(text string) { p.amount = text; refresh() }))
		}
		refresh()
		show(form, "Review addresses", func() {
			if err := suggestReceiptParts(payers, received); err != nil {
				ui.message(title, err.Error(), totals)
				return
			}
			review()
		}, back, "Enter only what each payer contributed to this deposit. Leave other names blank.\n Tab Next payer | F2 Review address split | Esc Cancel")
	}
	review = func() {
		form := themedForm().SetItemPadding(0)
		form.SetBorder(true).SetTitle(" Review payments by address | amounts are editable ")
		for i := range payers {
			p := &payers[i]
			if p.cents == 0 {
				continue
			}
			form.AddTextView("", tview.Escape(p.name+" paid "+closeUSD(p.cents)), 0, 1, false, false)
			for j, a := range p.addresses {
				form.AddInputField(tview.Escape(a.address+" | balance before payment: "+closeUSD(a.owed)), p.parts[j], 14, nil,
					func(text string) { p.parts[j] = text })
			}
		}
		show(form, "Use split in draft", func() {
			credits, warnings, err := receiptCredits(payers)
			if err != nil {
				ui.message(title, err.Error(), review)
				return
			}
			accept := func() {
				if err := d.unchanged(); err != nil {
					ui.message(title, err.Error(), back)
					return
				}
				use(append([]Posting{bank}, credits...))
			}
			if len(warnings) == 0 {
				accept()
				return
			}
			modal := themedModal().SetText(tview.Escape(strings.Join(warnings, "\n") +
				"\n\nKeep the excess as a credit on that service receivable? No money will move to income or another address.")).
				AddButtons([]string{"Back", "Keep credit"})
			modal.SetDoneFunc(func(i int, _ string) {
				if i == 1 {
					accept()
				} else {
					review()
				}
			})
			ui.app.SetRoot(modal, true).SetFocus(modal)
		}, totals, "Tab Next address | F2 Use split in unsaved transaction | Esc Edit payer totals\n Each payer's address amounts must add up to their payment.")
	}
	totals()
}
