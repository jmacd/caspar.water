package wat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

const invoiceAndPayment = `2025-12-31 Electric company | December pump power
    ; id: december
    ; receipt: "receipts/Power/December bill.pdf"
    Expense:615.000:Utility  $120.00
    Liability:231.000:Payable:Power  $-120.00

2026-01-15 Electric company | Partial payment
    ; id: january
    ; receipt: receipts/bank.pdf
    Liability:231.000:Payable:Power  $70.00
    Bank:131.200:Checking  $-70.00
`

func accrualFixture(t *testing.T) *Books {
	t.Helper()
	b, root := fixture(t, "")
	require.NoError(t, os.Mkdir(filepath.Join(root, "receipts", "Power"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "receipts", "Power", "December bill.pdf"), []byte("%PDF-bill"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "receipts", "bank.pdf"), []byte("%PDF-statement"), 0600))
	require.NoError(t, os.WriteFile(b.Config.ChartDefs[0], []byte(testChart+`  Liability:
    - number: "231"
      name: Accounts-Payable
`), 0600))
	config := strings.Replace(read(t, b.Config.configPath), "ledger_accounts:\n", "ledger_accounts:\n  - Liability:231.000:Payable:Power\n", 1)
	config += "accrual_checks:\n  payables: [Liability:231.000:Payable]\n"
	require.NoError(t, os.WriteFile(b.Config.configPath, []byte(config), 0600))
	cfg, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	return b
}

func TestAccrualCheck(t *testing.T) {
	b := accrualFixture(t)
	manual := b.Config.fixtureManual()
	check := func(text string) error {
		t.Helper()
		require.NoError(t, os.WriteFile(manual, []byte(text), 0600))
		err := b.Check()
		require.Equal(t, text, read(t, manual))
		return err
	}
	require.NoError(t, check(invoiceAndPayment))
	require.NoError(t, check(strings.ReplaceAll(invoiceAndPayment, `"`, "")), "hand-entered unquoted spaces are accepted")
	const last = `
2026-02-01 Electric company
    ; receipt: receipts/bank.pdf
    Liability:231.000:Payable:Power  $50.00
    Bank:131.200:Checking  $-50.00
`
	require.NoError(t, check(last+"\n"+invoiceAndPayment))
	const combined = `
2026-01-31 Electric company | January power
    ; id: january-bill
    ; receipt: receipts/power.pdf
    Expense:615.000:Utility  $80.00
    Liability:231.000:Payable:Power  $-80.00

2026-02-01 Electric company | Two invoices
    ; receipt: receipts/bank.pdf
    Liability:231.000:Payable:Power  $130.00
    Bank:131.200:Checking  $-130.00
`
	require.NoError(t, check(invoiceAndPayment+combined))
	require.NoError(t, check(strings.ReplaceAll(invoiceAndPayment, "receipts/bank.pdf", `"receipts/bank.pdf"`)))
	for _, tc := range []struct{ old, replacement, reason string }{
		{"2026-01-15", "2025-12-30", "payments exceed accrued balance"},
		{"December bill.pdf", "lost.pdf", "lost.pdf"},
		{"Power/December bill.pdf", "../wat.yaml", "invalid receipt path"},
		{"50.00", "50.01", "payments exceed accrued balance by $0.01"},
		{"receipts/bank.pdf", "receipts/bank.pdf row=1", "SHA256"},
		{"; id: december", "; id: december\n    ; cost: 2025-12-31  Expense:615.000:Utility  120.00", "cost belongs on a billing cutoff"},
		{"$120.00\n", "$120.00  ; assessment: S-0001 2025-12-01..2025-12-31\n", "assessment belongs above the first posting"},
		{"; id: december", "; id: december\n    ; amortization: 2025-12 asset invalid", "place amortization below the prepaid posting"},
	} {
		err := check(strings.ReplaceAll(invoiceAndPayment+last, tc.old, tc.replacement))
		require.ErrorContains(t, err, tc.reason)
	}
	const split = `2026-01-12 Electric company
    Bank:131.200:Checking  $-10.00
    Expense:615.000:Utility  $5.00
    Equity:218.000:Owner  $5.00
`
	require.NoError(t, os.WriteFile(manual, []byte(split), 0600))
	var out strings.Builder
	require.Error(t, b.CheckReport(&out, false))
	for _, value := range []string{"direct bank expense", "missing expense evidence", "manual.journal:1", "Electric company", "$5.00"} {
		require.Contains(t, out.String(), value)
	}
	require.Equal(t, split, read(t, manual))

	const repeated = `2021-03-09 Electric company
    Expense:615.000:Utility  $80.00  ; service-month: 2021-01
    Expense:615.000:Utility  $80.00  ; service-month: 2021-02
    Bank:131.200:Checking  $-160.00
`
	require.NoError(t, os.WriteFile(manual, []byte(repeated), 0600))
	out.Reset()
	require.Error(t, b.CheckReport(&out, false))
	require.Equal(t, 1, strings.Count(out.String(), "retired posting annotation: service-month"), out.String())
	require.Equal(t, 2, strings.Count(out.String(), "Expense:615.000:Utility  $80.00: direct bank expense"), out.String())
}

