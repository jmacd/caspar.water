package wat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const statementJSON = `{
 "wat_statement_period":{"start":"2021-04-01","end":"2021-05-31"},
 "transactions":[
  {"booking_date":"2021-04-01","description":"OPENING DEPOSIT","currency":"USD","amount":"100.00","account_id":"Checking"},
  {"booking_date":"2021-04-05","description":"POWER CO","currency":"USD","amount":"-12.34","account_id":"Checking"},
  {"booking_date":"2021-05-05","description":"POWER CO","currency":"USD","amount":"-20.00","account_id":"Checking"}
 ],
 "verification":{"opening_balance":"0.00","closing_balance":"67.66"},
 "warnings":["Compare with the PDF"]
}`

func statementFixture(t *testing.T) (*Books, *Statement, string) {
	t.Helper()
	books, root := fixture(t, "")
	pdf, extraction := filepath.Join(root, "receipts", "statement.pdf"), filepath.Join(root, "extraction.json")
	require.NoError(t, os.WriteFile(pdf, []byte("%PDF-1.7\nsynthetic source for cache tests\n"), 0600))
	require.NoError(t, os.WriteFile(extraction, []byte(statementJSON), 0600))
	s, err := books.LoadStatement(pdf, StatementOptions{Extraction: extraction}, nil)
	require.NoError(t, err)
	return books, s, pdf
}

func testStatementFile(t *testing.T, b *Books, s *Statement) *statementFile {
	t.Helper()
	file, err := b.readStatementFile(s.Source)
	require.NoError(t, err)
	return file
}

func replaceTestExtraction(t *testing.T, b *Books, s *Statement, extraction string) {
	t.Helper()
	file := testStatementFile(t, b, s)
	file.Extraction = []byte(extraction)
	file.RowsHash = statementRowsHash(s.Rows)
	require.NoError(t, writePrivateJSON(b.statementPath(s.Source), file))
}

func TestStatementCacheAndValidation(t *testing.T) {
	books, s, pdf := statementFixture(t)
	require.Equal(t, "receipts/statement.pdf", s.Source)
	require.FileExists(t, pdf+"-extract.json")
	require.NoDirExists(t, filepath.Join(books.Config.root, "sources"))
	require.Len(t, s.Rows, 3)
	require.Equal(t, &StatementPeriod{Start: "2021-04-01", End: "2021-05-31"}, s.Period)
	require.Equal(t, int64(-1234), s.Rows[1].Cents)
	again, err := books.LoadStatement(pdf, StatementOptions{}, nil)
	require.NoError(t, err)
	require.Equal(t, s, again, "cached extraction must not need Python or Ollama settings")
	_, err = books.LoadStatement(pdf, StatementOptions{Extraction: filepath.Join(books.Config.root, "extraction.json")}, nil)
	require.ErrorContains(t, err, "already cached")
	require.Empty(t, read(t, books.Config.fixtureManual()))

	for _, test := range []struct{ old, replacement, message string }{
		{`"67.66"`, `"67.65"`, "do not match"},
		{`"USD"`, `"GBP"`, "requires USD currency"},
		{`"-12.34"`, `"-12.345"`, "exact decimal amount"},
		{`"POWER CO"`, `"POWER; CO"`, "description"},
	} {
		t.Run(test.message+test.replacement, func(t *testing.T) {
			_, err := books.decodeStatement([]byte(strings.ReplaceAll(statementJSON, test.old, test.replacement)), s.Hash, s.Source)
			require.ErrorContains(t, err, test.message)
		})
	}
	require.NoError(t, os.WriteFile(filepath.Join(books.Config.root, s.Source), []byte("%PDF-changed"), 0600))
	_, err = books.LoadStatement(pdf, StatementOptions{}, nil)
	require.ErrorContains(t, err, "fingerprint")
	_, err = books.cachedStatement(s.Hash)
	require.ErrorContains(t, err, "fingerprint")
}

func TestStatementReceiptProtectsOriginalDescription(t *testing.T) {
	b, s, _ := statementFixture(t)
	draft, entry, err := b.StatementDraft(s, 1)
	require.NoError(t, err)
	entry.Payee = "Electric company"
	entry.Postings[1].Account = "Expense:615.000:Utility"
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	path := b.statementPath(s.Source)
	replaced := strings.Replace(read(t, path), "POWER CO", "CHANGED", 1)
	require.NoError(t, os.WriteFile(path, []byte(replaced), 0600))
	_, err = b.cachedStatement(s.Hash)
	require.ErrorContains(t, err, "extracted statement rows changed")
	_, err = draft.Save()
	require.ErrorContains(t, err, "extracted statement rows changed")
	require.Empty(t, read(t, draft.target))
}

func TestStatementReceiptRequiresShortLinkAndFullSidecar(t *testing.T) {
	b, s, _ := statementFixture(t)
	recordStatement(t, b, s)
	journal := bankJournal(t, b, s.BankAccount)
	short := s.Hash[:32]
	original := read(t, journal)
	text := strings.Replace(original, short+" row=2", s.Hash+" row=2", 1)
	require.NoError(t, os.WriteFile(journal, []byte(text), 0600))
	_, err := b.StatementStatuses(s)
	require.ErrorContains(t, err, "exactly 32 lowercase hex characters")
	require.NoError(t, os.WriteFile(journal, []byte(original), 0600))
	require.NoError(t, b.Check())

	duplicate := "2021-04-05 Electric company\n    ; receipt: " + s.Source + " " + short + " row=2\n" +
		"    Bank:131.200:Checking  $-12.34\n    Equity:218.000:Owner  $12.34\n"
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(duplicate), 0600))
	require.ErrorContains(t, b.Check(), "bank row already recorded")

	file := testStatementFile(t, b, s)
	file.Hash = short + strings.Repeat("0", 32)
	require.NoError(t, writePrivateJSON(b.statementPath(s.Source), file))
	_, err = b.statementAt(s.Source, short)
	require.ErrorContains(t, err, "statement extraction does not match the PDF fingerprint")
}

func TestStatementAzureUnauthorizedOffersFreshSignIn(t *testing.T) {
	books, root := fixture(t, "")
	parser := filepath.Join(root, "parser")
	calls := filepath.Join(root, "calls")
	t.Setenv("WAT_FAKE_CALLS", calls)
	require.NoError(t, os.WriteFile(parser, []byte("#!/bin/sh\necho called >> \"$WAT_FAKE_CALLS\"\nexit 77\n"), 0700))
	books.Config.Statement = StatementConfig{Python: parser, APIBase: "https://synthetic.cognitiveservices.azure.com", APIVersion: "test", Model: "azure/test"}
	var progress strings.Builder
	_, err := books.extractStatement("unused.pdf", StatementOptions{}, &progress)
	require.ErrorIs(t, err, errStatementAzureUnauthorized)
	require.Equal(t, "called\ncalled\n", read(t, calls))
	message := statementFailureDetail(err, progress.String())
	require.Contains(t, message, "401 Unauthorized")
	require.Contains(t, message, "bash wat/run.sh")
	require.NotContains(t, message, "exit status")
	require.NotContains(t, message, "Extracting bank statement")
}

