package wat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func recordStatement(t *testing.T, books *Books, statement *Statement) {
	t.Helper()
	declareTestPayees(t, books, "OPENING DEPOSIT", "POWER CO")
	for index := range statement.Rows {
		draft, entry, err := books.StatementDraft(statement, index)
		require.NoError(t, err)
		entry.Postings[1].Account = "Equity:218.000:Owner"
		_, err = draft.Preview(entry)
		require.NoError(t, err)
		_, err = draft.Save()
		require.NoError(t, err)
	}
}

func saveBankEntry(t *testing.T, books *Books, date, description, amount string) string {
	t.Helper()
	declareTestPayees(t, books, description)
	draft, err := books.NewDraft()
	require.NoError(t, err)
	entry := Entry{
		Date: date, Payee: description,
		Postings: []Posting{
			{Account: "Equity:218.000:Owner", Amount: amount},
			{Account: "Bank:131.200:Checking", Amount: "-" + amount},
		},
	}
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	return draft.id
}

func TestFinishReconciliationLocksTransactions(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	value, err := books.Reconciliation(statement)
	require.NoError(t, err)
	require.Equal(t, len(statement.Rows), value.RowsRecorded)
	require.Equal(t, int64(0), value.BookOpening)
	require.Equal(t, int64(10000), value.StatementCredits)
	require.Equal(t, int64(3234), value.StatementDebits)
	require.Equal(t, int64(10000), value.BookCredits)
	require.Equal(t, int64(3234), value.BookDebits)
	require.Equal(t, int64(6766), value.BookClosing)
	require.Equal(t, int64(6766), value.AdjustedStatement)
	require.Zero(t, value.Difference)
	require.Empty(t, value.Items)

	require.NoError(t, books.FinishReconciliation(statement))
	path := books.reconciliationPath(statement.Hash, "reconciliation.json")
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	require.NoFileExists(t, books.reconciliationPath(statement.Hash, "reconciliation-work.json"))
	finished, err := books.Reconciliation(statement)
	require.NoError(t, err)
	require.NotNil(t, finished.Checkpoint)
	require.Len(t, finished.Checkpoint.Transactions, len(statement.Rows))
	require.Empty(t, finished.Checkpoint.Outstanding)
	require.ErrorContains(t, books.FinishReconciliation(statement), "already finished")

	entries, err := books.JournalEntries()
	require.NoError(t, err)
	require.Len(t, entries, len(statement.Rows))
	for _, entry := range entries {
		require.Contains(t, entry.ReadOnly, "Locked by finished bank reconciliation")
		_, _, err := books.EditDraft(entry.ID)
		require.ErrorContains(t, err, "locked by finished bank reconciliation")
	}
	_, _, err = books.EditStatementDraft(statement, 0)
	require.ErrorContains(t, err, "locked by finished bank reconciliation")
	require.NoError(t, books.verifyReconciliations())

	journalPath := bankJournal(t, books, statement.BankAccount)
	journal := read(t, journalPath)
	require.NoError(t, os.WriteFile(journalPath,
		[]byte(strings.Replace(journal, "OPENING DEPOSIT", "Changed deposit", 1)), 0600))
	require.ErrorContains(t, books.verifyReconciliations(), "changed after Finish")
	_, err = Open(books.Config)
	require.ErrorContains(t, err, "verify reconciliations")
}

func TestReopenReconciliationUnlocksTransactions(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	require.NoError(t, books.FinishReconciliation(statement))

	reopened, err := books.ReopenReconciliation(statement)
	require.NoError(t, err)
	require.Len(t, reopened, 1)
	require.NoFileExists(t, books.reconciliationPath(statement.Hash, "reconciliation.json"))
	statuses, err := books.StatementStatuses(statement)
	require.NoError(t, err)
	for _, status := range statuses {
		require.True(t, status.Recorded, "reopening must not remove recorded journal entries")
	}
	entries, err := books.JournalEntries()
	require.NoError(t, err)
	_, _, err = books.EditDraft(entries[0].ID)
	require.NoError(t, err, "reopened transactions must become editable")
	reconciliation, err := books.Reconciliation(statement)
	require.NoError(t, err)
	require.Nil(t, reconciliation.Checkpoint)
	require.NoError(t, books.FinishReconciliation(statement), "a reopened statement can be finished again")
}

