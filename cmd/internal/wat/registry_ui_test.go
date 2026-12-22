package wat

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

func TestServiceLifecycleFormsCloseConfirmAndIssue(t *testing.T) {
	books := accountFixture(t)
	before := read(t, books.Config.Registry)
	_, key := registryTestTerminal(t, books, func(ui *terminal) { ui.accountDetails("service", "S-0001") })
	typeText := func(text string) {
		for _, r := range text {
			key(tcell.KeyRune, r)
		}
	}
	key(tcell.KeyRune, 'c')
	typeText("2021-01-31")
	frame := key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Saved S-0001")
	require.NotEqual(t, before, read(t, books.Config.Registry))
	require.Empty(t, read(t, books.Config.fixtureManual()))
	key(tcell.KeyEnter, 0)
	// Menu entries: three setup actions, account, connection, then this service.
	for i := 0; i < 5; i++ {
		key(tcell.KeyDown, 0)
	}
	key(tcell.KeyEnter, 0)
	key(tcell.KeyRune, 'b')
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "final billing requires", "empty review must not confirm billing")
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	typeText("Reviewed closure; no unbilled service or obligations")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Saved S-0001", "failed saves must allow corrected retry")
	key(tcell.KeyEnter, 0)
	for i := 0; i < 5; i++ {
		key(tcell.KeyDown, 0)
	}
	key(tcell.KeyEnter, 0)
	key(tcell.KeyRune, 'r')
	key(tcell.KeyTab, 0)
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, ": SETTLED")
	key(tcell.KeyEscape, 0)
	key(tcell.KeyEscape, 0)
	key(tcell.KeyRune, 's')
	for i := 0; i < 3; i++ {
		key(tcell.KeyTab, 0)
	}
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Statement issued")
	require.FileExists(t, filepath.Join(books.Config.Sources, "account-statements", "S-0001", "statement-0001.txt"))
	require.Empty(t, read(t, books.Config.fixtureManual()))
}

func TestServiceAdjustmentFormRequiresPreviewBeforeSave(t *testing.T) {
	books := accountFixture(t)
	closeTestService(t, books)
	_, key := registryTestTerminal(t, books, func(ui *terminal) { ui.serviceTransactionForm("S-0001", "adjust") })
	typeText := func(text string) {
		for _, r := range text {
			key(tcell.KeyRune, r)
		}
	}
	key(tcell.KeyTab, 0)
	typeText("10")
	key(tcell.KeyTab, 0)
	typeText("Approved final service charge")
	key(tcell.KeyTab, 0)
	typeText("2021-01-31")
	key(tcell.KeyTab, 0)
	typeText(serviceIncome)
	key(tcell.KeyTab, 0)
	frame := key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Preview - NOT SAVED")
	require.Contains(t, frame.text, "service-through: 2021-01-31")
	require.Empty(t, read(t, books.Config.fixtureManual()))
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Transaction saved and validated")
	data, err := os.ReadFile(books.Config.journalAt(manualJournal, time.Now().Format(time.DateOnly)))
	require.NoError(t, err)
	require.Contains(t, string(data), "Approved final service charge")
	require.Equal(t, 1, strings.Count(string(data), "; id:"))
}

func TestBindingFinalForm(t *testing.T) {
	b := bindingFixture(t)
	before := read(t, b.Config.fixtureManual())
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.accountDetails("service", "S-0001") })
	key(tcell.KeyRune, 'm')
	for _, field := range []string{"125", "Closing invoice"} {
		for _, r := range field {
			key(tcell.KeyRune, r)
		}
		key(tcell.KeyTab, 0)
	}
	frame := key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Preview - NOT SAVED")
	require.Contains(t, frame.text, "Binding final assessment S-0001 2021-04-01..2021-08-10")
	require.Equal(t, before, read(t, b.Config.fixtureManual()))
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Transaction saved and validated")
}