func TestStatementReaderOnlyRetriesExplicitAzureUnauthorized(t *testing.T) {
	for _, tc := range []struct{ name, provider, firstExit, calls string }{
		{"transient 401", "azure", "77", "rows\nrows\n"},
		{"ordinary reader failure", "azure", "1", "rows\n"},
		{"not Azure", "ollama", "77", "rows\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			calls := filepath.Join(dir, "calls")
			t.Setenv("WAT_FAKE_CALLS", calls)
			t.Setenv("WAT_FAKE_FIRST_EXIT", tc.firstExit)
			parser := filepath.Join(dir, "parser")
			require.NoError(t, os.WriteFile(parser, []byte(`#!/bin/sh
set -eu
if [ ! -e "$WAT_FAKE_CALLS" ]; then
  cat >> "$WAT_FAKE_CALLS"
  exit "$WAT_FAKE_FIRST_EXIT"
fi
cat >> "$WAT_FAKE_CALLS"
echo recovered
`), 0700))
			settings := statementAISettings{Provider: tc.provider, Python: parser}
			var progress strings.Builder
			data, err := settings.runReader(context.Background(), &progress, []byte("rows\n"), "synthetic", "unused.pdf")
			if tc.name == "transient 401" {
				require.NoError(t, err)
				require.Equal(t, "recovered\n", string(data))
				require.Contains(t, progress.String(), "Retrying")
			} else {
				require.Error(t, err)
				require.Empty(t, progress.String())
			}
			require.Equal(t, tc.calls, read(t, calls))
		})
	}
}

func TestStatementCanCrossCalendarYearBoundary(t *testing.T) {
	books, statement, _ := statementFixture(t)
	crossYear := strings.NewReplacer(
		`"start":"2021-04-01"`, `"start":"2021-12-01"`,
		`"end":"2021-05-31"`, `"end":"2022-01-31"`,
		`"booking_date":"2021-04-01"`, `"booking_date":"2021-12-01"`,
		`"booking_date":"2021-04-05"`, `"booking_date":"2021-12-05"`,
		`"booking_date":"2021-05-05"`, `"booking_date":"2022-01-05"`,
	).Replace(statementJSON)
	decoded, err := books.decodeStatement([]byte(crossYear), statement.Hash, statement.Source)
	require.NoError(t, err)
	require.Equal(t, "2021-12-01", decoded.Period.Start)
	require.Equal(t, "2022-01-05", decoded.Rows[2].Date)
	require.Equal(t, books.Config.BankAccounts[0].Account, decoded.BankAccount)
}

func TestStatementIgnoresZeroAmountBalanceMarkers(t *testing.T) {
	books, statement, _ := statementFixture(t)
	withMarker := strings.Replace(statementJSON, `"transactions":[`, `"transactions":[
  {"booking_date":"2021-04-01","description":"BEGINNING BALANCE","currency":"","amount":"0.00","account_id":"Checking"},`, 1)

	decoded, err := books.decodeStatement([]byte(withMarker), statement.Hash, statement.Source)
	require.NoError(t, err)
	require.Equal(t, statement.Rows, decoded.Rows, "a zero marker must not shift or create postable rows")
	require.Contains(t, decoded.Warnings, "Ignored 1 zero-amount statement row; no ledger posting is required.")
}

func TestStatementAccountIdentifierRoutesToUniqueBankJournal(t *testing.T) {
	books, root := fixture(t, "")
	declareTestPayees(t, books, "Power company")
	savings := addBankAccount(t, books, "Bank:131.200:Savings")
	extraction := strings.ReplaceAll(statementJSON, `"account_id":"Checking"`, `"account_id":"0000-Savings"`)
	pdf := filepath.Join(root, "receipts", "savings.pdf")
	jsonPath := filepath.Join(root, "savings.json")
	require.NoError(t, os.WriteFile(pdf, []byte("%PDF-1.7\nsavings\n"), 0600))
	require.NoError(t, os.WriteFile(jsonPath, []byte(extraction), 0600))

	statement, err := books.LoadStatement(pdf, StatementOptions{Extraction: jsonPath}, nil)
	require.NoError(t, err)
	require.Equal(t, savings.Account, statement.BankAccount)
	var extractionData struct {
		Bank string `json:"wat_bank_account"`
	}
	require.NoError(t, json.Unmarshal(testStatementFile(t, books, statement).Extraction, &extractionData))
	require.Equal(t, savings.Account, extractionData.Bank)

	draft, entry, err := books.StatementDraft(statement, 1)
	require.NoError(t, err)
	entry.Payee = "Power company"
	entry.Postings[1].Account = "Expense:615.000:Utility"
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	require.Contains(t, read(t, bankJournal(t, books, savings.Account)), savings.Account)
	require.Empty(t, read(t, bankJournal(t, books, books.Config.BankAccounts[0].Account)))
	require.Empty(t, read(t, books.Config.fixtureManual()))
}

func TestStatementPeriodValidation(t *testing.T) {
	books, statement, _ := statementFixture(t)
	for _, test := range []struct{ old, replacement, message string }{
		{`"start":"2021-04-01"`, `"start":"2021-04-31"`, "valid YYYY-MM-DD"},
		{`"end":"2021-05-31"`, `"end":"2021-05-32"`, "valid YYYY-MM-DD"},
		{`"start":"2021-04-01"`, `"start":"2021-06-01"`, "in order"},
		{`"start":"2021-04-01"`, `"start":"2021-04-02"`, "row 1 is outside"},
		{`"end":"2021-05-31"`, `"end":"2021-05-04"`, "row 3 is outside"},
	} {
		t.Run(test.replacement, func(t *testing.T) {
			_, err := books.decodeStatement([]byte(strings.Replace(statementJSON, test.old, test.replacement, 1)), statement.Hash, statement.Source)
			require.ErrorContains(t, err, test.message)
		})
	}
	legacy := strings.Replace(statementJSON, ` "wat_statement_period":{"start":"2021-04-01","end":"2021-05-31"},`, "", 1)
	decoded, err := books.decodeStatement([]byte(legacy), statement.Hash, statement.Source)
	require.NoError(t, err)
	require.Nil(t, decoded.Period, "do not infer statement dates from transactions")
	require.Equal(t, statement.Rows, decoded.Rows)
	for index := range statement.Rows {
		require.Equal(t, statement.rowReceipt(index), decoded.rowReceipt(index), "period metadata must not change row identity")
	}
}

