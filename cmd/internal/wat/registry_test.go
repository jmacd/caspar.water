package wat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInitAccountRegistryWithoutHledger(t *testing.T) {
	t.Setenv("PATH", "")
	root := t.TempDir()
	cfg := Config{root: root, Registry: filepath.Join(root, "registry.yaml")}
	require.NoError(t, InitAccountRegistry(cfg))
	original := read(t, cfg.Registry)
	registry, err := decodeRegistry([]byte(original), accountChart{})
	require.NoError(t, err)
	require.Empty(t, registry.Accounts)
	require.Empty(t, registry.Connections)
	require.Empty(t, registry.Services)
	info, err := os.Stat(cfg.Registry)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())

	for _, enabled := range []bool{false, true} {
		cfg.AccountRegistry = enabled
		err := InitAccountRegistry(cfg)
		require.ErrorIs(t, err, os.ErrExist)
		require.ErrorContains(t, err, "Open 'wat account' with the same --config")
		require.NotContains(t, err.Error(), ".wat-registry-")
		require.Equal(t, !enabled, strings.Contains(err.Error(), "Set account_registry: true"))
		require.Equal(t, original, read(t, cfg.Registry))
	}
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1, "initialization and retries must leave only the registry, not books or temporary files")
}

func TestInitAccountRegistryPreservesExistingPaths(t *testing.T) {
	for _, kind := range []string{"file", "directory", "symlink", "dangling symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			cfg := Config{root: root, Registry: filepath.Join(root, "registry.yaml"), AccountRegistry: true}
			target := filepath.Join(t.TempDir(), "existing.yaml")
			const original = "existing metadata must not be erased, even if malformed\n"
			switch kind {
			case "file":
				require.NoError(t, os.WriteFile(cfg.Registry, []byte(original), 0400))
			case "directory":
				require.NoError(t, os.Mkdir(cfg.Registry, 0700))
			case "symlink":
				require.NoError(t, os.WriteFile(target, []byte(original), 0600))
				require.NoError(t, os.Symlink(target, cfg.Registry))
			case "dangling symlink":
				require.NoError(t, os.Symlink(target, cfg.Registry))
			}
			before, err := os.Lstat(cfg.Registry)
			require.NoError(t, err)
			err = InitAccountRegistry(cfg)
			require.ErrorIs(t, err, os.ErrExist)
			require.ErrorContains(t, err, "will not overwrite")
			after, err := os.Lstat(cfg.Registry)
			require.NoError(t, err)
			require.Equal(t, before.Mode(), after.Mode())
			require.Equal(t, before.ModTime(), after.ModTime())
			if kind == "file" {
				require.Equal(t, original, read(t, cfg.Registry))
			}
			if kind == "symlink" || kind == "dangling symlink" {
				link, err := os.Readlink(cfg.Registry)
				require.NoError(t, err)
				require.Equal(t, target, link)
				if kind == "symlink" {
					require.Equal(t, original, read(t, target))
				} else {
					require.NoFileExists(t, target)
				}
			}
			entries, err := os.ReadDir(root)
			require.NoError(t, err)
			require.Len(t, entries, 1, "failed initialization must clean up its temporary file")
		})
	}
}

func accountTestChart() string {
	return strings.Replace(testChart, "  Equity:", `    - number: "141"
      name: Account-Receivables
  Equity:`, 1) + `    - number: "460.1"
      name: Unmetered-Units
  Liability:
    - number: "233"
      name: Account-Deposits
    - number: "241"
      name: Other-Current-Liabilities
`
}

func enableTestAccounts(t *testing.T, books *Books) *Books {
	t.Helper()
	configPath := filepath.Join(books.Config.root, "wat.yaml")
	require.NoError(t, os.WriteFile(books.Config.ChartDefs[0], []byte(accountTestChart()), 0600))
	config := read(t, configPath) + "\naccount_registry: true\n"
	config = strings.Replace(config, "accounts:\n", "accounts:\n  - Income:460.100:Service\n", 1)
	require.NoError(t, os.WriteFile(configPath, []byte(config), 0600))
	cfg, err := LoadConfig(configPath)
	require.NoError(t, err)
	require.NoError(t, InitAccountRegistry(cfg))
	books, err = Open(cfg)
	require.NoError(t, err)
	return books
}

func accountFixture(t *testing.T) *Books {
	t.Helper()
	books, _ := fixture(t, "")
	books = enableTestAccounts(t, books)
	draft, err := books.NewRegistryDraft()
	require.NoError(t, err)
	_, err = draft.AddAccount("Example Account", []string{"100 Example Street", "Exampletown"})
	require.NoError(t, err)
	_, err = draft.AddConnection("House", []string{"100 Example Street"}, "", "2021-01-01")
	require.NoError(t, err)
	_, err = draft.OpenService(Service{
		Account: "A-0001", Connection: "C-0001", ServiceFrom: "2021-01-01",
		CreditAccount:  "Liability:241.000:Accounts:S-0001",
		DepositAccount: "Liability:233.000:Accounts:S-0001",
	})
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	return books
}

