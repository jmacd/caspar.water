package wat

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const sampleRatePolicy = `version: 1
bill_from: 2021-12
billable_expenses: [Expense:615.000:Utility]
revenue_account: Income:460.100:Reconstruction
`

func TestBillingCutoverPreview(t *testing.T) {
	b := accountFixture(t)
	const activity = `2024-04-30 Journal | Costs recognized in May
    Expense:615.000:Utility  $20  ; date: 2024-05-03
    Expense:615.000:Utility  $2  ; date: 2024-05-03
    Equity:218.000:Owner  $-22

2024-05-03 Journal | Another charge and a credit
    Expense:615.000:Utility  $20
    Expense:615.000:Utility  $-1.25
    Equity:218.000:Owner  $-18.75

2024-05-31 Example Account | May assessment
    ; id: billing-2024-05-01..2024-05-31-S-0001
    ; billing-period: 2024-05-01..2024-05-31
    Asset:141.000:Accounts:S-0001  $2.91
    Income:460.100:Service  $-2.91

2024-05-31 Journal | Billing cutoff
    ; id: billing-close-2024-05-01..2024-05-31
    ; billing-close: 2024-05-01..2024-05-31
    ; billing-count: 1
    ; billing-expenses: 507d9a178c8ff4e7d778e953182f9309bb118d7e691c7084b6020551ba32aa79

2024-06-30 Journal | No costs or assessments
    ; id: billing-close-2024-06-01..2024-06-30
    ; billing-close: 2024-06-01..2024-06-30
    ; billing-count: 0
    ; billing-expenses: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(activity), 0600))
	b, err := OpenPrepared(b.Config)
	require.NoError(t, err)
	before, err := b.snapshot()
	require.NoError(t, err)
	report, err := b.PreviewBillingEvidenceCutover()
	require.NoError(t, err)
	require.Contains(t, report, "2024-05-01..2024-05-31 | assessments: 1 | expense rows: 4")
	require.Contains(t, report, "2024-06-01..2024-06-30 | assessments: 0 | expense rows: 0")
	after, err := b.snapshot()
	require.NoError(t, err)
	require.Equal(t, before, after)

	// These must be native, distinct hledger tags even when two rows are identical.
	_, annotations, ok := strings.Cut(report, "expense rows: 4\n")
	require.True(t, ok)
	annotations, _, _ = strings.Cut(annotations, "\n\n")
	example := filepath.Join(t.TempDir(), "roundtrip.journal")
	require.NoError(t, os.WriteFile(example, []byte("2024-05-31 Journal | Example\n"+annotations+"\n"), 0600))
	txs, err := b.transactions(example)
	require.NoError(t, err)
	require.Len(t, txs, 1)
	require.Empty(t, txs[0].Postings)
	require.ElementsMatch(t, [][2]string{
		{"billing-evidence-version", "2"},
		{"billing-expense-0001", "2024-05-03  Expense:615.000:Utility  -1.25"},
		{"billing-expense-0002", "2024-05-03  Expense:615.000:Utility  2.00"},
		{"billing-expense-0003", "2024-05-03  Expense:615.000:Utility  20.00"},
		{"billing-expense-0004", "2024-05-03  Expense:615.000:Utility  20.00"},
	}, txs[0].Tags)

	for _, tc := range []struct{ name, change, want string }{
		{"stale second cutoff", activity + "\n2024-06-01 Journal | Backdated\n    Expense:615.000:Utility  $1\n    Equity:218.000:Owner  $-1\n", "cutoff 2024-06-01..2024-06-30: expense fingerprint"},
		{"wrong assessment count", strings.Replace(activity, "billing-count: 1", "billing-count: 2", 1), "expects 2 assessments, found 1"},
		{"mixed evidence", activity + "    ; billing-evidence-version: 2\n", "unexpected tag"},
		{"month without evidence", activity + "\n2024-07-31 Journal | Old month\n    ; billing-month: 2024-07\n", "no expense fingerprint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(tc.change), 0600))
			out, err := b.PreviewBillingEvidenceCutover()
			require.ErrorContains(t, err, tc.want)
			require.Empty(t, out, "no partial baseline when any included cutoff fails")
			require.Equal(t, tc.change, read(t, b.Config.ManualJournal))
		})
	}
}

func TestReadableBillingCloseAndManualRename(t *testing.T) {
	b := accountFixture(t)
	path := b.Config.configPath
	config := strings.Replace(read(t, path), "  - Expense:615.000:Utility\n", "", 1) + "\nevidence_version: 2\nbillable_expenses: [Expense:615.000:Utility]\nbilling: {bill_from: 2021-02, revenue_account: Income:460.100:Service}\n"
	require.NoError(t, os.WriteFile(path, []byte(config), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	journal := `2021-01-31 Journal | Before billing
    Expense:615.000:Utility  $1
    Equity:218.000:Owner  $-1

2021-02-28 Journal | Both postings count
    Expense:615.000:Utility  $7
    Expense:615.000:Utility  $7
    Equity:218.000:Owner  $-14
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal), 0600))
	p, err := b.previewBillingClose(BillingDates{From: "2021-01-01", Through: "2021-02-28"}, BillingOptions{MarginPercent: "0"})
	require.NoError(t, err)
	require.Contains(t, p.journal, "billing-expense-0001: 2021-01-31")
	require.NotContains(t, p.journal, "billing-expenses:")
	_, err = p.apply(p.token)
	require.NoError(t, err)
	require.NoError(t, b.Check())
	// Change one posting first. Check must explain the difference without rebilling.
	old := read(t, b.Config.ManualJournal)
	changed := strings.Replace(strings.Replace(old, "  $7\n", "  $6.99\n", 1), "  $-14\n", "  $-13.99\n", 1)
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(changed), 0600))
	err = b.Check()
	require.ErrorContains(t, err, "missing: 2021-02-28  Expense:615.000:Utility  7.00 (1 posting")
	require.ErrorContains(t, err, "unexpected: 2021-02-28  Expense:615.000:Utility  6.99")
	rename := func(text string) string {
		return strings.ReplaceAll(text, "Expense:615.000:Utility", "Expense:615.000:Power")
	}
	require.NoError(t, os.WriteFile(path, []byte(rename(config)), 0600))
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(rename(old)), 0600))
	cfg, err = LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	require.NoError(t, b.Check())
	s, _, _, err := b.billingInputs(BillingDates{Through: "2021-03-01"}, true)
	require.NoError(t, err)
	require.Equal(t, "2021-03-01", s.first)
	// Mixed-format evidence cannot be opened as a valid v2 workspace.
	mixed := strings.Replace(rename(old), "billing-evidence-version: 2", "billing-expenses: "+strings.Repeat("0", 64), 1)
	require.NoError(t, os.WriteFile(cfg.ManualJournal, []byte(mixed), 0600))
	_, err = OpenPrepared(cfg)
	require.ErrorContains(t, err, "expected billing-evidence-version: 2")
}

