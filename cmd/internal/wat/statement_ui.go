package wat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (ui *terminal) bankStatements() {
	statements, err := ui.books.CachedStatements()
	if err != nil {
		ui.message(" Cannot list bank statements ", err.Error(), ui.menu)
		return
	}
	pending, err := ui.books.PendingStatements()
	if err != nil {
		ui.message(" Cannot list pending bank statements ", err.Error(), ui.menu)
		return
	}
	if len(statements) == 0 && len(pending) == 0 {
		ui.message(" Bank statements ", "No bank statements are available. Add PDF files to the configured statement inbox, then start wat again.", ui.menu)
		return
	}
	list := themedList().ShowSecondaryText(false)
	reconciled := 0
	for _, statement := range statements {
		statuses, err := ui.books.StatementStatuses(statement)
		if err != nil {
			ui.message(" Cannot review bank statement ", statement.Source+"\n\n"+err.Error(), ui.menu)
			return
		}
		recorded := 0
		for _, status := range statuses {
			if status.Recorded {
				recorded++
			}
		}
		checkpoint, err := ui.books.loadCheckpoint(statement)
		if err != nil {
			ui.message(" Cannot review bank statement ", statement.Source+"\n\n"+err.Error(), ui.menu)
			return
		}
		period := "Statement dates unavailable"
		if statement.Period != nil {
			period = statement.Period.Start + " to " + statement.Period.End
		}
		state := fmt.Sprintf("%d/%d RECORDED", recorded, len(statuses))
		if checkpoint != nil {
			reconciled++
			state = "RECONCILED"
		}
		label := fmt.Sprintf("%-14s  %s  %s", state, period, statementAccountLabel(statement.BankAccount))
		list.AddItem(tview.Escape(label), "", 0, func() {
			current, err := ui.books.cachedStatement(statement.Hash)
			if err != nil {
				ui.message(" Cannot open bank statement ", err.Error(), ui.bankStatements)
				return
			}
			if checkpoint != nil {
				ui.showStatementFromBrowser(current)
				return
			}
			ui.openStatementFromBrowser(current)
		})
	}
	for _, statement := range pending {
		label := fmt.Sprintf("%-14s  %s", "READY", statement.Name)
		list.AddItem(tview.Escape(label), "", 0, func() {
			ui.extractPendingStatement(statement)
		})
	}
	list.AddItem("Back to menu", "", 'q', ui.menu)
	list.SetBorder(true).SetTitle(fmt.Sprintf(
		" Bank statements | %d reconciled | %d unfinished | %d ready ",
		reconciled, len(statements)-reconciled, len(pending),
	))
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			ui.menu()
			return nil
		}
		return event
	})
	ui.screen("Bank statements", list, "Enter Open | Esc Menu\nOpening a READY statement starts extraction.")
}

func statementAccountLabel(account string) string {
	parts := strings.Split(account, ":")
	if len(parts) > 2 {
		return strings.Join(parts[2:], ":")
	}
	return account
}

func (ui *terminal) openStatementFromBrowser(statement *Statement) {
	if !statement.checkPayeesLoaded && len(statementCheckPayeeCandidates(statement)) != 0 {
		ui.extractCachedStatementPayees(statement)
		return
	}
	ui.prepareStatementAccounts(statement, func() { ui.showStatementFromBrowser(statement) })
}

func (ui *terminal) showStatementFromBrowser(statement *Statement) {
	previous, queue, back := ui.statement, ui.queue, ui.statementBack
	ui.statement, ui.queue = statement, nil
	ui.statementBack = func() {
		ui.statement, ui.queue, ui.statementBack = previous, queue, back
		ui.bankStatements()
	}
	ui.statementList()
}

func statementFailureDetail(err error, progress string) string {
	if errors.Is(err, errStatementAzureUnauthorized) {
		return errStatementAzureUnauthorized.Error()
	}
	if s := strings.TrimSpace(progress); s != "" {
		return s + "\n\n" + err.Error()
	}
	return err.Error()
}