func TestAccountFormsSaveAndCancelDirectly(t *testing.T) {
	books := accountFixture(t)
	_, key := registryTestTerminal(t, books, func(ui *terminal) { ui.registryMenu() })
	typeText := func(text string) {
		for _, r := range text {
			key(tcell.KeyRune, r)
		}
	}
	before := read(t, books.Config.Registry)
	key(tcell.KeyRune, 'n')
	typeText("Discarded house")
	key(tcell.KeyEscape, 0)
	key(tcell.KeyTab, 0)
	key(tcell.KeyEnter, 0)
	require.Equal(t, before, read(t, books.Config.Registry))

	key(tcell.KeyRune, 'n')
	typeText("Second house")
	key(tcell.KeyTab, 0)
	typeText("200 Example Street; Exampletown")
	key(tcell.KeyTab, 0)
	typeText("2021-05-01")
	frame := key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Saved C-0002")
	registry, err := books.ReadAccountRegistry()
	require.NoError(t, err)
	require.Len(t, registry.Connections, 2)
	require.Equal(t, []string{"200 Example Street", "Exampletown"}, registry.Connections[1].ServiceAddress.Lines)
	require.Equal(t, "2021-05-01", registry.Connections[1].BillingStart)
	require.Empty(t, read(t, books.Config.fixtureManual()))

	key(tcell.KeyEnter, 0)
	key(tcell.KeyRune, 'o')
	key(tcell.KeyEnter, 0)
	key(tcell.KeyDown, 0)
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	key(tcell.KeyEnter, 0)
	key(tcell.KeyDown, 0)
	key(tcell.KeyDown, 0)
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	typeText("2021-04-01")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Saved S-0002")
	registry, err = books.ReadAccountRegistry()
	require.NoError(t, err)
	require.Len(t, registry.Services, 2)
	require.Equal(t, "C-0002", registry.Services[1].Connection)
	require.Contains(t, read(t, books.Config.Journal), "Asset:141.000:Accounts:S-0002")
}

func TestAccountStatementKeepsAmountsBeforeLongDescriptions(t *testing.T) {
	b := accountFixture(t)
	saveAccountEntry(t, b, "2021-01-15", "Example Account", strings.Repeat("Long assessment description ", 6), []Posting{
		{serviceAR, "75"}, {serviceIncome, "-75"},
	})
	saveAccountEntry(t, b, "2021-02-01", "Deposit", "Payment", []Posting{
		{serviceBank, "80"}, {serviceAR, "-80"},
	})
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.accountReportForm("account", "A-0001") })
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	frame := key(tcell.KeyEnter, 0)
	require.Regexp(t, `2021-01-15 +\$75\.00 +\$75\.00 +Long assessment`, frame.text)
	require.Regexp(t, `2021-02-01 +-\$80\.00 +-\$5\.00 +Deposit`, frame.text)
	require.Contains(t, frame.text, "Closing balance: -$5.00")
}

func TestCustomerHistoryFromBalanceSheet(t *testing.T) {
	b := accountFixture(t)
	d, err := b.NewRegistryDraft()
	require.NoError(t, err)
	_, err = d.AddAccount("Another customer", []string{"Another street"})
	require.NoError(t, err)
	_, err = d.Save()
	require.NoError(t, err)
	saveAccountEntry(t, b, "2021-01-15", "Example Account", "Service charge", []Posting{
		{serviceAR, "50.00"}, {serviceIncome, "-50.00"},
	})
	id := saveAccountEntry(t, b, "2021-02-01", "Deposit", "Payment", []Posting{
		{serviceBank, "20.00"}, {serviceAR, "-20.00"},
	})
	original := read(t, b.Config.fixtureManual())
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.report("balance-sheet") })
	require.Contains(t, frame.text, "h Customer history")
	require.Contains(t, key(tcell.KeyRune, 'h').text, "Another customer")
	for _, ch := range "xAm" {
		frame = key(tcell.KeyRune, ch)
	}
	require.NotContains(t, frame.text, "Another customer")
	require.Contains(t, frame.text, "Example Account")
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Service charge")
	require.Contains(t, frame.text, "-$20.00")
	require.Contains(t, frame.text, "$30.00")
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "books/2021/manual.journal:")
	require.Contains(t, frame.text, "id: "+id)
	require.Contains(t, frame.text, serviceBank)
	require.Contains(t, frame.text, serviceAR)
	key(tcell.KeyEscape, 0)
	key(tcell.KeyEscape, 0)
	require.Contains(t, key(tcell.KeyEscape, 0).text, "balance-sheet")
	require.Equal(t, original, read(t, b.Config.fixtureManual()))
}