func TestAccountRegistryStrictFormat(t *testing.T) {
	chart, err := parseAccountChart([]byte(accountTestChart()))
	require.NoError(t, err)
	const valid = `version: 2
accounts:
  - id: A-0001
    payee: Example Account
    billing_address:
      lines: [Mailing address]
connections:
  - id: C-0001
    name: House
    service_address:
      lines: [Service address]
services:
  - id: S-0001
    account: A-0001
    connection: C-0001
    service_from: "2021-01-01"
    service_through: "2021-06-30"
    receivable_account: Asset:141.000:Accounts:S-0001
`
	for _, tc := range []struct{ name, text, message string }{
		{"unknown field", valid + "balance: 100\n", "field balance"},
		{"duplicate key", valid + "version: 2\n", "already defined"},
		{"second document", valid + "---\nversion: 2\n", "exactly one"},
		{"missing list", strings.Replace(valid, "connections:", "connections: null\nunused:", 1), "field unused"},
		{"missing version", strings.Replace(valid, "version: 2\n", "", 1), "version 2"},
		{"old registry version", strings.Replace(valid, "version: 2", "version: 1", 1), "version 2"},
		{"old registry list", strings.Replace(valid, "\naccounts:", "\ncustomers:", 1), "field customers"},
		{"old account id", strings.Replace(valid, "id: A-0001", "id: C-0001", 1), "invalid A ID"},
		{"old connection id", strings.Replace(valid, "id: C-0001", "id: CN-0001", 1), "invalid C ID"},
		{"old service id", strings.Replace(valid, "id: S-0001", "id: SA-0001", 1), "invalid S ID"},
		{"connection used as account", strings.Replace(valid, "account: A-0001", "account: C-0001", 1), "unknown account or connection"},
		{"account used as connection", strings.Replace(valid, "connection: C-0001", "connection: A-0001", 1), "unknown account or connection"},
		{"bad date", strings.Replace(valid, "2021-01-01", "2021-02-30", 1), "valid YYYY-MM-DD"},
		{"invalid billing start", strings.Replace(valid, "name: House", "name: House\n    billing_start: 2021-02-29", 1), "C-0001: billing_start"},
		{"shares without enrollment", strings.Replace(valid, "name: House", "name: House\n    billing_shares: {\"2023-03-31\": 2}", 1), "billing_shares requires a billing_start"},
		{"reverse dates", strings.Replace(valid, "2021-06-30", "2020-06-30", 1), "on or after"},
		{"unknown account", strings.Replace(valid, "account: A-0001", "account: A-9999", 1), "unknown account"},
		{"wrong role", strings.Replace(valid, "Asset:141.000", "Liability:233.000", 1), "incompatible CPUC"},
		{"empty address", strings.Replace(valid, "[Mailing address]", "[]", 1), "at least one"},
		{"missing billing class", valid + "billing_classes: {normal: Income:460.100:Service}\n", "C-0001: billing_class"},
		{"unknown billing class", strings.Replace(valid, "name: House", "name: House\n    billing_class: absent", 1) + "billing_classes: {normal: Income:460.100:Service}\n", "billing_class \"absent\""},
		{"non-water revenue", valid + "billing_classes: {normal: Income:421.000:Other}\n", "Income:460.xxx or Income:470.xxx"},
		{"undeclared CPUC branch", valid + "billing_classes: {metered: Income:470.100:Metered}\n", "not in the CPUC chart"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeRegistry([]byte(tc.text), chart)
			require.ErrorContains(t, err, tc.message)
		})
	}
	for _, invalid := range []string{
		`"2023-02-29": 2`, `"2020-12-31": 2`, `"2023-03-31": 0`, `"2023-03-31": 15`,
		`"2023-03-31": 1.5`, `"2023-03-31": 2, "2023-03-31": 3`,
	} {
		data := strings.Replace(valid, "name: House", "name: House\n    billing_start: \"2021-01-01\"\n    billing_shares: {"+invalid+"}", 1)
		_, err := decodeRegistry([]byte(data), chart)
		require.Error(t, err, invalid)
	}
	registry, err := decodeRegistry([]byte(valid), chart)
	require.NoError(t, err)
	next := registry.Services[0]
	next.ID = "S-0002"
	next.ReceivableAccount = "Asset:141.000:Accounts:S-0002"
	next.ServiceFrom = "2021-06-30"
	next.ServiceThrough = nil
	registry.Services = append(registry.Services, next)
	require.ErrorContains(t, registry.validate(chart), "overlaps")
	registry.Services[1].ServiceFrom = "2021-07-01"
	require.NoError(t, registry.validate(chart), "a new account may start the day after the old one closes")
	registry.Services[1].ReceivableAccount = registry.Services[0].ReceivableAccount + ":Child"
	require.ErrorContains(t, registry.validate(chart), "overlaps ownership")
	registry.Services = registry.Services[:1]
	registry.Accounts = append(registry.Accounts, registry.Accounts[0])
	require.ErrorContains(t, registry.validate(chart), "duplicate registry ID")
	registry.Accounts[1].ID = "A-0002"
	_, err = registry.Account("Example Account")
	require.ErrorContains(t, err, "matches 2")
}