func (ui *terminal) extractCachedStatementPayees(statement *Statement) {
	frames := []string{"|", "/", "-", "\\"}
	started := time.Now()
	name := filepath.Base(statement.Source)
	status := progressPanel().SetText(statementPayeeExtractionStatus(
		name, ui.books.Config.Statement.Model, frames[0], 0,
	))
	ui.screen("Check payee extraction", status, "")
	var progress bytes.Buffer
	result := make(chan error, 1)
	go func() {
		result <- ui.books.EnsureStatementCheckPayees(statement, &progress)
	}()
	ticker := time.NewTicker(250 * time.Millisecond)
	go func() {
		defer ticker.Stop()
		frame := 0
		for {
			select {
			case err := <-result:
				ui.app.QueueUpdateDraw(func() {
					if err != nil {
						detail := statementFailureDetail(err, progress.String())
						ui.message(" Check suggestions unavailable ", "Your verified bank rows are saved. Press OK to review them without check suggestions.\n\n"+detail, func() {
							ui.showStatementFromBrowser(statement)
						})
						return
					}
					ui.openStatementFromBrowser(statement)
				})
				return
			case now := <-ticker.C:
				frame = (frame + 1) % len(frames)
				text := statementPayeeExtractionStatus(
					name, ui.books.Config.Statement.Model, frames[frame], now.Sub(started),
				)
				ui.app.QueueUpdateDraw(func() {
					status.SetText(text)
				})
			}
		}
	}()
}

func (ui *terminal) extractPendingStatement(pending *PendingStatement) {
	frames := []string{"|", "/", "-", "\\"}
	started := time.Now()
	status := progressPanel().SetText(statementExtractionStatus(
		pending.Name, ui.books.Config.Statement.Model, frames[0], 0,
	))
	ui.screen("Statement extraction", status, "")
	var progress bytes.Buffer
	result := make(chan statementExtractionResult, 1)
	go func() {
		statement, err := ui.books.ExtractPendingStatement(pending.Hash, StatementOptions{}, &progress)
		result <- statementExtractionResult{statement: statement, err: err}
	}()
	ticker := time.NewTicker(250 * time.Millisecond)
	go func() {
		defer ticker.Stop()
		frame := 0
		for {
			select {
			case outcome := <-result:
				ui.app.QueueUpdateDraw(func() {
					if outcome.err != nil {
						detail := statementFailureDetail(outcome.err, progress.String())
						ui.message(" Statement extraction failed ", detail, ui.bankStatements)
						return
					}
					ui.openStatementFromBrowser(outcome.statement)
				})
				return
			case now := <-ticker.C:
				frame = (frame + 1) % len(frames)
				text := statementExtractionStatus(
					pending.Name, ui.books.Config.Statement.Model, frames[frame], now.Sub(started),
				)
				ui.app.QueueUpdateDraw(func() {
					status.SetText(text)
				})
			}
		}
	}()
}

type statementExtractionResult struct {
	statement *Statement
	err       error
}

func statementExtractionStatus(name, model, frame string, elapsed time.Duration) string {
	totalSeconds := int(elapsed / time.Second)
	return fmt.Sprintf(
		"Extracting %s\n\n[%s] Reading embedded PDF text and any check images with model %s\n    Elapsed %02d:%02d\n\nThe configured endpoint receives statement text and, when check rows are present, page images. No journal entries will be written.",
		name, frame, model, totalSeconds/60, totalSeconds%60,
	)
}

func statementPayeeExtractionStatus(name, model, frame string, elapsed time.Duration) string {
	totalSeconds := int(elapsed / time.Second)
	return fmt.Sprintf(
		"Extracting check payees from %s\n\n[%s] Reading statement page images with model %s\n    Elapsed %02d:%02d\n\nThe configured endpoint receives statement page images. Suggestions remain editable and no journal entries will be written.",
		name, frame, model, totalSeconds/60, totalSeconds%60,
	)
}