func TestRecoveryReopenCascadesAfterChangedTransaction(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	require.NoError(t, books.FinishReconciliation(statement))
	checkpoint, err := books.loadCheckpoint(statement)
	require.NoError(t, err)
	selector := checkpoint.Transactions[0].ID

	root := books.Config.root
	laterPDF := filepath.Join(root, "later.pdf")
	laterJSON := filepath.Join(root, "later.json")
	laterData := strings.NewReplacer(
		"2021-04-", "2021-06-",
		"2021-05-", "2021-07-",
		`"opening_balance":"0.00"`, `"opening_balance":"67.66"`,
		`"closing_balance":"67.66"`, `"closing_balance":"135.32"`,
	).Replace(statementJSON)
	require.NoError(t, os.WriteFile(laterPDF, []byte("%PDF-1.7\nlater statement\n"), 0600))
	require.NoError(t, os.WriteFile(laterJSON, []byte(laterData), 0600))
	later, err := books.LoadStatement(laterPDF, StatementOptions{Extraction: laterJSON}, nil)
	require.NoError(t, err)
	recordStatement(t, books, later)
	require.NoError(t, books.FinishReconciliation(later))

	journalPath := bankJournal(t, books, statement.BankAccount)
	journal := read(t, journalPath)
	require.NoError(t, os.WriteFile(journalPath,
		[]byte(strings.Replace(journal, "OPENING DEPOSIT", "Changed deposit", 1)), 0600))
	_, err = Open(books.Config)
	require.ErrorContains(t, err, "changed after Finish")

	reopened, err := ReopenReconciliationBySelector(books.Config, selector)
	require.NoError(t, err)
	require.Len(t, reopened, 2, "later reconciliation depends on the reopened closing balance")
	require.Equal(t, statement.Hash, reopened[0].StatementHash)
	require.Equal(t, later.Hash, reopened[1].StatementHash)
	require.NoFileExists(t, books.reconciliationPath(statement.Hash, "reconciliation.json"))
	require.NoFileExists(t, books.reconciliationPath(later.Hash, "reconciliation.json"))
	_, err = Open(books.Config)
	require.NoError(t, err, "recovery command must work when normal Open was blocked")
}

func TestReconciliationPersistsExplicitOutstandingItems(t *testing.T) {
	books, statement, _ := statementFixture(t)
	outstandingID := saveBankEntry(t, books, "2021-04-10", "Uncleared check", "25.00")
	recordStatement(t, books, statement)
	value, err := books.Reconciliation(statement)
	require.NoError(t, err)
	require.Equal(t, int64(4266), value.BookClosing)
	require.Equal(t, int64(10000), value.BookCredits)
	require.Equal(t, int64(5734), value.BookDebits)
	require.Equal(t, int64(6766), value.AdjustedStatement)
	require.Equal(t, int64(-2500), value.Difference)
	require.Len(t, value.Items, 1)
	require.Equal(t, outstandingID, value.Items[0].ID)
	require.False(t, value.Items[0].Outstanding)
	require.ErrorContains(t, books.FinishReconciliation(statement), "unexplained difference must be zero")

	require.NoError(t, books.SetOutstanding(statement, outstandingID, true))
	value, err = books.Reconciliation(statement)
	require.NoError(t, err)
	require.True(t, value.Items[0].Outstanding)
	require.Zero(t, value.OutstandingCredit)
	require.Equal(t, int64(2500), value.OutstandingDebit)
	require.Equal(t, int64(4266), value.AdjustedStatement)
	require.Zero(t, value.Difference)

	reopened, err := Open(books.Config)
	require.NoError(t, err)
	value, err = reopened.Reconciliation(statement)
	require.NoError(t, err)
	require.True(t, value.Items[0].Outstanding, "working selection must survive leaving the screen and restarting")
	require.NoError(t, reopened.FinishReconciliation(statement))
	checkpoint, err := reopened.loadCheckpoint(statement)
	require.NoError(t, err)
	require.Len(t, checkpoint.Outstanding, 1)
	require.Equal(t, outstandingID, checkpoint.Outstanding[0].ID)
	_, _, err = reopened.EditDraft(outstandingID)
	require.NoError(t, err, "outstanding entries are not cleared or locked by this statement")
	reopenedCheckpoints, err := reopened.ReopenReconciliation(statement)
	require.NoError(t, err)
	require.Len(t, reopenedCheckpoints, 1)
	value, err = reopened.Reconciliation(statement)
	require.NoError(t, err)
	require.True(t, value.Items[0].Outstanding, "reopening must restore saved outstanding selections")
}

