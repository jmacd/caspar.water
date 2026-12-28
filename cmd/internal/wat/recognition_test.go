package wat

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

const (
	testTaxAsset           = "Asset:174.001:Prepaid:Taxes:Plant:Test-Parcel"
	testTaxExpense         = "Expense:408.101:Tax:Property:Plant:Test-Parcel"
	testTaxLiability       = "Liability:236.001:Tax:Accrued:Plant:Test-Parcel"
	testInsuranceAsset     = "Asset:174.001:Prepaid:Insurance"
	testInsuranceLiability = "Liability:231.002:Payable:Insurance"
)

func recognitionFixture(t *testing.T) (*Books, string) {
	t.Helper()
	b, _ := fixture(t, "")
	chart := strings.Replace(testChart, "  Equity:", `    - number: "174"
      name: Prepayments
  Equity:`, 1)
	chart = strings.Replace(chart, "  Expense:", `  Liability:
    - number: "231"
      name: Accounts-Payable
    - number: "236"
      name: Tax-Accrued
  Expense:
    - number: "408.1"
      name: Property-Taxes
    - number: "684"
      name: General-Insurance`, 1)
	require.NoError(t, os.WriteFile(b.Config.ChartDefs[0], []byte(chart), 0600))
	config := read(t, b.Config.configPath)
	for _, name := range []string{testTaxAsset, testTaxExpense, testTaxLiability, testInsuranceAsset, testInsuranceLiability, "Expense:684.000:Insurance:General"} {
		config = strings.Replace(config, "ledger_accounts:\n", "ledger_accounts:\n  - "+name+"\n", 1)
	}
	config += "accrual_checks:\n  prepayments: [Asset:174.001:Prepaid]\n  payables: [Liability:231.002]\n"
	require.NoError(t, os.WriteFile(b.Config.configPath, []byte(config), 0600))
	cfg, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	bank := bankJournal(t, b, "Bank:131.200:Checking")
	require.NoError(t, os.WriteFile(filepath.Join(b.Config.root, "receipts", "tax.pdf"), []byte("%PDF-tax"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(b.Config.root, "receipts", "policy.pdf"), []byte("%PDF-policy"), 0600))
	require.NoError(t, os.WriteFile(bank, []byte(`2022-03-04 Journal | Test tax payment
    ; id: test-tax
    ; receipt: receipts/tax.pdf
    Bank:131.200:Checking  $-150.03
    Equity:218.000:Owner  $30
    `+testTaxAsset+`  $120.03

2023-10-25 Journal | Insurance premium
    ; id: test-insurance
    ; receipt: receipts/policy.pdf
    Bank:131.200:Checking  $-120.05
    `+testInsuranceAsset+`  $120.05
`), 0600))
	return b, bank
}

func TestRecognitionTaxFromSplitPayment(t *testing.T) {
	b, bank := recognitionFixture(t)
	original := read(t, bank)
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	_, err = s.plan(1, "2022-H1", "asset")
	require.ErrorContains(t, err, "not a supported")
	p, err := s.plan(3, "2022-H1", "asset")
	require.NoError(t, err)
	require.Contains(t, p.preview, "credit balance on 2022-01-31")
	require.Equal(t, 1, strings.Count(p.preview, "WARNING:"))
	require.Equal(t, 6, strings.Count(p.preview, "  Dr "))
	require.NotContains(t, p.preview, "Projected running balances")
	require.NotContains(t, p.preview, "| asset ")
	require.Equal(t, 6, strings.Count(p.journal, "amortizes: test-tax"))
	require.NotContains(t, p.journal, "Bank:")
	require.NotContains(t, p.journal, "Equity:218")
	_, err = p.apply(p.token, false)
	require.ErrorContains(t, err, "acknowledge")
	_, err = p.apply("wrong token", true)
	require.ErrorContains(t, err, "review token")
	a, err := s.plan(3, "2022-H1", "")
	require.NoError(t, err)
	require.False(t, a.warnings)
	require.Equal(t, 7, strings.Count(a.journal, "amortizes: test-tax"))
	require.Contains(t, a.journal, "amortizes: test-tax 1 clear")
	require.Contains(t, a.journal, "amortizes: test-tax 1 6/6")
	require.NotContains(t, a.journal, "1/7")
	require.Contains(t, a.preview, "2022-01-31  Dr "+testTaxExpense+"  Cr "+testTaxLiability+"  $20.01")
	require.Contains(t, a.preview, "2022-03-04  Dr "+testTaxLiability+"  Cr "+testTaxAsset+"  $40.02")
	require.Contains(t, a.preview, "2022-03-31  Dr "+testTaxExpense+"  Cr "+testTaxAsset+"  $20.01")
	require.Equal(t, 7, strings.Count(a.preview, "  Dr "))
	require.NotContains(t, a.preview, "| asset ")
	require.Empty(t, read(t, b.Config.fixtureManual()))
	_, err = b.SpreadPosting("test-tax", testTaxAsset, "2022-H1", "accrual", true, false)
	require.NoError(t, err)
	require.Equal(t, original, strings.Replace(read(t, bank), a.marker.comment()+"\n", "", 1))
	txs, err := b.transactions(a.snapshot.target)
	require.NoError(t, err)
	total := int64(0)
	for _, tx := range txs {
		n, err := bankAmount(tx, testTaxExpense)
		require.NoError(t, err)
		total += n
	}
	require.Equal(t, int64(12003), total, "recognize only the selected debit")
	saved := read(t, a.snapshot.target)
	require.Contains(t, saved, "2022-06-30 Journal")
	out, err := b.SpreadPosting("test-tax", testTaxAsset, "2030-H2", "asset", true, false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded; no new entries")
	require.Contains(t, out, "Coverage 2022-01-01 through 2022-06-30 | accounting method: accrual")
	require.Equal(t, saved, read(t, a.snapshot.target))
	// A partial batch must never trigger generation of a second full set.
	require.NoError(t, os.WriteFile(a.snapshot.target, []byte(saved[:strings.Index(saved, "2022-06-30 Journal")]), 0600))
	_, err = b.SpreadPosting("test-tax", testTaxAsset, "2022-H1", "asset", true, false)
	require.ErrorContains(t, err, "incomplete")
}

func TestRecognitionCoverageAndWarnings(t *testing.T) {
	_, ok := recognitionFor("Asset:174.001:Unpaid:Taxes:Plant:Test-Parcel")
	require.False(t, ok)
	tax, ok := recognitionFor(testTaxAsset)
	require.True(t, ok)
	span, lines, err := tax.schedule("2023-12-31", "2023-H2", "accrual", 605)
	require.NoError(t, err)
	require.Equal(t, billingSpan{"2023-07-01", "2023-12-31"}, span)
	require.Equal(t, int64(505), lines[6].cents)
	require.Equal(t, testTaxAsset, lines[5].credit, "month ending on the payment date releases the prepaid asset")
	b, _ := recognitionFixture(t)
	original := `2023-11-30 Journal | Already recognized part of premium
    Expense:684.000:Insurance:General  $1
    Asset:174.001:Prepaid:Insurance  $-1

2023-11-30 Journal | Previously applied cutoff
    ; id: billing-close-2023-11-01..2023-11-30
    ; billing-close: 2023-11-01..2023-11-30
    ; billing-count: 0
    ; billing-expenses: ` + strings.Repeat("0", 64) + "\n"
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(original), 0600))
	s, err := b.recognitionSource("test-insurance")
	require.NoError(t, err)
	p, err := s.plan(2, "2023-11", "")
	require.NoError(t, err)
	require.Equal(t, 12, strings.Count(p.journal, "Monthly amortization"))
	require.Contains(t, p.preview, "2024-02-29  Dr Expense:684.000:Insurance:General  Cr "+testInsuranceAsset+"  $10.01")
	require.Contains(t, p.preview, "2024-10-31  Dr Expense:684.000:Insurance:General  Cr "+testInsuranceAsset+"  $10.00")
	require.Contains(t, p.preview, "WARNING: applied billing")
	require.Equal(t, 1, strings.Count(p.preview, "check for prior recognition"))
	require.Contains(t, p.preview, "postings: 2; first: 2023-11-30")
	require.Equal(t, 12, strings.Count(p.preview, "  Dr "))
	require.NotContains(t, p.preview, "| asset ")
	require.NotContains(t, p.journal, "billing-close:")
	changed := strings.NewReplacer("$1\n", "$2\n", "$-1\n", "$-2\n").Replace(original)
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(changed), 0600))
	_, err = p.apply(p.token, true)
	require.ErrorContains(t, err, "journal changed")
	_, err = b.SpreadPosting("test-insurance", testInsuranceAsset, "2023-11", "asset", true, false)
	require.ErrorContains(t, err, "WARNING: applied billing")
	require.ErrorContains(t, err, "--acknowledge")
	require.NoFileExists(t, p.snapshot.target)
	require.Equal(t, changed, read(t, b.Config.fixtureManual()))
}

