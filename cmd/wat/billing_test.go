package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func billingReceipt(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "receipts"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "receipts", "bill.pdf"), []byte("%PDF-synthetic\n"), 0600))
}

func TestSpreadCLIApply(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	root := t.TempDir()
	year := filepath.Join(root, "books", "2021")
	require.NoError(t, os.MkdirAll(year, 0700))
	config := filepath.Join(root, "wat.yaml")
	require.NoError(t, os.WriteFile(config, []byte(`version: 3
name: Test
chart_defs: [chart.yaml]
evidence_version: 2
ledger_accounts: [Equity:218.000:Owner, Asset:174.001:Prepaid:Insurance, Expense:684.000:Insurance]
accrual_checks:
  prepayments: [Asset:174.001:Prepaid:Insurance]
recognition_rules:
  - kind: insurance
    asset: Asset:174.001:Prepaid:Insurance
    expense: Expense:684.000:Insurance
`), 0600))
	chart := strings.Replace(testAccountChart, "  Equity:", "    - number: \"174\"\n      name: Prepaid\n  Equity:", 1) + "  Expense:\n    - number: \"684\"\n      name: Insurance\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "chart.yaml"), []byte(chart), 0600))
	billingReceipt(t, root)
	const source = `2021-01-15 Journal | Prepaid policy
    ; id: policy
    ; receipt: receipts/bill.pdf
    Asset:174.001:Prepaid:Insurance  $120
    Equity:218.000:Owner  $-120
`
	manual := filepath.Join(year, "manual.journal")
	require.NoError(t, os.WriteFile(manual, []byte(source), 0600))
	run := func(args ...string) (string, error) {
		c := command()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(append([]string{"--config", config}, args...))
		err := c.Execute()
		return out.String(), err
	}
	_, err := run("check")
	require.NoError(t, err)
	const asset = "Asset:174.001:Prepaid:Insurance"
	_, err = run("spread", "policy", "--account", "Insurance", "--coverage", "2021-01", "--apply")
	require.ErrorContains(t, err, "use the full account name")
	require.ErrorContains(t, err, asset)
	args := []string{"spread", "policy", "--account", asset, "--coverage", "2021-01"}
	out, err := run(args...)
	require.NoError(t, err)
	require.Contains(t, out, "PREVIEW ONLY - No files changed.")
	require.Contains(t, out, asset+"  $120.00")
	require.Contains(t, out, "2021-01-31")
	require.Contains(t, out, "Wat will add this lock automatically")
	require.Contains(t, out, "No warnings.")
	require.Contains(t, out, "rerun this command with --apply")
	require.NotContains(t, out, "--acknowledge")
	require.NotContains(t, out, "Review token:")
	synthetic := filepath.Join(year, "synthetic.journal")
	require.NoFileExists(t, synthetic)
	early := []string{"spread", "policy", "--account", asset, "--coverage", "2020-12"}
	_, err = run(early...)
	require.ErrorContains(t, err, "ledger_accounts")
	require.ErrorContains(t, err, "liability: Liability:231.002:Payable:Insurance")
	_, err = run(append(early, "--apply", "--acknowledge")...)
	require.ErrorContains(t, err, "insurance accrual requires a payable")
	require.NoFileExists(t, synthetic)
	data, err := os.ReadFile(manual)
	require.NoError(t, err)
	require.Equal(t, source, string(data))
	// Apply must find the same debit even when the operator reordered the entry.
	reordered := strings.Replace(source, "    "+asset+"  $120\n    Equity:218.000:Owner  $-120\n",
		"    Equity:218.000:Owner  $-120\n    "+asset+"  $120\n", 1)
	require.NotEqual(t, source, reordered)
	require.NoError(t, os.WriteFile(manual, []byte(reordered), 0600))
	out, err = run(append(args, "--apply")...)
	require.NoError(t, err)
	require.Contains(t, out, "Saved amortization schedule")
	require.NotContains(t, out, "PREVIEW ONLY")
	data, err = os.ReadFile(manual)
	require.NoError(t, err)
	require.Contains(t, string(data), asset+"  $120\n        ; amortization:")
	out, err = run(args...)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded")
	require.NotContains(t, out, "--apply")
	data, err = os.ReadFile(synthetic)
	require.NoError(t, err)
	require.Equal(t, 12, strings.Count(string(data), "amortizes: policy"))
	_, err = run("check")
	require.NoError(t, err)
}