func TestBrowseRegistryFollowsLinksBothWays(t *testing.T) {
	b := accountFixture(t)
	d, err := b.registryDirectory("2021-01-01")
	require.NoError(t, err)
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.directoryPage(d, "connection", "", ui.registryMenu) })
	require.Contains(t, frame.text, "C-0001  House")
	require.Contains(t, frame.text, "A-0001  Example Account")
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "S-0001 | 2021-01-01 through open")
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "C-0001  House | 100 Example Street")
	require.Contains(t, frame.text, "receivable $0.00")
	require.Contains(t, key(tcell.KeyRune, 'a').text, "Current connections: 1")
	require.Contains(t, key(tcell.KeyRune, 'c').text, "By connection")
}

func TestFirstConnectionFormSavesWithLegacyJournalDescription(t *testing.T) {
	books, _ := fixture(t, legacyAccountJournal)
	books = enableTestAccounts(t, books)
	_, key := registryTestTerminal(t, books, func(ui *terminal) { ui.registryMenu() })
	key(tcell.KeyRune, 'n')
	for _, r := range "First house" {
		key(tcell.KeyRune, r)
	}
	key(tcell.KeyTab, 0)
	for _, r := range "100 Example Street" {
		key(tcell.KeyRune, r)
	}
	frame := key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Saved C-0001")
	registry, err := books.ReadAccountRegistry()
	require.NoError(t, err)
	require.Len(t, registry.Connections, 1)
	require.Equal(t, "First house", registry.Connections[0].Name)
	require.Equal(t, legacyAccountJournal, read(t, books.Config.fixtureManual()))
}

func TestAccountFormCreatesNameWithoutManualPayee(t *testing.T) {
	books, _ := fixture(t, "")
	configurePayees(t, books)
	books = enableTestAccounts(t, books)
	_, key := registryTestTerminal(t, books, func(ui *terminal) { ui.registryMenu() })
	key(tcell.KeyRune, 'a')
	for _, r := range "New Account" {
		key(tcell.KeyRune, r)
	}
	key(tcell.KeyTab, 0)
	for _, r := range "100 Example Street" {
		key(tcell.KeyRune, r)
	}
	frame := key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Saved A-0001")
	registry, err := books.ReadAccountRegistry()
	require.NoError(t, err)
	require.Len(t, registry.Accounts, 1)
	require.Equal(t, "New Account", registry.Accounts[0].Payee)
	require.Contains(t, read(t, books.Config.Journal), "payee New Account\n")
	require.Empty(t, read(t, books.Config.Payees))
	require.Empty(t, read(t, books.Config.fixtureManual()))
	require.NoError(t, books.Check())
}

