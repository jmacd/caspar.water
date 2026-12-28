package wat2

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/rivo/tview"
)

type terminal struct {
	books *Books
	app   *tview.Application
}

func (b *Books) Terminal(run func(*tview.Application) error) error {
	ui := &terminal{books: b, app: wat.NewApplication()}
	ui.home()
	return run(ui.app)
}

func (ui *terminal) screen(title string, body tview.Primitive, keys string) {
	wat.ShowScreen(ui.app, "Wat v2  |  "+title, ui.books.root.Name(), body, keys)
}

func (ui *terminal) page(title, text, action string, confirm, back func()) {
	view := tview.NewTextView().SetWordWrap(true).SetText(text)
	view.SetBorder(true)
	keys := "Esc Back | PgUp/PgDn Scroll"
	if confirm != nil {
		keys = "F2 " + action + " | " + keys
	}
	view.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEscape:
			back()
		case tcell.KeyF2:
			if confirm != nil {
				confirm()
			}
		default:
			return ev
		}
		return nil
	})
	ui.screen(title, view, keys)
}

func (ui *terminal) failed(err error, back func()) {
	ui.page("Cannot continue", err.Error(), "", nil, back)
}

func (ui *terminal) home() { ui.worklist("", "", 0) }

func (e historyEntry) amount() string {
	var total int64
	for _, p := range e.Postings {
		if strings.HasPrefix(p.Account, "Expense:") {
			if p.Cents < 0 {
				return "See split"
			}
			n, err := add(total, p.Cents)
			if err != nil {
				return "Amount out of range"
			}
			total = n
		}
	}
	if total == 0 {
		return ""
	}
	return "$" + wat.FormatCents(total)
}

func (ui *terminal) worklist(month, notice string, position int) {
	b := ui.books
	list := wat.NewList()
	back := func() { ui.worklist(month, "", list.GetCurrentItem()) }
	saved := func(message string) { ui.worklist(month, message, list.GetCurrentItem()) }
	title := "Needs review"
	if month != "" {
		title = month + "  |  All entries"
	}
	for n := len(b.entries) - 1; n >= 0; n-- {
		e := b.entries[n]
		r := b.history.Reviews[e.key()]
		status := e.status(r)
		if month == "" {
			if status == "" || r.Month != "" {
				continue
			}
		} else if !e.inMonth(month, r) {
			continue
		}
		if status == "" {
			status = "Unchanged"
		}
		list.AddItem(e.Date+"  "+e.amount()+"  "+e.Description, status, 0, func() {
			ui.historyForm(e, back, saved)
		})
	}
	for _, invoice := range b.items() {
		if month == "" && invoice.posted || month != "" && invoice.Month != month {
			continue
		}
		status := "Edit draft"
		switch {
		case invoice.posted:
			status = "Posted"
		case invoice.reviewed:
			status = "Confirmed - review and post"
		default:
			if _, err := b.review(*invoice); err != nil {
				status = err.Error()
			}
		}
		list.AddItem(fmt.Sprintf("%s  %s  %s  %s", invoice.ID, invoice.Month, invoice.Entry.Payee, invoice.Total), status, 0, func() {
			ui.openInvoice(invoice.ID, back, saved)
		})
	}
	count := list.GetItemCount()
	if month == "" {
		list.AddItem("Inbox", "Review incoming journals and PDF invoices", 'i', ui.inbox)
		list.AddItem("Browse months", "All transactions, including reviewed entries", 'm', ui.months)
		list.AddItem("New paper invoice", "Enter an invoice from a paper record", 'n', func() {
			ui.editInvoice(b.Paper(""), back, saved)
		})
		if len(b.entries) > 0 {
			list.AddItem("Reconstructed journal", "Original entries and reviewed adjustments", 'j', func() {
				text, err := b.HistoryJournal()
				if err != nil {
					ui.failed(err, back)
					return
				}
				ui.page("Reconstructed journal", text, "", nil, back)
			})
		}
		list.AddItem("Check books", "Verify the history, invoice evidence and posted balances", 'c', func() {
			text, err := b.Check()
			if err != nil {
				ui.failed(err, back)
				return
			}
			ui.page("Check books", text, "", nil, back)
		})
		list.AddItem("Quit", "", 'q', ui.app.Stop)
		list.SetDoneFunc(ui.app.Stop)
	} else {
		list.AddItem("Invoice payables", "Posted invoices at the end of this month", 'p', func() {
			start, err := time.Parse("2006-01", month)
			if err != nil {
				ui.failed(err, back)
				return
			}
			text, err := b.Payables(start.AddDate(0, 1, -1).Format(time.DateOnly))
			if err != nil {
				ui.failed(err, back)
				return
			}
			ui.page("Invoice payables", text, "", nil, back)
		})
		list.SetDoneFunc(ui.months)
	}
	list.SetCurrentItem(min(position, list.GetItemCount()-1))
	list.SetBorder(true).SetTitle(fmt.Sprintf(" %s (%d) ", title, count))
	body := tview.NewFlex().SetDirection(tview.FlexRow)
	if notice != "" {
		body.AddItem(tview.NewTextView().SetText(notice), 2, 0, false)
	}
	body.AddItem(list, 0, 1, true)
	keys := "Enter Open | Up/Down Select | Esc Months"
	if month == "" {
		title = "Monthly worklist"
		keys = "Enter Open | Up/Down Select | m Months | i Inbox | q Quit\nn New paper invoice | c Check books"
	}
	ui.screen(title, body, keys)
}