func TestBillingCLIRequiresPreparedWorkspace(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "wat.yaml")
	require.NoError(t, os.WriteFile(config, []byte("version: 3\nname: Test\nchart_defs: [chart.yaml]\nledger_accounts: [Equity:218.000:Owner]\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "chart.yaml"), []byte(testAccountChart), 0600))
	run := func(args ...string) (string, error) {
		c := command()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(append([]string{"--config", config}, args...))
		err := c.Execute()
		return out.String(), err
	}
	_, err := run("billing")
	require.ErrorContains(t, err, "interactive billing needs a terminal")
	require.NoDirExists(t, filepath.Join(dir, "books"), "a redirected menu command must not initialize a workspace")
	_, err = run("billing", "review", "2021-12")
	require.ErrorContains(t, err, "billing workspace")
	require.NoDirExists(t, filepath.Join(dir, "books"), "review must not initialize missing source journals")
	_, err = run("check")
	require.NoError(t, err)
	out, err := run("billing", "review", "2021-12")
	require.NoError(t, err)
	require.Contains(t, out, "2021-12-01 through 2021-12-31")
	out, err = run("billing", "review", "--from", "2021-01-15", "--through", "2021-12-31")
	require.NoError(t, err)
	require.Contains(t, out, "No applied billing cutoff")
	require.Contains(t, out, "2021-01-15 through 2021-12-31")
	master := filepath.Join(dir, "generated", "books.journal")
	original, err := os.ReadFile(master)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(master, append(original, []byte("account Expense:615.000:Wrong\n")...), 0600))
	_, err = run("billing", "review", "2021-12")
	require.ErrorContains(t, err, "is stale")
	_, err = run("payee", "add", "Another Payee")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(master, []byte("; stale master\n"), 0600))
	_, err = run("billing", "close", "2021-12", "--policy", "rates.yaml", "--margin-percent", "5")
	require.ErrorContains(t, err, "is stale")
	data, err := os.ReadFile(master)
	require.NoError(t, err)
	require.Equal(t, "; stale master\n", string(data))
}