func TestCachedStatementsResumeWithOriginalReceipts(t *testing.T) {
	books, first, pdf := statementFixture(t)
	root := books.Config.root
	laterPDF := filepath.Join(root, "receipts", "later.pdf")
	laterExtraction := filepath.Join(root, "later.json")
	require.NoError(t, os.WriteFile(laterPDF, []byte("%PDF-1.7\nlater synthetic statement\n"), 0600))
	laterJSON := strings.ReplaceAll(strings.ReplaceAll(statementJSON, "2021-04-", "2021-11-"), "2021-05-", "2021-12-")
	require.NoError(t, os.WriteFile(laterExtraction, []byte(laterJSON), 0600))
	later, err := books.LoadStatement(laterPDF, StatementOptions{Extraction: laterExtraction}, nil)
	require.NoError(t, err)
	for _, path := range []string{filepath.Join(root, "extraction.json"), laterExtraction} {
		require.NoError(t, os.Remove(path))
	}
	books.Config.Statement = StatementConfig{Python: "missing-python", APIBase: "http://invalid.test", Model: "ollama/unused"}
	cacheRoot := filepath.Join(root, "receipts")
	require.NoError(t, os.Mkdir(filepath.Join(cacheRoot, ".extract-unfinished"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(cacheRoot, "notes.txt"), []byte("not a statement"), 0600))
	statements, err := books.CachedStatements()
	require.NoError(t, err)
	require.Equal(t, []*Statement{first, later}, statements, "sort by extracted activity dates, not PDF fingerprints")
	require.Empty(t, read(t, books.Config.fixtureManual()), "browsing must not post anything")
	require.NoError(t, os.Remove(pdf))
	_, err = books.CachedStatements()
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestCachedStatementsEmptyWorkspace(t *testing.T) {
	books, _ := fixture(t, "")
	statements, err := books.CachedStatements()
	require.NoError(t, err)
	require.Empty(t, statements)
	require.NoDirExists(t, filepath.Join(books.Config.root, "sources"))
	require.NoError(t, os.Rename(filepath.Join(books.Config.root, "receipts"), filepath.Join(books.Config.root, "offline-receipts")))
	statements, err = books.CachedStatements()
	require.NoError(t, err)
	require.Empty(t, statements)
	require.NoDirExists(t, filepath.Join(books.Config.root, "receipts"))
}

func TestCachedStatementsRejectInvalidCache(t *testing.T) {
	for _, test := range []struct {
		name, message string
		change        func(*testing.T, *Books, string)
	}{
		{"changed PDF", "fingerprint", func(t *testing.T, b *Books, dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(b.Config.root, "receipts", "statement.pdf"), []byte("%PDF-changed"), 0600))
		}},
		{"missing extraction", "cache is incomplete", func(t *testing.T, _ *Books, path string) {
			var file statementFile
			require.NoError(t, decodeJSONFile(path, &file))
			file.Extraction = nil
			require.NoError(t, writePrivateJSON(path, &file))
		}},
		{"invalid extraction", "read statement extraction", func(t *testing.T, _ *Books, path string) {
			require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
		}},
		{"linked PDF", "nonsymlink", func(t *testing.T, b *Books, dir string) {
			path := filepath.Join(b.Config.root, "receipts", "statement.pdf")
			require.NoError(t, os.Rename(path, path+".saved"))
			require.NoError(t, os.Symlink(path+".saved", path))
		}},
		{"linked extraction", "not a regular file", func(t *testing.T, _ *Books, path string) {
			require.NoError(t, os.Rename(path, path+".saved"))
			require.NoError(t, os.Symlink(path+".saved", path))
		}},
		{"linked source directory", "not a regular directory", func(t *testing.T, books *Books, _ string) {
			dir := filepath.Join(books.Config.root, "receipts")
			require.NoError(t, os.Rename(dir, dir+".saved"))
			require.NoError(t, os.Symlink(dir+".saved", dir))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			books, statement, _ := statementFixture(t)
			test.change(t, books, books.statementPath(statement.Source))
			_, err := books.CachedStatements()
			require.ErrorContains(t, err, test.message)
			require.Empty(t, read(t, books.Config.fixtureManual()))
		})
	}
}

func TestStatementRecordingLearningAndProvenance(t *testing.T) {
	books, s, _ := statementFixture(t)
	declareTestPayees(t, books, "POWER CO")
	draft, entry, err := books.StatementDraft(s, 1)
	require.NoError(t, err)
	require.Equal(t, "Bank:131.200:Checking", entry.Postings[0].Account)
	require.Equal(t, "-12.34", entry.Postings[0].Amount)
	require.Equal(t, "12.34", entry.Postings[1].Amount)
	require.Empty(t, entry.Postings[1].Account)
	entry.Postings[1].Account = "Expense:615.000:Utility"
	entry.Payee = "Electric company"
	text, err := draft.Preview(entry)
	require.NoError(t, err)
	for _, mutated := range []string{
		strings.ReplaceAll(text, "12.34", "13.34"),
		strings.Replace(text, "2021-04-05", "2021-04-06", 1),
		strings.Replace(text, "Bank:131.200:Checking", "Equity:218.000:Owner", 1),
		strings.Replace(text, "row=2", "row=1", 1),
		strings.Replace(text, "receipt:", "missing-receipt:", 1),
	} {
		require.Error(t, draft.PreviewText(mutated), mutated)
		require.Empty(t, draft.text)
	}
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	stale, staleEntry, err := books.StatementDraft(s, 1)
	require.NoError(t, err)
	staleEntry.Postings[1].Account = "Expense:615.000:Utility"
	_, err = draft.Save()
	require.NoError(t, err)
	_, err = stale.Preview(staleEntry)
	require.ErrorContains(t, err, "journal changed")

	status, err := books.StatementStatuses(s)
	require.NoError(t, err)
	require.True(t, status[1].Recorded)
	require.Equal(t, "Expense:615.000:Utility", status[2].Suggestion, "learn using original bank description even if payee was edited")
	require.Empty(t, status[0].Suggestion, "an incoming deposit must not be guessed as income")
	_, _, err = books.StatementDraft(s, 1)
	require.ErrorContains(t, err, "already recorded")
	draft, entry, err = books.StatementDraft(s, 2)
	require.NoError(t, err)
	require.Equal(t, "Expense:615.000:Utility", entry.Postings[1].Account)
	entry.Postings[1].Account = "Equity:218.000:Owner"
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	future := &Statement{Hash: "other", BankAccount: s.BankAccount, Rows: []StatementRow{{Date: "2021-06-01", Description: "POWER CO", Cents: -100}}}
	status, err = books.StatementStatuses(future)
	require.NoError(t, err)
	require.Empty(t, status[0].Suggestion, "conflicting accepted assignments must not become a rule")
	status, err = books.StatementStatuses(&Statement{Hash: "other", BankAccount: s.BankAccount, Rows: []StatementRow{s.Rows[1]}})
	require.NoError(t, err)
	require.True(t, status[0].PossibleMatch, "overlapping/manual rows must be flagged, not silently posted or skipped")
	require.False(t, status[0].Recorded)
	require.Empty(t, status[0].RecordedPayee, "another row's payment must not supply a recorded payee")
}