func TestStatementAccountPickerHidesReceivablesOnlyOnWithdrawals(t *testing.T) {
	const ar = "Asset:141.000:Customers:Legacy"
	const child = ar + ":Fee"
	other := []string{"Asset:141.000:Customers:LegacyOther", "Asset:174.001:Prepaid:Insurance",
		"Expense:615.000:Utility", "Liability:231.001:Payable", "Equity:218.000:Owner"}
	books := &Books{registry: &AccountRegistry{Services: []Service{{ReceivableAccount: ar}}}}
	for _, tc := range []struct {
		name     string
		cents    int64
		revision bool
	}{
		{"withdrawal", -100, false},
		{"saved withdrawal", -100, true},
		{"deposit", 100, false},
		{"manual", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := &Draft{books: books, accounts: append([]string{ar, child}, other...),
				accountSearch: map[string]string{ar: "Example Customer"}}
			if tc.cents != 0 {
				draft.statement = &statementDraft{statement: &Statement{Rows: []StatementRow{{Cents: tc.cents}}}}
			}
			if tc.revision {
				draft.revision = &entryRevision{}
			}
			entry := Entry{Postings: []Posting{{Account: serviceBank, Amount: formatCents(tc.cents)}, {Amount: formatCents(-tc.cents)}}}
			_, key := registryTestTerminal(t, books, func(ui *terminal) {
				ui.entryForm(draft, entry, ui.menu, 7)
			})
			for _, query := range []string{"Example", "141", ""} {
				key(tcell.KeyCtrlU, 0)
				var frame terminalFrame
				if query == "" {
					frame = key(tcell.KeyEnter, 0)
					for _, name := range other {
						require.Contains(t, frame.text, name)
					}
				} else {
					for _, r := range query {
						frame = key(tcell.KeyRune, r)
					}
				}
				if tc.cents < 0 {
					require.NotContains(t, frame.text, ar+" ")
					require.NotContains(t, frame.text, child)
				} else {
					require.Contains(t, frame.text, ar+" ")
				}
			}
			require.Contains(t, draft.accounts, ar, "the picker must not change the chart used for validation")
		})
	}
}

func TestServiceChooserRevisesOnlySelectedPosting(t *testing.T) {
	books := accountFixture(t)
	id := saveAccountEntry(t, books, "2021-04-01", "Deposit", "Payment", []Posting{
		{"Bank:131.200:Checking", "100.00"}, {"Equity:218.000:Owner", "-100.00"},
	})
	original := read(t, books.Config.fixtureManual())
	draft, entry, err := books.EditDraft(id)
	require.NoError(t, err)
	require.Contains(t, draft.accountSearch["Asset:141.000:Accounts:S-0001"], "Example Account")
	matches := matchingAccountsWithDesignations(draft.accounts, draft.accountSearch, "Example Account")
	require.Contains(t, matches, "Asset:141.000:Accounts:S-0001")

	first, key := registryTestTerminal(t, books, func(ui *terminal) {
		ui.entryForm(draft, entry, ui.menu, 7)
	})
	require.Equal(t, "Equity:218.000:Owner", first.value)
	frame := key(tcell.KeyF3, 0)
	require.Contains(t, frame.text, "Select service and posting role")
	require.Contains(t, frame.text, "Example Account")
	frame = key(tcell.KeyEnter, 0)
	require.Equal(t, "Asset:141.000:Accounts:S-0001", frame.value)
	require.Equal(t, original, read(t, books.Config.fixtureManual()), "choosing a service account must not save")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Transaction saved and validated")
	require.Equal(t, 1, strings.Count(read(t, books.Config.fixtureManual()), "id: "+id))
	transactions, err := books.transactions(books.Config.Journal)
	require.NoError(t, err)
	require.Len(t, transactions, 1)
	bank, err := bankAmount(transactions[0], "Bank:131.200:Checking")
	require.NoError(t, err)
	require.Equal(t, int64(10000), bank)
	receivable, err := bankAmount(transactions[0], "Asset:141.000:Accounts:S-0001")
	require.NoError(t, err)
	require.Equal(t, int64(-10000), receivable)
}

func TestStatementSplitDepositByPayer(t *testing.T) {
	for _, tc := range []struct{ name, savedCredit string }{
		{"new", ""},
		{"reopen owner cash", "Equity:218.000:Owner"},
		{"replace existing receivable credit", "Asset:141.000:Accounts:S-0005"},
	} {
		t.Run(tc.name, func(t *testing.T) { testStatementSplitDepositByPayer(t, tc.savedCredit) })
	}
}

