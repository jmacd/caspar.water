package wat

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type terminal struct {
	app           *tview.Application
	books         *Books
	statement     *Statement
	queue         *statementQueue
	statementBack func()
	entryBack     func()
}

type statementQueue struct {
	position, total int
	path            string
	advance         bool
}

var (
	tuiBackground = tcell.NewHexColor(0x203c65)
	tuiPanel      = tcell.NewHexColor(0x324f76)
	tuiBanner     = tcell.NewHexColor(0x345f9d)
	tuiText       = tcell.NewHexColor(0xf2f6fa)
	tuiMutedText  = tcell.NewHexColor(0xb4c4d2)
	tuiAccent     = tcell.NewHexColor(0x7dddea)
	tuiHighlight  = tcell.NewHexColor(0xffda73)
)

func applyTUITheme() {
	tview.Styles = tview.Theme{
		PrimitiveBackgroundColor:    tuiBackground,
		ContrastBackgroundColor:     tuiPanel,
		MoreContrastBackgroundColor: tuiPanel,
		BorderColor:                 tuiMutedText,
		TitleColor:                  tuiAccent,
		GraphicsColor:               tuiAccent,
		PrimaryTextColor:            tuiText,
		SecondaryTextColor:          tuiAccent,
		TertiaryTextColor:           tuiMutedText,
		InverseTextColor:            tuiBackground,
		ContrastSecondaryTextColor:  tuiText,
	}
}

func highlightStyle() tcell.Style {
	return tcell.StyleDefault.Foreground(tuiBackground).Background(tuiHighlight).Bold(true)
}

func themedList() *tview.List {
	return tview.NewList().SetHighlightFullLine(true).SetSelectedStyle(highlightStyle()).SetWrapAround(false)
}

func themedTable() *tview.Table {
	return tview.NewTable().SetSelectedStyle(highlightStyle())
}

func themedButton(label string) *tview.Button {
	return tview.NewButton(label).SetStyle(tcell.StyleDefault.Foreground(tuiText).Background(tuiPanel)).SetActivatedStyle(highlightStyle())
}

func themedForm() *tview.Form {
	return tview.NewForm().SetButtonStyle(tcell.StyleDefault.Foreground(tuiText).Background(tuiPanel)).SetButtonActivatedStyle(highlightStyle())
}

func themedModal() *tview.Modal {
	return tview.NewModal().
		SetBackgroundColor(tuiBackground).
		SetTextColor(tuiText).
		SetButtonActivatedStyle(highlightStyle())
}

func themedInputField() *tview.InputField {
	return tview.NewInputField().SetLabelColor(tuiAccent).SetFieldBackgroundColor(tuiPanel).SetAutocompleteStyles(
		tuiPanel,
		tcell.StyleDefault.Foreground(tuiText).Background(tuiPanel),
		highlightStyle(),
	)
}

func RunTerminal(books *Books) error {
	return runTerminal(books, nil, nil)
}

func RunStatementTerminal(books *Books, statement *Statement) error {
	return runTerminal(books, statement, nil)
}

func RunStatementsTerminal(books *Books, paths []string, progress io.Writer) error {
	for index, path := range paths {
		statement, err := books.LoadStatement(path, StatementOptions{}, progress)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		queue := &statementQueue{position: index + 1, total: len(paths), path: path}
		if err := runTerminal(books, statement, queue); err != nil {
			return err
		}
		if !queue.advance {
			return nil
		}
	}
	return nil
}

func runTerminal(books *Books, statement *Statement, queue *statementQueue) error {
	applyTUITheme()
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement, queue: queue}
	ui.captureGlobalInput()
	if statement == nil {
		stopSplash := ui.splash()
		defer stopSplash()
	} else {
		ui.prepareStatementAccounts(statement, ui.statementList)
	}
	return ui.app.Run()
}

func (ui *terminal) captureGlobalInput() {
	ui.app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyCtrlC {
			ui.app.Stop()
			return nil
		}
		return event
	})
}

func (ui *terminal) message(title, text string, back func()) {
	modal := themedModal().SetText(tview.Escape(text)).AddButtons([]string{"OK"})
	modal.SetTitle(title).SetBorder(true)
	modal.SetDoneFunc(func(_ int, _ string) { back() })
	ui.app.SetRoot(modal, true).SetFocus(modal)
}