func TestBillingCostsOnlyClosedMonthlyAggregates(t *testing.T) {
	b := accountFixture(t)
	path := b.Config.configPath
	cfgText := strings.Replace(read(t, path), "  - Expense:615.000:Utility\n", "", 1) + `
billable_expenses: [Expense:615.000:Utility, Expense:615.001:Private]
billing: {bill_from: "2021-01", revenue_account: Income:460.100:Service}
`
	require.NoError(t, os.WriteFile(path, []byte(cfgText), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	const journal = `2021-01-10 Journal | Before coverage
    Expense:615.000:Utility  $1
    Equity:218.000:Owner  $-1

2021-01-20 Journal | Confidential invoice
    Expense:615.000:Utility  $20
    Expense:615.001:Private  $3.45
    Equity:218.000:Owner  $-23.45

2021-02-28 Journal | Credit effective in March
    Expense:615.001:Private  $-2  ; date: 2021-03-01
    Equity:218.000:Owner  $2

2021-04-01 Journal | Outside the close
    Expense:615.000:Utility  $100
    Equity:218.000:Owner  $-100
`
	require.NoError(t, os.WriteFile(cfg.ManualJournal, []byte(journal), 0600))
	_, err = b.BillingCosts([]string{"615"})
	require.ErrorContains(t, err, "no closed billing periods")
	plan, err := b.previewBillingClose(BillingDates{From: "2021-01-15", Through: "2021-03-31"}, BillingOptions{MarginPercent: "5"})
	require.NoError(t, err)
	_, err = plan.apply(plan.token)
	require.NoError(t, err)
	b, err = OpenPrepared(cfg)
	require.NoError(t, err)
	before, err := b.snapshot()
	require.NoError(t, err)
	_, err = b.BillingCosts([]string{"640"})
	require.ErrorContains(t, err, "outside the report allowlist")
	data, err := b.BillingCosts([]string{"615"})
	require.NoError(t, err)
	body, err := json.Marshal(data)
	require.NoError(t, err)
	require.JSONEq(t, `{"from":"2021-01-15","through":"2021-03-31",
		"monthly_cents":{"2021-01":{"615":2345},"2021-02":{"615":0},"2021-03":{"615":-200}}}`, string(body))
	full, err := b.FinancialReport([]string{"615"})
	require.NoError(t, err)
	require.Len(t, full.Statements, 1)
	require.Equal(t, int64(2145), full.Statements[0].Billable["615"])
	require.Equal(t, plan.assessed, full.Statements[0].Results.Water)
	require.Equal(t, plan.assessed, full.Statements[0].Balance.Receivables)
	body, err = json.Marshal(full)
	require.NoError(t, err)
	for _, detail := range []string{"Confidential", "Private", "Utility", "S-0001", "Example Account"} {
		require.NotContains(t, string(body), detail)
	}
	after, err := b.snapshot()
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestFinanceHandoffRejectsUnapprovedCells(t *testing.T) {
	const header = "scope,starts,ends,metric,cents\n"
	const first = "cycle,2023-01-01,2023-06-30,cash,123\n"
	const second = "cycle,2023-01-01,2023-06-30,equity,-456\n"
	check := func(data string) ([]byte, error) {
		return checkedFinanceCSV([]byte(data), map[financeKey]int64{
			{"cycle", "2023-01-01", "2023-06-30", "cash"}:   123,
			{"cycle", "2023-01-01", "2023-06-30", "equity"}: -456,
		})
	}
	csv, err := check(header + first + second)
	require.NoError(t, err)
	require.Equal(t, header+first+second, string(csv))
	for _, data := range []string{
		header + first, header + first + first,
		header + first + strings.Replace(second, "equity", "customer", 1),
		header + first + strings.Replace(second, "-456", "-455", 1),
		header + first + strings.Replace(second, "-456", "-456,memo", 1),
	} {
		out, err := check(data)
		require.Error(t, err)
		require.Empty(t, out)
	}
}

func TestFinancialStatementFlowsAndBalances(t *testing.T) {
	b, root := fixture(t, "")
	path := filepath.Join(root, "statement.journal")
	const activity = `2021-01-01 Contributions
    Asset:331.000:Mains  $900
    Equity:218.000:Capital  $-900

2021-01-02 Prior charge
    Asset:141.000:Customers  $25
    Income:460.100:Service  $-25

2021-02-10 Collection
    Bank:131.200:Checking  $25
    Asset:141.000:Customers  $-25

2021-02-12 Construction
    Asset:105.401:Plant  $100
    Liability:231.000:Payable  $-100

2021-02-15 Assessment
    Asset:141.000:Customers  $120
    Income:460.100:Service  $-120

2021-02-15 Costs
    Expense:615.000:Power  $60
    Expense:615.001:Other  $8
    Expense:426.001:Non-Utility  $4
    Expense:403.000:Depreciation  $10
    Asset:108.000:Accumulated  $-10
    Liability:231.000:Payable  $-72

2021-02-16 Subsequent
    Income:421.000:Misc  $-15
    Bank:131.200:Checking  $15
`
	require.NoError(t, os.WriteFile(path, []byte(activity), 0600))
	txs, err := b.transactions(path)
	require.NoError(t, err)
	codes := map[string]string{"Expense:615.000:Power": "615"}
	s := billingSpan{"2021-02-01", "2021-02-15"}
	f, err := s.statement(txs, codes)
	require.NoError(t, err)
	require.Equal(t, int64(6000), f.Billable["615"])
	require.Equal(t, periodResults{Water: 12000, Depreciation: 1000, NonUtility: 400, OtherExpense: 800}, f.Results)
	require.Equal(t, balanceSheet{Plant: 90000, Construction: 10000, Accumulated: -1000, Cash: 2500,
		Receivables: 12000, Liabilities: 17200, Equity: 96300}, f.Balance)
	next, err := (billingSpan{"2021-02-16", "2021-02-28"}).statement(txs, codes)
	require.NoError(t, err)
	require.Equal(t, periodResults{OtherIncome: 1500}, next.Results)
	require.Equal(t, int64(97800), next.Balance.Equity)
	date := "2021-02-16"
	txs[3].Postings[0].Date = &date
	_, err = s.statement(txs, codes)
	require.ErrorContains(t, err, "do not balance at 2021-02-15")
}

func TestBillingWorksheetMonthlyExpensesAndPlant(t *testing.T) {
	b, root := fixture(t, "")
	path := filepath.Join(root, "activity.journal")
	const activity = `2021-12-14 Before the interval
    Expense:615.000:Utility  $100
    Equity:218.000:Owner  $-100

2021-12-15 Start of the interval
    Expense:615.000:Utility  $12
    Asset:331.000:Water:Mains  $80
    Asset:174.001:Prepaid:Insurance  $6
    Equity:218.000:Owner  $-98

2022-01-31 Credit with a February posting date
    Expense:615.000:Utility  $-2  ; date: 2022-02-05
    Equity:218.000:Owner  $2

2022-02-06 After the interval
    Expense:615.000:Utility  $1000
    Equity:218.000:Owner  $-1000
`
	require.NoError(t, os.WriteFile(path, []byte(activity), 0600))
	txs, err := b.transactions(path)
	require.NoError(t, err)
	m, err := billingTotals(billingSpan{"2021-12-15", "2022-02-05"}, txs)
	require.NoError(t, err)
	output, err := m.review(nil)
	require.NoError(t, err)
	require.Contains(t, output, `; 2021-12 posted expenses, net of credits: 12.00
;   Expense:615.000:Utility  12.00  (charges: 1, credits: 0)
; 2022-01 posted expenses, net of credits: 0.00
;   No expense postings.
; 2022-02 posted expenses, net of credits: -2.00
;   Expense:615.000:Utility  -2.00  (charges: 0, credits: 1)
; Expense totals for the full interval:
;   Expense:615.000:Utility  10.00  (charges: 1, credits: 1)`)
	require.NotContains(t, output, "Asset:331.000")
	require.Contains(t, output, "Asset:174.001:Prepaid:Insurance  0.00 / 6.00 / 6.00")
}

func TestBillingCloseFromAccrualsNotPayments(t *testing.T) {
	b := accountFixture(t)
	const liability = "Liability:241.000:Accrued"
	path := b.Config.configPath
	cfgText := strings.Replace(read(t, path), "ledger_accounts:\n", "ledger_accounts:\n  - "+liability+"\n  - Expense:615.001:Excluded\n", 1)
	require.NoError(t, os.WriteFile(path, []byte(cfgText), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	const journal = `2021-11-30 Journal | Prior services
    Expense:615.000:Utility  $5
    Liability:241.000:Accrued  $-5

2021-12-31 Journal | Service now, pay next month
    Expense:615.000:Utility  $30
    Liability:241.000:Accrued  $-30

2021-12-31 Journal | Credit on included expense and excluded cost
    Expense:615.000:Utility  $-10
    Expense:615.001:Excluded  $20
    Bank:131.200:Checking  $-10

2021-12-31 Deposit | Receipt is not a bill
    Bank:131.200:Checking  $50
    Equity:218.000:Owner  $-50

2022-01-03 Journal | Settle liability
    Liability:241.000:Accrued  $35
    Bank:131.200:Checking  $-35
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal), 0600))
	policyPath := filepath.Join(b.Config.root, "policy.yaml")
	require.NoError(t, os.WriteFile(policyPath, []byte(sampleRatePolicy+"review_accounts: ["+liability+"]\n"), 0600))
	opt := BillingOptions{Policy: policyPath, MarginPercent: "5"}
	plan, err := b.previewBillingClose(BillingDates{From: "2021-11-01", Through: "2021-12-31"}, opt)
	require.NoError(t, err)
	require.Equal(t, []closeExpense{{"Expense:615.000:Utility", 2000}}, plan.expenses.included)
	require.Equal(t, []closeExpense{{"Expense:615.001:Excluded", 2000}, {"Expense:615.000:Utility (before billing)", 500}}, plan.expenses.outside)
	require.Equal(t, int64(4500), plan.expenses.posted)
	require.Equal(t, plan.expenses.posted, plan.cost+plan.expenses.outsideCost)
	review, err := b.BillingReview(BillingDates{From: "2021-11-01", Through: "2021-12-31"}, policyPath, false)
	require.NoError(t, err)
	require.Contains(t, review, "; 2021-11 billable before markup: 0.00\n; 2021-12 billable before markup: 20.00")
	require.Contains(t, review, "; Expense totals for the full interval:\n;   Expense:615.000:Utility  20.00 billable  (charges: 1, credits: 1)")
	require.NotContains(t, review, "Expense:615.001:Excluded")
	before, err := b.BillingClose("2021-11", opt)
	require.NoError(t, err)
	require.Contains(t, before, "Selected expenses left unbilled: $5.00")
	require.Contains(t, before, "billing-count: 0")
	preview, err := b.BillingClose("2021-12", opt)
	require.NoError(t, err)
	preamble, entries, ok := strings.Cut(preview, "\n; Journal entries\n")
	require.True(t, ok)
	require.True(t, strings.HasPrefix(preamble, "; Billing assessment | 2021-12-01 through 2021-12-31\n;\n; Cost to share"))
	require.True(t, strings.HasSuffix(preamble, "\n;"))
	require.Regexp(t, `\n; Policy SHA256: [0-9a-f]{64}; bill from: 2021-12\n; Review token: [0-9a-f]{32}\n; End billing assessment \| 2021-12-01 through 2021-12-31\n$`, entries)
	for _, detail := range []string{"Review token:", "Nonbank assets", liability, "Expense:615.", "shares=", "Billing worksheet"} {
		require.NotContains(t, preamble, detail)
	}
	summary := strings.Join(strings.Fields(preamble), " ")
	require.Contains(t, summary, "Billable expenses $20.00 Billed (1) $1.50")
	require.Contains(t, summary, "Markup (5.00%) $1.00 Unbilled (13) $19.50")
	require.Contains(t, summary, "Total $21.00 Approx. per share $1.50")
	require.Contains(t, entries, "Asset:141.000:Accounts:S-0001  $1.50")
	require.Contains(t, entries, "Income:460.100:Reconstruction  $-1.50")
	require.NotContains(t, preview, "Bank:")
	jan, err := b.BillingClose("2022-01", opt)
	require.NoError(t, err)
	require.NotContains(t, jan, liability)
	require.Contains(t, strings.Join(strings.Fields(jan), " "), "Billable expenses $0.00")
	require.Contains(t, jan, "billing-count: 0")
	worksheet, err := b.BillingReview(BillingDates{Month: "2022-01"}, policyPath, false)
	require.NoError(t, err)
	require.Contains(t, worksheet, liability+"  -35.00 / 35.00 / 0.00")
	opt.Output = filepath.Join(t.TempDir(), "assessment.journal")
	out, err := b.BillingClose("2021-12", opt)
	require.NoError(t, err)
	require.Equal(t, preview, out)
	require.Equal(t, preview, read(t, opt.Output))
	// Verify hledger can read the supplemental journal with the live declarations.
	list, err := b.run(b.Config.Journal, "-f", opt.Output, "check", "--strict", "payees")
	require.NoError(t, err, list)
	_, err = b.BillingClose("2021-12", opt)
	require.ErrorIs(t, err, os.ErrExist)
	opt.Output = filepath.Join(b.Config.root, "review.journal")
	_, err = b.BillingClose("2021-12", opt)
	require.ErrorContains(t, err, "outside the live workspace")
	require.NoFileExists(t, opt.Output)
	require.Equal(t, journal, read(t, b.Config.ManualJournal))
	// Simulate an operator explicitly including a reviewed journal later.
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal+"\n"+preview), 0600))
	_, err = b.BillingClose("2021-12", opt)
	require.ErrorContains(t, err, "already appear")
}

func TestBillingAllocationEligibilityAndCents(t *testing.T) {
	end := "2021-11-30"
	r := AccountRegistry{Connections: []Connection{
		{ID: "C-0002", BillingStart: "2021-12-31"}, {ID: "C-0001", BillingStart: "2021-12-10"},
		{ID: "C-0003", BillingStart: "2021-01-01"}, {ID: "C-0004"}, {ID: "C-0005", BillingStart: "2022-01-01"},
	},
		Services: []Service{
			{ID: "S-0001", Connection: "C-0001", ServiceFrom: "2021-12-10"},
			{ID: "S-0002", Connection: "C-0002", ServiceFrom: "2021-11-01"},
			{ID: "S-0003", Connection: "C-0003", ServiceFrom: "2021-01-01", ServiceThrough: &end},
			{ID: "S-0004", Connection: "C-0004", ServiceFrom: "2021-01-01"},
			{ID: "S-0005", Connection: "C-0005", ServiceFrom: "2021-01-01"},
		}}
	m := billingSpan{first: "2021-12-01", last: "2021-12-31"}
	shares, err := billingShares(&r, m, nil)
	require.NoError(t, err)
	require.Len(t, shares, 6)
	require.Equal(t, "No active service", shares[2].skip)
	require.Equal(t, "No billing start", shares[3].skip)
	require.Equal(t, "Starts after cutoff", shares[4].skip)
	for _, tc := range []struct {
		total int64
		want  []int64
	}{
		{35, []int64{3, 2, 0, 0, 0, 30}}, {-35, []int64{-3, -2, 0, 0, 0, -30}}, {0, []int64{0, 0, 0, 0, 0, 0}},
	} {
		distributeBilling(tc.total, shares)
		for i, share := range shares {
			require.Equal(t, tc.want[i], share.cents, share.key)
		}
	}
	next, err := billingShares(&r, billingSpan{"2022-01-01", "2022-01-31"}, nil)
	require.NoError(t, err)
	require.Equal(t, "S-0005", next[4].service.ID)
	for _, n := range []int64{-10, 10} {
		markup, err := billingMarkup(n, 500)
		require.NoError(t, err)
		require.Equal(t, n/10, markup, "half-cent markup rounds away from zero")
	}
	_, err = billingMarkup(math.MaxInt64, math.MaxInt64)
	require.Error(t, err)
}

func TestBillingDatedConnectionShares(t *testing.T) {
	var r AccountRegistry
	for i := 1; i <= 8; i++ {
		id := fmt.Sprintf("C-%04d", i)
		r.Connections = append(r.Connections, Connection{ID: id, BillingStart: "2021-10-01"})
		r.Services = append(r.Services, Service{ID: fmt.Sprintf("S-%04d", i), Connection: id, ServiceFrom: "2021-10-01"})
	}
	r.Connections[0].BillingShares = map[string]ShareCount{"2023-03-31": 2, "2024-03-31": 1}
	for _, tc := range []struct {
		cutoff string
		units  int64
	}{
		{"2022-03-31", 1}, {"2022-09-30", 1}, {"2023-03-30", 1},
		{"2023-03-31", 2}, {"2023-09-30", 2}, {"2024-03-31", 1},
	} {
		shares, err := billingShares(&r, billingSpan{"2021-10-01", tc.cutoff}, nil)
		require.NoError(t, err)
		require.Equal(t, tc.units, shares[0].units, tc.cutoff)
		require.Equal(t, 7+tc.units, billedShareCount(shares), tc.cutoff)
		require.Equal(t, 7-tc.units, shares[8].units, tc.cutoff)
	}
	shares, err := billingShares(&r, billingSpan{"2022-10-01", "2023-03-31"}, nil)
	require.NoError(t, err)
	for _, sign := range []int64{1, -1} {
		distributeBilling(sign*412908, shares)
		require.Equal(t, sign*58987, shares[0].cents)
		require.Equal(t, sign*147467, shares[8].cents)
		var assessed int64
		for _, share := range shares[:8] {
			assessed += share.cents
		}
		require.Equal(t, sign*265441, assessed)
	}
}

func TestBillingFixedShareLimit(t *testing.T) {
	var r AccountRegistry
	span := billingSpan{"2022-01-01", "2022-03-31"}
	for i := 1; i <= 15; i++ {
		id := fmt.Sprintf("C-%04d", i)
		r.Connections = append(r.Connections, Connection{ID: id, BillingStart: span.last})
		r.Services = append(r.Services, Service{ID: fmt.Sprintf("S-%04d", i), Connection: id, ServiceFrom: span.first})
	}
	_, err := billingShares(&r, span, nil)
	require.ErrorContains(t, err, "15 billed shares exceed the fixed 14")
	r.Connections = r.Connections[:14]
	shares, err := billingShares(&r, span, nil)
	require.NoError(t, err)
	require.Len(t, shares, 14)
	distributeBilling(14000, shares)
	for _, s := range shares {
		require.Equal(t, int64(1000), s.cents)
	}
	r.Connections[0].BillingShares = map[string]ShareCount{span.last: 2}
	_, err = billingShares(&r, span, nil)
	require.ErrorContains(t, err, "15 billed shares exceed the fixed 14")
}

func TestBillingPolicyFailsClosed(t *testing.T) {
	b := accountFixture(t)
	for _, data := range []string{
		sampleRatePolicy + "\ntypo: true\n",
		sampleRatePolicy + "\n---\n{}\n",
		strings.Replace(sampleRatePolicy, "Expense:615.000:Utility", "Expense:615.000:*", 1),
		strings.Replace(sampleRatePolicy, "Expense:615.000:Utility", "Bank:131.200:Checking", 1),
		strings.Replace(sampleRatePolicy, "Income:460.100", "Income:999.000", 1),
		sampleRatePolicy + "\nrevenue_by_connection: {C-9999: Income:460.100:Service}\n",
		sampleRatePolicy + "review_accounts: [Expense:615.000:Utility]\n",
		sampleRatePolicy + "review_accounts: [Asset:141.000:Accounts:S-0001]\nexcluded_accounts: [Asset:141.000:Accounts:S-0001]\n",
		sampleRatePolicy + "review_accounts: [Asset:141.000:Accounts:*]\n",
		sampleRatePolicy + "review_accounts: [Asset:141.000:Accounts:S-9999]\n",
		sampleRatePolicy + "excluded_accounts: [Equity:218.000:Owner]\n",
	} {
		_, err := b.billingPolicy([]byte(data))
		require.Error(t, err, data)
	}
}

func TestBillingCutoffPreviewApplyAndContinue(t *testing.T) {
	b := accountFixture(t)
	const before = `2021-11-30 Journal | Before the rate policy
    Expense:615.000:Utility  $70
    Equity:218.000:Owner  $-70

2021-12-01 Journal | Accrued edge of billing period
    Expense:615.000:Utility  $11
    Equity:218.000:Owner  $-11

2021-12-15 Journal | Credit on cutoff
    Expense:615.000:Utility  $-1
    Equity:218.000:Owner  $1

2021-12-16 Journal | Next day
    Expense:615.000:Utility  $3
    Equity:218.000:Owner  $-3
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(before), 0600))
	path := filepath.Join(b.Config.root, "policy.yaml")
	require.NoError(t, os.WriteFile(path, []byte(sampleRatePolicy), 0600))
	options := BillingOptions{Policy: path, MarginPercent: "0"}
	d := BillingDates{From: "2021-01-15", Through: "2021-12-15"}
	_, err := b.BillingReview(BillingDates{Through: d.Through}, "", false)
	require.ErrorContains(t, err, "no billing cutoff")
	review, err := b.BillingReview(d, "", false)
	require.NoError(t, err)
	require.Contains(t, review, "80.00  (charges: 2, credits: 1)")
	tokenFrom := func(preview string) string {
		t.Helper()
		_, token, ok := strings.Cut(preview, "\n; Review token: ")
		require.True(t, ok)
		token, _, _ = strings.Cut(token, "\n")
		require.Regexp(t, "^[0-9a-f]{32}$", token)
		return token
	}
	preview, err := b.BillingClosePeriod(d, options)
	require.NoError(t, err)
	require.Contains(t, preview, "Before billing began: $70.00 through 2021-11-30")
	require.Contains(t, strings.Join(strings.Fields(preview), " "), "Billed (1) $0.71")
	require.Contains(t, strings.Join(strings.Fields(preview), " "), "Unbilled (13) $9.29")
	require.Contains(t, preview, "billing-count: 1")
	options.Apply = tokenFrom(preview)
	options.MarginPercent = "5"
	_, err = b.BillingClosePeriod(d, options)
	require.ErrorContains(t, err, "review token does not match")
	require.Equal(t, before, read(t, b.Config.ManualJournal))
	options.MarginPercent = "0"
	result, err := b.BillingClosePeriod(d, options)
	require.NoError(t, err)
	require.Contains(t, result, "Next unbilled day: 2021-12-16")
	require.Contains(t, read(t, b.Config.ManualJournal), preview)
	_, err = b.BillingClosePeriod(d, options)
	require.ErrorContains(t, err, "must start 2021-12-16")
	options.Apply = ""
	_, err = b.BillingClosePeriod(BillingDates{From: "2021-12-17", Through: "2021-12-31"}, options)
	require.ErrorContains(t, err, "must start 2021-12-16")
	d = BillingDates{Through: "2021-12-31"}
	review, err = b.BillingReview(d, "", false)
	require.NoError(t, err)
	require.Contains(t, review, "2021-12-16 through 2021-12-31")
	require.Contains(t, review, "Asset:141.000:Accounts:S-0001  0.71 / 0.00 / 0.71")
	require.NotContains(t, review, "WARNING")
	original := read(t, b.Config.ManualJournal)
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(original+`
2021-12-05 Journal | Late expense
    Expense:615.000:Utility  $1
    Equity:218.000:Owner  $-1
`), 0600))
	// Only the new day is eligible, even if an old expense has changed.
	preview, err = b.BillingClosePeriod(d, options)
	require.NoError(t, err)
	require.Contains(t, preview, "WARNING: expense postings for applied period")
	require.Contains(t, strings.Join(strings.Fields(preview), " "), "Billed (1) $0.21")
	require.Contains(t, strings.Join(strings.Fields(preview), " "), "Unbilled (13) $2.79")
	options.Apply = tokenFrom(preview)
	_, err = b.BillingClosePeriod(d, options)
	require.NoError(t, err)
	options.Apply = ""
	d = BillingDates{Through: "2022-01-07"}
	preview, err = b.BillingClosePeriod(d, options)
	require.NoError(t, err)
	require.Contains(t, preview, "billing-count: 0")
	options.Apply = tokenFrom(preview)
	_, err = b.BillingClosePeriod(d, options)
	require.NoError(t, err, "a zero-charge interval must still persist a cutoff")
	review, err = b.BillingReview(BillingDates{Through: "2022-01-08"}, "", false)
	require.NoError(t, err)
	require.Contains(t, review, "Next unbilled day: 2022-01-08")
	require.Contains(t, review, "Asset:141.000:Accounts:S-0001  0.92 / 0.00 / 0.92")
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(strings.Replace(original, "billing-count: 1", "billing-count: 0", 1)), 0600))
	_, err = b.BillingReview(d, "", false)
	require.ErrorContains(t, err, "expects 0 assessments, found 1")
}