func TestStatementSplitAndChangedRecordedRow(t *testing.T) {
	books, s, _ := statementFixture(t)
	declareTestPayees(t, books, "OPENING DEPOSIT")
	draft, entry, err := books.StatementDraft(s, 0)
	require.NoError(t, err)
	entry.Postings[1] = Posting{"Equity:218.000:Owner", "-60.00"}
	entry.Postings = append(entry.Postings, Posting{"Expense:615.000:Utility", "-40.00"})
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	s.Rows[0].Description = "DIFFERENT SOURCE ROW"
	_, err = books.StatementStatuses(s)
	require.ErrorContains(t, err, "recorded statement row 1 does not match linked journal transaction")
	require.ErrorContains(t, err, draft.id)
	require.ErrorContains(t, err, "statement row: 2021-04-01 | DIFFERENT SOURCE ROW | 100.00 USD")
	require.ErrorContains(t, err, "journal entry: 2021-04-01 | OPENING DEPOSIT | 100.00 USD")
	require.ErrorContains(t, err, "mismatched evidence: original bank description link")
	require.ErrorContains(t, err, "books/2021/bank-checking.journal:")
}

func TestChangedRecordedRowReportsExpectedAndActualDate(t *testing.T) {
	books, s, _ := statementFixture(t)
	declareTestPayees(t, books, "POWER CO")
	draft, entry, err := books.StatementDraft(s, 1)
	require.NoError(t, err)
	entry.Postings[1].Account = "Expense:615.000:Utility"
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)

	journal := bankJournal(t, books, s.BankAccount)
	text := read(t, journal)
	require.NoError(t, os.WriteFile(
		journal,
		[]byte(strings.Replace(text, "2021-04-05", "2021-04-06", 1)),
		0600,
	))
	_, err = books.StatementStatuses(s)
	require.ErrorContains(t, err, "recorded statement row 2 does not match linked journal transaction")
	require.ErrorContains(t, err, draft.id)
	require.ErrorContains(t, err, "statement row: 2021-04-05 | POWER CO | -12.34 USD")
	require.ErrorContains(t, err, "journal entry: 2021-04-06 | POWER CO | -12.34 USD")
	require.ErrorContains(t, err, "mismatched evidence: date")
}

func TestStatementParserInvocation(t *testing.T) {
	books, _, _ := statementFixture(t)
	root := books.Config.root
	pdf := filepath.Join(root, "receipts", "another.pdf")
	require.NoError(t, os.WriteFile(pdf, []byte("%PDF-1.7\nanother synthetic source\n"), 0600))
	fake := filepath.Join(root, "parser")
	// A synthetic subprocess stands in for Python; tests never send bank data.
	require.NoError(t, os.WriteFile(fake, []byte("#!/bin/sh\ncat '"+filepath.Join(root, "extraction.json")+"'\n"), 0700))
	books.Config.Statement = StatementConfig{Python: fake, APIBase: "http://invalid.test:11434", Model: "ollama/test"}
	s, err := books.LoadStatement(pdf, StatementOptions{}, nil)
	require.NoError(t, err)
	require.Len(t, s.Rows, 3)
	books.Config.Statement.Python = filepath.Join(root, "missing-python")
	_, err = books.LoadStatement(pdf, StatementOptions{}, nil)
	require.NoError(t, err, "the second run must use cached data, not invoke extraction")
}