func TestMonthlyExpensesFollowPostingDates(t *testing.T) {
	b := accrualFixture(t)
	config := read(t, b.Config.configPath) + "monthly_expenses: [Expense:615.000]\n"
	require.NoError(t, os.WriteFile(b.Config.configPath, []byte(config), 0600))
	cfg, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	const journal = `2021-01-31 Electric company
    ; receipt: receipts/power.pdf
    Expense:615.000:Utility  $10
    Expense:615.000:Utility  $12
    Liability:231.000:Payable:Power  $-22

2021-02-15 Electric company | Payment
    ; receipt: "receipts/bank.pdf"
    Liability:231.000:Payable:Power  $22
    Bank:131.200:Checking  $-22
`
	require.NoError(t, os.WriteFile(cfg.fixtureManual(), []byte(journal), 0600))
	err = b.Check()
	require.ErrorContains(t, err, "2021-02  Expense:615.000: missing monthly expense")
	require.NotContains(t, err.Error(), "2021-01")
	const dated = `
2021-01-31 Electric company
    ; receipt: receipts/power.pdf
    Expense:615.000:Utility  $20  ; date: 2021-02-28
    Liability:231.000:Payable:Power  $-20  ; date: 2021-02-28
`
	require.NoError(t, os.WriteFile(cfg.fixtureManual(), []byte(journal+dated), 0600))
	require.NoError(t, b.Check())
	txs, err := b.transactions(cfg.Journal)
	require.NoError(t, err)
	r, err := b.localReadiness(billingSpan{"2021-01-01", "2021-02-28"}, txs)
	require.NoError(t, err)
	require.True(t, r.ready(), r.String())
}

func TestAccrualCheckAccountSelection(t *testing.T) {
	b := checkOperatorFixture(t)
	path := b.Config.configPath
	config := strings.Replace(read(t, path), "ledger_accounts:\n", `ledger_accounts:
  - Asset:131.200:Escrow:Taxes
  - Asset:131.200:EscrowFees
`, 1)
	const journal = `2021-03-01 Journal | Tax prepayment
    Asset:131.200:Escrow:Taxes  $15
    Equity:218.000:Owner

2021-03-02 Journal | Different account
    Asset:131.200:EscrowFees  $3
    Equity:218.000:Owner

2021-03-03 Electric company | Payment
    Liability:241.000:Treatment  $12
    Bank:131.200:Checking  $-12
`
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	check := func(settings string) error {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(config+settings), 0600))
		cfg, err := LoadConfig(path)
		require.NoError(t, err)
		books, err := Open(cfg)
		require.NoError(t, err)
		return books.Check()
	}
	require.NoError(t, check(""), "operator billing configuration does not select a payable for the audit")
	var findings auditFindings
	require.ErrorAs(t, check("accrual_checks:\n  prepayments: [Asset:131.200:Escrow]\n"), &findings)
	require.Len(t, findings, 1, "a parent must not match a sibling with a similar name")
	require.Contains(t, findings[0].reason, "missing prepayment evidence")
	require.ErrorAs(t, check("accrual_checks:\n  payables: [Liability:241.000:Treatment]\n"), &findings)
	require.Len(t, findings, 2)
	require.Contains(t, findings.Error(), "missing payable evidence")
	require.Contains(t, findings.Error(), "payments exceed accrued balance by $12.00")
}

