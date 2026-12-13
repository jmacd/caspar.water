package wat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

func TestBankStatementsMenuResumesRecordedRows(t *testing.T) {
	styles := tview.Styles
	applyTUITheme()
	t.Cleanup(func() { tview.Styles = styles })
	books, statement, pdf := statementFixture(t)
	draft, entry, err := books.StatementDraft(statement, 0)
	require.NoError(t, err)
	entry.Postings[1].Account = "Equity:218.000:Owner"
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	journal := bankJournal(t, books, statement.BankAccount)
	saved := read(t, journal)
	require.NoError(t, os.Remove(pdf), "the original import path is no longer needed")
	ui := &terminal{app: tview.NewApplication(), books: books}
	press := func(key tcell.Key, r rune) {
		t.Helper()
		list, ok := ui.app.GetFocus().(*tview.List)
		require.True(t, ok)
		list.InputHandler()(tcell.NewEventKey(key, r, tcell.ModNone), func(tview.Primitive) {})
	}
	ui.menu()
	press(tcell.KeyRune, '1')
	list := ui.app.GetFocus().(*tview.List)
	require.Equal(t, 2, list.GetItemCount())
	label, source := list.GetItemText(0)
	require.Contains(t, label, "2021-04-01 to 2021-05-31")
	require.NotContains(t, label, "2021-05-05", "last transaction date is not the statement end date")
	require.Contains(t, label, "1/3 RECORDED")
	require.Contains(t, label, "Checking")
	require.NotContains(t, label, statement.BankAccount)
	require.Empty(t, source)
	press(tcell.KeyEnter, 0)
	require.Equal(t, statement, ui.statement)
	list = ui.app.GetFocus().(*tview.List)
	label, hint := list.GetItemText(0)
	require.Contains(t, label, "RECORDED")
	require.Empty(t, hint, "recorded rows don't repeat keyboard instructions")
	label, _ = list.GetItemText(1)
	require.Contains(t, label, "PENDING")
	press(tcell.KeyEnter, 0)
	account, ok := ui.app.GetFocus().(*tview.InputField)
	require.True(t, ok, "recorded rows must reopen in the existing revision form")
	require.Equal(t, "Equity:218.000:Owner", account.GetText())
	ui.entryBack()
	press(tcell.KeyEscape, 0)
	require.Nil(t, ui.statement, "return from the browser must restore the previous active statement")
	press(tcell.KeyEscape, 0)
	list = ui.app.GetFocus().(*tview.List)
	label, _ = list.GetItemText(0)
	require.Equal(t, "Bank statements", label)
	require.Equal(t, saved, read(t, journal), "opening and navigating must not duplicate entries")
}

func TestBankStatementsDoesNotInventMissingPeriod(t *testing.T) {
	books, statement, _ := statementFixture(t)
	legacy := strings.Replace(statementJSON, ` "wat_statement_period":{"start":"2021-04-01","end":"2021-05-31"},`, "", 1)
	require.NoError(t, os.WriteFile(filepath.Join(books.Config.root, filepath.Dir(statement.Source), "extracted.json"), []byte(legacy), 0600))
	ui := &terminal{app: tview.NewApplication(), books: books}
	ui.bankStatements()
	label, _ := ui.app.GetFocus().(*tview.List).GetItemText(0)
	require.Contains(t, label, "Statement dates unavailable")
	require.NotContains(t, label, "2021-04-01")
	require.NotContains(t, label, "2021-05-05")
}

func TestBankStatementsListsExtractedBeforeReadyStatements(t *testing.T) {
	books, _, _ := statementFixture(t)
	inbox := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "pending.pdf"), []byte("%PDF-1.7\npending\n"), 0600))
	require.NoError(t, books.ImportStatementInbox(inbox, nil))

	ui := &terminal{app: tview.NewApplication(), books: books}
	ui.bankStatements()
	list := ui.app.GetFocus().(*tview.List)
	require.Contains(t, list.GetTitle(), "0 reconciled | 1 unfinished | 1 ready")
	extracted, _ := list.GetItemText(0)
	ready, _ := list.GetItemText(1)
	require.Contains(t, extracted, "0/3 RECORDED")
	require.Contains(t, ready, "READY")
}