func TestAccountSetupSavesOnlyRegistryAndDerivedDeclarations(t *testing.T) {
	books := accountFixture(t)
	registryBytes := read(t, books.Config.Registry)
	require.Empty(t, read(t, books.Config.ManualJournal))
	require.Empty(t, read(t, books.Config.BankAccounts[0].Journal))
	require.Contains(t, read(t, books.Config.LocalAccounts), "account Asset:141.000:Accounts:S-0001")
	require.Contains(t, read(t, books.Config.AccountPayees), "payee Example Account\n")
	require.NotContains(t, read(t, books.Config.Payees), "Example Account")
	require.NoError(t, books.Check())
	require.ErrorContains(t, InitAccountRegistry(books.Config), "will not overwrite")
	require.Equal(t, registryBytes, read(t, books.Config.Registry))

	stale, err := books.NewDraft()
	require.NoError(t, err)
	_, err = stale.Preview(testEntry())
	require.NoError(t, err)
	draft, err := books.NewRegistryDraft()
	require.NoError(t, err)
	draft.Registry.Accounts[0].BillingAddress.Lines = []string{"Updated mailing address"}
	backup, err := draft.Save()
	require.NoError(t, err)
	require.Equal(t, registryBytes, read(t, backup))
	_, err = stale.Save()
	require.ErrorContains(t, err, "input changed", "journal drafts must include registry content, not only generated declarations")
	_, err = draft.Save()
	require.ErrorContains(t, err, "already saved")
	draft.Registry.Accounts[0].Payee = "mutating a saved draft"
	registry, err := books.ReadAccountRegistry()
	require.NoError(t, err)
	require.Equal(t, "Example Account", registry.Accounts[0].Payee)

	// Rebuildable declarations may lag an authoritative registry save after interruption.
	require.NoError(t, os.WriteFile(books.Config.LocalAccounts, []byte("commodity $\n"), 0600))
	require.NoError(t, os.Remove(books.Config.AccountPayees))
	cfg, err := LoadConfig(books.Config.configPath)
	require.NoError(t, err)
	reopened, err := Open(cfg)
	require.NoError(t, err)
	require.Contains(t, read(t, reopened.Config.LocalAccounts), "Asset:141.000:Accounts:S-0001")
	require.Contains(t, read(t, reopened.Config.AccountPayees), "payee Example Account\n")
	require.NotContains(t, read(t, reopened.Config.Payees), "Example Account")
	require.NoError(t, reopened.Check())
	registry, err = reopened.ReadAccountRegistry()
	require.NoError(t, err)
	require.Equal(t, []string{"Updated mailing address"}, registry.Accounts[0].BillingAddress.Lines)
	require.Empty(t, read(t, reopened.Config.ManualJournal))
}

func TestAccountDeclarationsFollowRegistryWithoutEditingManualPayees(t *testing.T) {
	books := accountFixture(t)
	manualPayees := read(t, books.Config.Payees)
	draft, err := books.NewRegistryDraft()
	require.NoError(t, err)
	for _, address := range []string{"First mailing address", "Second mailing address"} {
		_, err = draft.AddAccount("Electric company", []string{address})
		require.NoError(t, err)
	}
	_, err = draft.Save()
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(read(t, books.Config.AccountPayees), "payee Electric company\n"))
	payees, err := books.declaredPayees()
	require.NoError(t, err)
	require.Contains(t, payees, "Electric company", "an account may share a name with a manually declared counterparty")
	require.NoError(t, books.Check())

	draft, err = books.NewRegistryDraft()
	require.NoError(t, err)
	draft.Registry.Accounts[0].Payee = "Updated Account"
	_, err = draft.Save()
	require.NoError(t, err)
	payees, err = books.declaredPayees()
	require.NoError(t, err)
	require.Contains(t, payees, "Updated Account")
	require.NotContains(t, payees, "Example Account")
	require.Equal(t, manualPayees, read(t, books.Config.Payees))
	require.Empty(t, read(t, books.Config.ManualJournal))
	require.NoError(t, books.Check())
}

const legacyAccountJournal = `2022-01-20 Legacy utility
    ; id: legacy-utility
    Expense:615.000:Utility  $12.34
    Bank:131.200:Checking  $-12.34
`