func TestRecognitionEditorRequiresSavedPosting(t *testing.T) {
	b, bank := recognitionFixture(t)
	original := read(t, bank)
	d, e, err := b.EditDraft("test-tax")
	require.NoError(t, err)
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.entryForm(d, e, ui.menu, 10) })
	frame := key(tcell.KeyF5, 0)
	require.Contains(t, frame.text, "Tax coverage")
	require.Contains(t, frame.text, "2022-H1")
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "Revise existing transaction")
	key(tcell.KeyRune, '1')
	require.Contains(t, key(tcell.KeyF5, 0).text, "Save the source transaction")
	require.Equal(t, original, read(t, bank))
	require.Empty(t, read(t, b.Config.fixtureManual()))
}

func TestRecognitionInsuranceFromJournalHistory(t *testing.T) {
	b, bank := recognitionFixture(t)
	original := read(t, bank)
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.journalEntryList("test-insurance") })
	require.Contains(t, key(tcell.KeyF5, 0).text, "Select the asset posting")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Policy effective month")
	var frame terminalFrame
	for _, r := range "2023-11" {
		frame = key(tcell.KeyRune, r)
	}
	require.Contains(t, frame.text, "Policy effective month")
	require.Contains(t, frame.text, "Review amortization schedule")
	require.Contains(t, frame.text, "2024-02-29")
	frame = key(tcell.KeyBackspace2, 0)
	require.Contains(t, frame.text, "Cannot preview")
	require.NotContains(t, frame.text, "2024-02-29")
	require.Contains(t, key(tcell.KeyRune, '1').text, "2024-02-29")
	require.Empty(t, read(t, b.Config.fixtureManual()))
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Schedule applied")
	require.Equal(t, 12, strings.Count(read(t, b.Config.journalAt(syntheticJournal, "2023-10-25")), "amortizes: test-insurance"))
	require.Contains(t, read(t, bank), "amortization: 2023-11 asset")
	require.Equal(t, strings.Count(original, "Bank:"), strings.Count(read(t, bank), "Bank:"))
}

// Exercise the one-off conversion tools against their actual input format,
// independently of how a new schedule is written.
func oldSchedule(t *testing.T, p *recognitionPlan, id string, number int, coverage, method, evidence string) string {
	t.Helper()
	var text strings.Builder
	for i, line := range p.lines {
		entry := Entry{Date: line.date, Payee: "Journal", Description: line.purpose + " " + coverage,
			comments: []string{"recognition-source: " + id, "recognition-posting: " + strconv.Itoa(number),
				evidence, "recognition-coverage: " + coverage, "recognition-method: " + method},
			Postings: []Posting{{line.debit, formatCents(line.cents)}, {line.credit, formatCents(-line.cents)}}}
		data, err := entry.render(p.snapshot.accounts, fmt.Sprintf("%s-%02d", spreadKey(id, number), i+1))
		require.NoError(t, err)
		text.WriteString(data + "\n")
	}
	return text.String()
}

