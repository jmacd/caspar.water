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

func TestBillingCLIRequiresPreparedWorkspace(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "wat.yaml")
	require.NoError(t, os.WriteFile(config, []byte("version: 3\nname: Test\nchart_defs: [chart.yaml]\naccounts: [Equity:218.000:Owner]\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "chart.yaml"), []byte(testAccountChart), 0600))
	run := func(args ...string) (string, error) {
		c := command()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(append([]string{"--config", config}, args...))
		err := c.Execute()
		return out.String(), err
	}
	_, err := run("billing", "review", "2021-12")
	require.ErrorContains(t, err, "billing workspace")
	require.NoDirExists(t, filepath.Join(dir, "books"), "review must not initialize missing source journals")
	_, err = run("payee", "add", "Journal")
	require.NoError(t, err)
	out, err := run("billing", "review", "2021-12")
	require.NoError(t, err)
	require.Contains(t, out, "2021-12-01 through 2021-12-31")
	out, err = run("billing", "review", "--from", "2021-01-15", "--through", "2021-12-31")
	require.NoError(t, err)
	require.Contains(t, out, "No applied billing cutoff")
	require.Contains(t, out, "2021-01-15 through 2021-12-31")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "books", "accounts.journal"), []byte("; wrong accounts\n"), 0600))
	_, err = run("billing", "review", "2021-12")
	require.ErrorContains(t, err, "is stale")
	_, err = run("payee", "add", "Another Payee")
	require.NoError(t, err)
	master := filepath.Join(dir, "books", "books.journal")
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
accounts:
  - Equity:218.000:Owner
  - Expense:684.000:Insurance
  - Expense:684.001:Nonutility
  - Asset:174.001:Prepaid:Insurance
  - Asset:174.001:Prepaid:Other
  - Asset:174.001:Prepaid:Idle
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
	_, err = run("payee", "add", "Journal")
	require.NoError(t, err)
	const journal = `2021-11-30 Journal | Prepay insurance
    Asset:174.001:Prepaid:Insurance  $120
    Equity:218.000:Owner  $-120

2021-12-01 Journal | Recognize one month
    Expense:684.000:Insurance  $10
    Asset:174.001:Prepaid:Insurance  $-10

2021-12-02 Journal | Other activity
    Asset:174.001:Prepaid:Other  $25
    Expense:684.001:Nonutility  $5
    Equity:218.000:Owner  $-30
`
	manual := filepath.Join(dir, "books", "manual.journal")
	require.NoError(t, os.WriteFile(manual, []byte(journal), 0600))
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
	require.NoError(t, os.WriteFile(policy, []byte(rates+"revenue_by_connection: {CN-0001: Income:460.100:Service}\n"), 0600))
	_, err = run("billing", "review", "2021-12", "--policy", policy)
	require.ErrorContains(t, err, "requires the customer registry")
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
accounts:
  - Expense:615.000:Power
  - Expense:615.001:Other
  - Equity:218.000:Owner
`
	chart := strings.Replace(testAccountChart, "  Equity:", "    - number: \"141\"\n      name: Customer-Receivables\n  Equity:", 1) + `  Expense:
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
	_, err = run("customer", "init")
	require.NoError(t, err)
	mode := base + "customer_registry: true\n"
	require.NoError(t, os.WriteFile(config, []byte(mode), 0600))
	for _, args := range [][]string{
		{"payee", "add", "Journal"},
		{"customer", "add", "--payee", "Example", "--address", "Test house"},
		{"connection", "add", "--name", "House", "--address", "Test house"},
		{"service", "open", "--customer", "C-0001", "--connection", "House", "--from", "2021-01-01"},
	} {
		_, err := run(args...)
		require.NoError(t, err)
	}
	manual := filepath.Join(root, "books", "manual.journal")
	const ledger = `2021-12-07 Journal | Two costs
    Expense:615.000:Power  $30
    Expense:615.001:Other  $7
    Equity:218.000:Owner  $-37
`
	require.NoError(t, os.WriteFile(manual, []byte(ledger), 0600))
	declarations := filepath.Join(root, "books", "accounts.journal")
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
	closeArgs := []string{"billing", "close", "2021-12", "--margin-percent", "0", "--default-weight", "1"}
	_, err = run(closeArgs...)
	require.ErrorContains(t, err, "billing.bill_from and billing.revenue_account")
	require.NoError(t, os.WriteFile(config, []byte(split+"billing:\n  bill_from: '2021-10'\n  revenue_account: Income:460.100:Service\n"), 0600))
	out, err = run(closeArgs...)
	require.NoError(t, err)
	require.Contains(t, out, "Assessed: 30.00; unassigned: 0.00")
	policy := filepath.Join(root, "alternate.yaml")
	require.NoError(t, os.WriteFile(policy, []byte("version: 1\nbill_from: 2021-12\nrevenue_account: Income:460.100:Service\nbillable_expenses: [Expense:615.001:Other]\n"), 0600))
	out, err = run(append(closeArgs, "--policy", policy)...)
	require.NoError(t, err)
	require.Contains(t, out, "Assessed: 7.00; unassigned: 0.00")
	after, err := os.ReadFile(declarations)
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