func TestBankStatementsBrowserPreservesActiveBatch(t *testing.T) {
	books, statement, _ := statementFixture(t)
	for index := range statement.Rows {
		draft, entry, err := books.StatementDraft(statement, index)
		require.NoError(t, err)
		entry.Postings[1].Account = "Equity:218.000:Owner"
		_, err = draft.Preview(entry)
		require.NoError(t, err)
		_, err = draft.Save()
		require.NoError(t, err)
	}
	queue := &statementQueue{position: 1, total: 2, path: "first.pdf"}
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement, queue: queue}
	ui.bankStatements()
	ui.app.GetFocus().(*tview.List).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	require.Nil(t, ui.queue, "a cached review must not advance a command-line batch")
	list := ui.app.GetFocus().(*tview.List)
	require.Equal(t, len(statement.Rows)+3, list.GetItemCount())
	label, _ := list.GetItemText(len(statement.Rows) + 2)
	require.Equal(t, "Back to statements", label)
	list.InputHandler()(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), func(tview.Primitive) {})
	require.Same(t, statement, ui.statement)
	require.Same(t, queue, ui.queue)
	require.Nil(t, ui.statementBack)
	require.False(t, queue.advance)
	ui.menu()
	ui.app.GetFocus().(*tview.List).InputHandler()(tcell.NewEventKey(tcell.KeyRune, '6', tcell.ModNone), func(tview.Primitive) {})
	list = ui.app.GetFocus().(*tview.List)
	label, _ = list.GetItemText(len(statement.Rows))
	require.Equal(t, "Reconcile statement", label)
}

func TestStatementListShowsRegisterDefault(t *testing.T) {
	books, statement, _ := statementFixture(t)
	writeStatementRegister(t, books,
		"4/5/2021,Expense,44,Electric Company,April power,Utilities,12.34,,87.66\n",
	)
	require.NoError(t, books.saveQuickBooksMappings([]quickBooksAccountMapping{{
		Label: "Utilities", Account: "Expense:615.000:Utility",
	}}))
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement}
	ui.statementList()
	list := ui.app.GetFocus().(*tview.List)
	_, hint := list.GetItemText(1)
	require.Contains(t, hint, "QuickBooks: exact match")
	require.Contains(t, hint, "Expense:615.000:Utility")
	list.SetCurrentItem(1)
	list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	account, ok := ui.app.GetFocus().(*tview.InputField)
	require.True(t, ok)
	require.Equal(t, "Expense:615.000:Utility", account.GetText())
}

func TestBankStatementsMenuEmptyAndInvalidCache(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		books, _ := fixture(t, "")
		ui := &terminal{app: tview.NewApplication(), books: books}
		ui.menu()
		ui.app.GetFocus().(*tview.List).InputHandler()(tcell.NewEventKey(tcell.KeyRune, '1', tcell.ModNone), func(tview.Primitive) {})
		button, ok := ui.app.GetFocus().(*tview.Button)
		require.True(t, ok)
		require.Equal(t, "OK", button.GetLabel())
	})
	t.Run("invalid", func(t *testing.T) {
		books, _, _ := statementFixture(t)
		books.Config.Sources = books.Config.ManualJournal
		ui := &terminal{app: tview.NewApplication(), books: books}
		ui.bankStatements()
		button, ok := ui.app.GetFocus().(*tview.Button)
		require.True(t, ok, "cache errors must be shown rather than silently skipped")
		require.Equal(t, "OK", button.GetLabel())
	})
}