func TestBillingCutoffAtMove(t *testing.T) {
	move := "2022-01-15"
	r := AccountRegistry{
		Connections: []Connection{{ID: "C-0001", BillingStart: "2021-10-01"}, {ID: "C-0002", BillingStart: "2021-10-01"}},
		Services: []Service{
			{ID: "S-0001", Connection: "C-0001", ServiceFrom: "2021-10-01", ServiceThrough: &move},
			{ID: "S-0002", Connection: "C-0002", ServiceFrom: "2021-10-01"},
			{ID: "S-0003", Connection: "C-0001", ServiceFrom: "2022-01-16"},
		},
	}
	_, err := billingShares(&r, billingSpan{"2021-10-01", "2022-01-31"}, nil)
	require.ErrorContains(t, err, "--through 2022-01-15")
	for _, tc := range []struct {
		period billingSpan
		first  string
	}{
		{billingSpan{"2021-10-01", move}, "S-0001"},
		{billingSpan{"2022-01-16", "2022-03-31"}, "S-0003"},
	} {
		shares, err := billingShares(&r, tc.period, nil)
		require.NoError(t, err)
		require.Len(t, shares, 3)
		require.Equal(t, tc.first, shares[0].service.ID)
		require.Equal(t, "S-0002", shares[1].service.ID)
	}
	r.Connections[0].BillingStart = "2022-01-16"
	shares, err := billingShares(&r, billingSpan{"2021-10-01", "2022-01-31"}, nil)
	require.NoError(t, err)
	require.Equal(t, "S-0003", shares[0].service.ID, "a move before enrollment does not charge the previous occupant")
}

