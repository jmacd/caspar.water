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

func TestAccountCommandsDirectFileMilestone(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	root := t.TempDir()
	configPath := filepath.Join(root, "wat.yaml")
	require.NoError(t, os.Mkdir(filepath.Join(root, "reference"), 0700))
	config := `version: 3
name: Test utility
chart_defs: [reference/chart.yaml]
ledger_accounts:
  - Equity:218.000:Owner
  - Income:460.100:Service
bank_accounts:
  - Bank:131.200:Checking
`
	chart := strings.Replace(testAccountChart, "  Equity:", `    - number: "141"
      name: Account-Receivables
  Equity:`, 1) + `  Income:
    - number: "460.1"
      name: Unmetered-Units
`
	require.NoError(t, os.WriteFile(configPath, []byte(config), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "reference", "chart.yaml"), []byte(chart), 0600))
	run := func(args ...string) (string, error) {
		t.Helper()
		cmd := command()
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetErr(&output)
		cmd.SetArgs(append([]string{"--config", configPath}, args...))
		err := cmd.Execute()
		return output.String(), err
	}
	output, err := run("account", "init")
	require.NoError(t, err)
	require.Contains(t, output, "account_registry: true")
	require.NoDirExists(t, filepath.Join(root, "books"), "registry initialization must not prepare or change journals")
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.Equal(t, config, string(data))
	_, err = run("account", "init")
	require.ErrorContains(t, err, "will not overwrite")
	require.ErrorContains(t, err, "Set account_registry: true")
	require.NoError(t, os.WriteFile(configPath, []byte(config+"account_registry: true\n"), 0600))
	_, err = run("account", "init")
	require.ErrorIs(t, err, os.ErrExist)
	require.ErrorContains(t, err, "Open 'wat account' with the same --config")
	require.NotContains(t, err.Error(), "Set account_registry: true")
	require.NoDirExists(t, filepath.Join(root, "books"), "reinitializing an enabled registry must not open or modify the books")
	_, err = run("uncollected")
	require.Error(t, err)
	_, err = run("account", "history", "Example Account")
	require.Error(t, err)
	require.NoDirExists(t, filepath.Join(root, "books"), "the report must not initialize missing books")
	for _, args := range [][]string{
		{"payee", "add", "Deposit"},
		{"account", "add", "--payee", "Example Account", "--address", "100 Example Street", "--address", "Exampletown, CA"},
		{"connection", "add", "--name", "House", "--address", "100 Example Street"},
		{"service", "open", "--account", "A-0001", "--connection", "House", "--from", "2021-01-01"},
	} {
		output, err := run(args...)
		require.NoError(t, err, "%v: %s", args, output)
	}
	manual := filepath.Join(root, "books", "manual.journal")
	data, err = os.ReadFile(manual)
	require.NoError(t, err)
	require.Empty(t, data, "setup must not fabricate money")
	payeesPath := filepath.Join(root, "books", "payees.journal")
	manualPayees, err := os.ReadFile(payeesPath)
	require.NoError(t, err)
	require.NotContains(t, string(manualPayees), "Example Account")
	accountPayees, err := os.ReadFile(filepath.Join(root, "books", "account-payees.journal"))
	require.NoError(t, err)
	require.Contains(t, string(accountPayees), "payee Example Account\n")
	for _, args := range [][]string{
		{"account", "list"}, {"connection", "list"}, {"service", "list"},
		{"account", "show", "Example Account", "--as-of", "2021-02-01"},
		{"connection", "show", "C-0001", "--as-of", "2021-02-01"},
		{"service", "statement", "S-0001", "--as-of", "2021-02-01"},
		{"check"},
	} {
		output, err := run(args...)
		require.NoError(t, err, "%v: %s", args, output)
		require.NotEmpty(t, output)
	}
	original := `2021-01-15 Example Account | Service charge
    ; id: charge-1
    Asset:141.000:Accounts:S-0001  $150.00
    Income:460.100:Service  $-150.00

2021-02-01 Deposit | Account payment
    ; id: receipt-1
    Bank:131.200:Checking  $100.00
    Equity:218.000:Owner  $-100.00
`
	require.NoError(t, os.WriteFile(manual, []byte(original), 0600))
	output, err = run("service", "allocate", "receipt-1", "--to", "S-0001=100")
	require.NoError(t, err)
	require.Contains(t, output, "Preview only")
	data, err = os.ReadFile(manual)
	require.NoError(t, err)
	require.Equal(t, original, string(data))
	_, err = run("service", "allocate", "receipt-1", "--to", "S-0001=100", "--save")
	require.NoError(t, err)
	data, err = os.ReadFile(manual)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(data), "id: receipt-1"))
	require.Equal(t, 1, strings.Count(string(data), "Bank:131.200:Checking"))
	output, err = run("service", "statement", "S-0001", "--from", "2021-02-01", "--as-of", "2021-02-28")
	require.NoError(t, err)
	require.Contains(t, output, "Opening balance: $150.00")
	require.Contains(t, output, "Closing balance: $50.00")
	output, err = run("account", "history", "Example Account", "--from", "2021-02-01", "--as-of", "2021-02-01")
	require.NoError(t, err)
	require.Contains(t, output, "Opening: receivable $150.00")
	require.Contains(t, output, "Deposit | Account payment")
	require.NotContains(t, output, "Service charge")
	require.Contains(t, output, "Closing: receivable $50.00")
	partial, err := run("account", "history", "EXAMPLE", "--from", "2021-02-01", "--as-of", "2021-02-01")
	require.NoError(t, err)
	require.Equal(t, output, partial)
	_, err = run("account", "history", "A-0001", "--from", "2021-02-02", "--as-of", "2021-02-01")
	require.ErrorContains(t, err, "on or before")
	output, err = run("uncollected", "--as-of", "2021-02-01")
	require.NoError(t, err)
	require.Contains(t, output, "Example Account: $50.00\nTotal uncollected: $50.00")
	for _, args := range [][]string{
		{"account", "browse", "A-0001", "--as-of", "2021-02-01", "--plain"},
		{"connection", "browse", "C-0001", "--as-of", "2021-02-01"},
	} {
		output, err = run(args...)
		require.NoError(t, err)
		for _, want := range []string{"A-0001", "C-0001", "S-0001", "receivable $50.00"} {
			require.Contains(t, output, want)
		}
	}
	_, err = run("account", "browse", "C-0001")
	require.ErrorContains(t, err, "unknown account ID")
	_, err = run("connection", "browse", "--as-of", "2021-02-30")
	require.ErrorContains(t, err, "as-of")
	_, err = run("account", "edit", "A-0001", "--address", "New mailing address")
	require.NoError(t, err)
	output, err = run("account", "show", "A-0001", "--as-of", "2021-02-28")
	require.NoError(t, err)
	require.Contains(t, output, "New mailing address")
	require.Contains(t, output, "Closing balance: $50.00")
	_, err = run("service", "open", "--account", "A-0001", "--connection", "C-0001", "--from", "2021-02-01")
	require.ErrorContains(t, err, "overlaps")
	_, err = run("account", "add", "--payee", "Undeclared", "--address", "Somewhere")
	require.NoError(t, err, "account names are declared automatically from the registry")
	data, err = os.ReadFile(payeesPath)
	require.NoError(t, err)
	require.Equal(t, manualPayees, data)

	_, err = run("service", "close", "S-0001", "--through", "2021-01-31")
	require.NoError(t, err)
	_, err = run("service", "final-assessment", "S-0001", "--amount", "25", "--reference", "Closing invoice")
	require.ErrorContains(t, err, "billing settings in wat.yaml", "the final charge takes no posting date, account or liability role")
	output, err = run("service", "settle", "S-0001", "--as-of", "2021-02-28")
	require.NoError(t, err)
	require.Contains(t, output, "NOT SETTLED")
	require.Contains(t, output, "not been confirmed")
	_, err = run("service", "statement", "S-0001", "--as-of", "2021-02-28", "--issue")
	require.ErrorContains(t, err, "cannot issue")
	output, err = run("service", "adjust", "S-0001", "--date", "2021-02-28", "--through", "2021-01-31",
		"--amount", "-50", "--account", "Income:460.100:Service", "--reference", "Reviewed final service credit")
	require.NoError(t, err)
	require.Contains(t, output, "Preview only")
	_, err = run("service", "adjust", "S-0001", "--date", "2021-02-28", "--through", "2021-01-31",
		"--amount", "-50", "--account", "Income:460.100:Service", "--reference", "Reviewed final service credit", "--save")
	require.NoError(t, err)
	_, err = run("service", "confirm-billing", "S-0001", "--through", "2021-01-31",
		"--date", "2021-02-28", "--review", "Reviewed all service and final credit; no further unbilled service")
	require.NoError(t, err)
	output, err = run("service", "settle", "S-0001", "--as-of", "2021-02-28")
	require.NoError(t, err)
	require.Contains(t, output, "S-0001 as of 2021-02-28: SETTLED")
	output, err = run("uncollected")
	require.NoError(t, err)
	require.Contains(t, output, "No uncollected balances.\nTotal uncollected: $0.00")
	require.NotContains(t, output, "Example Account")
	output, err = run("service", "statement", "S-0001", "--as-of", "2021-02-28", "--issue")
	require.NoError(t, err)
	require.Contains(t, output, "statement-0001.txt")
}