func TestReceiptSyntax(t *testing.T) {
	hash := strings.Repeat("a", 32)
	for _, link := range []receipt{
		{path: "receipts/bank.pdf"},
		{path: "receipts/power.pdf", hash: hash},
		{path: "receipts/Bank/April bill.pdf", hash: hash, row: 17},
		{path: "receipts/Power/December bill.pdf", hash: hash},
		{path: `receipts/Bank "A"/January 2026.pdf`, hash: hash, row: 17},
	} {
		got, err := parseReceipt(link.String())
		require.NoError(t, err)
		require.Equal(t, link, got)
	}
	for _, bad := range []string{
		`"receipts/file.pdf`, "receipts/../wat.yaml", "receipts/bank.pdf row=2",
		"receipts/bank.pdf " + hash + " row=0", "receipts/bank.pdf " + hash + " row=2 junk",
		`"receipts/bank.pdf" ` + hash[:31], `"receipts/bank.pdf" ` + hash + "0",
		"receipts/bank.pdf " + strings.ToUpper(hash),
		"receipts/bank.pdf " + hash + hash, `"receipts/bank.pdf" ` + hash + hash,
		"receipts/April bill.pdf " + hash + hash + " row=17",
	} {
		_, err := parseReceipt(bad)
		require.Error(t, err, bad)
	}
}

func TestReceiptRequiresShortFingerprint(t *testing.T) {
	b, _ := fixture(t, "")
	full := statementHash([]byte("%PDF-synthetic utility bill\n"))
	check := func(hash string) error {
		t.Helper()
		journal := "2021-04-15 Journal\n    ; receipt: receipts/power.pdf " + hash + "\n" +
			"    Expense:615.000:Utility  $10\n    Equity:218.000:Owner\n"
		require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
		return b.Check()
	}
	require.ErrorContains(t, check(full), "exactly 32 lowercase hex characters")
	require.NoError(t, check(full[:32]))
	require.ErrorContains(t, check(strings.Repeat("0", 32)), "receipt fingerprint changed")
}

func TestCheckBooksPrepaidReceipt(t *testing.T) {
	b, _ := markedRecognitionFixture(t)
	const journal = `2021-01-15 ! Journal | First parcel
    ; receipt: receipts/settlement.pdf
    ` + testTaxExpense + `  $25.00
    Equity:218.000:Owner

2021-01-15 ! Journal | Second parcel
    ; id: tax-h1
    ` + testTaxAsset + `  $60.03
    Equity:218.000:Owner
`
	require.NoError(t, os.WriteFile(filepath.Join(b.Config.root, "receipts", "settlement.pdf"), []byte("%PDF-settlement"), 0600))
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(journal), 0600))
	prepayments := b.Config.AccrualChecks.Prepayments
	b.Config.AccrualChecks.Prepayments = nil
	require.NoError(t, b.Check(), "the asset number and amortization rule do not select this prepayment")
	b.Config.AccrualChecks.Prepayments = prepayments
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.checkBooks() })
	require.Contains(t, frame.text, "Accrual and receipt exceptions (1)")
	require.Contains(t, frame.text, "Second parcel")
	require.Contains(t, frame.text, "missing prepayment evidence")
	key(tcell.KeyF7, 0)
	for _, r := range "settlement" {
		key(tcell.KeyRune, r)
	}
	key(tcell.KeyEnter, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "id: tax-h1")
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "The books pass")
	require.Equal(t, 2, strings.Count(read(t, b.Config.fixtureManual()), "receipt: receipts/settlement.pdf"))
}