func bindingFixture(t *testing.T) *Books {
	t.Helper()
	b := accountFixture(t)
	r, err := b.NewRegistryDraft()
	require.NoError(t, err)
	r.Registry.Connections[0].BillingClass = "normal"
	require.NoError(t, r.CloseService("S-0001", "2021-08-10"))
	account, err := r.AddAccount("New resident", []string{"Example address"})
	require.NoError(t, err)
	_, err = r.OpenService(Service{Account: account, Connection: "C-0001", ServiceFrom: "2021-08-11"})
	require.NoError(t, err)
	registry, err := encodeRegistry(r.Registry)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(b.Config.Registry, registry, 0600))
	path := b.Config.configPath
	config := strings.Replace(read(t, path), "  - Expense:615.000:Utility\n", "", 1) + `
evidence_version: 2
billable_expenses: [Expense:615.000:Utility]
billing_classes: {normal: Income:460.100:Service}
billing: {bill_from: "2021-01"}
`
	require.NoError(t, os.WriteFile(path, []byte(config), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	saveAccountEntry(t, b, "2021-02-01", "Journal", "Previous costs", []Posting{
		{"Expense:615.000:Utility", "1400"}, {"Equity:218.000:Owner", "-1400"},
	})
	p, err := b.previewBillingClose(BillingDates{From: "2021-01-01", Through: "2021-03-31"}, BillingOptions{MarginPercent: "0"})
	require.NoError(t, err)
	_, err = p.apply(p.token)
	require.NoError(t, err)
	return b
}

func TestBindingFinalAndRegularCutoff(t *testing.T) {
	b := bindingFixture(t)
	before := read(t, b.Config.ManualJournal)
	_, _, err := b.ServiceFinalDraft("S-0002", "150", "Closing invoice")
	require.ErrorContains(t, err, "close service")
	_, _, err = b.ServiceFinalDraft("S-0001", "150", "")
	require.ErrorContains(t, err, "reference")
	final, text, err := b.ServiceFinalDraft("S-0001", "150", "Closing invoice")
	require.NoError(t, err)
	require.Contains(t, text, "2021-08-10 Example Account")
	require.Contains(t, text, "service-from: 2021-04-01")
	require.Contains(t, text, serviceIncome+"  $-150.00")
	require.Equal(t, before, read(t, b.Config.ManualJournal))
	_, err = final.Save()
	require.NoError(t, err)
	_, _, err = b.ServiceFinalDraft("S-0001", "150", "Closing invoice")
	require.ErrorContains(t, err, "already has")
	_, _, err = b.EditDraft(final.id)
	require.ErrorContains(t, err, "read-only")
	change, err := b.NewRegistryDraft()
	require.NoError(t, err)
	change.Registry.Connections[0].BillingStart = "2021-05-01"
	_, err = change.Save()
	require.ErrorContains(t, err, "invalid binding assessment evidence")
	saveAccountEntry(t, b, "2021-09-01", "Deposit", "Combined receipt", []Posting{
		{serviceBank, "270"}, {serviceAR, "-250"}, {"Equity:218.000:Owner", "-20"},
	})
	r, err := b.NewRegistryDraft()
	require.NoError(t, err)
	require.NoError(t, r.ConfirmServiceBilling("S-0001", "2021-08-10", "2021-09-01", "Reviewed final invoice and payment"))
	_, err = r.Save()
	require.NoError(t, err)
	saveAccountEntry(t, b, "2021-07-01", "Journal", "Cycle expenses", []Posting{
		{"Expense:615.000:Utility", "2562"}, {"Equity:218.000:Owner", "-2562"},
	})
	opt := BillingOptions{MarginPercent: "0"}
	_, err = b.previewBillingClose(BillingDates{Through: "2021-07-31"}, opt)
	require.ErrorContains(t, err, "entire binding")
	sameDay, err := b.previewBillingClose(BillingDates{Through: "2021-08-10"}, opt)
	require.NoError(t, err)
	require.Zero(t, sameDay.count, "a cutoff at closure must not bill the same service again")
	plan, err := b.previewBillingClose(BillingDates{Through: "2021-09-30"}, opt)
	require.NoError(t, err)
	require.Contains(t, plan.journal, "132/183 days | Normal $132.00 | Final posted $150.00 | Variance $18.00")
	require.Contains(t, plan.journal, "51/183 days | New charge $51.00")
	require.Contains(t, plan.journal, "2021-08-11..2021-09-30 S-0002")
	require.NotContains(t, plan.journal, "billing-2021-04-01..2021-09-30-S-0001")
	require.Contains(t, plan.journal, "billing-count: 1")
	require.Equal(t, int64(5100), plan.assessed)
	require.Equal(t, int64(237900), plan.pool-plan.assessed-plan.replaced)
	_, err = plan.apply(plan.token)
	require.NoError(t, err)
	reopened, err := OpenPrepared(b.Config)
	require.NoError(t, err)
	status, err := reopened.ServiceSettlement("S-0001", "2021-09-30")
	require.NoError(t, err)
	require.True(t, status.Settled, status.Reason)
	incoming, err := reopened.ServiceSettlement("S-0002", "2021-09-30")
	require.NoError(t, err)
	require.Equal(t, int64(5100), incoming.Balances[0].Cents)

	journal := read(t, b.Config.ManualJournal)
	for _, bad := range []string{
		strings.Replace(journal, "Closing invoice", "Different source", 1),
		strings.Replace(journal, text, strings.ReplaceAll(text, "150.00", "151.00"), 1),
		strings.Replace(journal, text, "", 1),
		strings.Replace(journal, "applied-final-S-0001:", "removed:", 1),
	} {
		require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(bad), 0600))
		require.ErrorContains(t, b.Check(), "binding final assessment")
	}
}

