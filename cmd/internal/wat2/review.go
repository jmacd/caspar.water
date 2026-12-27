package wat2

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/rivo/tview"
)

func (b *Books) Review(id string, run func(*tview.Application) error) (string, error) {
	i, err := b.Invoice(id)
	if err != nil {
		return "", err
	}
	if i.posted {
		return b.Preview(*i)
	}
	return b.edit(i, run)
}

func (b *Books) ReviewPaper(locator string, run func(*tview.Application) error) (string, error) {
	if locator == "" || !cleanText(locator) || strings.Contains(locator, ",") {
		return "", errors.New("provide a single-line paper locator without commas or journal delimiters")
	}
	return b.edit(b.Paper(locator), run)
}

func (b *Books) edit(i *Invoice, run func(*tview.Application) error) (string, error) {
	app := wat.NewApplication()
	var result string
	b.invoiceForm(app, i, func(saved bool) {
		switch {
		case !saved:
			result = "Review cancelled. No changes saved.\n"
		case b.invoices[i.ID].reviewed:
			result = fmt.Sprintf("Confirmed %s. Preview with invoice post %s.\n", i.ID, i.ID)
		default:
			result = fmt.Sprintf("Saved %s pending review. No posting made.\n", i.ID)
		}
		app.Stop()
	})
	if err := run(app); err != nil {
		return "", err
	}
	return result, nil
}

func (b *Books) invoiceForm(app *tview.Application, i *Invoice, done func(saved bool)) {
	form := wat.TransactionForm{
		Title: i.ID, Journal: masterPath, Entry: &i.Entry,
		Accounts: b.chart.accounts(), Payees: b.vendors, Fields: i.fields(),
	}
	initial := i.journal(false)
	show := func() { form.Show(app) }
	page := func(title, text, keys string, confirm func()) {
		view := tview.NewTextView().SetWordWrap(true).SetText(text)
		view.SetBorder(true)
		view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			switch event.Key() {
			case tcell.KeyEscape:
				show()
			case tcell.KeyF2:
				if confirm != nil {
					confirm()
				}
			default:
				return event
			}
			return nil
		})
		wat.ShowScreen(app, i.ID+" | "+title, masterPath, view, keys+"Esc Edit\nPgUp/PgDn Scroll")
	}
	form.Source = func() {
		text, err := b.Source(*i)
		if err != nil {
			text = fmt.Sprintf("%s\n\nCannot display source text: %v", i.Entry.Source, err)
		}
		page("Source", text, "", nil)
	}
	form.Back = func() {
		if i.journal(false) == initial {
			done(false)
			return
		}
		page("Unsaved changes", "Discard changes to this invoice?", "F2 Discard | ", func() { done(false) })
	}
	form.Save = func() {
		preview, err := b.Preview(*i)
		approve := err == nil
		title, keys := "Confirm invoice | No posting", "F2 Confirm and save | "
		text := "Confirm the service month and expense accounts against the source.\n\n" + preview
		if !approve {
			title, keys = "Posting blocked", "F2 Save pending | "
			text = err.Error() + "\n\n" + i.journal(false)
		}
		page(title, text, keys, func() {
			if err := b.saveDraft(*i, approve); err != nil {
				page("Cannot save", err.Error(), "", nil)
				return
			}
			done(true)
		})
	}
	show()
}