func (ui *terminal) menu() {
	list := themedList().ShowSecondaryText(false)
	list.SetBorder(true).SetTitle(" Water Accounting Terminal ")
	list.AddItem("Bank statements", "Extract one pending inbox PDF or reopen a statement", '1', ui.bankStatements).
		AddItem("Review / revise journal", "Browse entries; revise entries in the working journal", '2', ui.journalEntries).
		AddItem("Reports", "Trial balance, balance sheet, income statement", '3', ui.reports).
		AddItem("Check books", "Validate accounts, accruals, settlements and receipt links", '4', ui.checkBooks).
		AddItem("Record a transaction", "Balanced postings with a live balance", '5', ui.entry).
		AddItem("Accounts / services", "Private file-backed registry and account statements", 'a', ui.registryMenu).
		AddItem("Billing close", "Preview charges by connection billing start and post the reviewed period", 'b', func() { ui.startBillingClose(ui.menu) }).
		AddItem("Quit", "Leave all saved journal files in place", 'q', ui.app.Stop)
	shortcuts := "1-5 Open numbered item | a Accounts | b Billing close"
	if ui.statement != nil {
		list.AddItem("Continue bank statement", "Return to the current statement review", '6', ui.statementList)
		shortcuts = "1-6 Open numbered item | a Accounts | b Billing close"
	}
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			ui.app.Stop()
			return nil
		}
		return event
	})
	ui.screen("Menu", list, "Enter Open | q Quit\n"+shortcuts)
}

func (ui *terminal) reports() {
	list := themedList().ShowSecondaryText(false)
	list.SetBorder(true).SetTitle(" Reports ")
	for _, name := range []string{"journal", "trial-balance", "balance-sheet", "income-statement"} {
		name := name
		list.AddItem(name, "", 0, func() { ui.report(name) })
	}
	if ui.books.registry != nil {
		list.AddItem("Customer history", "", 'h', func() { ui.chooseCustomerHistory(ui.reports) })
	}
	list.AddItem("Back", "", 'q', ui.menu)
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			ui.menu()
			return nil
		}
		return event
	})
	ui.screen("Reports", list, "Enter Select | Esc Back")
}

func (ui *terminal) report(name string) {
	text, err := ui.books.Report(name)
	if err != nil {
		ui.message(" Report failed ", err.Error(), ui.menu)
		return
	}
	view := tview.NewTextView().SetDynamicColors(false).SetWrap(false).SetText(text)
	view.SetBorder(true).SetTitle(" " + name + " ")
	view.SetDoneFunc(func(_ tcell.Key) { ui.menu() })
	history := name == "balance-sheet" && ui.books.registry != nil
	controls := "Arrows/PgUp/PgDn Scroll | Esc Back | q Back"
	if history {
		controls = "h Customer history | " + controls
	}
	show := func() { ui.screen(name, view, controls) }
	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if history && (event.Rune() == 'h' || event.Rune() == 'H') {
			ui.chooseCustomerHistory(show)
			return nil
		}
		if event.Rune() == 'q' {
			ui.menu()
			return nil
		}
		return event
	})
	show()
}

func (ui *terminal) entry() {
	draft, err := ui.books.NewDraft()
	if err != nil {
		ui.message(" Cannot start transaction ", err.Error(), ui.menu)
		return
	}
	entry := Entry{Postings: make([]Posting, 2)}
	ui.entryForm(draft, entry, ui.menu, 0)
}