func TestCutoverIndependentReviewCopy(t *testing.T) {
	b, _ := recognitionFixture(t)
	old := map[string]string{}
	for _, tc := range []struct {
		id, coverage string
		posting      int
	}{{"test-tax", "2022-H1", 3}, {"test-insurance", "2023-11", 2}} {
		s, err := b.recognitionSource(tc.id)
		require.NoError(t, err)
		p, err := s.plan(tc.posting, tc.coverage, "")
		require.NoError(t, err)
		old[p.snapshot.target] = oldSchedule(t, p, tc.id, tc.posting, tc.coverage, strings.Fields(p.marker.value)[1], "recognition-digest: "+s.digest)
	}
	for path, data := range old {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	}
	settings, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	b, err = Open(settings)
	require.NoError(t, err)
	// Coverage predates the payments and has a verified empty expense list.
	const marker = `
2021-01-31 Journal | Cutoff
    ; id: billing-close-2021-01-01..2021-01-31
    ; billing-close: 2021-01-01..2021-01-31
    ; billing-count: 0
    ; billing-expenses: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
`
	original := read(t, b.Config.fixtureManual()) + marker
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(original), 0600))
	_, err = cutoverGit(b.Config.root, "init", "--quiet", "--template=")
	require.NoError(t, err)
	_, err = cutoverGit(b.Config.root, "add", ".")
	require.NoError(t, err)
	_, err = cutoverGit(b.Config.root, "-c", "user.name=Wat Test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "Synthetic baseline")
	require.NoError(t, err)
	copy := filepath.Join(t.TempDir(), "review")
	out, err := b.ReviewEvidenceCopy(copy, true)
	require.NoError(t, err)
	require.Contains(t, out, "2 recognition schedule(s), 19 entries, 2 source payment(s)")
	rel, err := filepath.Rel(b.Config.root, b.Config.fixtureManual())
	require.NoError(t, err)
	converted := read(t, filepath.Join(copy, rel))
	synthetic := filepath.Join(copy, "books", "2022", "synthetic.journal")
	convertedSchedule := read(t, synthetic)
	require.NotContains(t, convertedSchedule, "recognition-digest:")
	require.NotContains(t, converted, "billing-expenses:")
	require.Contains(t, converted, "billing-evidence-version: 2")
	require.NoFileExists(t, filepath.Join(copy, recognitionSourcesFile))
	require.Contains(t, read(t, filepath.Join(copy, "books", "2021", "bank-checking.journal")), testTaxAsset+"  $120.03\n        ; amortization: 2022-H1 accrual ")
	require.Equal(t, original, read(t, b.Config.fixtureManual()))
	_, err = b.ReviewEvidenceCopy(copy, true)
	require.ErrorContains(t, err, "already exists")
	_, err = b.ReviewEvidenceCopy(b.Config.root, true)
	require.ErrorContains(t, err, "separate")
	_, err = b.ReviewEvidenceCopy(copy, false)
	require.NoError(t, err)
	configPath := filepath.Join(copy, filepath.Base(b.Config.configPath))
	cfg, err := LoadConfig(configPath)
	require.NoError(t, err)
	runtime, err := OpenPrepared(cfg)
	require.NoError(t, err)
	require.NoError(t, runtime.Check())
	out, err = runtime.SpreadPosting("test-tax", testTaxAsset, "2022-H1", "", false, false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded")
	require.NoError(t, os.WriteFile(synthetic, []byte(strings.Replace(convertedSchedule, "$20.01", "$20.02", 1)), 0600))
	_, err = b.ReviewEvidenceCopy(copy, false)
	require.ErrorContains(t, err, "changed workspace file")
	// Even if the bank amount still balances, a changed source is not a verified schedule.
	bank := bankJournal(t, b, "Bank:131.200:Checking")
	require.NoError(t, os.WriteFile(bank, []byte(strings.Replace(read(t, bank), "Test tax payment", "Edited memo", 1)), 0600))
	_, err = b.evidenceCandidate()
	require.ErrorContains(t, err, "recognition source fingerprint")
}

func TestYearDirectoryRecognitionUsesPaymentYear(t *testing.T) {
	b, bank := recognitionFixture(t)
	source := read(t, bank)
	dir := b.Config.booksDir()
	s, err := b.recognitionSource("test-insurance")
	require.NoError(t, err)
	p, err := s.plan(2, "2023-11", "")
	require.NoError(t, err)
	require.NoDirExists(t, filepath.Join(dir, "2023"))
	_, err = p.apply(p.token, true)
	require.NoError(t, err)
	schedule := read(t, filepath.Join(dir, "2023", "synthetic.journal"))
	require.Equal(t, 12, strings.Count(schedule, "amortizes: test-insurance"))
	require.Contains(t, schedule, "2024-10-31 Journal")
	require.NoDirExists(t, filepath.Join(dir, "2024"))
	require.Equal(t, source, strings.Replace(read(t, bank), p.marker.comment()+"\n", "", 1))
	require.NoError(t, b.Check())
}

func markedRecognitionFixture(t *testing.T) (*Books, string) {
	t.Helper()
	b, bank := recognitionFixture(t)
	path := b.Config.configPath
	cfgText := read(t, path) + `
evidence_version: 2
recognition_rules:
  - kind: insurance
    asset: Asset:174.001:Prepaid:Insurance
    expense: Expense:684.000:Insurance:General
    liability: ` + testInsuranceLiability + `
    billing_check: monthly_expense
  - kind: plant_tax
    asset: ` + testTaxAsset + `
    expense: ` + testTaxExpense + `
    liability: ` + testTaxLiability + "\n"
	require.NoError(t, os.WriteFile(path, []byte(cfgText), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	return b, bank
}

func TestRecognitionManualPrepayments(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	manual := b.Config.fixtureManual()
	const sources = `2021-01-15 ! Journal | Owner-funded tax
    ; id: tax-h1
    ; receipt: receipts/tax.pdf
    ` + testTaxAsset + `  $60.03
    Equity:218.000:Owner

2021-07-01 ! Journal | Tax payable
    ; id: tax-h2
    ; receipt: receipts/tax.pdf
    ` + testTaxAsset + `  $66.03
    ` + testTaxLiability + `

2021-02-19 ! Journal | Owner-funded policy
    ; id: policy
    ; receipt: receipts/policy.pdf
    ` + testInsuranceAsset + `  $120.05
    Equity:218.000:Owner
`
	require.NoError(t, os.WriteFile(manual, []byte(sources), 0600))
	settlement := read(t, bank) + `
2022-01-25 Journal | Settle tax payable
    ` + testTaxLiability + `  $66.03
    Bank:131.200:Checking  $-66.03
`
	require.NoError(t, os.WriteFile(bank, []byte(settlement), 0600))
	for _, tc := range []struct {
		id, coverage, first string
		months              int
	}{{"tax-h1", "2021-H1", "2021-01-31", 6}, {"tax-h2", "2021-H2", "2021-07-31", 6}, {"policy", "2021-01", "2021-01-31", 12}} {
		before := read(t, manual)
		s, err := b.recognitionSource(tc.id)
		require.NoError(t, err)
		p, err := s.plan(1, tc.coverage, "")
		require.NoError(t, err)
		require.Equal(t, before, read(t, manual))
		require.Equal(t, tc.first, p.lines[0].date)
		require.NotContains(t, p.journal, testTaxLiability)
		require.NotContains(t, p.journal, "Bank:")
		if tc.id == "policy" {
			require.Contains(t, p.preview, "accounting method: accrual")
			require.Len(t, p.lines, tc.months+1)
			require.Contains(t, p.preview, "2021-01-31  Dr Expense:684.000:Insurance:General  Cr "+testInsuranceLiability+"  $10.01")
			require.Contains(t, p.preview, "2021-02-19  Dr "+testInsuranceLiability+"  Cr "+testInsuranceAsset+"  $10.01")
			require.NotContains(t, p.preview, "taxes payable")
			rule, ok := b.Config.recognitionRule(testInsuranceAsset)
			require.True(t, ok)
			summary := p.scheduleSummary(rule)
			require.Contains(t, summary, "Insurance payable")
			require.Contains(t, summary, "Debit insurance payable; credit prepaid insurance.")
			require.NotContains(t, summary, "Plant property tax")
		} else {
			require.Contains(t, p.preview, "accounting method: asset")
			require.Len(t, p.lines, tc.months)
		}
		require.False(t, p.warnings, p.warningText)
		_, err = b.SpreadPosting(tc.id, s.tx.Postings[0].Account, tc.coverage, "", true, false)
		require.NoError(t, err)
		require.Equal(t, before, strings.Replace(read(t, manual), p.marker.comment()+"\n", "", 1))
	}
	require.Equal(t, settlement, read(t, bank))
	b, err := OpenPrepared(b.Config)
	require.NoError(t, err)
	require.NoError(t, b.Check())
	out, err := b.SpreadPosting("tax-h2", testTaxAsset, "2021-H2", "", false, false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded")
	txs, err := b.transactions(b.Config.Journal)
	require.NoError(t, err)
	readiness, err := b.localReadiness(billingSpan{"2021-01-15", "2021-12-31"}, txs)
	require.NoError(t, err)
	require.Len(t, readiness.Checks, 12)
	require.True(t, readiness.ready(), readiness.String())
	for _, tc := range []struct {
		account, date string
		cents         int64
	}{
		{testTaxAsset, "2021-12-31", 0},
		{testInsuranceAsset, "2021-01-31", 0},
		{testInsuranceLiability, "2021-01-31", -1001},
		{testInsuranceLiability, "2021-02-19", 0},
		{testInsuranceAsset, "2021-02-19", 11004},
		{testInsuranceAsset, "2021-12-31", 0},
		{testTaxLiability, "2021-12-31", -6603},
		{testTaxLiability, "2022-01-25", 0},
	} {
		balance, err := b.serviceBalance(tc.account, tc.date)
		require.NoError(t, err)
		require.Equal(t, tc.cents, balance, "%s on %s", tc.account, tc.date)
	}
}

func TestRecognitionInsuranceAccrual(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	s, err := b.recognitionSource("test-insurance")
	require.NoError(t, err)
	_, err = s.plan(2, "2023-08", "asset")
	require.ErrorContains(t, err, "precedes funding")
	p, err := s.plan(2, "2023-08", "")
	require.NoError(t, err)
	require.Len(t, p.lines, 13)
	require.Equal(t, testInsuranceLiability, p.lines[0].credit)
	require.Equal(t, testInsuranceLiability, p.lines[1].credit)
	require.Equal(t, recognitionLine{"2023-10-25", testInsuranceLiability, testInsuranceAsset, "Clear recognized accrual", 2002}, p.lines[2])
	require.Equal(t, testInsuranceAsset, p.lines[3].credit)
	_, err = p.apply(p.token, false)
	require.NoError(t, err)
	require.Contains(t, read(t, bank), "amortization: 2023-08 accrual ")
	require.NoError(t, b.Check())
	saved := read(t, p.snapshot.target)
	out, err := b.SpreadPosting("test-insurance", testInsuranceAsset, "2023-08", "", true, false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded")
	require.Equal(t, saved, read(t, p.snapshot.target))
}

func TestRecognitionRejectsInvalidFunding(t *testing.T) {
	b, _ := markedRecognitionFixture(t)
	for _, tc := range []struct {
		asset, credit, coverage, method, problem string
	}{
		{testInsuranceAsset, testTaxLiability, "2021-01", "", "unsupported recognition funding"},
		{testInsuranceAsset, testInsuranceLiability, "2021-01", "", "bank or owner payment"},
		{testTaxAsset, "Income:421.000:Misc", "2021-H1", "", "unsupported recognition funding"},
		{testTaxAsset, testTaxLiability, "2021-H1", "accrual", "use --method asset"},
		{testTaxAsset, "Equity:218.000:Owner  $-60  ; date: 2021-03-05", "2021-H1", "", "must be dated with the source"},
	} {
		entry := "2021-03-04 Journal | Prepayment\n    ; id: invalid\n    " + tc.asset + "  $60\n    " + tc.credit + "\n"
		require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(entry), 0600))
		_, err := b.SpreadPosting("invalid", tc.asset, tc.coverage, tc.method, false, false)
		require.ErrorContains(t, err, tc.problem)
	}
}

func TestReadableRecognitionRecordsNewSources(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	source := read(t, bank)
	path := b.Config.configPath
	want := source
	legacy := map[string]string{}
	migrated := source
	for _, tc := range []struct {
		id                       string
		number                   int
		coverage, method, anchor string
	}{{"test-tax", 3, "2022-H1", "accrual", testTaxAsset + "  $120.03\n"}, {"test-insurance", 2, "2023-11", "asset", testInsuranceAsset + "  $120.05\n"}} {
		s, err := b.recognitionSource(tc.id)
		require.NoError(t, err)
		p, err := s.plan(tc.number, tc.coverage, "")
		require.NoError(t, err)
		require.NoFileExists(t, p.snapshot.target, "preview must not create a yearly journal")
		require.Equal(t, want, read(t, bank), "preview must not annotate the payment")
		require.Contains(t, p.preview, p.marker.comment())
		require.NotContains(t, p.journal, "evidence-version:")
		require.Contains(t, p.journal, "amortizes: "+tc.id+" 1 1/")
		require.Equal(t, len(p.lines), strings.Count(p.journal, "    ; "))
		require.NotContains(t, p.journal, "recognition-posting:")
		require.NotContains(t, p.journal, "recognition-digest:")
		_, err = p.apply(p.token, true)
		require.NoError(t, err)
		want = strings.Replace(want, tc.anchor, tc.anchor+p.marker.comment()+"\n", 1)
		require.Equal(t, want, read(t, bank), "only the new marker should be inserted")
		// Old schedules use the original posting position as their ID.
		legacy[p.snapshot.target] = oldSchedule(t, p, tc.id, tc.number, tc.coverage, tc.method, "recognition-evidence-version: 2")
		m, err := recognitionMarkerFor(s.tx, tc.number, tc.number, tc.coverage, tc.method, p.lines, false)
		require.NoError(t, err)
		migrated = strings.Replace(migrated, tc.anchor, tc.anchor+m.comment()+"\n", 1)
	}
	require.NoError(t, b.Check())
	dir := b.Config.booksDir()
	require.Equal(t, 7, strings.Count(read(t, filepath.Join(dir, "2022", "synthetic.journal")), "amortizes: test-tax"))
	insurance := filepath.Join(dir, "2023", "synthetic.journal")
	require.Equal(t, 12, strings.Count(read(t, insurance), "amortizes: test-insurance"))
	require.Contains(t, read(t, insurance), "2024-10-31 Journal")
	require.NoFileExists(t, filepath.Join(dir, "2024", "synthetic.journal"))
	require.NoFileExists(t, filepath.Join(dir, "2023", "manual.journal"))
	evidencePath := filepath.Join(b.Config.root, recognitionSourcesFile)
	require.NoFileExists(t, evidencePath)
	_, err := b.parseRecognitionSources([]byte("include generated/books.journal\n"))
	require.ErrorContains(t, err, "must not include other journals")
	// Reconstruct an older workspace: the schedules stay exactly as posted.
	original := sourceNotice + "include books/accounts.journal\n\n" + source
	for file, schedule := range legacy {
		require.NoError(t, os.WriteFile(file, []byte(schedule), 0600))
	}
	require.NoError(t, os.WriteFile(bank, []byte(source), 0600))
	require.NoError(t, os.WriteFile(evidencePath, []byte(original), 0600))
	require.NoError(t, os.Remove(b.Config.Journal))
	_, err = Open(b.Config)
	require.ErrorContains(t, err, "missing its recognition marker")
	require.ErrorContains(t, err, "wat recognition-markers")
	require.ErrorContains(t, b.Check(), "missing its recognition marker")
	_, err = b.SpreadPosting("test-tax", testTaxAsset, "", "", false, false)
	require.ErrorContains(t, err, "missing its recognition marker")
	report, err := RecognitionMarkers(b.Config)
	require.NoError(t, err)
	require.Contains(t, report, "2 missing recognition marker(s)")
	require.Contains(t, report, "books/2021/bank-checking.journal:6")
	require.Contains(t, report, "After "+testTaxAsset+"  $120.03")
	require.Equal(t, source, read(t, bank))
	require.Equal(t, original, read(t, evidencePath))
	for line := range strings.Lines(migrated) {
		if strings.Contains(line, "; amortization:") {
			require.Contains(t, report, line)
		}
	}
	// The saved copy names the old position; place the lock on the live
	// debit even if the bank and the other split now follow it.
	reorder := func(payment string) string {
		const others = "    Bank:131.200:Checking  $-150.03\n    Equity:218.000:Owner  $30\n"
		payment = strings.Replace(payment, others, "", 1)
		return strings.Replace(payment, "\n\n2023-10-25", "\n"+others+"\n2023-10-25", 1)
	}
	require.NoError(t, os.WriteFile(bank, []byte(reorder(source)), 0600))
	ordered, err := RecognitionMarkers(b.Config)
	require.NoError(t, err)
	require.Equal(t, strings.Replace(report, "bank-checking.journal:6", "bank-checking.journal:4", 1), ordered)
	first, _, ok := strings.Cut(migrated, "2023-10-25")
	require.True(t, ok)
	_, last, ok := strings.Cut(source, "2023-10-25")
	require.True(t, ok)
	require.NoError(t, os.WriteFile(bank, []byte(first+"2023-10-25"+last), 0600))
	_, err = OpenPrepared(b.Config)
	require.ErrorContains(t, err, "payment test-insurance schedule 2 is missing its recognition marker")
	report, err = RecognitionMarkers(b.Config)
	require.NoError(t, err)
	require.Contains(t, report, "1 missing recognition marker(s)")
	require.NotContains(t, report, "test-tax")
	require.NoError(t, os.WriteFile(bank, []byte(reorder(migrated)), 0600))
	report, err = RecognitionMarkers(b.Config)
	require.NoError(t, err)
	require.Contains(t, report, "No missing recognition markers")
	require.NoError(t, os.WriteFile(evidencePath, []byte("obsolete evidence is not a ledger input\n"), 0600))
	b, err = OpenPrepared(b.Config)
	require.NoError(t, err)
	require.NoError(t, b.Check(), "normal validation must not read the obsolete file")
	require.NoError(t, os.Remove(evidencePath))
	require.NoError(t, b.Check(), "the markers alone must verify the existing schedules")
	existing, err := b.SpreadPosting("test-tax", testTaxAsset, "", "", false, false)
	require.NoError(t, err)
	require.Contains(t, existing, "Already recorded")
	for file, schedule := range legacy {
		require.Equal(t, schedule, read(t, file))
	}
	require.NoError(t, os.WriteFile(evidencePath, []byte(original), 0600))
	require.NoError(t, os.WriteFile(bank, []byte(source), 0600))
	// Renaming a configured path is not a change of amount or custody.
	rename := func(text string) string {
		return strings.ReplaceAll(text, testInsuranceAsset, "Asset:174.001:Prepaid:Policy")
	}
	for _, file := range []string{bank, path, insurance, evidencePath} {
		require.NoError(t, os.WriteFile(file, []byte(rename(read(t, file))), 0600))
	}
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	_, err = Open(cfg)
	require.ErrorContains(t, err, "missing its recognition marker")
	report, err = RecognitionMarkers(cfg)
	require.NoError(t, err)
	require.Contains(t, report, "After Asset:174.001:Prepaid:Policy")
	// Editing the payee does not make the payment disappear. Show both
	// spellings and locations without accepting the revised transaction.
	renamed := rename(source)
	changed := strings.Replace(renamed, "Journal | Test tax payment", "Tax office | Test tax payment", 1)
	require.NoError(t, os.WriteFile(bank, []byte(changed), 0600))
	_, err = RecognitionMarkers(cfg)
	require.ErrorContains(t, err, "recognition payment source test-tax changed (payee only)")
	require.ErrorContains(t, err, `Saved:   2022-03-04 "Journal | Test tax payment"  (recognition-sources.journal:4)`)
	require.ErrorContains(t, err, `Current: 2022-03-04 "Tax office | Test tax payment"  (books/2021/`+filepath.Base(bank)+`:1)`)
	require.Equal(t, rename(original), read(t, evidencePath))
	require.Equal(t, changed, read(t, bank))
	require.NoError(t, os.WriteFile(bank, []byte(renamed), 0600))
	require.NoError(t, os.WriteFile(evidencePath, []byte(strings.Replace(rename(original), "Insurance premium", "Changed memo", 1)), 0600))
	_, err = RecognitionMarkers(cfg)
	require.ErrorContains(t, err, "recognition payment source test-insurance changed (payee or memo)")
}

func TestRecognitionNumberedLockMigration(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	source := read(t, bank)
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	p, err := s.plan(3, "2022-H1", "")
	require.NoError(t, err)
	legacy, err := recognitionMarkerFor(s.tx, 3, 3, "2022-H1", "accrual", p.lines, true)
	require.NoError(t, err)
	old := strings.Replace(source, "; id: test-tax\n", "; id: test-tax\n    ; recognition-lock-3: "+legacy.value+"\n", 1)
	schedule := oldSchedule(t, p, "test-tax", 3, "2022-H1", "accrual", "recognition-evidence-version: 2")
	require.NoError(t, os.MkdirAll(filepath.Dir(p.snapshot.target), 0700))
	require.NoError(t, os.WriteFile(p.snapshot.target, []byte(schedule), 0600))
	require.NoError(t, os.WriteFile(bank, []byte(old), 0600))
	cfg, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	_, err = Open(cfg)
	require.ErrorContains(t, err, "recognition-lock-3 is a transaction-level lock")
	require.ErrorContains(t, err, "wat recognition-markers")
	report, err := RecognitionMarkers(cfg)
	require.NoError(t, err)
	require.Contains(t, report, "Remove the old ; recognition-lock-3:")
	require.Equal(t, old, read(t, bank))
	require.NoError(t, os.WriteFile(bank, []byte(strings.Replace(old, legacy.value, legacy.value+"0", 1)), 0600))
	bad, err := RecognitionMarkers(cfg)
	require.ErrorContains(t, err, "checksum mismatch")
	require.Empty(t, bad)
	_, lock, ok := strings.Cut(report, "After "+testTaxAsset+"  $120.03\n")
	require.True(t, ok)
	const anchor = "    " + testTaxAsset + "  $120.03\n"
	require.NoError(t, os.WriteFile(bank, []byte(strings.Replace(source, anchor, anchor+lock, 1)), 0600))
	b, err = OpenPrepared(cfg)
	require.NoError(t, err)
	require.NoError(t, b.Check())
	require.Equal(t, schedule, read(t, p.snapshot.target))
}

func TestRecognitionMarkerLocksFinancialFactsNotDescriptions(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	p, err := s.plan(3, "2022-H1", "accrual")
	require.NoError(t, err)
	_, err = p.apply(p.token, true)
	require.NoError(t, err)
	d, entry, err := b.EditDraft("test-tax")
	require.NoError(t, err)
	entry.Payee, entry.Description = "Electric company", "Corrected memo"
	_, err = d.Preview(entry)
	require.NoError(t, err)
	_, err = d.Save()
	require.NoError(t, err)
	require.NoError(t, b.Check())
	payment := read(t, bank)
	require.Contains(t, payment, p.marker.comment())
	require.Contains(t, payment, "Electric company | Corrected memo")
	schedule := read(t, p.snapshot.target)
	lock := p.marker.comment() + "\n"
	relocated := strings.Replace(payment, lock, "", 1)
	for _, tc := range []struct{ name, path, data, message string }{
		{"other split", bank, strings.NewReplacer("$-150.03", "$-151.03", "$30.00", "$31.00").Replace(payment), "checksum mismatch"},
		{"other account", bank, strings.Replace(payment, "Equity:218.000:Owner", "Expense:615.000:Utility", 1), "checksum mismatch"},
		{"payment date", bank, strings.Replace(payment, "2022-03-04", "2022-03-05", 1), "recognition"},
		{"missing marker", bank, relocated, "missing its recognition marker"},
		{"duplicate marker", bank, strings.Replace(payment, lock, lock+lock, 1), "duplicate recognition marker"},
		{"wrong posting", bank, strings.Replace(relocated, "$30.00\n", "$30.00\n"+lock, 1), "unsupported posting"},
		{"on transaction", bank, strings.Replace(relocated, "; id: test-tax\n", "; id: test-tax\n"+lock, 1), "below the prepaid posting"},
		{"wrong terms", bank, strings.Replace(payment, "2022-H1 accrual", "2022-H2 accrual", 1), "checksum mismatch"},
		{"missing schedule", p.snapshot.target, "", "marker but no schedule"},
		{"changed schedule", p.snapshot.target, strings.ReplaceAll(schedule, "20.01", "20.02"), "scheduled postings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := read(t, tc.path)
			require.NotEqual(t, original, tc.data)
			require.NoError(t, os.WriteFile(tc.path, []byte(tc.data), 0600))
			t.Cleanup(func() { require.NoError(t, os.WriteFile(tc.path, []byte(original), 0600)) })
			out, err := RecognitionMarkers(b.Config)
			require.ErrorContains(t, err, tc.message)
			require.Empty(t, out, "do not supply replacement checksums for unverified entries")
		})
	}
}

func TestRecognitionMarkersSharePayment(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	text := strings.Replace(read(t, bank), "Equity:218.000:Owner", testInsuranceAsset, 1)
	require.NoError(t, os.WriteFile(bank, []byte(text), 0600))
	for _, tc := range []struct {
		number   int
		coverage string
	}{{3, "2022-H1"}, {2, "2022-01"}} {
		s, err := b.recognitionSource("test-tax")
		require.NoError(t, err)
		p, err := s.plan(tc.number, tc.coverage, "")
		require.NoError(t, err)
		_, err = p.apply(p.token, true)
		require.NoError(t, err)
	}
	require.Equal(t, 2, strings.Count(read(t, bank), "; amortization:"))
	require.NoError(t, b.Check())
	d, e, err := b.EditDraft("test-tax")
	require.NoError(t, err)
	e.Postings[0], e.Postings[1], e.Postings[2] = e.Postings[1], e.Postings[2], e.Postings[0]
	_, err = d.Preview(e)
	require.NoError(t, err)
	_, err = d.Save()
	require.NoError(t, err)
	require.NoError(t, b.Check())
	for _, asset := range []string{testInsuranceAsset, testTaxAsset} {
		out, err := b.SpreadPosting("test-tax", asset, "", "", false, false)
		require.NoError(t, err)
		require.Contains(t, out, "Already recorded")
		require.Contains(t, out, asset)
	}
}

func TestRecognitionEqualDebitsAndPaymentOrder(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	const debit = "    " + testTaxAsset + "  $120.03\n"
	const credit = "    Bank:131.200:Checking  $-240.06\n"
	const header = "2022-03-04 Journal | Taxes\n    ; id: test-tax\n    ; receipt: receipts/tax.pdf\n"
	prepare := func(postings string, number int) *recognitionPlan {
		t.Helper()
		require.NoError(t, os.WriteFile(bank, []byte(header+postings), 0600))
		s, err := b.recognitionSource("test-tax")
		require.NoError(t, err)
		p, err := s.plan(number, "2022-H1", "")
		require.NoError(t, err)
		return p
	}
	first := prepare(credit+debit+debit, 3)
	_, err := b.SpreadPosting("test-tax", testTaxAsset, "2022-H1", "", true, false)
	require.ErrorContains(t, err, "multiple postings to "+testTaxAsset)
	require.ErrorContains(t, err, "F5")
	require.Equal(t, header+credit+debit+debit, read(t, bank))
	require.NoFileExists(t, first.snapshot.target)
	second := prepare(debit+debit+credit, 2)
	require.Equal(t, first.marker.value, second.marker.value)
	require.Equal(t, first.journal, second.journal)
	_, err = second.apply(second.token, true)
	require.NoError(t, err)
	lock := second.marker.comment() + "\n"
	require.Equal(t, header+debit+debit+lock+credit, read(t, bank))
	other := prepare(debit+lock+credit+debit, 3)
	require.False(t, other.existing)
	require.NotEqual(t, other.marker.value, second.marker.value)
	_, err = other.apply(other.token, true)
	require.NoError(t, err)
	require.NoError(t, b.Check())
	require.NoError(t, os.WriteFile(bank, []byte(header+credit+debit+lock+debit+lock), 0600))
	require.Error(t, b.Check(), "a repeated lock cannot stand in for the second schedule")
}

func TestRecognitionInterruptedSaveReportsRecovery(t *testing.T) {
	b, bank := markedRecognitionFixture(t)
	original := read(t, bank)
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	p, err := s.plan(3, "2022-H1", "")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(p.snapshot.target), 0700))
	require.NoError(t, os.WriteFile(p.snapshot.target+".wat-lock", []byte("busy"), 0600))
	backup, err := p.apply(p.token, true)
	require.ErrorContains(t, err, "incomplete spread")
	require.ErrorContains(t, err, backup)
	require.Equal(t, original, read(t, backup))
	require.Contains(t, read(t, bank), p.marker.comment())
	require.Empty(t, read(t, p.snapshot.target))
	require.ErrorContains(t, b.Check(), "marker but no schedule")
}

