package wat

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/stretchr/testify/require"
)

func declareTestPayees(t *testing.T, b *Books, names ...string) {
	t.Helper()
	declared, err := b.declaredPayees()
	require.NoError(t, err)
	for _, name := range names {
		if !slices.Contains(declared, name) {
			_, _, err := b.DeclarePayee(name)
			require.NoError(t, err)
			declared = append(declared, name)
		}
	}
}

func TestResolveCheckPayeeUsesDeclaredNameWithoutChangingEvidence(t *testing.T) {
	b, s, _ := statementFixture(t)
	b = enableTestPayees(t, b)
	s.checkPayees = map[int]statementCheckPayee{1: {Row: 2, Payee: "Electric Co", Confidence: .95}}
	d, e, err := b.StatementDraft(s, 1)
	require.NoError(t, err)
	e.Postings[1].Account = "Expense:615.000:Utility"
	_, err = d.Preview(e)
	require.ErrorContains(t, err, `payee "Electric Co" is not declared`)
	require.Empty(t, d.text)
	original := read(t, b.Config.PayeeRegistryFile)
	frame, key := registryTestTerminal(t, b, func(ui *terminal) { ui.entryForm(d, e, ui.menu, 7) })
	require.Contains(t, frame.text, "Payee (undeclared)")
	frame = key(tcell.KeyF2, 0)
	require.Contains(t, frame.text, "Check image: Electric Co (95%)")
	require.Contains(t, frame.text, "Electric company")
	frame = key(tcell.KeyEscape, 0)
	require.Contains(t, frame.text, "Electric Co")
	require.Contains(t, frame.text, e.Postings[1].Account)
	key(tcell.KeyF2, 0)
	for _, r := range "elect" {
		key(tcell.KeyRune, r)
	}
	frame = key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "Electric company")
	require.Empty(t, read(t, d.target))
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved and validated")
	require.Equal(t, original, read(t, b.Config.PayeeRegistryFile))
	saved := read(t, d.target)
	require.Contains(t, saved, "2021-04-05 Electric company")
	require.NotContains(t, saved, "bank-description:")
	require.Contains(t, saved, "receipt: "+s.Source+" "+s.Hash[:32]+" row=2")
	require.Equal(t, "Electric Co", s.checkPayees[1].Payee)
	require.ErrorContains(t, b.Check(), "direct bank expense")
}

func TestDeclarePayeeInPlaceDoesNotPostUntilSecondSave(t *testing.T) {
	b, _ := fixture(t, "")
	b = enableTestPayees(t, b)
	d, err := b.NewDraft()
	require.NoError(t, err)
	e := testEntry()
	e.Payee = "New supplier"
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.entryForm(d, e, ui.menu, 1) })
	key(tcell.KeyF2, 0)
	require.Contains(t, key(tcell.KeyF2, 0).text, "payees.yaml")
	key(tcell.KeyEnter, 0) // Cancel is the default.
	require.NotContains(t, read(t, b.Config.PayeeRegistryFile), e.Payee)
	key(tcell.KeyF2, 0)
	key(tcell.KeyRight, 0)
	frame := key(tcell.KeyEnter, 0)
	require.Contains(t, frame.text, "UNSAVED")
	require.Contains(t, frame.text, e.Payee)
	require.Contains(t, read(t, b.Config.Journal), "payee New supplier")
	require.Empty(t, read(t, d.target))
	require.Contains(t, key(tcell.KeyF2, 0).text, "Transaction saved and validated")
	require.Equal(t, 1, strings.Count(read(t, d.target), "; id: "+d.id))
	require.ErrorContains(t, b.Check(), "direct bank expense")
}

func TestPayeeValidationScopedToDraft(t *testing.T) {
	b, _ := fixture(t, "2020-02-01 Legacy mistake\n    Equity:218.000:Owner  $1\n    Bank:131.200:Checking  $-1\n")
	d, err := b.NewDraft()
	require.NoError(t, err)
	entry := testEntry()
	entry.Payee = "New vendor"
	text := "; New vendor\n" + entry.journalText(d.id)
	require.ErrorContains(t, d.PreviewText(text), "is not declared")
	_, err = d.Save()
	require.ErrorContains(t, err, "preview")
	updated, ok := replaceEditedPayee(text, entry.Payee, "Electric company")
	require.True(t, ok)
	require.Contains(t, updated, "; New vendor\n2021-04-05 Electric company | Power bill")
	require.NoError(t, d.PreviewText(updated))
	_, err = d.Save()
	require.NoError(t, err)
	require.ErrorContains(t, b.Check(), "Legacy mistake")

	d, err = b.NewDraft()
	require.NoError(t, err)
	_, saved, err := d.declarePayee("Second vendor")
	require.NoError(t, err)
	require.True(t, saved)
	entry.Payee = "Second vendor"
	_, err = d.Preview(entry)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(d.target, []byte(read(t, d.target)+"; other writer\n"), 0600))
	_, _, err = d.declarePayee("Third vendor")
	require.ErrorContains(t, err, "journal changed")
	require.NotContains(t, read(t, b.Config.Payees), "Third vendor")
	_, err = d.Save()
	require.ErrorContains(t, err, "journal changed")
}