func TestReconciliationRequiresMatchingBookOpening(t *testing.T) {
	books, statement, _ := statementFixture(t)
	saveBankEntry(t, books, "2021-03-31", "Preexisting mistake", "25.00")
	recordStatement(t, books, statement)
	_, err := books.Reconciliation(statement)
	require.ErrorContains(t, err, "cannot begin reconciliation")
	require.ErrorContains(t, err, "book opening balance -25.00")
	require.ErrorContains(t, err, "statement opening 0.00")
	require.ErrorContains(t, books.FinishReconciliation(statement), "cannot begin reconciliation")
	require.NoFileExists(t, books.reconciliationPath(statement.Hash, "reconciliation.json"))
}

func TestReconciliationRequiresRecordedRowsAndEarlierStatements(t *testing.T) {
	books, statement, _ := statementFixture(t)
	require.ErrorContains(t, books.FinishReconciliation(statement), "record every statement row")

	root := books.Config.root
	earlierPDF := filepath.Join(root, "earlier.pdf")
	earlierJSON := filepath.Join(root, "earlier.json")
	earlierData := strings.ReplaceAll(statementJSON, "2021-04-", "2021-02-")
	earlierData = strings.ReplaceAll(earlierData, "2021-05-", "2021-03-")
	require.NoError(t, os.WriteFile(earlierPDF, []byte("%PDF-1.7\nearlier\n"), 0600))
	require.NoError(t, os.WriteFile(earlierJSON, []byte(earlierData), 0600))
	_, err := books.LoadStatement(earlierPDF, StatementOptions{Extraction: earlierJSON}, nil)
	require.NoError(t, err)
	_, err = books.Reconciliation(statement)
	require.ErrorContains(t, err, "finish the earlier statement")
}

func TestReconciliationOrderingIsIndependentPerBankAccount(t *testing.T) {
	books, statement, _ := statementFixture(t)
	addBankAccount(t, books, "Bank:131.200:Savings")
	root := books.Config.root
	earlierPDF := filepath.Join(root, "earlier-savings.pdf")
	earlierJSON := filepath.Join(root, "earlier-savings.json")
	earlierData := strings.NewReplacer(
		"2021-04-", "2021-02-",
		"2021-05-", "2021-03-",
		`"account_id":"Checking"`, `"account_id":"Savings"`,
	).Replace(statementJSON)
	require.NoError(t, os.WriteFile(earlierPDF, []byte("%PDF-1.7\nearlier savings\n"), 0600))
	require.NoError(t, os.WriteFile(earlierJSON, []byte(earlierData), 0600))
	earlier, err := books.LoadStatement(earlierPDF, StatementOptions{Extraction: earlierJSON}, nil)
	require.NoError(t, err)
	require.Equal(t, "Bank:131.200:Savings", earlier.BankAccount)

	_, err = books.Reconciliation(statement)
	require.NoError(t, err, "an unfinished statement for another account must not block reconciliation")
}