func TestRecognitionPaymentDiagnostics(t *testing.T) {
	b := &Books{Config: Config{PayeeRegistry: true}}
	saved := journalTransaction{Date: "2022-03-04", Description: "Old name"}
	current := saved
	current.Description = "New name"
	sources := map[string]journalTransaction{"payment": saved}
	verify := func(matches ...journalTransaction) error {
		_, err := b.checkRecognitionPayments(sources, map[string][]journalTransaction{"payment": matches})
		return err
	}
	missing := verify()
	require.ErrorContains(t, missing, "payment is missing")
	require.ErrorContains(t, missing, "generated/books.journal")
	require.ErrorContains(t, missing, "Do not include recognition-sources.journal")
	require.ErrorContains(t, verify(saved, saved), "payment is ambiguous")
	require.ErrorContains(t, verify(current), "alias in payees.yaml")
	current.Comment = "Updated reference"
	err := verify(current)
	require.ErrorContains(t, err, "transaction metadata")
	require.NotContains(t, err.Error(), "payee only")
	require.NotContains(t, err.Error(), "alias")
}

func TestRecognitionPreviewContrast(t *testing.T) {
	const preview = "Source test\n2022-01-31  Dr Expense  Cr Asset  $20.01\nWARNING: prior [red] posting\nTarget: manual.journal"
	require.Equal(t, preview, recognitionPreviewText(preview, false))
	screen := tcell.NewSimulationScreen("UTF-8")
	require.NoError(t, screen.Init())
	t.Cleanup(screen.Fini)
	view := tview.NewTextView().SetDynamicColors(true).SetText(recognitionPreviewText(preview, true))
	view.SetRect(0, 0, 65, 6)
	view.Draw(screen)
	styleAt := func(row int) (tcell.Color, tcell.AttrMask) {
		_, _, style, _ := screen.GetContent(0, row)
		color, _, attrs := style.Decompose()
		return color, attrs
	}
	entry, _ := styleAt(1)
	warning, attrs := styleAt(2)
	source, _ := styleAt(0)
	target, _ := styleAt(3)
	require.NotEqual(t, entry, warning)
	require.NotEqual(t, entry, source)
	require.NotZero(t, attrs&tcell.AttrBold)
	require.Equal(t, source, target, "warning styling must not bleed onto other lines")
	require.Equal(t, preview, view.GetText(true), "markup in journal data is literal text")
}