func TestAccountSetupDoesNotAuditUnrelatedJournalHistory(t *testing.T) {
	for _, tc := range []struct{ name, description string }{
		{"legacy description", "Legacy utility"},
		{"undeclared historical payee", "Legacy utility | Existing memo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := strings.Replace(legacyAccountJournal, "Legacy utility", tc.description, 1)
			books, _ := fixture(t, original)
			books = enableTestAccounts(t, books)
			draft, err := books.NewRegistryDraft()
			require.NoError(t, err)
			connection, err := draft.AddConnection("First house", []string{"100 Example Street"}, "", "")
			require.NoError(t, err)
			_, err = draft.Save()
			require.NoError(t, err, "adding a connection must not audit unrelated transaction descriptions or payees")

			_, saved, err := books.DeclarePayee("Example Account")
			require.NoError(t, err, "declaring a payee is not a historical-journal audit")
			require.True(t, saved)
			draft, err = books.NewRegistryDraft()
			require.NoError(t, err)
			account, err := draft.AddAccount("Example Account", []string{"Mailing address"})
			require.NoError(t, err)
			_, err = draft.OpenService(Service{
				Account: account, Connection: connection, ServiceFrom: "2022-01-01",
			})
			require.NoError(t, err)
			_, err = draft.Save()
			require.NoError(t, err)
			registry, err := books.ReadAccountRegistry()
			require.NoError(t, err)
			require.Len(t, registry.Connections, 1)
			require.Len(t, registry.Accounts, 1)
			require.Len(t, registry.Services, 1)
			require.Equal(t, original, read(t, books.Config.ManualJournal))
			require.Empty(t, read(t, books.Config.BankAccounts[0].Journal))
			require.ErrorContains(t, books.Check(), "payees", "native full-book validation must still report undeclared payees")
			_, saved, err = books.DeclarePayee("Legacy utility")
			require.NoError(t, err)
			require.True(t, saved)
			require.NoError(t, books.Check())
			_, err = books.AccountReport("connection", connection, "", "2022-01-31")
			require.NoError(t, err, "account reports must accept native descriptions without rewriting historical entries")
			require.Equal(t, original, read(t, books.Config.ManualJournal))
		})
	}
}

func TestRegistrySaveValidatesAffectedServiceNotUnrelatedMetadata(t *testing.T) {
	books := accountFixture(t)
	closeTestService(t, books)
	const journal = `2021-02-01 Example Account | Unsupported postclosure charge
    ; id: later-charge
    Asset:141.000:Accounts:S-0001  $10
    Income:460.100:Service  $-10
`
	require.NoError(t, os.WriteFile(books.Config.ManualJournal, []byte(journal), 0600))
	draft, err := books.NewRegistryDraft()
	require.NoError(t, err)
	_, err = draft.AddConnection("Unrelated connection", []string{"Another address"}, "", "")
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	savedRegistry := read(t, books.Config.Registry)

	draft, err = books.NewRegistryDraft()
	require.NoError(t, err)
	require.NoError(t, draft.ConfirmServiceBilling("S-0001", "2021-01-31", "2021-02-01", "Reviewed"))
	_, err = draft.Save()
	require.ErrorContains(t, err, "service-through", "changes to this service still require valid service coverage")
	require.Equal(t, savedRegistry, read(t, books.Config.Registry))
	require.Equal(t, journal, read(t, books.Config.ManualJournal))
	require.ErrorContains(t, books.Check(), "service-through")
}

func TestAccountRegistryRejectsInvalidAndStaleSaves(t *testing.T) {
	books := accountFixture(t)
	original := read(t, books.Config.Registry)
	for _, tc := range []struct {
		name, message string
		change        func(*RegistryDraft)
	}{
		{"invalid account name", "invalid account name", func(d *RegistryDraft) { d.Registry.Accounts[0].Payee = "Invalid\ninclude other.journal" }},
		{"removed account", "unknown account", func(d *RegistryDraft) { d.Registry.Accounts = []Account{} }},
		{"reassigned service", "cannot be removed or reassigned", func(d *RegistryDraft) { d.Registry.Services[0].ServiceFrom = "2020-01-01" }},
		{"duplicate ownership", "overlaps ownership", func(d *RegistryDraft) {
			d.Registry.Connections = append(d.Registry.Connections, Connection{ID: "C-0002", Name: "Second house", ServiceAddress: RegistryAddress{[]string{"Second address"}}})
			service := d.Registry.Services[0]
			service.ID, service.Connection = "S-0002", "C-0002"
			d.Registry.Services = append(d.Registry.Services, service)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft, err := books.NewRegistryDraft()
			require.NoError(t, err)
			tc.change(draft)
			_, err = draft.Save()
			require.ErrorContains(t, err, tc.message)
			require.Equal(t, original, read(t, books.Config.Registry))
		})
	}
	draft, err := books.NewRegistryDraft()
	require.NoError(t, err)
	lock := books.Config.Registry + ".wat-lock"
	require.NoError(t, os.WriteFile(lock, nil, 0600))
	_, err = draft.Save()
	require.ErrorContains(t, err, "lock")
	require.NoError(t, os.Remove(lock))
	require.NoError(t, os.WriteFile(books.Config.Registry, []byte(original+"# concurrent edit\n"), 0600))
	_, err = draft.Save()
	require.ErrorContains(t, err, "input changed")
	require.Contains(t, read(t, books.Config.Registry), "# concurrent edit")
}

func TestAccountRegistryMissingOrSymlinkedNeverDisablesFeature(t *testing.T) {
	books := accountFixture(t)
	accounts := read(t, books.Config.LocalAccounts)
	original := books.Config.Registry + ".original"
	require.NoError(t, os.Rename(books.Config.Registry, original))
	_, err := Open(books.Config)
	require.ErrorContains(t, err, "account registry")
	require.Equal(t, accounts, read(t, books.Config.LocalAccounts))
	require.NoError(t, os.Symlink(original, books.Config.Registry))
	_, err = Open(books.Config)
	require.ErrorContains(t, err, "nonsymlink")
	require.Equal(t, accounts, read(t, books.Config.LocalAccounts))
}

