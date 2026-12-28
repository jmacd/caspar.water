package wat2

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/rivo/tview"
)

func (ui *terminal) historyForm(e historyEntry, back func(), saved func(string)) {
	b := ui.books
	review := b.history.Reviews[e.key()]
	opt := HistoryOptions{Paper: review.Paper, Month: review.Month}
	pdf := review.PDF
	var show func()
	show = func() {
		source := tview.NewTextView().SetText(e.Text)
		source.SetBorder(true).SetTitle(" Original transaction ")
		form := wat.NewForm().SetCancelFunc(back)
		if pdf == "" {
			form.AddInputField("Paper locator", opt.Paper, 0, nil, func(s string) { opt.Paper = s })
		}
		form.AddInputField("Service month (YYYY-MM)", opt.Month, 7, nil, func(s string) { opt.Month = s })
		preview := func() {
			if review.Month != "" && opt.Month == "" || review.Paper != "" && opt.Paper == "" && opt.PDF == "" {
				ui.page("Review evidence", "Replace the existing evidence or service month rather than clearing it.", "", nil, show)
				return
			}
			if opt.Paper == "" && opt.Month == "" && opt.PDF == "" {
				ui.page("Review evidence", "Enter a paper locator or choose a PDF with F3.", "", nil, show)
				return
			}
			text, err := b.ReviewHistory(e.key(), opt)
			if err != nil {
				ui.failed(err, show)
				return
			}
			summary := "Keep the original postings and link the supporting evidence."
			if opt.Month != "" && opt.Month < e.Date[:7] {
				summary = fmt.Sprintf("Recognize %s in %s and clear the payable on %s.\nThe original payment stays in place.", e.amount(), opt.Month, e.Date)
			}
			text = strings.TrimSuffix(text, "Use --apply to save this review.\n")
			ui.page("Review changes", summary+"\n\n"+text, "Save review", func() {
				apply := opt
				apply.Apply = true
				if _, err := b.ReviewHistory(e.key(), apply); err != nil {
					ui.failed(err, show)
					return
				}
				saved("Review saved: " + e.Description)
			}, show)
		}
		form.AddButton("Preview", preview).AddButton("Back", back)
		form.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
			switch ev.Key() {
			case tcell.KeyF2:
				preview()
			case tcell.KeyF3:
				ui.pickPDF(func(doc Document) {
					pdf, opt.Paper, opt.PDF = doc.Name, "", doc.ID()
					show()
				}, show)
			case tcell.KeyPgUp, tcell.KeyPgDn:
				source.InputHandler()(ev, func(p tview.Primitive) { ui.app.SetFocus(p) })
			default:
				return ev
			}
			return nil
		})
		body := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(source, 0, 1, false)
		if pdf != "" {
			body.AddItem(tview.NewTextView().SetText("PDF: "+pdf), 2, 0, false)
		}
		body.AddItem(form, 9, 0, true)
		ui.screen("Evidence and service month", body, "F2 Preview | F3 Choose PDF | Tab Next | Esc Back\nPgUp/PgDn Scroll original | Use the month of service, not the payment date. Leave it blank to save evidence alone.")
	}
	show()
}

func (ui *terminal) pickPDF(choose func(Document), back func()) {
	docs, err := ui.books.Inbox()
	if err != nil {
		ui.failed(err, back)
		return
	}
	list := wat.NewList().ShowSecondaryText(false).SetDoneFunc(back)
	for _, doc := range docs {
		if !doc.Journal && doc.Problem == "" {
			list.AddItem(doc.Name, "", 0, func() { choose(doc) })
		}
	}
	if list.GetItemCount() == 0 {
		ui.page("Choose evidence", "No readable PDFs. Place the supporting PDF in the inbox and try again.", "", nil, back)
		return
	}
	ui.screen("Choose evidence from inbox", list, "Enter Select | Esc Back")
}

func (ui *terminal) inbox() {
	b := ui.books
	docs, err := b.Inbox()
	if err != nil {
		ui.failed(err, ui.home)
		return
	}
	list := wat.NewList().SetDoneFunc(ui.home)
	for _, doc := range docs {
		state := "New invoice PDF"
		switch {
		case doc.Problem != "":
			state = doc.Problem
		case b.history.Sources[doc.Hash] != "":
			state = "Staged journal - browse months"
		case b.historyEvidence(doc.Hash):
			state = "Already linked as historical evidence"
		case doc.InvoiceID != "":
			state = b.label(b.invoices[doc.InvoiceID])
		case doc.Journal:
			state = "New historical journal"
		}
		list.AddItem(doc.Name, state, 0, func() {
			switch {
			case doc.Problem != "", b.historyEvidence(doc.Hash):
				ui.page("Inbox", state, "", nil, ui.inbox)
			case b.history.Sources[doc.Hash] != "":
				ui.months()
			case doc.InvoiceID != "":
				ui.openInvoice(doc.InvoiceID, ui.inbox, func(msg string) { ui.worklist("", msg, 0) })
			default:
				ui.accept(doc, false)
			}
		})
	}
	if len(docs) == 0 {
		ui.page("Inbox", "Place journal files or invoice PDFs in:\n"+b.root.Name()+"/inbox/\n\nReopen the inbox to rescan.", "", nil, ui.home)
		return
	}
	ui.screen("Inbox", list, "Enter Open | Up/Down Select | Esc Worklist")
}

func (ui *terminal) accept(doc Document, manual bool) {
	preview, err := ui.books.Accept(doc.ID(), manual, false)
	if err != nil {
		if !doc.Journal && !manual {
			ui.page("PDF intake", err.Error(), "Transcribe manually", func() { ui.accept(doc, true) }, ui.inbox)
		} else {
			ui.failed(err, ui.inbox)
		}
		return
	}
	preview, _, _ = strings.Cut(preview, "\nUse --apply")
	ui.page("Inbox | "+doc.Name, preview, "Accept", func() {
		if _, err := ui.books.Accept(doc.ID(), manual, true); err != nil {
			ui.failed(err, ui.inbox)
			return
		}
		ui.worklist("", fmt.Sprintf("Accepted %s for review. No posting made.", doc.Name), 0)
	}, ui.inbox)
}