func (ui *terminal) statementList() {
	back := ui.menu
	destination := "Menu"
	if ui.statementBack != nil {
		back = ui.statementBack
		destination = "Statements"
	}
	statuses, err := ui.books.StatementStatuses(ui.statement)
	if err != nil {
		ui.message(" Statement review failed ", err.Error(), back)
		return
	}
	checkpoint, err := ui.books.loadCheckpoint(ui.statement)
	if err != nil {
		ui.message(" Statement review failed ", err.Error(), back)
		return
	}
	table := themedTable().SetSelectable(true, false).SetFixed(1, 0).SetEvaluateAllRows(true)
	const (
		stateCol = iota
		dateCol
		amountCol
		payeeCol
		accountCol
	)
	put := func(r, col int, text string) *tview.TableCell {
		cell := tview.NewTableCell(tview.Escape(text))
		switch col {
		case amountCol:
			cell.SetAlign(tview.AlignRight)
		case payeeCol:
			cell.SetMaxWidth(32)
		case accountCol:
			cell.SetExpansion(1)
		}
		table.SetCell(r, col, cell)
		return cell
	}
	for col, heading := range []string{"Status", "Date", "Amount (USD)", "Payee", "Account"} {
		put(0, col, heading).SetAttributes(tcell.AttrBold).SetSelectable(false)
	}
	notes := make(map[int]string)
	controls := []string{"Enter Open row"}
	recorded := 0
	for index, row := range ui.statement.Rows {
		status := statuses[index]
		label := "PENDING"
		color := tuiHighlight
		if status.Recorded {
			label = "RECORDED"
			color = tcell.ColorLightGreen
			recorded++
		} else if status.PossibleMatch {
			label = "POSSIBLE MATCH"
			color = tcell.ColorLightSalmon
		}
		if checkpoint != nil {
			label = "RECONCILED"
			color = tuiAccent
		}
		r := index + 1
		payee := ui.books.canonicalDescription(row.Description)
		account := ""
		if status.Recorded {
			payee = status.RecordedPayee
			account = status.RecordedCounteraccount
			if account == "" {
				account = "(Split)"
			}
		} else if checkpoint == nil {
			if status.CheckPayeeEvidence != "" {
				payee = status.CheckPayeeEvidence
			} else if statementRowIsCheck(row) && !statementAccountHasIdentity(payee) {
				payee = "Check"
			}
			notes[r] = status.QuickBooksEvidence
			switch {
			case len(status.rulePostings) > 1:
				account = "(Split)"
			case len(status.rulePostings) == 1:
				account = status.rulePostings[0].Account
			case status.RegisterAccount != "":
				account = status.RegisterAccount
			case status.checkRule:
				account = "Review allocation"
			case status.Suggestion != "":
				account = status.Suggestion
				notes[r] = strings.TrimSpace(notes[r] + "  Account learned from history.")
			default:
				account = status.AIAccountEvidence
			}
			if ui.statement.checkPayees[index].MemoOmitted {
				notes[r] = strings.TrimSpace(notes[r] + "  Memo omitted.")
			}
		}
		stateCell := put(r, stateCol, label).SetAttributes(tcell.AttrBold)
		if os.Getenv("NO_COLOR") == "" {
			stateCell.SetTextColor(color)
		}
		put(r, dateCol, row.Date)
		put(r, amountCol, formatCents(row.Cents))
		put(r, payeeCol, payee)
		put(r, accountCol, account)
	}
	shortcuts := map[rune]func(){'q': back}
	addShortcut := func(key rune, label string, run func()) {
		shortcuts[key] = run
		controls = append(controls, string(key)+" "+label)
	}
	// When a statement is complete, Enter still offers the next step. Keep
	// that button separate from the bank rows and let Tab return to them.
	var next *tview.Button
	var warning string
	if checkpoint == nil && recorded == len(statuses) {
		if _, err := ui.books.Reconciliation(ui.statement); err != nil {
			warning = "Reconciliation blocked: " + err.Error()
			next = themedButton("Reconciliation blocked - details").SetSelectedFunc(func() {
				ui.message(" Cannot begin reconciliation ", err.Error(), ui.statementList)
			})
		} else {
			next = themedButton("Reconcile statement").SetSelectedFunc(ui.reconciliation)
			addShortcut('r', "Reconcile", ui.reconciliation)
		}
	}
	if ui.queue != nil && checkpoint != nil {
		label := "Next statement"
		if ui.queue.position == ui.queue.total {
			label = "Exit statement batch"
		}
		advance := func() {
			ui.queue.advance = true
			ui.app.Stop()
		}
		next = themedButton(label).SetSelectedFunc(advance)
		addShortcut('n', label, advance)
	}
	if checkpoint != nil {
		addShortcut('u', "Reopen",
			func() {
				modal := themedModal().
					SetText("Reopen this reconciliation?\n\nIts recorded entries will remain in the journal and become editable. Any later finished reconciliation for the same bank account will also be reopened.").
					AddButtons([]string{"Cancel", "Reopen"})
				modal.SetDoneFunc(func(index int, _ string) {
					if index != 1 {
						ui.statementList()
						return
					}
					reopened, err := ui.books.ReopenReconciliation(ui.statement)
					if err != nil {
						ui.message(" Cannot reopen reconciliation ", err.Error(), ui.statementList)
						return
					}
					message := "Removed the Finish checkpoint. Recorded entries remain unchanged and editable."
					if len(reopened) > 1 {
						message = fmt.Sprintf(
							"Reopened %d dependent reconciliations. Recorded entries remain unchanged and editable.",
							len(reopened),
						)
					}
					ui.message(" Reconciliation reopened ", message, ui.statementList)
				})
				ui.app.SetRoot(modal, true).SetFocus(modal)
			},
		)
	}
	if checkpoint == nil && recorded < len(statuses) && ui.books.statementAccountAIConfigured() {
		addShortcut('a', "Refresh suggestions", func() {
			modal := themedModal().
				SetText("Re-run check payee recognition and account suggestions?\n\nThis sends statement images and relevant journal examples to the configured model. Saved transactions and original statement data will not change.").
				AddButtons([]string{"Cancel", "Re-run"})
			modal.SetDoneFunc(func(index int, _ string) {
				if index == 1 {
					ui.refreshStatementSuggestions()
				} else {
					ui.statementList()
				}
			})
			ui.app.SetRoot(modal, true).SetFocus(modal)
		})
	}
	addShortcut('i', "Notices", func() {
		period := "Statement dates unavailable"
		if ui.statement.Period != nil {
			period = ui.statement.Period.Start + " to " + ui.statement.Period.End
		}
		message := "Statement period: " + period + "\nSource PDF: " + ui.statement.Source + "\n\n" + strings.Join(ui.statement.Warnings, "\n") +
			"\n\nCompare extracted rows with the PDF. Matching opening/closing balances alone does not establish completeness or reconciliation."
		ui.message(" Statement source ", message, ui.statementList)
	})
	controls = append(controls, "Esc Back")
	state := fmt.Sprintf("%d/%d recorded", recorded, len(statuses))
	if checkpoint != nil {
		state = "RECONCILED - read-only"
	}
	table.SetBorder(true).SetTitle(fmt.Sprintf(" Bank statement | %s | %d notices (i) ", state, len(ui.statement.Warnings)))
	table.SetSelectedFunc(func(r, _ int) {
		if r >= 1 && r <= len(ui.statement.Rows) {
			ui.statementOpen(r - 1)
		}
	})
	capture := func(event *tcell.EventKey) *tcell.EventKey {
		if next != nil && (event.Key() == tcell.KeyTab || event.Key() == tcell.KeyBacktab) {
			if next.HasFocus() {
				ui.app.SetFocus(table)
			} else {
				ui.app.SetFocus(next)
			}
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			back()
			return nil
		}
		if run := shortcuts[event.Rune()]; event.Key() == tcell.KeyRune && run != nil {
			run()
			return nil
		}
		return event
	}
	table.SetInputCapture(capture)
	title := "Bank statement review"
	if ui.statement.Period != nil {
		title += " | " + ui.statement.Period.Start + " to " + ui.statement.Period.End
	}
	if ui.queue != nil {
		title = fmt.Sprintf("Statement %d/%d | %s", ui.queue.position, ui.queue.total, ui.queue.path)
	}
	table.SetBackgroundColor(tuiBackground)
	body := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(table, 0, 1, next == nil)
	note := tview.NewTextView().SetWordWrap(true)
	note.SetBackgroundColor(tuiBackground)
	body.AddItem(note, 0, 0, false)
	updateNote := func(row, _ int) {
		text := notes[row]
		if warning != "" {
			text = warning
		}
		note.SetText(text).ScrollToBeginning()
		height := 0
		if text != "" {
			height = 2
		}
		body.ResizeItem(note, height, 0)
	}
	table.SetSelectionChangedFunc(updateNote).Select(1, 0)
	updateNote(1, 0)
	if next != nil {
		next.SetInputCapture(capture)
		body.AddItem(next, 1, 0, true)
		controls[0] = "Enter Select | Tab Rows/action"
	}
	ui.screen(title, body, strings.Join(controls, " | ")+"\nq Back to "+destination)
}