func TestPayeeDeclarationIsSeparateFromAccountSave(t *testing.T) {
	books := accountFixture(t)
	original := read(t, books.Config.Registry)
	backup, saved, err := books.DeclarePayee("Another Account")
	require.NoError(t, err)
	require.True(t, saved)
	require.NotContains(t, read(t, backup), "Another Account")
	require.Equal(t, original, read(t, books.Config.Registry))
	require.Empty(t, read(t, books.Config.ManualJournal))
	_, _, err = books.DeclarePayee("Another Account")
	require.ErrorContains(t, err, "already declared")
	_, _, err = books.DeclarePayee("Invalid\ninclude other.journal")
	require.Error(t, err)
}

func saveAccountEntry(t *testing.T, books *Books, date, payee, memo string, postings []Posting) string {
	t.Helper()
	draft, err := books.NewDraft()
	require.NoError(t, err)
	_, err = draft.Preview(Entry{Date: date, Payee: payee, Description: memo, Postings: postings})
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	return draft.id
}

func TestServicePaymentAllocationAndDatedStatement(t *testing.T) {
	books := accountFixture(t)
	receivable := "Asset:141.000:Accounts:S-0001"
	saveAccountEntry(t, books, "2021-01-15", "Example Account", "Service charge", []Posting{
		{receivable, "150.00"}, {"Income:460.100:Service", "-150.00"},
	})
	id := saveAccountEntry(t, books, "2021-02-01", "Deposit", "Account payment", []Posting{
		{"Bank:131.200:Checking", "100.00"}, {"Income:421.000:Misc", "-100.00"},
	})
	original := read(t, books.Config.ManualJournal)
	for _, allocations := range [][]string{{"S-0001=99"}, {"S-0001=100", "S-0001=1"}, {"S-9999=100"}, {"S-0001=-100"}, {"S-0001:unknown=100"}} {
		_, _, err := books.ServicePaymentDraft(id, allocations)
		require.Error(t, err)
		require.Equal(t, original, read(t, books.Config.ManualJournal))
	}
	draft, preview, err := books.ServicePaymentDraft(id, []string{"S-0001=100"})
	require.NoError(t, err)
	require.Contains(t, preview, receivable)
	require.Equal(t, original, read(t, books.Config.ManualJournal), "preview does not save")
	_, err = draft.Save()
	require.NoError(t, err)
	retry, _, err := books.ServicePaymentDraft(id, []string{"S-0001=100"})
	require.NoError(t, err)
	_, err = retry.Save()
	require.NoError(t, err)
	transactions, err := books.transactions(books.Config.Journal)
	require.NoError(t, err)
	require.Len(t, transactions, 2)
	bank, err := bankAmount(transactions[1], "Bank:131.200:Checking")
	require.NoError(t, err)
	require.Equal(t, int64(10000), bank)
	require.Equal(t, id, transactionTag(transactions[1], "id"))
	saveAccountEntry(t, books, "2021-03-01", "Example Account", "Later charge", []Posting{
		{receivable, "20.00"}, {"Income:460.100:Service", "-20.00"},
	})
	report, err := books.ServiceStatement("S-0001", "2021-02-01", "2021-02-28")
	require.NoError(t, err)
	require.Contains(t, report, "Opening balance: $150.00")
	require.Contains(t, report, "Closing balance: $50.00")
	require.Contains(t, strings.Join(strings.Fields(report), " "), "2021-02-01 -$100.00 $50.00 Deposit | Account payment")
	require.NotContains(t, report, "Later charge")
	require.Contains(t, report, "liability")
	require.Contains(t, report, "billing completeness")
	require.NoError(t, books.Check())
}