func (ui *terminal) months() {
	months := map[string]bool{}
	for _, e := range ui.books.entries {
		months[e.Date[:7]] = true
		months[ui.books.history.Reviews[e.key()].Month] = true
		for _, p := range e.Postings {
			months[p.Date[:7]], months[p.ServiceMonth] = true, true
		}
	}
	for _, i := range ui.books.invoices {
		if _, err := time.Parse("2006-01", i.Month); err == nil {
			months[i.Month] = true
		}
	}
	delete(months, "")
	list := wat.NewList().ShowSecondaryText(false).SetDoneFunc(ui.home)
	for _, month := range slices.Backward(slices.Sorted(maps.Keys(months))) {
		list.AddItem(month, "", 0, func() { ui.worklist(month, "", 0) })
	}
	if list.GetItemCount() == 0 {
		list.AddItem("No dated entries yet - open inbox", "", 0, ui.inbox)
	}
	ui.screen("Browse months", list, "Enter Open | Up/Down Select | Esc Worklist")
}

func (ui *terminal) editInvoice(i *Invoice, back func(), saved func(string)) {
	ui.books.invoiceForm(ui.app, i, func(changed bool) {
		switch {
		case !changed:
			back()
		case ui.books.invoices[i.ID].reviewed:
			ui.postInvoice(i.ID, back, saved)
		default:
			saved("Draft saved. No posting made.")
		}
	})
}

func (ui *terminal) openInvoice(id string, back func(), saved func(string)) {
	i, err := ui.books.Invoice(id)
	if err != nil {
		ui.failed(err, back)
		return
	}
	if !i.posted {
		ui.editInvoice(i, back, saved)
		return
	}
	text, err := ui.books.Preview(*i)
	if err != nil {
		ui.failed(err, back)
		return
	}
	ui.page(id, text, "", nil, back)
}

func (ui *terminal) postInvoice(id string, back func(), saved func(string)) {
	text, err := ui.books.Preview(*ui.books.invoices[id])
	if err != nil {
		ui.failed(err, back)
		return
	}
	ui.page(id+" | Confirmed, not posted", text, "Post invoice", func() {
		result, err := ui.books.Post(id, true)
		if err != nil {
			ui.failed(err, back)
			return
		}
		saved(result)
	}, back)
}
