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

func TestCheckPrintsAllUndeclaredPayees(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "books", "2021"), 0700))
	const journal = `2021-03-12 Water supplier | Later
    ; reference: private-reference
    Bank:131.200:Checking  $-10
    Equity:218.000:Owner  $10

2021-03-01 Water supplier|Earlier
    Bank:131.200:Checking  $-15
    Equity:218.000:Owner  $15

2021-03-05 Parts, Inc.
    Bank:131.200:Checking  $-20
    Equity:218.000:Owner  $20

2021-03-06 POWER ONLINE
    Bank:131.200:Checking  $-25
    Equity:218.000:Owner  $25
`
	const payees = "version: 1\npayees:\n  - name: Power company\n    aliases: [POWER ONLINE]\n"
	for name, text := range map[string]string{
		"wat.yaml":   "version: 3\nname: Test\npayee_registry: true\nchart_defs: [chart.yaml]\nledger_accounts: [Equity:218.000:Owner]\nbank_accounts: [Bank:131.200:Checking]\n",
		"chart.yaml": testAccountChart, "books/2021/manual.journal": journal, "payees.yaml": payees,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0600))
	}
	run := func(flags ...string) (string, error) {
		cmd := command()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{"--config", filepath.Join(root, "wat.yaml"), "check"}, flags...))
		err := cmd.Execute()
		return out.String(), err
	}
	out, err := run()
	require.ErrorContains(t, err, "check --details")
	require.NotContains(t, err.Error(), "hledger: Error:")
	require.Contains(t, out, "Undeclared payees (2)")
	require.Contains(t, out, "payees.yaml")
	require.Contains(t, strings.Join(strings.Fields(out), " "), "Parts, Inc. 1 2021-03-05 books/2021/manual.journal:10 Water supplier 2 2021-03-01 books/2021/manual.journal:6")
	require.Equal(t, 1, strings.Count(out, "Water supplier"))
	require.NotContains(t, out, "POWER ONLINE")
	require.NotContains(t, out, "private-reference")
	require.NotContains(t, out, "2021-03-12")
	detail, err := run("--details")
	require.ErrorContains(t, err, "has not been declared")
	require.Contains(t, detail, "2021-03-12  books/2021/manual.journal:1")
	for name, text := range map[string]string{"books/2021/manual.journal": journal, "payees.yaml": payees} {
		body, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		require.Equal(t, text, string(body))
	}
}

func TestPayeeRegistryCommandsAndCanonicalHistory(t *testing.T) {
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("requires hledger")
	}
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "books", "2021"), 0700))
	config := "version: 3\nname: Test\nchart_defs: [chart.yaml]\nledger_accounts: [Equity:218.000:Owner]\nbank_accounts: [Bank:131.200:Checking]\n"
	journal := "2021-01-01 POWER ONLINE | Original payment\n    Bank:131.200:Checking  $-10\n    Equity:218.000:Owner  $10\n"
	for name, text := range map[string]string{
		"wat.yaml": config, "chart.yaml": testAccountChart,
		"books/2021/manual.journal": journal, "books/payees.journal": "payee Power company\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0600))
	}
	run := func(args ...string) (string, error) {
		t.Helper()
		cmd := command()
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetErr(&output)
		cmd.SetArgs(append([]string{"--config", filepath.Join(root, "wat.yaml")}, args...))
		err := cmd.Execute()
		return output.String(), err
	}
	_, err := run("payee", "init")
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(root, "books/payees.journal.pre-registry"))
	require.NoError(t, err)
	require.Equal(t, "payee Power company\n", string(data))
	_, err = run("payee", "init")
	require.ErrorIs(t, err, os.ErrExist)
	require.NoError(t, os.WriteFile(filepath.Join(root, "wat.yaml"), []byte(config+"payee_registry: true\n"), 0600))
	_, err = run("payee", "alias", "Power company", "POWER ONLINE")
	require.NoError(t, err)
	_, err = run("payee", "add", "New supplier")
	require.NoError(t, err)
	output, err := run("payee", "list")
	require.NoError(t, err)
	require.Contains(t, output, "name: Power company")
	require.Contains(t, output, "POWER ONLINE")
	require.Contains(t, output, "name: New supplier")
	output, err = run("history", "--search", "POWER ONLINE")
	require.NoError(t, err)
	require.Contains(t, output, "Power company | Original payment")
	require.NotContains(t, output, "POWER ONLINE")
	_, err = run("check")
	require.NoError(t, err)
	data, err = os.ReadFile(filepath.Join(root, "books/2021/manual.journal"))
	require.NoError(t, err)
	require.Equal(t, journal, string(data))
}