func TestYearlyAssessmentJournal(t *testing.T) {
	b := bindingFixture(t)
	dir := b.Config.booksDir()
	path := b.Config.configPath
	// Existing assessments have already been moved by the operator.
	statements := filepath.Join(dir, "statements.journal")
	require.NoError(t, os.Rename(b.Config.ManualJournal, statements))
	require.NoError(t, os.WriteFile(path, []byte(read(t, path)+"manual_journal: books/manual-*.journal\n"), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	d, _, err := b.ServiceFinalDraft("S-0001", "150", "Closing invoice")
	require.NoError(t, err)
	_, err = d.Save()
	require.NoError(t, err)
	saveAccountEntry(t, b, "2021-07-01", "Journal", "Cycle expenses", []Posting{
		{"Expense:615.000:Utility", "2562"}, {"Equity:218.000:Owner", "-2562"},
	})
	manual := filepath.Join(dir, "manual-2021.journal")
	before := read(t, manual)
	require.Contains(t, before, "Cycle expenses")
	require.NotContains(t, before, "final-assessment")
	p, err := b.previewBillingClose(BillingDates{Through: "2021-09-30"}, BillingOptions{MarginPercent: "0"})
	require.NoError(t, err)
	_, err = p.apply(p.token)
	require.NoError(t, err)
	require.Equal(t, before, read(t, manual))
	require.Contains(t, read(t, statements), "; final-assessment: S-0001")
	require.Contains(t, read(t, statements), "; billing-close: 2021-04-01..2021-09-30")
	require.NoError(t, b.Check())
}

func TestYearDirectoryAssessmentsUsePostingYear(t *testing.T) {
	b := bindingFixture(t)
	dir, path := b.Config.booksDir(), b.Config.configPath
	prior := filepath.Join(dir, "opening.journal")
	require.NoError(t, os.Rename(b.Config.ManualJournal, prior))
	original := read(t, prior)
	require.NoError(t, os.WriteFile(path, []byte(read(t, path)+`
manual_journal: books/*/manual.journal
historical_journals: [books/opening.journal]
`), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	d, _, err := b.ServiceFinalDraft("S-0001", "150", "Closing invoice")
	require.NoError(t, err)
	require.NoDirExists(t, filepath.Join(dir, "2021"))
	_, err = d.Save()
	require.NoError(t, err)
	saveAccountEntry(t, b, "2021-07-01", "Journal", "Cycle expenses", []Posting{
		{"Expense:615.000:Utility", "2562"}, {"Equity:218.000:Owner", "-2562"},
	})
	p, err := b.previewBillingClose(BillingDates{Through: "2022-03-31"}, BillingOptions{MarginPercent: "0"})
	require.NoError(t, err)
	require.NoDirExists(t, filepath.Join(dir, "2022"))
	_, err = p.apply(p.token)
	require.NoError(t, err)
	require.Contains(t, read(t, filepath.Join(dir, "2021", "manual.journal")), "Cycle expenses")
	require.Contains(t, read(t, filepath.Join(dir, "2021", "statements.journal")), "; final-assessment: S-0001")
	cutoff := read(t, filepath.Join(dir, "2022", "statements.journal"))
	require.Contains(t, cutoff, "; billing-close: 2021-04-01..2022-03-31")
	require.Contains(t, cutoff, "; billing-period: 2021-04-01..2022-03-31")
	require.Equal(t, original, read(t, prior))
	require.NoFileExists(t, filepath.Join(dir, "statements.journal"))
	require.NoError(t, b.Check())
}

func TestBindingMoveRequiresContinuousOccupancy(t *testing.T) {
	end := "2024-02-29"
	first := Service{ID: "S-0001", ServiceFrom: "2024-01-01", ServiceThrough: &end}
	next := Service{ID: "S-0002", ServiceFrom: "2024-03-02"}
	finals := map[string]finalAssessment{first.ID: {service: first, span: billingSpan{"2024-02-28", end}, cents: 50}}
	period := billingSpan{"2024-02-28", "2024-03-02"}
	var share billShare
	require.ErrorContains(t, share.assignServices([]Service{first, next}, period, finals), "one successor")
	next.ServiceFrom = "2024-03-01"
	require.NoError(t, share.assignServices([]Service{next, first}, period, finals))
	require.NoError(t, share.move.prorate(103))
	require.Equal(t, int64(52), share.move.normal, "odd cent goes to the earlier service")
	require.Equal(t, int64(-2), share.move.variance)
	require.NoError(t, share.move.prorate(-103))
	require.Equal(t, int64(-52), share.move.normal)
}