func TestStatementRunningBalancesStayWithServiceAndRole(t *testing.T) {
	b := accountFixture(t)
	draft, err := b.NewRegistryDraft()
	require.NoError(t, err)
	conn, err := draft.AddConnection("Shop", []string{"Second Street"}, "", "")
	require.NoError(t, err)
	second, err := draft.OpenService(Service{Account: "A-0001", Connection: conn, ServiceFrom: "2021-01-01"})
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	other, err := draft.Registry.Service(second)
	require.NoError(t, err)
	text := `2021-03-31 Example Account | Next assessment
    ` + serviceAR + `  $30.00
    ` + serviceIncome + `  $-30.00

2021-01-31 Example Account | First assessment
    ` + serviceAR + `  $80.000
    ` + serviceIncome + `  $-80.000

2021-02-01 Deposit | Combined payment
    ` + serviceBank + `  $160.00
    ` + serviceAR + `  $-100.00
    ` + serviceDeposit + `  $-10.00
    ` + other.ReceivableAccount + `  $-50.00
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(text), 0600))
	report, err := b.AccountReport("account", "A-0001", "", "2021-03-31")
	require.NoError(t, err)
	plain := strings.Join(strings.Fields(report), " ")
	require.Contains(t, plain, "Date Change Balance Description 2021-01-31 $80.00 $80.00 First assessment "+
		"2021-02-01 -$100.00 -$20.00 Deposit | Combined payment 2021-03-31 $30.00 $10.00 Next assessment Closing balance: $10.00")
	require.Contains(t, plain, "2021-02-01 -$10.00 -$10.00 Deposit | Combined payment Closing balance: -$10.00")
	require.Contains(t, plain, "2021-02-01 -$50.00 -$50.00 Deposit | Combined payment Closing balance: -$50.00")
	require.NotContains(t, report, "$160.00")
	require.Equal(t, text, read(t, b.Config.ManualJournal))
}

func TestRegistryRenameRetainsLedgerBalancesAndCutoff(t *testing.T) {
	b := accountFixture(t)
	const oldAR = "Asset:141.000:Customers:SA-0001"
	data := strings.Replace(read(t, b.Config.Registry), "Asset:141.000:Accounts:S-0001", oldAR, 1)
	require.NoError(t, os.WriteFile(b.Config.Registry, []byte(data), 0600))
	const journal = `2021-01-31 Example Account | Water service assessment SA-0001
    ; id: billing-2021-01-01..2021-01-31-SA-0001
    ; billing-period: 2021-01-01..2021-01-31
    ; service-through: 2021-01-31
    ` + oldAR + `  $100
    Income:460.100:Service  $-100

2021-01-31 Journal | Billing cutoff
    ; id: billing-close-2021-01-01..2021-01-31
    ; billing-close: 2021-01-01..2021-01-31
    ; billing-count: 1
    ; billing-expenses: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal), 0600))
	cfg, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	require.NoError(t, b.Check())
	require.Contains(t, read(t, cfg.LocalAccounts), "account "+oldAR+"\n")
	require.NotContains(t, read(t, cfg.LocalAccounts), "account Asset:141.000:Accounts:S-0001\n")
	report, err := b.AccountReport("account", "A-0001", "", "2021-01-31")
	require.NoError(t, err)
	for _, line := range []string{"Account: A-0001", "Connection: C-0001", "Service statement: S-0001", "receivable: " + oldAR} {
		require.Contains(t, report, line)
	}
	balance, err := b.serviceBalance(oldAR, "2021-01-31")
	require.NoError(t, err)
	require.Equal(t, int64(10000), balance)
	s, _, _, err := b.billingInputs(BillingDates{Through: "2021-02-28"}, true)
	require.NoError(t, err)
	require.Equal(t, "2021-02-01", s.first)
	require.Equal(t, journal, read(t, cfg.ManualJournal))
}