func TestReceiptsInOriginalForm(t *testing.T) {
	b := accrualFixture(t)
	d, err := b.NewDraft()
	require.NoError(t, err)
	entry := Entry{Date: "2025-12-31", Payee: "Electric company", Postings: []Posting{
		{"Expense:615.000:Utility", "120"}, {"Liability:231.000:Payable:Power", "-120"},
	}}
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.entryForm(d, entry, ui.menu, 0) })
	require.Contains(t, key(tcell.KeyF7, 0).text, "December bill.pdf")
	for _, r := range "december" {
		key(tcell.KeyRune, r)
	}
	require.Contains(t, key(tcell.KeyEnter, 0).text, "1 attached")
	key(tcell.KeyF2, 0)
	key(tcell.KeyF7, 0)
	for _, r := range "bank" {
		key(tcell.KeyRune, r)
	}
	require.Contains(t, key(tcell.KeyEnter, 0).text, "2 attached")
	key(tcell.KeyF2, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved")
	text := read(t, d.target)
	require.Contains(t, text, `; receipt: "receipts/Power/December bill.pdf" `+statementHash([]byte("%PDF-bill"))[:32]+"\n")
	require.Contains(t, text, "; receipt: receipts/bank.pdf")
	require.Equal(t, 1, strings.Count(text, "December bill.pdf"))
	require.NoError(t, b.Check())
	rev, edit, err := b.EditDraft(d.id)
	require.NoError(t, err)
	edit.Description = "revised"
	_, err = rev.Preview(edit)
	require.NoError(t, err)
	_, err = rev.Save()
	require.NoError(t, err)
	require.Contains(t, read(t, d.target), "; receipt: receipts/bank.pdf")
	entries, err := b.JournalEntries()
	require.NoError(t, err)
	require.Len(t, FilterJournalEntries(entries, "bank.pdf"), 1)
	next, value, err := b.EditDraft(d.id)
	require.NoError(t, err)
	_, err = next.Preview(value)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(b.Config.root, "receipts", "bank.pdf"), []byte("%PDF-changed"), 0600))
	_, err = next.Save()
	require.ErrorContains(t, err, "receipt fingerprint changed")
	require.ErrorContains(t, b.Check(), "receipt fingerprint changed")
}

func TestReceiptOnAnnotatedInvoice(t *testing.T) {
	b := accrualFixture(t)
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(invoiceAndPayment), 0600))
	draft, entry, err := b.EditDraft("december")
	require.NoError(t, err)
	require.NoError(t, b.toggleReceipt(&entry, "receipts/power.pdf"))
	_, err = draft.Preview(entry)
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	text := read(t, draft.target)
	require.Contains(t, text, `receipt: "receipts/Power/December bill.pdf"`)
	require.Contains(t, text, "receipt: receipts/power.pdf")
	require.NoError(t, b.Check())
}

func TestStatementReceiptsAndSettlement(t *testing.T) {
	b := accrualFixture(t)
	invoice, _, _ := strings.Cut(invoiceAndPayment, "\n\n")
	invoice = strings.ReplaceAll(invoice, "2025-12", "2021-03")
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(invoice+"\n"), 0600))
	extraction := filepath.Join(b.Config.root, "extraction.json")
	require.NoError(t, os.WriteFile(extraction, []byte(statementJSON), 0600))
	statement, err := b.LoadStatement(filepath.Join(b.Config.root, "receipts", "bank.pdf"), StatementOptions{Extraction: extraction}, nil)
	require.NoError(t, err)
	d, entry, err := b.StatementDraft(statement, 1)
	require.NoError(t, err)
	entry.Payee = "Electric company"
	entry.Postings[1].Account = "Liability:231.000:Payable:Power"
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.entryForm(d, entry, ui.menu, 0) })
	key(tcell.KeyF7, 0)
	frame := key(tcell.KeyF3, 0)
	require.Contains(t, frame.text, "bank.pdf")
	require.NotContains(t, frame.text, "December bill.pdf")
	for _, r := range "power.pdf" {
		key(tcell.KeyRune, r)
	}
	key(tcell.KeyEnter, 0)
	key(tcell.KeyF2, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved")
	text := read(t, d.target)
	require.Contains(t, text, "; receipt: receipts/bank.pdf "+statement.Hash[:32]+" row=2")
	require.Contains(t, text, "; receipt: receipts/power.pdf")
	require.NotContains(t, text, "bank-description")
	require.NotContains(t, text, "settles:")
	require.NoError(t, b.Check())
	require.NoError(t, os.Remove(filepath.Join(b.Config.root, "receipts", "power.pdf")))
	require.ErrorContains(t, b.Check(), "power.pdf")
}