func (ui *terminal) entryForm(draft *Draft, entry Entry, back func(), focus int) {
	ui.entryBack = back
	initial := entry.journalText(draft.id)
	var showForm func()
	showForm = func() {
		discard := func() {
			modal := themedModal().SetText("Discard this unsaved transaction?\nPress Esc again to discard and go back.").
				AddButtons([]string{"Keep editing", "Discard"})
			modal.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
				if event.Key() == tcell.KeyEscape {
					back()
					return nil
				}
				return event
			})
			modal.SetDoneFunc(func(index int, _ string) {
				if index == 1 {
					back()
				} else {
					showForm()
				}
			})
			ui.app.SetRoot(modal, true).SetFocus(modal)
		}
		add := func() {
			focus = 5 + 2*len(entry.Postings)
			entry.Postings = append(entry.Postings, Posting{})
			showForm()
		}
		remove := func() {
			if len(entry.Postings) > 2 {
				entry.Postings = entry.Postings[:len(entry.Postings)-1]
				focus = 5 + 2*(len(entry.Postings)-1)
				showForm()
			}
		}
		save := func() {
			_, err := draft.Preview(entry)
			var unknown *undeclaredPayee
			if errors.As(err, &unknown) {
				focus = 1
				ui.resolvePayee(draft, unknown.name, func(name string) {
					entry.Payee = name
					showForm()
				}, showForm)
				return
			}
			if err != nil {
				ui.message(" Cannot save ", err.Error(), showForm)
				return
			}
			ui.save(draft, showForm)
		}
		form := newEntryGrid(ui.app, &entry, draft, &focus, add, remove, save, discard)
		if draft.statement != nil {
			form.SetTitle(fmt.Sprintf(" Statement row %d/%d - UNSAVED ", draft.statement.index+1, len(draft.statement.statement.Rows)))
		}
		title := "Record transaction"
		if draft.revision != nil {
			title = "Revise working transaction"
			form.SetTitle(" Revise existing transaction - UNSAVED ")
		}
		navigate := form.GetInputCapture()
		payerSplit := draft.statement != nil && ui.books.Config.AccountRegistry &&
			draft.statement.statement.Rows[draft.statement.index].Cents > 0
		form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if event.Key() == tcell.KeyF7 {
				ui.attachReceipts(draft, &entry, showForm, showForm)
				return nil
			}
			if payerSplit && event.Key() == tcell.KeyF6 {
				ui.splitStatementReceipt(draft, entry, func(postings []Posting) {
					entry.Postings = postings
					focus = 7 // first nonbank account
					showForm()
				}, showForm)
				return nil
			}
			if event.Key() == tcell.KeyF5 {
				switch {
				case payerSplit:
					ui.message(" Split deposit ", "Use "+ui.books.Config.Shortcuts.label(splitKey)+" to split this deposit by payer.", showForm)
				case draft.revision == nil || entry.journalText(draft.id) != initial:
					ui.message(" Amortize posting ", "Save the source transaction and reopen it before spreading a posting.", showForm)
				case focus < 5 || focus >= 5+2*len(entry.Postings):
					ui.message(" Amortize posting ", "Focus the account or amount of the asset posting first.", showForm)
				default:
					if err := draft.unchanged(); err != nil {
						ui.message(" Source changed ", err.Error(), back)
					} else {
						ui.spreadPosting(draft.id, 1+(focus-5)/2, showForm, back)
					}
				}
				return nil
			}
			if event.Key() == tcell.KeyF3 {
				if focus < 5 || focus >= 5+2*len(entry.Postings) {
					ui.message(" Service ", "Focus a nonbank posting row first.", showForm)
					return nil
				}
				index := (focus - 5) / 2
				if strings.HasPrefix(entry.Postings[index].Account, "Bank:") {
					ui.message(" Service ", "Select a counterposting, not the bank posting.", showForm)
					return nil
				}
				ui.chooseServicePosting(draft, func(account string) {
					entry.Postings[index].Account = account
					showForm()
				}, showForm)
				return nil
			}
			if event.Key() == tcell.KeyF4 {
				ui.edit(draft, entry.journalText(draft.id), showForm)
				return nil
			}
			if event.Key() == tcell.KeyF2 {
				save()
				return nil
			}
			if event.Key() == tcell.KeyEscape {
				discard()
				return nil
			}
			return navigate(event)
		})
		target := focus
		hint := "F2 Save | Esc Back | F7 Receipts"
		actions := []shortcut{saveKey, chooseKey, editorKey, receiptsKey}
		if payerSplit {
			label := "F6 Split deposit by payer"
			if ui.books.Config.Shortcuts == laptopShortcuts {
				label = "F6 Split deposit"
			}
			hint = label + " | " + hint
			actions = append(actions, splitKey)
		} else if draft.revision != nil {
			label := "F5 Amortize posting"
			if ui.books.Config.Shortcuts == laptopShortcuts {
				label = "F5 Amortize"
			}
			hint = label + " | " + hint
			actions = append(actions, amortizeKey)
		}
		detail := "F3 Service | F4 Ledger editor | Up/Down Move | Tab/Shift-Tab Next/previous field | Ctrl-N/P Suggest | Enter Accept"
		detail += "\nTransaction id: " + draft.id
		if draft.statement != nil {
			if why := draft.statement.accountSuggestion.hint(); why != "" {
				detail = why + "\n\n" + detail
			}
		}
		ui.screen(title, form, hint+"\n"+detail, actions...)
		ui.app.SetFocus(form.controls[target].primitive)
	}
	showForm()
}

