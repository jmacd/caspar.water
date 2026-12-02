package wat

import (
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

const (
	testTaxAsset       = "Asset:174.001:Prepaid:Taxes:Plant:Test-Parcel"
	testTaxExpense     = "Expense:408.101:Tax:Property:Plant:Test-Parcel"
	testTaxLiability   = "Liability:236.001:Tax:Accrued:Plant:Test-Parcel"
	testInsuranceAsset = "Asset:174.001:Prepaid:Insurance"
)

func recognitionFixture(t *testing.T) (*Books, string) {
	t.Helper()
	b, _ := fixture(t, "")
	chart := strings.Replace(testChart, "  Equity:", `    - number: "174"
      name: Prepayments
  Equity:`, 1)
	chart = strings.Replace(chart, "  Expense:", `  Liability:
    - number: "236"
      name: Tax-Accrued
  Expense:
    - number: "408.1"
      name: Property-Taxes
    - number: "684"
      name: General-Insurance`, 1)
	require.NoError(t, os.WriteFile(b.Config.ChartDefs[0], []byte(chart), 0600))
	config := read(t, b.Config.configPath)
	for _, name := range []string{testTaxAsset, testTaxExpense, testTaxLiability, testInsuranceAsset, "Expense:684.000:Insurance:General"} {
		config = strings.Replace(config, "accounts:\n", "accounts:\n  - "+name+"\n", 1)
	}
	require.NoError(t, os.WriteFile(b.Config.configPath, []byte(config), 0600))
	cfg, err := LoadConfig(b.Config.configPath)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	bank := bankJournal(t, b, "Bank:131.200:Checking")
	require.NoError(t, os.WriteFile(bank, []byte(`2022-03-04 Journal | Test tax payment
    ; id: test-tax
    Bank:131.200:Checking  $-150.03
    Expense:615.000:Utility  $30
    `+testTaxAsset+`  $120.03

2023-10-25 Journal | Insurance premium
    ; id: test-insurance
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
	require.Equal(t, 6, strings.Count(p.journal, "recognition-source: test-tax"))
	require.NotContains(t, p.journal, "Bank:")
	require.NotContains(t, p.journal, "Expense:615")
	_, err = p.apply(p.token, false)
	require.ErrorContains(t, err, "acknowledge")
	_, err = p.apply("wrong token", true)
	require.ErrorContains(t, err, "review token")
	a, err := s.plan(3, "2022-H1", "")
	require.NoError(t, err)
	require.False(t, a.warnings)
	require.Equal(t, 7, strings.Count(a.journal, "recognition-source: test-tax"))
	require.Contains(t, a.preview, "2022-01-31  Dr "+testTaxExpense+"  Cr "+testTaxLiability+"  $20.01")
	require.Contains(t, a.preview, "2022-03-04  Dr "+testTaxLiability+"  Cr "+testTaxAsset+"  $40.02")
	require.Contains(t, a.preview, "2022-03-31  Dr "+testTaxExpense+"  Cr "+testTaxAsset+"  $20.01")
	require.Equal(t, 7, strings.Count(a.preview, "  Dr "))
	require.NotContains(t, a.preview, "| asset ")
	require.Empty(t, read(t, b.Config.ManualJournal))
	_, err = b.SpreadPosting("test-tax", 3, "2022-H1", "accrual", a.token, false)
	require.NoError(t, err)
	require.Equal(t, original, read(t, bank))
	txs, err := b.transactions(b.Config.ManualJournal)
	require.NoError(t, err)
	total := int64(0)
	for _, tx := range txs {
		n, err := bankAmount(tx, testTaxExpense)
		require.NoError(t, err)
		total += n
	}
	require.Equal(t, int64(12003), total, "recognize only the selected debit")
	saved := read(t, b.Config.ManualJournal)
	require.Contains(t, saved, "2022-06-30 Journal")
	out, err := b.SpreadPosting("test-tax", 3, "2030-H2", "asset", "", false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded; no new entries")
	require.Contains(t, out, "Coverage 2022-01-01 through 2022-06-30 | accounting method: accrual")
	require.Equal(t, saved, read(t, b.Config.ManualJournal))
	// A partial batch must never trigger generation of a second full set.
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(saved[:strings.Index(saved, "2022-06-30 Journal")]), 0600))
	_, err = b.SpreadPosting("test-tax", 3, "2022-H1", "asset", "", false)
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
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(original), 0600))
	s, err := b.recognitionSource("test-insurance")
	require.NoError(t, err)
	p, err := s.plan(2, "2023-11", "")
	require.NoError(t, err)
	require.Equal(t, 12, strings.Count(p.journal, "Monthly recognition"))
	require.Contains(t, p.preview, "2024-02-29  Dr Expense:684.000:Insurance:General  Cr "+testInsuranceAsset+"  $10.01")
	require.Contains(t, p.preview, "2024-10-31  Dr Expense:684.000:Insurance:General  Cr "+testInsuranceAsset+"  $10.00")
	require.Contains(t, p.preview, "WARNING: applied billing")
	require.Equal(t, 1, strings.Count(p.preview, "check for prior recognition"))
	require.Contains(t, p.preview, "postings: 2; first: 2023-11-30")
	require.Equal(t, 12, strings.Count(p.preview, "  Dr "))
	require.NotContains(t, p.preview, "| asset ")
	require.NotContains(t, p.journal, "billing-close:")
	changed := strings.NewReplacer("$1\n", "$2\n", "$-1\n", "$-2\n").Replace(original)
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(changed), 0600))
	_, err = p.apply(p.token, true)
	require.ErrorContains(t, err, "journal changed")
	_, err = b.SpreadPosting("test-insurance", 2, "2023-11", "asset", p.token, true)
	require.ErrorContains(t, err, "review token", "the CLI must notice a changed amount even when the warning is unchanged")
	require.Equal(t, changed, read(t, b.Config.ManualJournal))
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
	require.Empty(t, read(t, b.Config.ManualJournal))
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
	require.Contains(t, frame.text, "Review recognition schedule")
	require.Contains(t, frame.text, "2024-02-29")
	frame = key(tcell.KeyBackspace2, 0)
	require.Contains(t, frame.text, "Cannot preview")
	require.NotContains(t, frame.text, "2024-02-29")
	require.Contains(t, key(tcell.KeyRune, '1').text, "2024-02-29")
	require.Empty(t, read(t, b.Config.ManualJournal))
	key(tcell.KeyTab, 0)
	key(tcell.KeyTab, 0)
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Schedule applied")
	require.Equal(t, 12, strings.Count(read(t, b.Config.ManualJournal), "recognition-source: test-insurance"))
	require.Equal(t, original, read(t, bank))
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
	require.NoError(t, os.WriteFile(b.Config.ManualJournal, []byte(prior), 0600))
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	var app *tview.Application
	first, key := registryTestTerminal(t, b, func(ui *terminal) {
		app = ui.app
		ui.spreadForm(s, 3, ui.menu, ui.menu)
	})
	require.Contains(t, first.text, "accounting method: accrual")
	require.Contains(t, first.text, "2022-01-31  Dr "+testTaxExpense+"  Cr "+testTaxLiability)
	require.Contains(t, first.text, "2022-03-04  Dr "+testTaxLiability+"  Cr "+testTaxAsset)
	require.Contains(t, first.text, "WARNING: check for prior recognition")
	key(tcell.KeyTab, 0)
	check := app.GetFocus().(*tview.Checkbox)
	key(tcell.KeyRune, ' ')
	require.True(t, check.IsChecked())
	key(tcell.KeyBacktab, 0)
	require.Contains(t, key(tcell.KeyBackspace2, 0).text, "Cannot preview")
	require.False(t, check.IsChecked(), "changing coverage must revoke the acknowledgment")
	frame := key(tcell.KeyRune, '2')
	require.Contains(t, frame.text, "2022-07-31  Dr")
	require.NotContains(t, frame.text, "2022-01-31  Dr")
	require.Equal(t, prior, read(t, b.Config.ManualJournal))
}

func TestRecognitionRecordedAssetMethodSurvivesTaxDefault(t *testing.T) {
	b, _ := recognitionFixture(t)
	s, err := b.recognitionSource("test-tax")
	require.NoError(t, err)
	p, err := s.plan(3, "2022-H1", "asset")
	require.NoError(t, err)
	_, err = p.apply(p.token, true)
	require.NoError(t, err)
	journal := read(t, b.Config.ManualJournal)
	out, err := b.SpreadPosting("test-tax", 3, "", "", "", false)
	require.NoError(t, err)
	require.Contains(t, out, "Already recorded; no new entries")
	require.Contains(t, out, "accounting method: asset")
	require.Equal(t, journal, read(t, b.Config.ManualJournal))
}