func TestBillingReviewWithPolicy(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	config := filepath.Join(dir, "wat.yaml")
	require.NoError(t, os.WriteFile(config, []byte(`version: 3
name: Test
chart_defs: [chart.yaml]
ledger_accounts:
  - Equity:218.000:Owner
  - Expense:684.000:Insurance
  - Expense:684.001:Nonutility
  - Asset:174.001:Prepaid:Insurance
  - Asset:174.001:Prepaid:Other
  - Asset:174.001:Prepaid:Idle
accrual_checks:
  prepayments: [Asset:174.001:Prepaid]
`), 0600))
	chart := strings.Replace(testAccountChart, "  Equity:", "    - number: \"174\"\n      name: Prepaid\n  Equity:", 1) + `  Expense:
    - number: "684"
      name: Insurance
  Income:
    - number: "460.1"
      name: Service
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "chart.yaml"), []byte(chart), 0600))
	run := func(args ...string) (string, error) {
		c := command()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(append([]string{"--config", config}, args...))
		err := c.Execute()
		return out.String(), err
	}
	_, err = run("check")
	require.NoError(t, err)
	const journal = `2021-11-30 Journal | Prepay insurance
    ; receipt: receipts/bill.pdf
    Asset:174.001:Prepaid:Insurance  $120
    Equity:218.000:Owner  $-120

2021-12-01 Journal | Recognize one month
    ; receipt: receipts/bill.pdf
    Expense:684.000:Insurance  $10
    Asset:174.001:Prepaid:Insurance  $-10

2021-12-02 Journal | Other activity
    ; receipt: receipts/bill.pdf
    Asset:174.001:Prepaid:Other  $25
    Expense:684.001:Nonutility  $5
    Equity:218.000:Owner  $-30
`
	manual := filepath.Join(dir, "books", "2021", "manual.journal")
	billingReceipt(t, dir)
	require.NoError(t, os.MkdirAll(filepath.Dir(manual), 0700))
	require.NoError(t, os.WriteFile(manual, []byte(journal), 0600))
	_, err = run("check")
	require.NoError(t, err)
	policy := filepath.Join(dir, "policy.yaml")
	const rates = `version: 1
bill_from: 2021-12
revenue_account: Income:460.100:Service
billable_expenses: [Expense:684.000:Insurance]
review_accounts: [Asset:174.001:Prepaid:Insurance, Asset:174.001:Prepaid:Idle]
excluded_accounts: [Expense:684.001:Nonutility]
`
	require.NoError(t, os.WriteFile(policy, []byte(rates), 0600))
	report, err := run("billing", "review", "2021-12", "--policy", policy)
	require.NoError(t, err)
	plain, err := run("billing", "review", "2021-12", "--policy", policy, "--plain")
	require.NoError(t, err)
	require.Equal(t, report, plain, "redirected output must preserve the plain worksheet")
	for _, line := range []string{
		"2021-12 billable before markup: 10.00",
		"Expense:684.000:Insurance  10.00 billable",
		"Asset:174.001:Prepaid:Insurance  120.00 / -10.00 / 110.00 review only",
		"Asset:174.001:Prepaid:Idle  0.00 / 0.00 / 0.00 review only",
		"Asset:174.001:Prepaid:Other  0.00 / 25.00 / 25.00 unclassified (not billed)",
	} {
		require.Contains(t, report, line)
	}
	require.NotContains(t, report, "Expense:684.001:Nonutility")
	require.NoError(t, os.WriteFile(policy, []byte(rates+"revenue_by_connection: {C-0001: Income:460.100:Service}\n"), 0600))
	_, err = run("billing", "review", "2021-12", "--policy", policy)
	require.ErrorContains(t, err, "requires the account registry")
	data, err := os.ReadFile(manual)
	require.NoError(t, err)
	require.Equal(t, journal, string(data))
}

func TestBillingConfigSplitAndOverride(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	config := filepath.Join(root, "wat.yaml")
	const base = `version: 3
name: Test
chart_defs: [chart.yaml]
ledger_accounts:
  - Expense:615.000:Power
  - Expense:615.001:Other
  - Equity:218.000:Owner
`
	chart := strings.Replace(testAccountChart, "  Equity:", "    - number: \"141\"\n      name: Account-Receivables\n  Equity:", 1) + `  Expense:
    - number: "615"
      name: Power
  Income:
    - number: "460.1"
      name: Unmetered-Units
`
	require.NoError(t, os.WriteFile(config, []byte(base), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "chart.yaml"), []byte(chart), 0600))
	run := func(args ...string) (string, error) {
		t.Helper()
		c := command()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(append([]string{"--config", config}, args...))
		err := c.Execute()
		return out.String(), err
	}
	_, err = run("account", "init")
	require.NoError(t, err)
	mode := base + "account_registry: true\n"
	require.NoError(t, os.WriteFile(config, []byte(mode), 0600))
	for _, args := range [][]string{
		{"account", "add", "--payee", "Example", "--address", "Test house"},
		{"connection", "add", "--name", "House", "--address", "Test house"},
		{"service", "open", "--account", "A-0001", "--connection", "House", "--from", "2021-01-01"},
	} {
		_, err := run(args...)
		require.NoError(t, err)
	}
	manual := filepath.Join(root, "books", "2021", "manual.journal")
	require.NoError(t, os.MkdirAll(filepath.Dir(manual), 0700))
	const ledger = `2021-12-07 Journal | Two costs
    ; receipt: receipts/bill.pdf
    Expense:615.000:Power  $30
    Expense:615.001:Other  $7
    Equity:218.000:Owner  $-37
`
	billingReceipt(t, root)
	require.NoError(t, os.WriteFile(manual, []byte(ledger), 0600))
	_, err = run("check")
	require.NoError(t, err)
	declarations := filepath.Join(root, "generated", "books.journal")
	original, err := os.ReadFile(declarations)
	require.NoError(t, err)
	split := strings.Replace(mode, "  - Expense:615.000:Power\n", "", 1) + "billable_expenses: [Expense:615.000:Power]\n"
	require.NoError(t, os.WriteFile(config, []byte(split), 0600))
	out, err := run("billing", "review", "2021-12", "--plain")
	require.NoError(t, err, "moving an existing account must not require regenerating journals before review")
	require.Contains(t, out, "selected expenses: 30.00")
	require.Contains(t, out, "Expense:615.000:Power  30.00 billable")
	require.NotContains(t, out, "Expense:615.001:Other")
	require.NotContains(t, out, "37.00")
	out, err = run("billing", "review", "2021-12", "--plain", "--all-expenses")
	require.NoError(t, err)
	require.Contains(t, out, "37.00 (all expenses); selected expenses: 30.00")
	require.Contains(t, out, "Expense:615.001:Other  7.00 not billed")
	closeArgs := []string{"billing", "close", "2021-12", "--margin-percent", "0"}
	_, err = run(closeArgs...)
	require.ErrorContains(t, err, "billing.bill_from")
	require.NoError(t, os.WriteFile(config, []byte(split+"billing:\n  bill_from: '2021-10'\n  revenue_account: Income:460.100:Service\n"), 0600))
	out, err = run(closeArgs...)
	require.NoError(t, err)
	require.Contains(t, out, "No eligible connections")
	require.Contains(t, strings.Join(strings.Fields(out), " "), "Unbilled (14) $30.00")
	require.Contains(t, out, "cutoff: 2021-12-01..2021-12-31 0")
	after, err := os.ReadFile(declarations)
	require.NoError(t, err)
	require.Equal(t, original, after, "read-only review and close do not regenerate the reordered declarations")
	require.NotContains(t, out, "Review token:")
	_, err = run(append(closeArgs, "--apply", "--output", filepath.Join(t.TempDir(), "export.journal"))...)
	require.ErrorContains(t, err, "choose either --apply or --output")
	require.NoFileExists(t, filepath.Join(root, "books", "2021", "statements.journal"))
	_, err = run("connection", "edit", "C-0001", "--billing-start", "2021-12-32")
	require.ErrorContains(t, err, "C-0001: billing_start")
	_, err = run("connection", "edit", "C-0001", "--billing-start", "2021-12-31")
	require.NoError(t, err)
	original, err = os.ReadFile(declarations) // the registry command refreshed generated files
	require.NoError(t, err)
	out, err = run(closeArgs...)
	require.NoError(t, err)
	require.Contains(t, out, "Allocation (14 shares)")
	require.Contains(t, strings.Join(strings.Fields(out), " "), "Billed (1) $2.14")
	require.Contains(t, strings.Join(strings.Fields(out), " "), "Unbilled (13) $27.86")
	for _, flag := range []string{"--bill", "--effective-connections", "--default-weight", "--unbilled-weight", "--weight"} {
		_, err := run(append(closeArgs, flag, "1")...)
		require.ErrorContains(t, err, "unknown flag: "+flag)
	}
	policy := filepath.Join(root, "alternate.yaml")
	require.NoError(t, os.WriteFile(policy, []byte("version: 1\nbill_from: 2021-12\nrevenue_account: Income:460.100:Service\nbillable_expenses: [Expense:615.001:Other]\n"), 0600))
	out, err = run(append(closeArgs, "--policy", policy)...)
	require.NoError(t, err)
	require.Contains(t, strings.Join(strings.Fields(out), " "), "Billed (1) $0.50")
	require.Contains(t, strings.Join(strings.Fields(out), " "), "Unbilled (13) $6.50")
	after, err = os.ReadFile(declarations)
	require.NoError(t, err)
	require.Equal(t, original, after, "billing review and previews do not refresh declarations")
	after, err = os.ReadFile(manual)
	require.NoError(t, err)
	require.Equal(t, ledger, string(after))
	_, err = run("check")
	require.NoError(t, err)
	after, err = os.ReadFile(declarations)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(after), "account Expense:615.000:Power\n"))
	require.Equal(t, 1, strings.Count(string(after), "account Expense:615.001:Other\n"))
}

func TestBillingConfigClasses(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	config := filepath.Join(root, "wat.yaml")
	const settings = `version: 3
name: Test
account_registry: true
chart_defs: [chart.yaml]
ledger_accounts: [Equity:218.000:Owner]
billable_expenses: [Expense:615.000:Power]
billing: {bill_from: 2021-12}
`
	const classes = `billing_classes:
  normal: Income:460.100:Service
  commercial: Income:460.200:Commercial
  metered_normal: Income:470.100:Metered
`
	require.NoError(t, os.WriteFile(config, []byte(settings+classes), 0600))
	chart := strings.Replace(testAccountChart, "  Equity:", "    - number: \"141\"\n      name: Account-Receivables\n  Equity:", 1) + `  Expense:
    - number: "615"
      name: Power
  Income:
    - {number: "460.1", name: Unmetered-Units}
    - {number: "460.2", name: Unmetered-Commercial}
    - {number: "470.1", name: Metered-Units}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "chart.yaml"), []byte(chart), 0600))
	registryPath := filepath.Join(root, "registry.yaml")
	const empty = `version: 2
accounts: []
connections: []
services: []
`
	run := func(args ...string) (string, error) {
		t.Helper()
		c := command()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(append([]string{"--config", config}, args...))
		err := c.Execute()
		return out.String(), err
	}
	require.NoError(t, os.WriteFile(registryPath, []byte(empty+classes), 0600))
	_, err = run("check")
	require.ErrorContains(t, err, "move billing_classes from registry.yaml to the top level of wat.yaml")
	require.NoDirExists(t, filepath.Join(root, "books"))
	require.NoError(t, os.WriteFile(registryPath, []byte(empty), 0600))
	require.NoError(t, os.WriteFile(config, []byte(settings+classes+"  unknown: Income:470.200:Other\n"), 0600))
	_, err = run("check")
	require.ErrorContains(t, err, "not in the CPUC chart")
	require.NoError(t, os.WriteFile(config, []byte(settings+classes), 0600))
	_, err = run("account", "add", "--payee", "Example", "--address", "Example house")
	require.NoError(t, err)
	_, err = run("connection", "add", "--name", "Unclassified", "--address", "Example street")
	require.ErrorContains(t, err, "billing_class")
	_, err = run("connection", "add", "--name", "Unknown", "--address", "Example street", "--billing-class", "absent")
	require.ErrorContains(t, err, "billing_class \"absent\"")
	for _, row := range []struct{ name, class string }{
		{"House A", "normal"}, {"House B", "normal"}, {"Shop", "commercial"}, {"Metered unit", "metered_normal"},
	} {
		_, err := run("connection", "add", "--name", row.name, "--address", "Example street", "--billing-class", row.class, "--billing-start", "2021-12-01")
		require.NoError(t, err)
		_, err = run("service", "open", "--account", "A-0001", "--connection", row.name, "--from", "2021-12-01")
		require.NoError(t, err)
	}
	manual := filepath.Join(root, "books", "2021", "manual.journal")
	require.NoError(t, os.MkdirAll(filepath.Dir(manual), 0700))
	billingReceipt(t, root)
	const ledger = "2021-12-15 Journal | Power\n    ; receipt: receipts/bill.pdf\n    Expense:615.000:Power  $280\n    Equity:218.000:Owner  $-280\n"
	require.NoError(t, os.WriteFile(manual, []byte(ledger), 0600))
	_, err = run("check")
	require.NoError(t, err)
	closeArgs := []string{"billing", "close", "2021-12", "--margin-percent", "0"}
	out, err := run(closeArgs...)
	require.NoError(t, err)
	for id, income := range map[string]string{
		"S-0001": "Income:460.100:Service", "S-0002": "Income:460.100:Service",
		"S-0003": "Income:460.200:Commercial", "S-0004": "Income:470.100:Metered",
	} {
		require.Contains(t, out, "Asset:141.000:Accounts:"+id+"  $20.00\n    "+income+"  $-20.00")
	}
	decls, err := os.ReadFile(filepath.Join(root, "generated", "books.journal"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(decls), "account Income:460.100:Service\n"))
	statements := filepath.Join(root, "books", "2021", "statements.journal")
	require.NoFileExists(t, statements)
	registry, err := os.ReadFile(registryPath)
	require.NoError(t, err)
	require.NotContains(t, string(registry), "billing_classes:")
	require.NotContains(t, string(registry), "Income:")
	changed := strings.Replace(string(registry), "billing_class: commercial", `billing_class: commercial
    billing_shares:
      "2021-12-31": 2`, 1)
	require.NoError(t, os.WriteFile(registryPath, []byte(changed), 0600))
	out, err = run(closeArgs...)
	require.NoError(t, err)
	require.Contains(t, out, "Billed (5)")
	require.Contains(t, out, "Unbilled (9)")
	require.Contains(t, out, "cutoff: 2021-12-01..2021-12-31 4")
	require.Equal(t, 1, strings.Count(out, "S-0003 (2 shares)"))
	require.Contains(t, out, "Asset:141.000:Accounts:S-0003  $40.00\n    Income:460.200:Commercial  $-40.00")
	_, err = run("connection", "edit", "Shop", "--billing-class", "normal")
	require.NoError(t, err)
	policy := filepath.Join(root, "alternate.yaml")
	const overrides = "version: 1\nbill_from: 2021-12\nbillable_expenses: [Expense:615.000:Power]\n"
	require.NoError(t, os.WriteFile(policy, []byte(overrides+"revenue_account: Income:460.100:Service\n"), 0600))
	_, err = run(append(closeArgs, "--policy", policy)...)
	require.ErrorContains(t, err, "wat.yaml billing_classes already define revenue")
	require.NoError(t, os.WriteFile(policy, []byte(overrides), 0600))
	out, err = run(append(closeArgs, "--policy", policy)...)
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(out, "Income:460.100:Service  $-20.00"))
	require.Contains(t, out, "Income:460.100:Service  $-40.00", "editing the class must preserve the dated shares")
	out, err = run(append(closeArgs, "--apply")...)
	require.NoError(t, err)
	require.Contains(t, out, "Applied billing")
	batch, err := os.ReadFile(statements)
	require.NoError(t, err)
	require.Contains(t, string(batch), "Income:460.100:Service  $-40.00", "apply uses the current class, not an earlier preview")
	require.NotContains(t, string(batch), "Income:460.200:Commercial")
	require.NotContains(t, string(batch), "Review token:")
	data, err := os.ReadFile(manual)
	require.NoError(t, err)
	require.Equal(t, ledger, string(data))
}