func TestBankStatementsShowsPendingInboxPDFsWithoutExtracting(t *testing.T) {
	books, root := fixture(t, "")
	inbox := filepath.Join(root, "inbox")
	require.NoError(t, os.Mkdir(inbox, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "2021-12.pdf"), []byte("%PDF-1.7\nDecember\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "2022-01.pdf"), []byte("%PDF-1.7\nJanuary\n"), 0600))
	require.NoError(t, books.ImportStatementInbox(inbox, nil))

	ui := &terminal{app: tview.NewApplication(), books: books}
	ui.bankStatements()
	list := ui.app.GetFocus().(*tview.List)
	require.Equal(t, 3, list.GetItemCount())
	for index, name := range []string{"2021-12.pdf", "2022-01.pdf"} {
		label, hint := list.GetItemText(index)
		require.Contains(t, label, "READY")
		require.Contains(t, label, name)
		require.Empty(t, hint)
	}
	pending, err := books.PendingStatements()
	require.NoError(t, err)
	require.Len(t, pending, 2)
}

func TestStatementExtractionStatusShowsProgress(t *testing.T) {
	status := statementExtractionStatus("2022-01.pdf", "azure/gpt-5-mini", "/", 83*time.Second)
	require.Contains(t, status, "Extracting 2022-01.pdf")
	require.Contains(t, status, "[/]")
	require.Contains(t, status, "azure/gpt-5-mini")
	require.Contains(t, status, "Elapsed 01:23")
	require.Contains(t, status, "statement text")
	require.Contains(t, status, "when check rows are present")
	require.Contains(t, status, "No journal entries will be written")

	status = statementPayeeExtractionStatus("2022-01.pdf", "azure/gpt-5-mini", "-", 62*time.Second)
	require.Contains(t, status, "Extracting check payees from 2022-01.pdf")
	require.Contains(t, status, "statement page images")
	require.Contains(t, status, "Suggestions remain editable")
}

func TestFinishedStatementIsReadOnlyInStatementMenus(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	require.NoError(t, books.FinishReconciliation(statement))
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement}
	ui.statementList()
	list := ui.app.GetFocus().(*tview.List)
	require.Equal(t, len(statement.Rows)+3, list.GetItemCount(), "finished statements offer Reopen but no edit actions")
	for index := range statement.Rows {
		label, hint := list.GetItemText(index)
		require.Contains(t, label, "RECONCILED")
		require.Empty(t, hint)
	}
	require.Contains(t, list.GetTitle(), "read-only")
	label, hint := list.GetItemText(len(statement.Rows))
	require.Equal(t, "Reopen reconciliation", label)
	require.Contains(t, hint, "recorded entries remain")
	list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	button, ok := ui.app.GetFocus().(*tview.Button)
	require.True(t, ok)
	require.Equal(t, "OK", button.GetLabel(), "opening a finished row explains its lock instead of editing")

	ui.bankStatements()
	list = ui.app.GetFocus().(*tview.List)
	label, hint = list.GetItemText(0)
	require.Contains(t, label, "RECONCILED")
	require.Empty(t, hint)
}

func TestReconciliationScreenOffersFinishAtZeroDifference(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement}
	ui.reconciliation()
	list, ok := ui.app.GetFocus().(*tview.List)
	require.True(t, ok)
	require.Equal(t, 2, list.GetItemCount())
	label, hint := list.GetItemText(0)
	require.Equal(t, "Finish reconciliation", label)
	require.Contains(t, hint, "Persist checkpoint")
}

func TestReconciliationScreenDoesNotOpenTransactionEditor(t *testing.T) {
	books, statement, _ := statementFixture(t)
	saveBankEntry(t, books, "2021-04-10", "Unexplained check", "25.00")
	recordStatement(t, books, statement)
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement}
	ui.reconciliation()
	list, ok := ui.app.GetFocus().(*tview.List)
	require.True(t, ok)
	label, hint := list.GetItemText(0)
	require.Contains(t, label, "UNEXPLAINED")
	require.Contains(t, hint, "Review or edit it from the journal")
	list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	require.Same(t, list, ui.app.GetFocus(), "Enter must not open a reconciliation transaction or editor")
}

func TestStatementPageShowsBlockedReconciliationForOpeningMismatch(t *testing.T) {
	books, statement, _ := statementFixture(t)
	saveBankEntry(t, books, "2021-03-31", "Preexisting mistake", "25.00")
	recordStatement(t, books, statement)
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement}
	ui.statementList()
	list := ui.app.GetFocus().(*tview.List)
	label, hint := list.GetItemText(len(statement.Rows))
	require.Equal(t, "Reconciliation blocked", label)
	require.Contains(t, hint, "book opening balance -25.00")
	require.NotContains(t, hint, "outstanding")
	list.InputHandler()(tcell.NewEventKey(tcell.KeyRune, 'r', tcell.ModNone), func(tview.Primitive) {})
	require.Same(t, list, ui.app.GetFocus(), "blocked reconciliation has no r shortcut")
}