func (ui *terminal) statementNext(previous int) {
	statuses, err := ui.books.StatementStatuses(ui.statement)
	if err != nil {
		ui.message(" Statement review failed ", err.Error(), ui.menu)
		return
	}
	for offset := 1; offset <= len(statuses); offset++ {
		index := (previous + offset) % len(statuses)
		if !statuses[index].Recorded {
			ui.statementOpen(index)
			return
		}
	}
	ui.statementList()
}

func (ui *terminal) statementOpen(index int) {
	checkpoint, err := ui.books.loadCheckpoint(ui.statement)
	if err != nil {
		ui.message(" Cannot open statement row ", err.Error(), ui.statementList)
		return
	}
	if checkpoint != nil {
		ui.message(" Reconciled transaction ", fmt.Sprintf(
			"This transaction is read-only because statement %s to %s was finished at %s.",
			checkpoint.Period.Start, checkpoint.Period.End, checkpoint.FinishedAt), ui.statementList)
		return
	}
	statuses, err := ui.books.StatementStatuses(ui.statement)
	if err != nil {
		ui.message(" Statement review failed ", err.Error(), ui.statementList)
		return
	}
	if statuses[index].Recorded {
		draft, entry, err := ui.books.EditStatementDraft(ui.statement, index)
		if err != nil {
			ui.message(" Cannot revise recorded row ", err.Error(), ui.statementList)
			return
		}
		focus := 5
		for index, posting := range entry.Postings {
			if posting.Account != ui.statement.BankAccount {
				focus = 5 + 2*index
				break
			}
		}
		ui.entryForm(draft, entry, ui.statementList, focus)
		return
	}
	open := func() {
		draft, entry, err := ui.books.StatementDraft(ui.statement, index)
		if err != nil {
			ui.message(" Cannot start statement row ", err.Error(), ui.statementList)
			return
		}
		ui.entryForm(draft, entry, ui.statementList, 7)
	}
	if statuses[index].PossibleMatch {
		modal := themedModal().SetText("The journal already has a bank posting with this date and amount. It may be this transaction. Check the existing entry before recording another. Back leaves this row pending.").
			AddButtons([]string{"Back", "Record separate transaction"})
		modal.SetDoneFunc(func(index int, _ string) {
			if index == 1 {
				open()
			} else {
				ui.statementList()
			}
		})
		ui.app.SetRoot(modal, true).SetFocus(modal)
		return
	}
	open()
}