func TestReconciliationRejectsChangedStatementEvidence(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	require.NoError(t, books.FinishReconciliation(statement))
	cache := filepath.Dir(filepath.Join(books.Config.root, statement.Source))
	extracted := read(t, filepath.Join(cache, "extracted.json"))
	require.NoError(t, os.WriteFile(filepath.Join(cache, "extracted.json"),
		[]byte(strings.Replace(extracted, `"end":"2021-05-31"`, `"end":"2021-06-01"`, 1)), 0600))
	changed, err := books.cachedStatement(statement.Hash)
	require.NoError(t, err)
	_, err = books.loadCheckpoint(changed)
	require.ErrorContains(t, err, "no longer matches")
}

func TestReconciliationRejectsIncompleteCheckpoint(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	require.NoError(t, books.FinishReconciliation(statement))
	path := books.reconciliationPath(statement.Hash, "reconciliation.json")
	var checkpoint ReconciliationCheckpoint
	require.NoError(t, decodeJSONFile(path, &checkpoint))
	checkpoint.Transactions = checkpoint.Transactions[1:]
	require.NoError(t, writePrivateJSON(path, checkpoint))
	_, err := books.loadCheckpoint(statement)
	require.ErrorContains(t, err, "cover every statement row")
	_, err = Open(books.Config)
	require.ErrorContains(t, err, "verify reconciliations")
}

func TestFinishReconciliationHonorsWriterLock(t *testing.T) {
	books, statement, _ := statementFixture(t)
	recordStatement(t, books, statement)
	lock := bankJournal(t, books, statement.BankAccount) + ".wat-lock"
	require.NoError(t, os.WriteFile(lock, []byte("busy"), 0600))
	require.ErrorContains(t, books.FinishReconciliation(statement), "acquire journal lock")
	require.NoFileExists(t, books.reconciliationPath(statement.Hash, "reconciliation.json"))
	require.NoError(t, os.Remove(lock))
	require.NoError(t, books.FinishReconciliation(statement))
}