func TestStatementTerminalSaveAndLearnNext(t *testing.T) {
	books, statement, _ := statementFixture(t)
	app := tview.NewApplication()
	screen := tcell.NewSimulationScreen("UTF-8")
	app.SetScreen(screen)
	screen.SetSize(120, 40)
	ui := &terminal{app: app, books: books, statement: statement}
	frames := make(chan string, 100)
	app.SetAfterDrawFunc(func(_ tcell.Screen) {
		var text strings.Builder
		for y := 0; y < 40; y++ {
			for x := 0; x < 120; x++ {
				r, _, _, _ := screen.GetContent(x, y)
				text.WriteRune(r)
			}
			text.WriteByte('\n')
		}
		frames <- text.String()
	})
	ui.statementOpen(1)
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	t.Cleanup(app.Stop)
	next := func() string {
		t.Helper()
		select {
		case frame := <-frames:
			return frame
		case err := <-done:
			t.Fatalf("terminal exited: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("terminal did not draw")
		}
		return ""
	}
	key := func(k tcell.Key, r rune) string {
		app.QueueEvent(tcell.NewEventKey(k, r, tcell.ModNone))
		return next()
	}
	require.Contains(t, next(), "Statement row 2/3")
	focused, ok := app.GetFocus().(*tview.InputField)
	require.True(t, ok)
	require.Empty(t, focused.GetText(), "start directly in the counteraccount")
	for _, r := range "power" {
		key(tcell.KeyRune, r)
	}
	key(tcell.KeyEnter, 0)
	require.Contains(t, key(tcell.KeyF2, 0), "Transaction saved and validated")
	journal := bankJournal(t, books, statement.BankAccount)
	saved := read(t, journal)
	require.Contains(t, saved, "; bank-row: "+statement.key(1))
	require.Contains(t, saved, "Bank:131.200:Checking  $-12.34")
	require.Contains(t, key(tcell.KeyEnter, 0), "Statement row 3/3")
	focused, ok = app.GetFocus().(*tview.InputField)
	require.True(t, ok)
	require.Equal(t, "Expense:615.000:Utility", focused.GetText(), "next statement row learns the just-saved category")
	require.Contains(t, key(tcell.KeyEscape, 0), "Press Esc again to discard")
	require.Contains(t, key(tcell.KeyEscape, 0), "1/3 recorded")
	require.Equal(t, saved, read(t, journal), "deferring the next row must not post it")
	key(tcell.KeyDown, 0)
	require.Contains(t, key(tcell.KeyEnter, 0), "Revise working transaction")
	focused, ok = app.GetFocus().(*tview.InputField)
	require.True(t, ok)
	require.Equal(t, "Expense:615.000:Utility", focused.GetText())
	key(tcell.KeyCtrlU, 0)
	for _, r := range "Income:421.000:Misc" {
		key(tcell.KeyRune, r)
	}
	require.Contains(t, key(tcell.KeyF2, 0), "Transaction saved and validated")
	require.Contains(t, key(tcell.KeyEnter, 0), "1/3 recorded")
	require.Equal(t, 1, strings.Count(read(t, journal), "; bank-row: "+statement.key(1)))
	statuses, err := books.StatementStatuses(statement)
	require.NoError(t, err)
	require.Equal(t, "Income:421.000:Misc", statuses[2].Suggestion)
	app.Stop()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("terminal did not exit")
	}
}