func (ui *terminal) refreshStatementSuggestions() {
	statement := ui.statement
	prepared := *statement
	status := progressPanel().SetText(
		"Re-reading check images, then refreshing account suggestions for unmatched rows.\n\nNo journal entries or original statement data will be changed.")
	ui.screen("Re-run AI suggestions", status, "")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()
		err := ui.books.RefreshStatementSuggestions(ctx, &prepared, nil)
		ui.app.QueueUpdateDraw(func() {
			statement.checkPayees = prepared.checkPayees
			statement.checkPayeesLoaded = prepared.checkPayeesLoaded
			statement.accountSuggestions = prepared.accountSuggestions
			statement.accountSuggestionsLoaded = prepared.accountSuggestionsLoaded
			if err != nil {
				if ui.showStatementAccountConflict(err, statement, ui.statementList) {
					return
				}
				ui.message(" AI refresh failed ", err.Error()+"\n\nCheck payees may have refreshed before account inference failed. Saved transactions are unchanged.", ui.statementList)
				return
			}
			ui.statementList()
		})
	}()
}

func (ui *terminal) showStatementAccountConflict(err error, statement *Statement, back func()) bool {
	var conflict *statementAccountConflict
	if !errors.As(err, &conflict) {
		return false
	}
	view := tview.NewTextView().SetWordWrap(true).SetText(err.Error() +
		"\n\nNo account defaults were applied. Check the invoice or receipt and choose the account or split for this payment.")
	view.SetBorder(true).SetTitle(" Journal evidence ")
	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			back()
			// The browser callback establishes the statement context. Don't bypass
			// an error opening the statement, or its normal duplicate/lock checks.
			if _, ok := ui.app.GetFocus().(*tview.Table); ok && ui.statement == statement {
				ui.statementOpen(conflict.row - 1)
			}
		case tcell.KeyEscape:
			back()
		default:
			return event
		}
		return nil
	})
	ui.screen("Choose an account", view, fmt.Sprintf("Enter Review row %d | Esc Statement | PgUp/PgDn Scroll", conflict.row))
	return true
}