func TestStatementAutomaticallyExtractsCheckPayees(t *testing.T) {
	books, root := fixture(t, "")
	require.NoError(t, os.WriteFile(books.Config.Payees, []byte(`payee Deposit
payee Electric company
payee Feiner Fixings
payee Journal
`), 0600))
	books = enableTestPayees(t, books)
	_, _, err := books.AddPayeeAlias("Feiner Fixings", "FIXINGS WEB")
	require.NoError(t, err)
	pdfBytes := []byte("%PDF-1.7\nsynthetic check statement\n")
	pdf := filepath.Join(root, "receipts", "checks.pdf")
	require.NoError(t, os.WriteFile(pdf, pdfBytes, 0600))
	extraction := strings.Replace(
		statementJSON,
		`"description":"POWER CO"`,
		`"description":"CHECK 1001"`,
		1,
	)
	extractionPath := filepath.Join(root, "check-extraction.json")
	require.NoError(t, os.WriteFile(extractionPath, []byte(extraction), 0600))
	hash := statementHash(pdfBytes)
	payeesPath := filepath.Join(root, "check-payees-response.json")
	postingAccounts, err := books.PostingAccounts()
	require.NoError(t, err)
	var declaredAccounts []string
	for _, account := range postingAccounts {
		if !strings.HasPrefix(account.Name, "Bank:") {
			declaredAccounts = append(declaredAccounts, account.Name)
		}
	}
	transactionPrompts := []StatementTransactionPrompt{{
		Payee:  "Feiner Fixings",
		Prompt: "Split the total between chlorine and operations.",
	}}
	response, err := json.Marshal(statementCheckPayeeCache{
		Version:            1,
		StatementHash:      hash,
		Model:              "ollama/test",
		CreatedAt:          "2025-01-02T03:04:05Z",
		Candidates:         []int{2},
		DeclaredPayees:     []string{"Electric company", "Feiner Fixings"},
		DeclaredAccounts:   declaredAccounts,
		TransactionPrompts: transactionPrompts,
		Payees: []statementCheckPayee{{
			Row: 2, Payee: "Feiner Fixings", Confidence: 0.97,
			Memo: "Chlorine and operations work",
			Postings: []statementSuggestedPosting{
				{Account: "Expense:615.000:Utility", Amount: "5.00"},
				{Account: "Income:421.000:Misc", Amount: "7.34"},
			},
		}},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(payeesPath, response, 0600))
	requestPath := filepath.Join(root, "check-payees-request.json")
	fake := filepath.Join(root, "fake-statement-python")
	require.NoError(t, os.WriteFile(fake, []byte(`#!/bin/sh
set -eu
if printf '%s' "$2" | grep -q CHECK_PAYEE_SYSTEM_PROMPT; then
  cat > "$WAT_FAKE_REQUEST"
  cat "$WAT_FAKE_PAYEES"
else
  cat "$WAT_FAKE_EXTRACTION"
fi
`), 0700))
	t.Setenv("WAT_FAKE_EXTRACTION", extractionPath)
	t.Setenv("WAT_FAKE_PAYEES", payeesPath)
	t.Setenv("WAT_FAKE_REQUEST", requestPath)
	books.Config.Statement = StatementConfig{
		Python: fake, APIBase: "http://invalid.test:11434", Model: "ollama/test",
		TransactionPrompts: append([]StatementTransactionPrompt{}, transactionPrompts...),
	}
	books.Config.Statement.TransactionPrompts[0].Payee = "FIXINGS WEB"

	var progress strings.Builder
	statement, err := books.LoadStatement(pdf, StatementOptions{}, &progress)
	require.NoError(t, err)
	require.True(t, statement.checkPayeesLoaded)
	require.Equal(t, "Feiner Fixings", statement.checkPayees[1].Payee)
	require.Contains(t, progress.String(), "sending statement page images")
	require.Contains(t, progress.String(), "http://invalid.test:11434")
	var request statementCheckPayeeRequest
	require.NoError(t, json.Unmarshal([]byte(read(t, requestPath)), &request))
	require.Equal(t, []string{"Electric company", "Feiner Fixings"}, request.DeclaredPayees)
	require.Equal(t, declaredAccounts, request.DeclaredAccounts)
	require.Equal(t, transactionPrompts, request.TransactionPrompts)
	require.NotEmpty(t, testStatementFile(t, books, statement).CheckPayees)

	_, entry, err := books.StatementDraft(statement, 1)
	require.NoError(t, err)
	require.Equal(t, "Feiner Fixings", entry.Payee)
	require.Equal(t, "Chlorine and operations work", entry.Description)
	require.Equal(t, []Posting{
		{Account: "Bank:131.200:Checking", Amount: "-12.34"},
		{Account: "Expense:615.000:Utility", Amount: "5.00"},
		{Account: "Income:421.000:Misc", Amount: "7.34"},
	}, entry.Postings)
	require.Empty(t, read(t, books.Config.fixtureManual()), "AI defaults must not write journals")
	statuses, err := books.StatementStatuses(statement)
	require.NoError(t, err)
	require.Equal(t, "Feiner Fixings (97%)", statuses[1].CheckPayeeEvidence)
	require.NoError(t, books.saveQuickBooksMappings([]quickBooksAccountMapping{{
		Label: "Utilities", Account: "Expense:615.000:Utility",
	}}))

	writeStatementRegister(t, books,
		"4/5/2021,Expense,1001,Feiner Fixings,April power,Utilities,12.34,,87.66\n",
	)
	_, entry, err = books.StatementDraft(statement, 1)
	require.NoError(t, err)
	require.Equal(t, "Feiner Fixings", entry.Payee)
	require.Equal(t, "April power", entry.Description, "a nonempty QuickBooks memo is stronger evidence")
	require.Len(t, entry.Postings, 3, "a QuickBooks account must not replace a matched AI split")

	writeStatementRegister(t, books,
		"4/5/2021,Expense,1001,Electric Company,April power,Utilities,12.34,,87.66\n",
	)
	books.quickBooksRegisterYear = make(map[int][]quickBooksRecord)
	_, entry, err = books.StatementDraft(statement, 1)
	require.NoError(t, err)
	require.Equal(t, "Electric company", entry.Payee, "an exact QuickBooks match is stronger evidence, using its canonical spelling")
	require.Equal(t, []Posting{
		{Account: "Bank:131.200:Checking", Amount: "-12.34"},
		{Account: "Expense:615.000:Utility", Amount: "12.34"},
	}, entry.Postings, "a QuickBooks payee conflict must suppress the unrelated AI split")

	books.Config.Statement.Python = filepath.Join(root, "missing-python")
	again, err := books.LoadStatement(pdf, StatementOptions{}, nil)
	require.NoError(t, err, "the validated sidecar must prevent another model call")
	require.Equal(t, "Feiner Fixings", again.checkPayees[1].Payee)
	books.Config.Statement.TransactionPrompts[0].Prompt = "Use a changed split instruction."
	_, err = books.LoadStatement(pdf, StatementOptions{}, nil)
	require.Error(t, err, "changing a transaction prompt must invalidate cached AI defaults")
}

func TestEnsureStatementCheckPayeesEnrichesOlderCache(t *testing.T) {
	books, root := fixture(t, "")
	pdfBytes := []byte("%PDF-1.7\nolder cached check statement\n")
	pdf := filepath.Join(root, "receipts", "older-checks.pdf")
	extractionPath := filepath.Join(root, "older-check-extraction.json")
	require.NoError(t, os.WriteFile(pdf, pdfBytes, 0600))
	require.NoError(t, os.WriteFile(extractionPath, []byte(strings.Replace(
		statementJSON,
		`"description":"POWER CO"`,
		`"description":"1013"`,
		1,
	)), 0600))
	statement, err := books.LoadStatement(pdf, StatementOptions{Extraction: extractionPath}, nil)
	require.NoError(t, err)
	require.False(t, statement.checkPayeesLoaded)
	file := testStatementFile(t, books, statement)
	file.CheckPayees = []byte(`{
 "statement_hash":"` + statement.Hash + `",
 "model":"azure/gpt-5-mini-statements",
 "created_at":"2025-01-02T03:04:05Z",
 "version":1,
 "candidates":[],
 "payees":[]
}`)
	require.NoError(t, writePrivateJSON(books.statementPath(statement.Source), file))
	statement, err = books.cachedStatement(statement.Hash)
	require.NoError(t, err)
	require.False(t, statement.checkPayeesLoaded, "an older empty sidecar must be retried automatically")

	response := filepath.Join(root, "older-check-payees.json")
	postingAccounts, err := books.PostingAccounts()
	require.NoError(t, err)
	var declaredAccounts []string
	for _, account := range postingAccounts {
		if !strings.HasPrefix(account.Name, "Bank:") {
			declaredAccounts = append(declaredAccounts, account.Name)
		}
	}
	responseData, err := json.Marshal(statementCheckPayeeCache{
		Version:          1,
		StatementHash:    statement.Hash,
		Model:            "ollama/test",
		CreatedAt:        "2025-01-02T03:04:05Z",
		Candidates:       []int{2},
		DeclaredPayees:   []string{"Electric company"},
		DeclaredAccounts: declaredAccounts,
		Payees: []statementCheckPayee{{
			Row: 2, Payee: "Feiner Fixings", Confidence: 0.97,
		}},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(response, responseData, 0600))
	fake := filepath.Join(root, "fake-check-payee-python")
	require.NoError(t, os.WriteFile(fake, []byte("#!/bin/sh\ncat \"$WAT_FAKE_PAYEES\"\n"), 0700))
	t.Setenv("WAT_FAKE_PAYEES", response)
	books.Config.Statement = StatementConfig{
		Python: fake, APIBase: "http://invalid.test:11434", Model: "ollama/test",
	}

	require.NoError(t, books.EnsureStatementCheckPayees(statement, nil))
	require.True(t, statement.checkPayeesLoaded)
	require.Equal(t, "Feiner Fixings", statement.checkPayees[1].Payee)
	require.NotEmpty(t, testStatementFile(t, books, statement).CheckPayees)
}

func TestStatementPreservesVerifiedRowsWhenCheckReaderFails(t *testing.T) {
	for _, pending := range []bool{false, true} {
		name := "direct"
		if pending {
			name = "inbox"
		}
		t.Run(name, func(t *testing.T) {
			b, root := fixture(t, "")
			content := []byte("%PDF-1.7\nsynthetic checks\n")
			pdf := filepath.Join(root, "receipts", "checks.pdf")
			require.NoError(t, os.WriteFile(pdf, content, 0600))
			if pending {
				require.NoError(t, b.ImportStatementInbox(filepath.Dir(pdf), nil))
			}
			extraction := filepath.Join(root, "rows.json")
			require.NoError(t, os.WriteFile(extraction, []byte(strings.Replace(statementJSON, "POWER CO", "CHECK 123", 1)), 0600))
			t.Setenv("WAT_FAKE_EXTRACTION", extraction)
			fake := filepath.Join(root, "parser")
			require.NoError(t, os.WriteFile(fake, []byte(`#!/bin/sh
	if printf '%s' "$2" | grep -q CHECK_PAYEE_SYSTEM_PROMPT; then exit 1; fi
	cat "$WAT_FAKE_EXTRACTION"
	`), 0700))
			b.Config.Statement = StatementConfig{Python: fake, APIBase: "http://invalid.test", Model: "ollama/test"}
			_, err := b.LoadStatement(pdf, StatementOptions{}, nil)
			require.ErrorContains(t, err, "verified bank rows are saved")
			require.NoError(t, os.Remove(extraction))
			statement, err := b.cachedStatement(statementHash(content))
			require.NoError(t, err)
			require.Len(t, statement.Rows, 3)
			require.Equal(t, int64(-1234), statement.Rows[1].Cents)
			require.False(t, statement.checkPayeesLoaded)
			require.Empty(t, testStatementFile(t, b, statement).CheckPayees)
			require.Empty(t, read(t, b.Config.fixtureManual()))
		})
	}
}

func TestStatementTransactionPromptRequiresDeclaredPayee(t *testing.T) {
	books, _ := fixture(t, "")
	books.Config.Statement = StatementConfig{
		Python:  "python3",
		APIBase: "http://invalid.test:11434",
		Model:   "ollama/test",
		TransactionPrompts: []StatementTransactionPrompt{{
			Payee:  "Feiner Fixings",
			Prompt: "Split chlorine from operations.",
		}},
	}
	_, err := books.extractStatementCheckPayees("", &Statement{
		Rows: []StatementRow{{
			Date: "2021-04-05", Description: "CHECK 1001", Cents: -1234,
		}},
	}, nil)
	require.ErrorContains(t, err, `payee "Feiner Fixings" is not declared`)
}

func TestStatementCheckPayeeCacheValidation(t *testing.T) {
	statement := &Statement{
		Hash: strings.Repeat("a", 64),
		Rows: []StatementRow{
			{Date: "2021-04-05", Description: "CHECK 1001", Cents: -1234},
			{Date: "2021-04-06", Description: "CARD PURCHASE", Cents: -2000},
		},
	}
	valid := `{
 "version":1,
 "statement_hash":"` + statement.Hash + `",
 "model":"azure/test",
 "created_at":"2025-01-02T03:04:05Z",
 "candidates":[1],
 "declared_payees":["Alpha Labs","Feiner Fixings"],
 "declared_accounts":["Expense:615.000:Chlorine","Expense:615.000:Operations"],
 "transaction_prompts":[{"payee":"Feiner Fixings","prompt":"Split chlorine from operations."}],
 "payees":[{"row":1,"payee":"Feiner Fixings","confidence":0.97,"memo":"Treatment work","postings":[{"account":"Expense:615.000:Chlorine","amount":"5.00"},{"account":"Expense:615.000:Operations","amount":"7.34"}]}]
}`
	cache, err := decodeStatementCheckPayees([]byte(valid), statement)
	require.NoError(t, err)
	require.Equal(t, "Feiner Fixings", cache.Payees[0].Payee)
	require.Equal(t, "Treatment work", cache.Payees[0].Memo)
	require.Len(t, cache.Payees[0].Postings, 2)
	legacy, err := decodeStatementCheckPayees([]byte(`{
 "statement_hash":"`+statement.Hash+`",
 "model":"azure/test",
 "created_at":"2025-01-02T03:04:05Z",
 "candidates":[1],
 "payees":[{"row":1,"payee":"Feiner Fixings","confidence":0.97}]
}`), statement)
	require.NoError(t, err)
	require.Zero(t, legacy.Version, "older caches must be eligible for automatic re-extraction")

	for _, test := range []struct {
		name, data, message string
	}{
		{"wrong hash", strings.Replace(valid, statement.Hash, strings.Repeat("b", 64), 1), "fingerprint"},
		{"wrong candidates", strings.Replace(valid, `"candidates":[1]`, `"candidates":[2]`, 1), "check rows"},
		{"duplicate row", strings.Replace(valid,
			`"payees":[`,
			`"payees":[{"row":1,"payee":"Other","confidence":0.8},`, 1),
			"duplicate"},
		{"invalid payee", strings.Replace(valid,
			`"row":1,"payee":"Feiner Fixings"`,
			`"row":1,"payee":"Feiner | Fixings"`, 1),
			"invalid payee"},
		{"invalid confidence", strings.Replace(valid, "0.97", "1.01", 1), "invalid confidence"},
		{"duplicate declared payee", strings.Replace(valid,
			`"declared_payees":["Alpha Labs","Feiner Fixings"]`,
			`"declared_payees":["Alpha Labs","Alpha Labs","Feiner Fixings"]`, 1),
			"duplicated"},
		{"unsorted declared payees", strings.Replace(valid,
			`"declared_payees":["Alpha Labs","Feiner Fixings"]`,
			`"declared_payees":["Feiner Fixings","Alpha Labs"]`, 1),
			"not sorted"},
		{"duplicate declared account", strings.Replace(valid,
			`"declared_accounts":["Expense:615.000:Chlorine","Expense:615.000:Operations"]`,
			`"declared_accounts":["Expense:615.000:Chlorine","Expense:615.000:Chlorine"]`, 1),
			"duplicated"},
		{"duplicate transaction prompt", strings.Replace(valid,
			`"transaction_prompts":[{"payee":"Feiner Fixings","prompt":"Split chlorine from operations."}]`,
			`"transaction_prompts":[{"payee":"Feiner Fixings","prompt":"First."},{"payee":"Feiner Fixings","prompt":"Second."}]`, 1),
			"duplicated"},
		{"unknown posting account", strings.Replace(valid,
			`"account":"Expense:615.000:Chlorine"`,
			`"account":"Expense:615.000:Unknown"`, 1),
			"undeclared account"},
		{"duplicate posting account", strings.Replace(valid,
			`"account":"Expense:615.000:Operations"`,
			`"account":"Expense:615.000:Chlorine"`, 1),
			"more than once"},
		{"inexact posting amount", strings.Replace(valid, `"amount":"5.00"`, `"amount":"5.0"`, 1), "invalid amount"},
		{"unbalanced postings", strings.Replace(valid, `"amount":"7.34"`, `"amount":"7.33"`, 1), "do not balance"},
		{"instructions without matched payee", strings.Replace(valid,
			`"payee":"Feiner Fixings","confidence":0.97`,
			`"payee":"Other","confidence":0.97`, 1),
			"unmatched payee"},
		{"unsupported version", strings.Replace(valid, `"version":1`, `"version":2`, 1), "unsupported version"},
		{"extra field", strings.Replace(valid, `"model":"azure/test"`, `"model":"azure/test","unexpected":true`, 1), "unknown field"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := decodeStatementCheckPayees([]byte(test.data), statement)
			require.ErrorContains(t, err, test.message)
		})
	}
}

func TestStatementCheckRowDetection(t *testing.T) {
	for _, description := range []string{
		"1013", " 1013 ", "#1013", "CHECK 1006", "Cheque No. 1006", "CHK 1006",
		"1006 03/04/2022 $3,218.07", "1006 03/05/2022 $3,218.08",
	} {
		require.True(t, statementRowIsCheck(StatementRow{
			Date: "2022-03-04", Description: description, Cents: -321807,
		}), "inspect possible check images without assuming the text extraction is consistent: %s", description)
	}
	for _, row := range []StatementRow{
		{Date: "2022-03-04", Description: "1013", Cents: 321807},
		{Date: "2022-03-04", Description: "PGANDE/WEB ONLINE", Cents: -321807},
		{Date: "2022-03-04", Description: "1006 03/04/2022 $3,218.07", Cents: 321807},
		{Date: "2022-03-04", Description: "ORDER 1006 03/04/2022 $3,218.07", Cents: -321807},
	} {
		require.False(t, statementRowIsCheck(row), row.Description)
	}
}

func TestStatementReferencesFromExtractionAndCheckDescriptions(t *testing.T) {
	books, statement, _ := statementFixture(t)
	for _, test := range []struct {
		description, reference, amount, want string
	}{
		{"1013", "", "-12.34", "1013"},
		{" # 001013 ", "", "-12.34", "001013"},
		{"CHECK 1014", "", "-12.34", "1014"},
		{"Cheque No. 1015", "", "-12.34", "1015"},
		{"CHK #1016 monthly service", "", "-12.34", "1016"},
		{"1017 04/05/2021 $12.34", "", "-12.34", "1017"},
		{"CHECK 1013", "bank-reference", "-12.34", "bank-reference"},
		{"POWER CO", " transfer-18 ", "-12.34", "transfer-18"},
		{"POWER CO 12.34", "", "-12.34", ""},
		{"ORDER 1013", "", "-12.34", ""},
		{"1013", "", "12.34", ""},
	} {
		t.Run(test.description+test.reference+test.amount, func(t *testing.T) {
			var data map[string]any
			require.NoError(t, json.Unmarshal([]byte(statementJSON), &data))
			tx := data["transactions"].([]any)[1].(map[string]any)
			tx["description"], tx["amount"] = test.description, test.amount
			if test.reference != "" {
				tx["reference"] = test.reference
			} else {
				tx["reference"] = nil
			}
			if test.amount == "12.34" {
				data["verification"].(map[string]any)["closing_balance"] = "92.34"
			}
			encoded, err := json.Marshal(data)
			require.NoError(t, err)
			decoded, err := books.decodeStatement(encoded, statement.Hash, statement.Source)
			require.NoError(t, err)
			_, entry, err := books.StatementDraft(decoded, 1)
			require.NoError(t, err)
			require.Equal(t, test.want, entry.Memo)
			require.Equal(t, statement.rowReceipt(1), bankReceipt(entry.receipts), "memo defaults must not alter provenance")
			require.Equal(t, test.description, decoded.Rows[1].Description)
		})
	}
	invalid := strings.Replace(statementJSON, `"description":"POWER CO"`, `"reference":"bad,ref","description":"POWER CO"`, 1)
	_, err := books.decodeStatement([]byte(invalid), statement.Hash, statement.Source)
	require.ErrorContains(t, err, "reference")
	require.Empty(t, read(t, bankJournal(t, books, statement.BankAccount)))
}

func TestStatementParserRuntimeOverride(t *testing.T) {
	books, _, _ := statementFixture(t)
	root := books.Config.root
	pdf := filepath.Join(root, "receipts", "runtime-override.pdf")
	require.NoError(t, os.WriteFile(pdf, []byte("%PDF-1.7\nruntime override source\n"), 0600))
	fake := filepath.Join(root, "runtime-parser")
	require.NoError(t, os.WriteFile(fake, []byte("#!/bin/sh\ncat '"+filepath.Join(root, "extraction.json")+"'\n"), 0700))
	books.Config.Statement = StatementConfig{
		Python:  filepath.Join(root, "missing-python"),
		APIBase: "http://invalid.test:11434",
		Model:   "ollama/test",
	}
	t.Setenv("WAT_STATEMENT_PYTHON", fake)

	statement, err := books.LoadStatement(pdf, StatementOptions{}, nil)
	require.NoError(t, err)
	require.Len(t, statement.Rows, 3)
	require.Equal(t, books.Config.Statement.Python, filepath.Join(root, "missing-python"), "runtime override must not rewrite accounting configuration")
}

func TestStatementInboxDefersJSONUntilExtraction(t *testing.T) {
	books, root := fixture(t, "")
	extraction := filepath.Join(root, "inbox-extraction.json")
	require.NoError(t, os.WriteFile(extraction, []byte(statementJSON), 0600))

	inbox := filepath.Join(root, "receipts", "bank statements")
	require.NoError(t, os.Mkdir(inbox, 0700))
	firstBytes := []byte("%PDF-1.7\nfirst inbox statement\n")
	secondBytes := []byte("%PDF-1.7\nsecond inbox statement\n")
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "02-second.PDF"), secondBytes, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "01-first.pdf"), firstBytes, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "notes.txt"), []byte("ignored"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(inbox, "duplicate.pdf"), firstBytes, 0600))

	var progress strings.Builder
	require.NoError(t, books.ImportStatementInbox(inbox, &progress))
	require.Contains(t, progress.String(), "01-first.pdf")
	require.Contains(t, progress.String(), "02-second.PDF")
	pending, err := books.PendingStatements()
	require.NoError(t, err)
	require.Len(t, pending, 2, "identical PDFs appear only once")
	require.Equal(t, "01-first.pdf", pending[0].Name)
	statements, err := books.CachedStatements()
	require.NoError(t, err)
	require.Empty(t, statements, "scanning the inbox must not run statement extraction")
	for _, statement := range pending {
		require.Equal(t, "receipts/bank statements/"+statement.Name, statement.Source)
		require.NoFileExists(t, filepath.Join(inbox, statement.Name+"-extract.json"))
		cached, err := os.ReadFile(filepath.Join(books.Config.root, statement.Source))
		require.NoError(t, err)
		require.Contains(t, []string{string(firstBytes), string(secondBytes)}, string(cached))
	}

	reopened, err := Open(books.Config)
	require.NoError(t, err)
	require.NoError(t, reopened.ImportStatementInbox(inbox, nil))
	again, err := reopened.PendingStatements()
	require.NoError(t, err)
	require.Equal(t, pending, again)
	books = reopened
	bad := filepath.Join(root, "bad.json")
	require.NoError(t, os.WriteFile(bad, []byte("{}"), 0600))
	_, err = books.ExtractPendingStatement(pending[0].Hash, StatementOptions{Extraction: bad}, nil)
	require.ErrorContains(t, err, "statement must contain transactions")
	require.NoFileExists(t, filepath.Join(inbox, pending[0].Name+"-extract.json"))

	extracted, err := books.ExtractPendingStatement(pending[0].Hash, StatementOptions{Extraction: extraction}, nil)
	require.NoError(t, err)
	require.Equal(t, pending[0].Hash, extracted.Hash)
	require.Equal(t, pending[0].Source, extracted.Source)
	require.FileExists(t, filepath.Join(inbox, pending[0].Name+"-extract.json"))
	require.NoFileExists(t, filepath.Join(inbox, pending[1].Name+"-extract.json"))
	require.NoFileExists(t, filepath.Join(inbox, "duplicate.pdf-extract.json"))
	resumed, err := books.ExtractPendingStatement(pending[0].Hash, StatementOptions{}, nil)
	require.NoError(t, err)
	require.Equal(t, extracted, resumed, "a stale pending selection reuses the verified extraction")
	pending, err = books.PendingStatements()
	require.NoError(t, err)
	require.Len(t, pending, 1, "extracting one statement must leave the other statement pending")
	statements, err = books.CachedStatements()
	require.NoError(t, err)
	require.Len(t, statements, 1)
	paths, err := books.receiptPaths()
	require.NoError(t, err)
	require.NotContains(t, paths, extracted.Source, "statements are not receipt evidence")
	require.NotContains(t, paths, pending[0].Source, "pending statements are not receipt evidence")
	require.NotContains(t, paths, extracted.Source+"-extract.json")
	require.NoDirExists(t, filepath.Join(root, "sources"))
}