func TestStatementTerminalAIAccountFallback(t *testing.T) {
	const knownVendor = `{"suggestions":[{"row":3,"account":"Expense:615.000:Utility","example":1,` +
		`"explanation":"PGANDE is PG&E with the payment amount appended."},` +
		`{"row":4,"account":"Expense:615.000:Utility","example":1,"explanation":"Same vendor."}]}`
	for _, test := range []struct {
		name, content, wantText, wantAccount string
		fail, cancel, direct, refresh        bool
	}{
		{
			name:     "suggestion",
			content:  knownVendor,
			wantText: "Expense:615.000:Utility", wantAccount: "Expense:615.000:Utility",
		},
		{
			name: "direct statement", direct: true, content: knownVendor,
			wantText: "Expense:615.000:Utility", wantAccount: "Expense:615.000:Utility",
		},
		{
			name: "explicit refresh", refresh: true, content: knownVendor,
			wantText: "Expense:615.000:Utility", wantAccount: "Expense:615.000:Utility",
		},
		{
			name: "abstention", content: `{"suggestions":[{"row":3,"account":"","example":0,"explanation":"Vendor is ambiguous."},{"row":4,"account":"","example":0,"explanation":"Vendor is ambiguous."}]}`,
			wantText: "no confident account match",
		},
		{name: "failure", fail: true, wantText: "AI account suggestions failed"},
		{name: "cancel", cancel: true, wantText: "Bank statement review"},
	} {
		t.Run(test.name, func(t *testing.T) {
			books, statement := statementAccountFixture(t)
			journal := bankJournal(t, books, statement.BankAccount)
			saved := read(t, journal)
			started, release := make(chan struct{}), make(chan struct{})
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if requests.Add(1) == 1 {
					close(started)
				}
				if test.cancel {
					select {
					case <-request.Context().Done():
					case <-release:
					}
					return
				}
				if test.fail {
					http.Error(writer, "model unavailable", http.StatusServiceUnavailable)
					return
				}
				require.NoError(t, json.NewEncoder(writer).Encode(map[string]any{
					"message": chatMessage{Role: "assistant", Content: test.content},
				}))
			}))
			t.Cleanup(func() {
				close(release)
				server.Close()
			})
			books.Config.Statement = StatementConfig{APIBase: server.URL, Model: "ollama/test-model"}
			app := tview.NewApplication()
			screen := tcell.NewSimulationScreen("UTF-8")
			app.SetScreen(screen)
			screen.SetSize(140, 40)
			ui := &terminal{app: app, books: books, statement: statement}
			frames := make(chan string, 100)
			app.SetAfterDrawFunc(func(_ tcell.Screen) {
				var text strings.Builder
				for y := 0; y < 40; y++ {
					for x := 0; x < 140; x++ {
						r, _, _, _ := screen.GetContent(x, y)
						text.WriteRune(r)
					}
					text.WriteByte('\n')
				}
				select {
				case frames <- text.String():
				default:
				}
			})
			if test.direct {
				ui.prepareStatementAccounts(statement, ui.statementList)
			} else {
				ui.openStatementFromBrowser(statement)
			}
			done := make(chan error, 1)
			go func() { done <- app.Run() }()
			t.Cleanup(func() {
				app.Stop()
				select {
				case err := <-done:
					require.NoError(t, err)
				case <-time.After(5 * time.Second):
					t.Error("terminal did not exit")
				}
			})
			waitFor := func(text string) string {
				t.Helper()
				timer := time.NewTimer(5 * time.Second)
				defer timer.Stop()
				for {
					select {
					case current := <-frames:
						if strings.Contains(current, text) {
							return current
						}
					case <-timer.C:
						t.Fatalf("terminal did not show %q", text)
						return ""
					}
				}
			}
			if test.cancel {
				progress := waitFor("Matching statement rows to accounts")
				require.Contains(t, progress, "Esc Skip suggestions")
				require.NotContains(t, progress, "Declared payees and accounts")
				app.QueueEvent(tcell.NewEventKey(tcell.KeyF1, 0, tcell.ModNone))
				help := waitFor("Declared payees and accounts")
				require.Contains(t, help, books.Config.Statement.Model)
				app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
				waitFor("Matching statement rows to accounts")
				select {
				case <-started:
				case <-time.After(5 * time.Second):
					t.Fatal("model request did not start")
				}
				app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
			}
			current := waitFor(test.wantText)
			if test.wantAccount != "" {
				require.NotContains(t, current, "AI suggestion:")
				require.NotContains(t, current, "PGANDE is PG&E")
			}
			if test.fail {
				require.Contains(t, current, "503")
				app.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
				waitFor("Bank statement review")
			}
			if test.refresh {
				app.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone))
				waitFor("Re-run check payee recognition")
				app.QueueEvent(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone))
				app.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
				waitFor("Re-reading check images")
				waitFor(test.wantText)
			}
			app.QueueUpdate(func() { ui.app.GetFocus().(*tview.List).SetCurrentItem(2) })
			app.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
			editor := waitFor("Statement row 3/4")
			require.NotContains(t, editor, "AI suggestion:")
			if test.wantAccount != "" {
				require.Contains(t, editor, "Account prefilled from history.")
				require.NotContains(t, editor, "PGANDE is PG&E")
				app.QueueEvent(tcell.NewEventKey(tcell.KeyF1, 0, tcell.ModNone))
				waitFor("PGANDE is PG&E")
				app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
				waitFor("Statement row 3/4")
			} else if test.name == "abstention" {
				require.Contains(t, editor, "No history match. Choose an account.")
				require.NotContains(t, editor, "Vendor is ambiguous")
			}
			var focused *tview.InputField
			var account string
			app.QueueUpdate(func() {
				focused, _ = app.GetFocus().(*tview.InputField)
				if focused != nil {
					account = focused.GetText()
				}
			})
			require.NotNil(t, focused)
			require.Equal(t, test.wantAccount, account)
			app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
			waitFor("Press Esc again to discard")
			app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
			waitFor("PENDING")
			app.QueueUpdate(func() { ui.app.GetFocus().(*tview.List).SetCurrentItem(3) })
			app.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
			waitFor("Statement row 4/4")
			app.QueueUpdate(func() {
				account = ui.app.GetFocus().(*tview.InputField).GetText()
			})
			require.Equal(t, test.wantAccount, account)
			expectedRequests := int32(1)
			if test.refresh {
				expectedRequests++
			}
			require.Equal(t, expectedRequests, requests.Load(), "transaction navigation must never perform inference")
			require.Equal(t, saved, read(t, journal), "suggestions, failures and cancellation must never save an entry")
		})
	}
}