func testStatementSplitDepositByPayer(t *testing.T, savedCredit string) {
	t.Helper()
	styles := tview.Styles
	applyTUITheme()
	t.Cleanup(func() { tview.Styles = styles })
	books, statement, _ := statementFixture(t) // first row is one $100 deposit
	books = enableTestAccounts(t, books)
	r, err := books.NewRegistryDraft()
	require.NoError(t, err)
	first, err := r.AddAccount("First payer", []string{"Mail A"})
	require.NoError(t, err)
	second, err := r.AddAccount("Second payer", []string{"Mail B"})
	require.NoError(t, err)
	for i, owner := range []string{first, first, first, first, second, second} {
		address := fmt.Sprintf("%d Example Street", i+1)
		c, err := r.AddConnection(address, []string{address}, "", "2021-01-01")
		require.NoError(t, err)
		_, err = r.OpenService(Service{Account: owner, Connection: c, ServiceFrom: "2021-01-01"})
		require.NoError(t, err)
	}
	_, err = r.Save()
	require.NoError(t, err)
	var charges []Posting
	for i, amount := range []string{"20", "20", "20", "20", "39.98"} {
		charges = append(charges, Posting{r.Registry.Services[i].ReceivableAccount, amount})
	}
	saveAccountEntry(t, books, "2021-03-31", "Journal", "Charges", append(charges, Posting{"Income:460.100:Service", "-119.98"}))
	saveAccountEntry(t, books, "2021-04-02", "Journal", "After deposit", []Posting{
		{r.Registry.Services[5].ReceivableAccount, "10"}, {"Income:460.100:Service", "-10"},
	})
	d, entry, err := books.StatementDraft(statement, 0)
	require.NoError(t, err)
	entry.Payee, entry.Description, entry.Reference = "Deposit", "Combined receipt", "Slip 7"
	entry.Postings[1].Account = "Equity:218.000:Owner"
	title := "Statement row 1/3 - UNSAVED"
	if savedCredit != "" {
		entry.Postings[1].Account = savedCredit
		_, err = d.Preview(entry)
		require.NoError(t, err)
		_, err = d.Save()
		require.NoError(t, err)
		id := d.id
		d, entry, err = books.EditStatementDraft(statement, 0)
		require.NoError(t, err)
		require.Equal(t, id, d.id)
		title = "Revise existing transaction - UNSAVED"
	}
	journal := bankJournal(t, books, statement.BankAccount)
	before := read(t, journal)
	frame, key := registryTestTerminal(t, books, func(ui *terminal) {
		ui.statement = statement
		ui.entryForm(d, entry, ui.menu, 0)
	})
	typeIn := func(text string) {
		for _, ch := range text {
			key(tcell.KeyRune, ch)
		}
	}
	require.Contains(t, frame.text, "F6 Split deposit by payer")
	require.Contains(t, key(tcell.KeyF5, 0).text, "Use F6")
	key(tcell.KeyEnter, 0)
	frame = key(tcell.KeyF6, 0)
	require.Empty(t, frame.invisibleText, "all payer names, placeholders and actions must be visible without selection")
	require.Contains(t, frame.text, "First payer")
	require.Contains(t, frame.text, "Amount paid: $")
	require.Contains(t, frame.text, "Type amount")
	require.Contains(t, frame.text, "Deposit: $100.00")
	require.Contains(t, frame.text, "Left to assign: $100.00")
	require.NotContains(t, frame.text, "$80.00", "payment entry must not imply that the payer contributed their entire balance")
	typeIn("2")
	frame = key(tcell.KeyRune, '0')
	require.Contains(t, frame.text, "Entered: $20.00 | Left to assign: $80.00")
	require.Empty(t, frame.invisibleText, "typed amounts must remain visible")
	require.Contains(t, key(tcell.KeyRune, '0').text, "Over by: $100.00")
	require.Contains(t, key(tcell.KeyEscape, 0).text, entry.Postings[1].Account)
	require.Equal(t, before, read(t, journal))
	require.Contains(t, key(tcell.KeyF6, 0).text, "Second payer")
	typeIn("60.01")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "payer amounts add to $60.01")
	require.Contains(t, frame.text, "$100.00")
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	typeIn("39.9")
	require.Contains(t, key(tcell.KeyRune, '9').text, "Left to assign: $0.00")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "First payer paid $60.01")
	require.Empty(t, frame.invisibleText, "the address review must also be readable")
	require.Contains(t, frame.text, "5 Example Street")
	require.Contains(t, frame.text, "balance before payment: $39.98")
	require.NotContains(t, frame.text, "6 Example Street", "future charges must not participate")
	require.Equal(t, "15.01", frame.value)
	key(tcell.KeyCtrlU, 0)
	typeIn("14")
	require.Contains(t, key(tcell.KeyF2, 0).text, "address amounts add to $59.00")
	key(tcell.KeyEnter, 0)
	key(tcell.KeyTab, 0)
	key(tcell.KeyCtrlU, 0)
	typeIn("16.01")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "$0.01")
	require.Contains(t, frame.text, "Keep credit")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Review payments by address", "do not silently keep a receivable credit")
	key(tcell.KeyF2, 0)
	key(tcell.KeyTab, 0)
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, title)
	require.NotContains(t, frame.text, "Equity:218.000:Owner")
	require.Equal(t, before, read(t, journal))
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved and validated")
	written := read(t, journal)
	for _, want := range []string{statement.key(0), entry.Source, entry.BankDescription, "Slip 7", "Deposit | Combined receipt", statement.BankAccount + "  $100.00"} {
		require.Contains(t, written, want)
	}
	require.Equal(t, 1, strings.Count(written, "bank-row:"))
	require.Equal(t, 1, strings.Count(written, "; id: "+d.id))
	require.Equal(t, 1, strings.Count(written, statement.BankAccount+"  $100.00"))
	for i, want := range []string{"-14.00", "-16.01", "-15.00", "-15.00", "-39.99"} {
		require.Contains(t, written, r.Registry.Services[i].ReceivableAccount+"  $"+want)
	}
}