func TestStatementInboxRejectsSymlinksAndNonregularPDFs(t *testing.T) {
	books, root := fixture(t, "")
	inbox := filepath.Join(root, "inbox")
	require.NoError(t, os.Mkdir(inbox, 0700))
	outside := filepath.Join(root, "outside.pdf")
	require.NoError(t, os.WriteFile(outside, []byte("%PDF-1.7\noutside\n"), 0600))
	require.NoError(t, os.Symlink(outside, filepath.Join(inbox, "linked.pdf")))
	require.ErrorContains(t, books.ImportStatementInbox(inbox, nil), "not a regular file")

	require.NoError(t, os.Remove(filepath.Join(inbox, "linked.pdf")))
	require.NoError(t, os.Mkdir(filepath.Join(inbox, "directory.pdf"), 0700))
	require.ErrorContains(t, books.ImportStatementInbox(inbox, nil), "not a regular file")

	linkedInbox := filepath.Join(root, "linked-inbox")
	require.NoError(t, os.Symlink(inbox, linkedInbox))
	require.ErrorContains(t, books.ImportStatementInbox(linkedInbox, nil), "not a regular directory")
	require.Empty(t, read(t, books.Config.fixtureManual()))
}

func TestStatementSidecarRejectsPartialData(t *testing.T) {
	books, s, pdf := statementFixture(t)
	file := testStatementFile(t, books, s)
	file.Extraction = nil
	require.NoError(t, writePrivateJSON(pdf+"-extract.json", file))
	_, err := books.LoadStatement(pdf, StatementOptions{}, nil)
	require.ErrorContains(t, err, "cache is incomplete")
}