func TestStatementTerminalAIAccountPreservesExistingDefault(t *testing.T) {
	books, statement := statementAccountFixture(t)
	statement.Rows[2].Description = statement.Rows[1].Description
	statement.accountSuggestions = map[int]statementAccountSuggestion{
		2: {Account: "Equity:218.000:Owner", Explanation: "Older cached guess."},
	}
	books.Config.Statement = StatementConfig{APIBase: "http://invalid.test", Model: "ollama/test"}
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement}
	ui.statementOpen(2)
	input, ok := ui.app.GetFocus().(*tview.InputField)
	require.True(t, ok, "a learned default must open directly without calling the model")
	require.Equal(t, "Expense:615.000:Utility", input.GetText())
}

func TestStatementBatchAdvanceRequiresRecordedRows(t *testing.T) {
	books, statement, _ := statementFixture(t)
	queue := &statementQueue{position: 1, total: 2, path: "2021-01.pdf"}
	ui := &terminal{app: tview.NewApplication(), books: books, statement: statement, queue: queue}
	ui.statementList()
	list, ok := ui.app.GetFocus().(*tview.List)
	require.True(t, ok)
	require.Equal(t, len(statement.Rows)+2, list.GetItemCount(), "pending rows must not offer Next")
	list.InputHandler()(tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone), func(tview.Primitive) {})
	require.False(t, queue.advance)
	for index := range statement.Rows {
		draft, entry, err := books.StatementDraft(statement, index)
		require.NoError(t, err)
		entry.Postings[1].Account = "Equity:218.000:Owner"
		_, err = draft.Preview(entry)
		require.NoError(t, err)
		_, err = draft.Save()
		require.NoError(t, err)
	}
	ui.statementList()
	list = ui.app.GetFocus().(*tview.List)
	label, _ := list.GetItemText(len(statement.Rows))
	require.Equal(t, "Reconcile statement", label)
	require.Equal(t, len(statement.Rows), list.GetCurrentItem(), "offer advancement directly after recording the final row")
	ui.menu()
	ui.app.GetFocus().(*tview.List).InputHandler()(tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone), func(tview.Primitive) {})
	require.False(t, queue.advance, "Quit must end the batch, not load the next file")
	require.NoError(t, books.FinishReconciliation(statement))
	ui.statementList()
	list = ui.app.GetFocus().(*tview.List)
	label, _ = list.GetItemText(len(statement.Rows))
	require.Equal(t, "Next statement", label)
	list.InputHandler()(tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone), func(tview.Primitive) {})
	require.True(t, queue.advance)
	queue.advance = false
	queue.position = queue.total
	ui.statementList()
	list = ui.app.GetFocus().(*tview.List)
	label, _ = list.GetItemText(len(statement.Rows))
	require.Equal(t, "Exit statement batch", label)
	list.InputHandler()(tcell.NewEventKey(tcell.KeyRune, 'n', tcell.ModNone), func(tview.Primitive) {})
	require.True(t, queue.advance)
}