func TestBalanceSheetLabelsServiceBalancesAfterMove(t *testing.T) {
	b := accountFixture(t)
	d, err := b.NewRegistryDraft()
	require.NoError(t, err)
	require.NoError(t, d.CloseService("S-0001", "2021-01-31"))
	next, err := d.AddAccount("Next occupant", []string{"House"})
	require.NoError(t, err)
	_, err = d.OpenService(Service{
		Account: next, Connection: "C-0001", ServiceFrom: "2021-02-01",
		ReceivableAccount: "Asset:141.000:Customers:Custom",
	})
	require.NoError(t, err)
	_, err = d.Save()
	require.NoError(t, err)
	const journal = `account Asset:141.000:Accounts:S-0001:Fee
account Asset:141.000:Accounts:S-00010
2021-01-15 Journal | Customer balances
    Asset:141.000:Accounts:S-0001  $30
    Asset:141.000:Accounts:S-0001:Fee  $2
    Asset:141.000:Accounts:S-00010  $1
    Liability:233.000:Accounts:S-0001  $-5
    Liability:241.000:Accounts:S-0001  $-3
    Income:460.100:Service  $-25

2021-02-02 Journal | New occupant credit
    Bank:131.200:Checking  $7
    Asset:141.000:Customers:Custom  $-7
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal), 0600))
	raw, err := b.run(b.Config.Journal, "balancesheetequity", "--strict")
	require.NoError(t, err)
	report, err := b.Report("balance-sheet")
	require.NoError(t, err)
	labels := map[string]string{
		"Asset:141.000:Accounts:S-0001":     "Example Account (House)",
		"Asset:141.000:Accounts:S-0001:Fee": "Example Account (House)",
		"Liability:233.000:Accounts:S-0001": "Example Account (House)",
		"Liability:241.000:Accounts:S-0001": "Example Account (House)",
		"Asset:141.000:Customers:Custom":    "Next occupant (House)",
	}
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		field, _, _ := strings.Cut(line, "||")
		path := strings.TrimSpace(field)
		if label, ok := labels[path]; ok {
			lines[i] += "  " + label
			delete(labels, path)
		}
	}
	require.Empty(t, labels)
	require.Equal(t, strings.Join(lines, "\n"), report, "unowned accounts, balances, and totals stay intact")
	require.Equal(t, journal, read(t, b.Config.ManualJournal))
}

func TestCustomerHistoryNameLookup(t *testing.T) {
	r := AccountRegistry{Accounts: []Account{
		{ID: "A-0001", Payee: "North Community Center"},
		{ID: "A-0002", Payee: "North Community Center Annex"},
		{ID: "A-0003", Payee: "C-0001"},
	}}
	for query, id := range map[string]string{
		"north COMMUNITY center": "A-0001",
		"  center  ANNEX ":       "A-0002",
		"A-0002":                 "A-0002",
	} {
		a, err := r.historyAccount(query)
		require.NoError(t, err)
		require.Equal(t, id, a.ID)
	}
	_, err := r.historyAccount("Community Center")
	require.ErrorContains(t, err, "North Community Center (A-0001)")
	require.ErrorContains(t, err, "North Community Center Annex (A-0002)")
	_, err = r.historyAccount("South")
	require.ErrorContains(t, err, "try a shorter name")
	_, err = r.historyAccount("   ")
	require.Error(t, err)
	_, err = r.historyAccount("C-0001")
	require.Error(t, err, "a connection ID cannot select a customer")
	_, err = r.Account("Center Annex")
	require.Error(t, err, "ordinary registry selectors must remain exact")
}

func TestCustomerHistoryFollowsOwnedPostingsAcrossMoves(t *testing.T) {
	b := accountFixture(t)
	d, err := b.NewRegistryDraft()
	require.NoError(t, err)
	require.NoError(t, d.CloseService("S-0001", "2021-01-31"))
	next, err := d.AddAccount("Next occupant", []string{"House"})
	require.NoError(t, err)
	_, err = d.OpenService(Service{Account: next, Connection: "C-0001", ServiceFrom: "2021-02-01"})
	require.NoError(t, err)
	second, err := d.AddConnection("Shop", []string{"Second Street"}, "", "")
	require.NoError(t, err)
	_, err = d.OpenService(Service{
		Account: "A-0001", Connection: second, ServiceFrom: "2021-01-01",
		ReceivableAccount: "Asset:141.000:Customers:Custom",
	})
	require.NoError(t, err)
	_, err = d.Save()
	require.NoError(t, err)
	const journal = `account Asset:141.000:Accounts:S-0001:Fee
2021-02-02 Deposit | Shared payment
    Bank:131.200:Checking  $50
    Asset:141.000:Accounts:S-0001  $-10
    Asset:141.000:Accounts:S-0002  $-35
    Liability:233.000:Accounts:S-0001  $-5

2021-01-30 Journal | Prior fee
    Asset:141.000:Accounts:S-0001:Fee  $20
    Income:460.100:Service  $-20

2021-02-01 Journal | Shop charge
    Asset:141.000:Customers:Custom  $15
    Income:460.100:Service  $-15

2021-02-03 Example Account | Not a customer posting
    Bank:131.200:Checking  $5
    Equity:218.000:Owner  $-5
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal), 0600))
	h, err := b.customerHistory("Example Account", "2021-02-01", "2021-02-02")
	require.NoError(t, err)
	require.Equal(t, int64(2000), h.opening["receivable"])
	require.Len(t, h.rows, 3)
	require.Equal(t, "Shop", h.rows[0].connection)
	require.Equal(t, int64(3500), h.rows[0].balance)
	require.Equal(t, "S-0001", h.rows[1].service, "payment still belongs to the old service")
	require.Equal(t, int64(-1000), h.rows[1].change)
	require.Equal(t, int64(2500), h.rows[1].balance)
	require.Equal(t, map[string]int64{"receivable": 2500, "credit": 0, "deposit": -500}, h.closing)
	report, err := b.CustomerHistory("A-0001", "", "")
	require.NoError(t, err)
	require.Contains(t, report, "books/manual.journal:2")
	require.Contains(t, report, "Prior fee")
	require.NotContains(t, report, "Not a customer posting")
	require.NotContains(t, report, "S-0002")
	h, err = b.customerHistory(next, "", "2021-02-01")
	require.NoError(t, err)
	require.Empty(t, h.rows)
	require.Equal(t, journal, read(t, b.Config.ManualJournal))
}