func TestRecognitionTaxInlineWarningsResetOnEdit(t *testing.T) {
	b, _ := recognitionFixture(t)
	prior := "2022-01-31 Journal | Prior tax accrual to review\n    " + testTaxExpense + "  $1\n    " + testTaxLiability + "  $-1\n"
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(prior), 0600))
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	var app *tview.Application
	first, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.spreadForm(s, 3, ui.menu, ui.menu)
	})
	summary := strings.Join(strings.Fields(first.text), " ")
	require.Contains(t, summary, "Plant property tax | $120.03 from the 2022-03-04 entry")
	require.Contains(t, summary, "2022-01-31 20.01 Taxes payable")
	require.Contains(t, summary, "2022-03-31 20.01 Prepaid tax")
	require.Contains(t, summary, "Payable clearing (not an expense)")
	require.Contains(t, summary, "2022-03-04 $40.02")
	require.NotContains(t, first.text, "Source test-tax")
	require.Contains(t, first.text, "WARNING: check for prior recognition")
	key(tcell.KeyTab, 0)
	check := app.GetFocus().(*tview.Checkbox)
	key(tcell.KeyRune, ' ')
	require.True(t, check.IsChecked())
	full := key(tcell.KeyF4, 0)
	require.Contains(t, full.text, "2022-03-04  Dr "+testTaxLiability+"  Cr "+testTaxAsset)
	require.Contains(t, full.text, "WARNING: check for prior recognition")
	require.Contains(t, key(tcell.KeyF4, 0).text, "Payable clearing (not an expense)")
	require.True(t, check.IsChecked(), "switching views is not a coverage edit")
	key(tcell.KeyBacktab, 0)
	require.Contains(t, key(tcell.KeyBackspace2, 0).text, "Cannot preview")
	require.False(t, check.IsChecked(), "changing coverage must revoke the acknowledgment")
	frame := key(tcell.KeyRune, '2')
	require.Contains(t, strings.Join(strings.Fields(frame.text), " "), "2022-07-31 20.01 Prepaid tax")
	require.NotContains(t, frame.text, "Payable clearing")
	require.Equal(t, prior, read(t, b.Config.fixtureManual()))
}

func TestRecognitionRecordedAssetMethodSurvivesTaxDefault(t *testing.T) {
	b, _ := recognitionFixture(t)
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	p, err := s.plan(3, "2022-H1", "asset")
	require.NoError(t, err)
	_, err = p.apply(p.token, true)
	require.NoError(t, err)
	journal := read(t, p.snapshot.target)
	out, err := b.SpreadPosting("test-tax", testTaxAsset, "", "", false, false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded; no new entries")
	require.Contains(t, out, "accounting method: asset")
	require.Equal(t, journal, read(t, p.snapshot.target))
}