func (ui *terminal) save(draft *Draft, back func()) {
	backup, err := draft.Save()
	if err != nil {
		if draft.saved {
			back = ui.menu
		}
		ui.message(" Save result ", err.Error(), back)
		return
	}
	next := ui.menu
	if draft.revision != nil {
		next = ui.entryBack
	} else if draft.statement != nil {
		next = func() { ui.statementNext(draft.statement.index) }
	}
	ui.message(" Saved ", "Transaction saved and validated.\nRecovery copy: "+backup, next)
}

func formNavigation(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() != tcell.KeyUp && event.Key() != tcell.KeyDown {
		return event
	}
	key := tcell.KeyTab
	if event.Key() == tcell.KeyUp {
		key = tcell.KeyBacktab
	}
	return tcell.NewEventKey(key, 0, event.Modifiers())
}

func (ui *terminal) preview(draft *Draft, text string, back, edit func()) {
	view := tview.NewTextView().SetWrap(false).SetText(text)
	view.SetBorder(true).SetTitle(" Preview - NOT SAVED ")
	buttons := themedForm().
		AddButton("Save", func() { ui.save(draft, back) }).
		AddButton("Edit ledger text ("+ui.books.Config.Shortcuts.label(editorKey)+")", edit).
		AddButton("Back to edit", back)
	buttons.SetCancelFunc(back)
	buttons.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		return formNavigation(event)
	})
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(view, 0, 1, false).
		AddItem(buttons, 3, 0, true)
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyF4 {
			edit()
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			back()
			return nil
		}
		if event.Key() == tcell.KeyPgUp || event.Key() == tcell.KeyPgDn {
			view.InputHandler()(event, func(tview.Primitive) {})
			return nil
		}
		return event
	})
	ui.screen("Preview transaction", body, "Up/Down or Tab Choose | F4 Ledger editor | PgUp/PgDn Scroll | Esc Back", editorKey)
	ui.app.SetFocus(buttons)
}

func (ui *terminal) edit(draft *Draft, initial string, back func()) {
	text := initial
	var err error
	if !ui.app.Suspend(func() { text, err = ui.books.editText(initial) }) {
		err = fmt.Errorf("could not suspend the terminal to open the editor")
	}
	ui.editedText(draft, text, err, back)
}

func (ui *terminal) editedText(draft *Draft, text string, err error, back func()) {
	if err == nil {
		err = draft.PreviewText(text)
	}
	var unknown *undeclaredPayee
	if errors.As(err, &unknown) {
		reopen := func() { ui.edit(draft, text, back) }
		ui.resolvePayee(draft, unknown.name, func(name string) {
			if name != unknown.name {
				updated, ok := replaceEditedPayee(text, unknown.name, name)
				if !ok {
					ui.message(" Edit payee ", "Cannot safely replace the payee in this header. Set it to "+name+" in the editor.", reopen)
					return
				}
				text = updated
			}
			ui.editedText(draft, text, nil, back)
		}, reopen)
		return
	}
	if err != nil {
		modal := themedModal().
			SetText(tview.Escape(err.Error() + "\n\nThe journals have not changed. Reopen the editor to keep working on this text.")).
			AddButtons([]string{"Edit again", "Discard text edits"})
		modal.SetTitle(" Pending transaction ").SetBorder(true)
		modal.SetDoneFunc(func(index int, _ string) {
			if index == 1 {
				back()
			} else {
				ui.edit(draft, text, back)
			}
		})
		ui.app.SetRoot(modal, true).SetFocus(modal)
		return
	}
	var showPreview func()
	showPreview = func() {
		ui.preview(draft, draft.text, func() {
			modal := themedModal().
				SetText("Discard ledger-text edits and return to the entry form?").
				AddButtons([]string{"Keep text", "Discard text edits"})
			modal.SetDoneFunc(func(index int, _ string) {
				if index == 1 {
					draft.text = ""
					back()
				} else {
					showPreview()
				}
			})
			ui.app.SetRoot(modal, true).SetFocus(modal)
		}, func() { ui.edit(draft, draft.text, back) })
	}
	showPreview()
}

func ReportNames() string {
	return strings.Join([]string{"journal", "trial-balance", "balance-sheet", "income-statement"}, ", ")
}