func TestRegistryDirectoryAsOfMove(t *testing.T) {
	b := accountFixture(t)
	draft, err := b.NewRegistryDraft()
	require.NoError(t, err)
	require.NoError(t, draft.CloseService("S-0001", "2021-01-31"))
	next, err := draft.AddAccount("Next occupant", []string{"House"})
	require.NoError(t, err)
	second, err := draft.AddConnection("Second house", []string{"Second street"}, "", "")
	require.NoError(t, err)
	vacant, err := draft.AddConnection("Vacant lot", []string{"Third street"}, "", "")
	require.NoError(t, err)
	_, err = draft.OpenService(Service{Account: "A-0001", Connection: second, ServiceFrom: "2021-01-01"})
	require.NoError(t, err)
	_, err = draft.OpenService(Service{Account: next, Connection: "C-0001", ServiceFrom: "2021-02-01"})
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	const journal = `account Asset:141.000:Accounts:S-0001:Fee
2021-01-31 Journal | Charge and fee
    Asset:141.000:Accounts:S-0001  $25
    Asset:141.000:Accounts:S-0001:Fee  $5
    Income:460.100:Service  $-30

2021-01-31 Journal | Combined receipt
    Bank:131.200:Checking  $15
    Asset:141.000:Accounts:S-0001  $-5
    Liability:233.000:Accounts:S-0001  $-10

2021-01-31 Journal | Second connection
    Asset:141.000:Accounts:S-0002  $8
    Income:460.100:Service  $-8

2021-02-02 Journal | Later charge for incoming occupant
    Asset:141.000:Accounts:S-0003  $60
    Income:460.100:Service  $-60
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal), 0600))
	before, err := b.registryDirectory("2021-01-31")
	require.NoError(t, err)
	a := before.groups["account"]["A-0001"]
	require.Len(t, a.links, 2)
	require.Equal(t, "C-0001", a.links[0].other.id)
	require.Equal(t, int64(2500), a.links[0].balances["receivable"])
	require.Equal(t, int64(3300), a.totals["receivable"])
	require.Equal(t, int64(-1000), a.totals["deposit"], "liabilities are not netted against receivables")
	require.Empty(t, before.groups["account"][next].links)
	require.Empty(t, before.groups["connection"][vacant].links)
	after, err := b.registryDirectory("2021-02-01")
	require.NoError(t, err)
	c := after.groups["connection"]["C-0001"]
	require.Len(t, c.links, 1)
	require.Equal(t, next, c.links[0].other.id)
	require.Equal(t, map[string]int64{"receivable": 0}, c.totals, "neither prior debt/deposit nor tomorrow's charge belongs here")
	require.Equal(t, int64(800), after.groups["account"]["A-0001"].totals["receivable"])
	require.Equal(t, journal, read(t, b.Config.ManualJournal))

	var out strings.Builder
	require.NoError(t, b.Uncollected("2021-02-01", &out))
	require.Equal(t, "Uncollected balances as of 2021-02-01\nExample Account: $33.00\nTotal uncollected: $33.00\n", out.String(),
		"include the closed service and its fee, but not the deposit or tomorrow's charge")
	const payment = `
2021-02-02 Journal | Overpayment on second connection
    Bank:131.200:Checking  $10
    Asset:141.000:Accounts:S-0002  $-10
`
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(journal+payment), 0600))
	out.Reset()
	require.NoError(t, b.Uncollected("2021-02-02", &out))
	require.Equal(t, "Uncollected balances as of 2021-02-02\nExample Account: $25.00\nNext occupant: $60.00\nTotal uncollected: $85.00\n", out.String(),
		"do not subtract an overpayment on another service or transfer a former occupant's balance")
}

func TestServicePaymentSplitsAndRetainsReconciliationLock(t *testing.T) {
	books, statement, _ := statementFixture(t)
	books = enableTestAccounts(t, books)
	draft, err := books.NewRegistryDraft()
	require.NoError(t, err)
	_, err = draft.AddAccount("Electric company", []string{"Address"})
	require.NoError(t, err)
	for _, house := range []string{"House one", "House two"} {
		connection, err := draft.AddConnection(house, []string{house}, "", "")
		require.NoError(t, err)
		_, err = draft.OpenService(Service{Account: "A-0001", Connection: connection, ServiceFrom: "2021-01-01"})
		require.NoError(t, err)
	}
	_, err = draft.Save()
	require.NoError(t, err)
	var receiptID string
	for index := range statement.Rows {
		draft, entry, err := books.StatementDraft(statement, index)
		require.NoError(t, err)
		entry.Payee, entry.Description = "Journal", "Reviewed bank row"
		entry.Postings[1].Account = "Equity:218.000:Owner"
		_, err = draft.Preview(entry)
		require.NoError(t, err)
		_, err = draft.Save()
		require.NoError(t, err)
		if index == 0 {
			receiptID = draft.id
		}
	}
	before, err := books.transactions(books.Config.Journal)
	require.NoError(t, err)
	allocated, _, err := books.ServicePaymentDraft(receiptID, []string{"S-0001=60.00", "S-0002=40.00"})
	require.NoError(t, err)
	_, err = allocated.Save()
	require.NoError(t, err)
	after, err := books.transactions(books.Config.Journal)
	require.NoError(t, err)
	require.Len(t, after, len(before))
	for _, tag := range []string{"id", "bank-row", "bank-description", "source"} {
		require.Equal(t, transactionTag(before[0], tag), transactionTag(after[0], tag))
	}
	require.Equal(t, before[0].Date, after[0].Date)
	require.Len(t, after[0].Postings, 3)
	pending, _, err := books.ServicePaymentDraft(receiptID, []string{"S-0001=75", "S-0002=25"})
	require.NoError(t, err)
	require.NoError(t, books.FinishReconciliation(statement))
	_, err = pending.Save()
	require.ErrorContains(t, err, "locked by finished bank reconciliation")
	_, _, err = books.ServicePaymentDraft(receiptID, []string{"S-0001=100"})
	require.ErrorContains(t, err, "locked by finished bank reconciliation")
}