func TestYearDirectoryStatementAcrossNewYear(t *testing.T) {
	old, root := fixture(t, "")
	path := old.Config.configPath
	require.NoError(t, os.WriteFile(path, []byte(read(t, path)+"manual_journal: books/*/manual.journal\nevidence_version: 2\n"), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err := Open(cfg)
	require.NoError(t, err)
	pdf, extraction := filepath.Join(root, "year-end.pdf"), filepath.Join(root, "year-end.json")
	data := strings.NewReplacer("2021-04-", "2021-12-", "2021-05-", "2022-01-").Replace(statementJSON)
	require.NoError(t, os.WriteFile(pdf, []byte("%PDF-1.7\nyear end\n"), 0600))
	require.NoError(t, os.WriteFile(extraction, []byte(data), 0600))
	s, err := b.LoadStatement(pdf, StatementOptions{Extraction: extraction}, nil)
	require.NoError(t, err)
	first := filepath.Join(cfg.booksDir(), "2021", "bank-checking.journal")
	second := filepath.Join(cfg.booksDir(), "2022", "bank-checking.journal")
	d, entry, err := b.StatementDraft(s, 2)
	require.NoError(t, err)
	entry.Payee = "Electric company"
	entry.Postings[1].Account = "Expense:615.000:Utility"
	_, err = d.Preview(entry)
	require.NoError(t, err)
	require.NoDirExists(t, filepath.Dir(second))
	recordStatement(t, b, s)
	require.Equal(t, 2, strings.Count(read(t, first), "; bank-row:"))
	require.Contains(t, read(t, second), s.key(2))
	require.NotContains(t, read(t, first), s.key(2))
	require.Empty(t, read(t, old.Config.BankAccounts[0].Journal))

	cfg, err = LoadConfig(path)
	require.NoError(t, err)
	b, err = OpenPrepared(cfg)
	require.NoError(t, err)
	revision, _, err := b.EditStatementDraft(s, 2)
	require.NoError(t, err)
	require.Equal(t, second, revision.target)
	require.NoError(t, os.WriteFile(second+".wat-lock", []byte("busy"), 0600))
	require.ErrorContains(t, b.FinishReconciliation(s), "acquire journal lock")
	require.NoFileExists(t, first+".wat-lock")
	require.NoError(t, os.Remove(second+".wat-lock"))
	require.NoError(t, b.FinishReconciliation(s))
	for _, i := range []int{0, 2} {
		_, _, err = b.EditStatementDraft(s, i)
		require.ErrorContains(t, err, "locked by finished")
	}
	require.NoError(t, b.verifyReconciliations())
}

func TestReadableReconciliationRenameAndRecovery(t *testing.T) {
	b, s, _ := statementFixture(t)
	config := b.Config.configPath
	require.NoError(t, os.WriteFile(config, []byte(read(t, config)+"\nevidence_version: 2\n"), 0600))
	cfg, err := LoadConfig(config)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	pending := saveBankEntry(t, b, "2021-04-10", "Uncleared check", "25.00")
	recordStatement(t, b, s)
	require.NoError(t, b.SetOutstanding(s, pending, true))
	require.NoError(t, b.FinishReconciliation(s))
	locked, err := b.loadCheckpoint(s)
	require.NoError(t, err)
	require.Len(t, locked.Outstanding, 1)
	require.NotNil(t, locked.Outstanding[0].Transaction)
	path := filepath.Join(b.Config.root, "reconciliations", s.Hash+".json")
	require.NoFileExists(t, filepath.Join(b.Config.Sources, "statements", s.Hash, "reconciliation.json"))
	text := read(t, path)
	require.NotContains(t, text, `"digest"`)
	require.NotContains(t, text, "statement_digest")
	require.Contains(t, text, `"account": "Equity:218.000:Owner"`)
	id := locked.Transactions[0].ID
	_, _, err = b.EditDraft(id)
	require.ErrorContains(t, err, "locked by finished")
	_, _, err = b.EditDraft(pending)
	require.NoError(t, err, "an outstanding entry is not a cleared row")
	rename := func(text string) string {
		return strings.ReplaceAll(text, "Equity:218.000:Owner", "Equity:218.000:Capital")
	}
	bank := bankJournal(t, b, s.BankAccount)
	for _, f := range []string{config, bank, b.Config.ManualJournal} {
		require.NoError(t, os.WriteFile(f, []byte(rename(read(t, f))), 0600))
	}
	cfg, err = LoadConfig(config)
	require.NoError(t, err)
	_, err = Open(cfg)
	require.ErrorContains(t, err, "changed after Finish", "one-sided rename must not unlock a finished statement")
	require.NoError(t, os.WriteFile(path, []byte(rename(text)), 0600))
	b, err = Open(cfg)
	require.NoError(t, err, "renaming the checkpoint postings too preserves the lock")
	_, _, err = b.EditDraft(id)
	require.ErrorContains(t, err, "locked by finished")
	// A different split preserving the total is not a rename.
	saved := read(t, bank)
	require.NoError(t, os.WriteFile(bank, []byte(strings.Replace(saved, "Equity:218.000:Capital  $-100.00", "Equity:218.000:Capital  $-99.00\n    Equity:218.000:Capital  $-1.00", 1)), 0600))
	_, err = OpenPrepared(cfg)
	require.ErrorContains(t, err, "changed after Finish")
	reopened, err := ReopenReconciliationBySelector(cfg, id)
	require.NoError(t, err)
	require.Len(t, reopened, 1)
	require.NoFileExists(t, path)
	b, err = OpenPrepared(cfg)
	require.NoError(t, err)
	selected, err := b.loadReconciliationWork(s)
	require.NoError(t, err)
	require.True(t, selected[pending])
}