func configurePayees(t *testing.T, books *Books, names ...string) {
	t.Helper()
	text := ""
	for _, name := range names {
		text += "payee " + name + "\n"
	}
	require.NoError(t, os.WriteFile(books.Config.Payees, []byte(text), 0600))
}

func TestCheckUsesHledgerDeclaredPayees(t *testing.T) {
	for _, description := range []string{"PG&E", "PG&E | Electricity"} {
		t.Run(description, func(t *testing.T) {
			journal := "2021-01-01 " + description + "\n" +
				"    ; receipt: receipts/power.pdf\n" +
				"    Expense:615.000:Utility  $12.34\n" +
				"    Equity:218.000:Owner  $-12.34\n"
			books, _ := fixture(t, journal)
			configurePayees(t, books, "PG&E")
			require.NoError(t, books.Check())

			configurePayees(t, books, "Electric Company")
			err := books.Check()
			require.ErrorContains(t, err, `payee "PG&E" has not been declared`)
			require.ErrorContains(t, err, "payee PG&E")
		})
	}
}

func TestCheckAcceptsDeclaredPayeeWithSplitExpenses(t *testing.T) {
	journal := `2021-01-01 Feiner Fixings | Water treatment
    ; receipt: receipts/power.pdf
    Expense:615.000:Utility  $40.00
    Expense:615.000:Utility  $200.00
    Equity:218.000:Owner  $-240.00
`
	books, _ := fixture(t, journal)
	configurePayees(t, books, "Feiner Fixings")
	require.NoError(t, books.Check())
}

func TestCheckAcceptsBankDeposit(t *testing.T) {
	journal := `2021-01-01 Deposit
    Bank:131.200:Checking  $100.00
    Equity:218.000:Owner  $-100.00
`
	books, _ := fixture(t, journal)
	configurePayees(t, books)
	require.NoError(t, books.Check())
}

func TestCheckRequiresEvidenceForOwnerExpense(t *testing.T) {
	journal := `2021-01-01 Journal | Owner-contributed utility expense
    Expense:615.000:Utility  $12.34
    Equity:218.000:Owner  $-12.34
`
	books, _ := fixture(t, journal)
	configurePayees(t, books)
	require.ErrorContains(t, books.Check(), "missing expense evidence")
}

func TestBuiltInLabelsWithoutRegisteredPayees(t *testing.T) {
	books, _ := fixture(t, "")
	books = enableTestPayees(t, books)
	payees, err := books.Payees()
	require.NoError(t, err)
	require.Equal(t, []string{"Electric company"}, payees.declarations(), "import skips built-in labels")
	for _, label := range []string{"Deposit", "Journal", "DEPOSIT", "jOuRnAl"} {
		_, _, err := books.DeclarePayee(label)
		require.ErrorContains(t, err, "built-in transaction label")
		_, _, err = books.AddPayeeAlias("Electric company", label)
		require.ErrorContains(t, err, "built-in transaction label")
		saveAccountEntry(t, books, "2021-04-05", label, "Example", []Posting{
			{serviceBank, "10.00"}, {"Equity:218.000:Owner", "-10.00"},
		})
	}
	require.NoError(t, books.Check())
	journal := read(t, books.Config.fixtureManual())
	require.Equal(t, 2, strings.Count(journal, "2021-04-05 Deposit | Example"))
	require.Equal(t, 2, strings.Count(journal, "2021-04-05 Journal | Example"))
	draft, err := books.NewDraft()
	require.NoError(t, err)
	entry := testEntry()
	entry.Payee = "Deposit Supply"
	_, err = draft.Preview(entry)
	require.ErrorContains(t, err, "not declared")
}

func TestCheckAcceptsNativeDescriptionSyntax(t *testing.T) {
	for _, description := range []string{
		"PG&E",
		"PG&E|Electricity",
		"PG&E  | Electricity",
		"PG&E |  Electricity",
		"PG&E | Electricity | January",
		"PG&E |",
	} {
		t.Run(description, func(t *testing.T) {
			journal := "2021-01-01 " + description + "\n" +
				"    ; receipt: receipts/power.pdf\n" +
				"    Expense:615.000:Utility  $12.34\n" +
				"    Equity:218.000:Owner  $-12.34\n"
			books, _ := fixture(t, journal)
			configurePayees(t, books, "PG&E")
			require.NoError(t, books.Check())
			require.Equal(t, journal, read(t, books.Config.fixtureManual()))
		})
	}
}

func TestCheckDepositSemantics(t *testing.T) {
	for _, tc := range []struct {
		name, journal, message string
	}{
		{
			name: "expense",
			journal: `2021-01-01 Deposit | Vendor refund
    Bank:131.200:Checking  $12.34
    Expense:615.000:Utility  $-12.34
`,
			message: "must not contain Expense postings",
		},
		{
			name: "bare deposit without bank",
			journal: `2021-01-01 Deposit
    Equity:218.000:Owner  $12.34
    Income:421.000:Misc  $-12.34
`,
			message: "requires a Bank posting",
		},
		{
			name: "without bank",
			journal: `2021-01-01 Deposit | Customer payment
    Equity:218.000:Owner  $12.34
    Income:421.000:Misc  $-12.34
`,
			message: "requires a Bank posting",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			books, _ := fixture(t, tc.journal)
			configurePayees(t, books, "Deposit")
			require.ErrorContains(t, books.Check(), tc.message)
		})
	}
}