func TestCheckBooksReceiptWorkflow(t *testing.T) {
	const first = `2021-02-01 Electric company | Pump one
    ; id: pump-one
    Expense:615.000:Utility  $12
    Equity:218.000:Owner  $-12

`
	const second = `2021-02-01 ! Electric company | Pump two
    ; keep my note
    Expense:615.000:Utility  $23  ; date: 2021-01-31
    Equity:218.000:Owner  $-23    ; another note
`
	journal := first + strings.ReplaceAll(second, "\n", "\r\n")
	b, _ := fixture(t, journal)
	path := b.Config.fixtureManual()
	var app *tview.Application
	frame, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.checkBooks()
	})
	require.Contains(t, frame.text, "Accrual and receipt exceptions (2)")
	require.Contains(t, frame.text, "Pump two")
	key(tcell.KeyDown, 0)
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Receipts only")
	require.Contains(t, key(tcell.KeyF7, 0).text, "power.pdf")
	key(tcell.KeyEnter, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "receipt: receipts/power.pdf")
	require.Equal(t, journal, read(t, path), "preview must not change any entry")
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Accrual and receipt exceptions (1)")
	line := "    ; receipt: receipts/power.pdf " + statementHash([]byte("%PDF-synthetic utility bill\n"))[:32] + "\r\n"
	require.Equal(t, strings.Replace(journal, "    Expense:615.000:Utility  $23", line+"    Expense:615.000:Utility  $23", 1), read(t, path))
	require.Contains(t, app.GetFocus().(*tview.Table).GetCell(1, 1).Text, "Pump one")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Revise working transaction")
	key(tcell.KeyF7, 0)
	key(tcell.KeyEnter, 0)
	key(tcell.KeyF2, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "The books pass")
	require.Equal(t, 2, strings.Count(read(t, path), "receipt: receipts/power.pdf"))
}

func TestCheckBooksDirectPickerAndCancel(t *testing.T) {
	const journal = `2021-03-02 Journal | First
    Expense:615.000:Utility  $5
    Equity:218.000:Owner  $-5

2021-03-03 Journal | Second
    Expense:615.000:Utility  $6
    Equity:218.000:Owner  $-6

2021-03-04 Journal | Third
    Expense:615.000:Utility  $7
    Equity:218.000:Owner  $-7
`
	b, _ := fixture(t, journal)
	var app *tview.Application
	_, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.checkBooks()
	})
	key(tcell.KeyDown, 0)
	require.Contains(t, key(tcell.KeyF7, 0).text, "power.pdf")
	key(tcell.KeyEnter, 0)
	key(tcell.KeyEscape, 0)
	row, _ := app.GetFocus().(*tview.Table).GetSelection()
	require.Equal(t, 2, row)
	require.Equal(t, journal, read(t, b.Config.fixtureManual()))
	key(tcell.KeyF7, 0)
	key(tcell.KeyEnter, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "Journal | Second")
	key(tcell.KeyF2, 0)
	frame := key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Accrual and receipt exceptions (2)")
	row, _ = app.GetFocus().(*tview.Table).GetSelection()
	require.Equal(t, 2, row)
	require.Contains(t, app.GetFocus().(*tview.Table).GetCell(row, 1).Text, "Third")
	require.Contains(t, key(tcell.KeyEscape, 0).text, "Bank statements")
}

func TestReceiptRevisionRejectsStaleEntry(t *testing.T) {
	const journal = `2021-03-01 * Journal | Power
    Expense:615.000:Utility  $5
    Equity:218.000:Owner  $-5
`
	b, _ := fixture(t, journal)
	var findings auditFindings
	require.ErrorAs(t, b.Check(), &findings)
	d, err := b.receiptDraft(findings[0].tx)
	require.NoError(t, err)
	_, err = d.previewReceipts([]receipt{{path: "receipts/power.pdf"}})
	require.NoError(t, err)
	changed := strings.Replace(journal, "Power", "Other", 1)
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(changed), 0600))
	_, err = d.Save()
	require.ErrorContains(t, err, "journal changed")
	_, err = b.receiptDraft(findings[0].tx)
	require.ErrorContains(t, err, "checked transaction changed")
	require.Equal(t, changed, read(t, b.Config.fixtureManual()))
}

func TestReceiptRevisionRespectsReconciliation(t *testing.T) {
	b, statement, _ := statementFixture(t)
	recordStatement(t, b, statement)
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	d, err := b.receiptDraft(&txs[1])
	require.NoError(t, err)
	_, err = d.previewReceipts([]receipt{{path: "receipts/power.pdf"}})
	require.ErrorContains(t, err, "keep the statement receipt")
	links := []receipt{bankReceipt(txs[1].receipts), {path: "receipts/power.pdf"}}
	_, err = d.previewReceipts(links)
	require.NoError(t, err)
	original := read(t, d.target)
	require.NoError(t, b.FinishReconciliation(statement))
	_, err = d.Save()
	require.ErrorContains(t, err, "locked by finished bank reconciliation")
	_, err = b.receiptDraft(&txs[1])
	require.ErrorContains(t, err, "locked by finished bank reconciliation")
	require.Equal(t, original, read(t, d.target))
}