func registryTestTerminal(t *testing.T, books *Books, start func(*terminal)) (terminalFrame, func(tcell.Key, rune) terminalFrame) {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen)
	screen.SetSize(140, 40)
	ui := &terminal{app: app, books: books}
	frames := make(chan terminalFrame, 100)
	app.SetAfterDrawFunc(func(_ tcell.Screen) {
		var text, invisible strings.Builder
		width, height := screen.Size()
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				r, _, style, _ := screen.GetContent(x, y)
				text.WriteRune(r)
				if fg, bg, _ := style.Decompose(); r != ' ' && fg != tcell.ColorDefault && fg == bg {
					invisible.WriteRune(r)
				}
			}
			text.WriteByte('\n')
		}
		frames <- terminalFrame{text: text.String(), invisibleText: invisible.String()}
	})
	start(ui)
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	t.Cleanup(func() {
		app.Stop()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("terminal did not stop")
		}
	})
	next := func() terminalFrame {
		t.Helper()
		select {
		case frame := <-frames:
			if field, ok := app.GetFocus().(*tview.InputField); ok {
				frame.value = field.GetText()
			}
			return frame
		case <-time.After(5 * time.Second):
			t.Fatal("terminal did not draw")
			return terminalFrame{}
		}
	}
	key := func(key tcell.Key, r rune) terminalFrame {
		app.QueueEvent(tcell.NewEventKey(key, r, tcell.ModNone))
		return next()
	}
	return next(), key
}