func TestStatementSidecarFreshStart(t *testing.T) {
	books, root := fixture(t, "")
	inbox := filepath.Join(root, "receipts", "bank-example-1234")
	require.NoError(t, os.Mkdir(inbox, 0700))
	pdf := filepath.Join(inbox, "November 2021.pdf")
	content := []byte("%PDF-synthetic statement")
	require.NoError(t, os.WriteFile(pdf, content, 0600))
	old := filepath.Join(root, "sources", "statements", statementHash(content))
	require.NoError(t, os.MkdirAll(old, 0700))
	link := filepath.Join(old, "source.json")
	const legacy = `{"name":"November 2021.pdf"}`
	require.NoError(t, os.WriteFile(link, []byte(legacy), 0600))
	require.NoError(t, books.ImportStatementInbox(inbox, nil))
	require.NoFileExists(t, pdf+"-extract.json")
	extraction := filepath.Join(root, "rows.json")
	require.NoError(t, os.WriteFile(extraction, []byte("{}"), 0600))
	_, err := books.LoadStatement(pdf, StatementOptions{Extraction: extraction}, nil)
	require.ErrorContains(t, err, "statement must contain transactions")
	require.NoFileExists(t, pdf+"-extract.json")
	require.NoError(t, os.WriteFile(extraction, []byte(statementJSON), 0600))
	s, err := books.LoadStatement(pdf, StatementOptions{Extraction: extraction}, nil)
	require.NoError(t, err)
	require.Equal(t, "receipts/bank-example-1234/November 2021.pdf", s.Source)
	require.Equal(t, legacy, read(t, link))
	require.Equal(t, string(content), read(t, pdf))
	files, err := os.ReadDir(inbox)
	require.NoError(t, err)
	require.Len(t, files, 2)
	require.FileExists(t, pdf+"-extract.json")
	reopened, err := Open(books.Config)
	require.NoError(t, err)
	again, err := reopened.CachedStatements()
	require.NoError(t, err)
	require.Equal(t, []*Statement{s}, again)
}

func TestBankAmountExactQuantities(t *testing.T) {
	for _, tc := range []struct {
		quantity string
		expected int64
		failure  string
	}{
		{`{"decimalMantissa":1234000000000000000000,"decimalPlaces":20}`, 1234, ""},
		{`{"decimalMantissa":1,"decimalPlaces":3}`, 0, "fractional cents"},
		{`{"decimalMantissa":9223372036854775808,"decimalPlaces":2}`, 0, "exceeds supported"},
	} {
		var tx journalTransaction
		require.NoError(t, json.Unmarshal([]byte(`{"tpostings":[{"paccount":"Bank:131.200:Checking","ptype":"RegularPosting","pamount":[{"acommodity":"$","aquantity":`+tc.quantity+`}]}]}`), &tx))
		cents, err := bankAmount(tx, "Bank:131.200:Checking")
		if tc.failure != "" {
			require.ErrorContains(t, err, tc.failure)
		} else {
			require.NoError(t, err)
			require.Equal(t, tc.expected, cents)
		}
	}
}