func (ui *terminal) prepareStatementAccounts(statement *Statement, open func()) {
	if statement.accountSuggestionsLoaded || !ui.books.statementAccountAIConfigured() {
		open()
		return
	}
	checkpoint, err := ui.books.loadCheckpoint(statement)
	if err != nil {
		ui.message(" Cannot open statement ", err.Error(), ui.menu)
		return
	}
	if checkpoint != nil {
		open()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	cancelled := false
	status := progressPanel().SetText("Matching statement rows to accounts...\nModel input: bank rows and journal examples.")
	status.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			cancelled = true
			cancel()
			open()
			return nil
		}
		return event
	})
	ui.screen("AI account suggestions", status, "Esc Skip suggestions\nModel: "+ui.books.Config.Statement.Model+
		"\n\nSent to the model:\n  Unmatched rows\n  Declared payees and accounts\n  Same-bank journal examples with the same debit or credit direction"+
		"\n\nSuggestions are saved with the statement. No journal entries are written.")
	prepared := *statement
	go func() {
		defer cancel()
		err := ui.books.EnsureStatementAccountSuggestions(ctx, &prepared)
		ui.app.QueueUpdateDraw(func() {
			if cancelled {
				return
			}
			if err != nil {
				if ui.showStatementAccountConflict(err, statement, open) {
					return
				}
				ui.message(" AI account suggestions failed ", err.Error()+"\n\nNo AI account defaults were applied. Continue to review the statement manually.", open)
				return
			}
			statement.accountSuggestions = prepared.accountSuggestions
			statement.accountSuggestionsLoaded = prepared.accountSuggestionsLoaded
			open()
		})
	}()
}
