package wat

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

func TestBillingCloseFromMenu(t *testing.T) {
	b := accountFixture(t)
	draft, err := b.NewRegistryDraft()
	require.NoError(t, err)
	c, err := draft.AddConnection("Second house", []string{"Second street"}, "", "")
	require.NoError(t, err)
	_, err = draft.OpenService(Service{Account: "A-0001", Connection: c, ServiceFrom: "2021-01-01"})
	require.NoError(t, err)
	_, err = draft.Save()
	require.NoError(t, err)
	path := b.Config.configPath
	config := strings.Replace(read(t, path), "  - Expense:615.000:Utility\n", "  - Expense:615.001:Outside\n", 1) +
		"\nbillable_expenses: [Expense:615.000:Utility]\nbilling: {bill_from: 2021-01, revenue_account: Income:460.100:Service}\n"
	require.NoError(t, os.WriteFile(path, []byte(config), 0600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	b, err = Open(cfg)
	require.NoError(t, err)
	const original = "2021-01-15 Journal | Power\n    Expense:615.000:Utility  $20\n    Expense:615.001:Outside  $8\n    Equity:218.000:Owner  $-28\n"
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(original), 0600))
	_, key := registryTestTerminal(t, b, func(ui *terminal) { ui.menu() })
	typeIn := func(s string) {
		t.Helper()
		for _, r := range s {
			key(tcell.KeyRune, r)
		}
	}
	require.Contains(t, key(tcell.KeyRune, 'b').text, "Billing terms")
	typeIn("2021-01-15")
	key(tcell.KeyTab, 0)
	typeIn("2021-01-31")
	key(tcell.KeyTab, 0)
	typeIn("0")
	frame := key(tcell.KeyF2, 0)
	figures := strings.Join(strings.Fields(frame.text), " ")
	require.Contains(t, figures, "Cost to share Allocation (14 shares)")
	require.Contains(t, figures, "Billable expenses $20.00 Billed (1) $1.43")
	require.Contains(t, figures, "Unbilled (13) $18.57")
	require.Contains(t, figures, "Approx. per share $1.43")
	require.NotContains(t, frame.text, "All posted expenses")
	require.Contains(t, frame.text, "NOT POSTED")
	require.Contains(t, frame.text, "C-0002")
	require.Contains(t, frame.text, "No billing start")
	require.Contains(t, frame.text, "2021-01-01")
	require.Contains(t, frame.text, "Left unbilled")
	frame = key(tcell.KeyRune, '2')
	require.Contains(t, frame.text, "All posted expenses: $28.00")
	require.Contains(t, frame.text, "615.000:Utility")
	require.Contains(t, frame.text, "615.001:Outside")
	require.NotContains(t, frame.text, "C-0002")
	frame = key(tcell.KeyRune, '3')
	require.Contains(t, frame.text, "Journal entries")
	require.Contains(t, frame.text, "Water service assessment")
	require.Equal(t, 1, strings.Count(frame.text, "Billable expenses"))
	require.NotContains(t, frame.text, "Nonbank assets")
	require.Contains(t, key(tcell.KeyRune, '1').text, "C-0002")
	require.Contains(t, key(tcell.KeyRune, 'p').text, "Post 1 assessment")
	require.Contains(t, key(tcell.KeyEnter, 0).text, "NOT POSTED", "confirmation defaults to cancel")
	require.Equal(t, original, read(t, b.Config.fixtureManual()))

	const changed = original + "; journal changed after preview\n"
	require.NoError(t, os.WriteFile(b.Config.fixtureManual(), []byte(changed), 0600))
	post := func() terminalFrame {
		key(tcell.KeyRune, 'p')
		key(tcell.KeyTab, 0)
		return key(tcell.KeyEnter, 0)
	}
	require.Contains(t, post().text, "journal changed")
	require.Equal(t, changed, read(t, b.Config.fixtureManual()))
	require.Contains(t, key(tcell.KeyEnter, 0).text, "Billing terms")
	require.Contains(t, strings.Join(strings.Fields(key(tcell.KeyF2, 0).text), " "), "Billed (1) $1.43")

	want, err := b.BillingClosePeriod(BillingDates{From: "2021-01-15", Through: "2021-01-31"}, BillingOptions{
		MarginPercent: "0",
	})
	require.NoError(t, err)
	frame = post()
	require.Contains(t, frame.text, "Billing posted")
	require.Contains(t, frame.text, "2021-02-01")
	require.True(t, strings.HasSuffix(read(t, b.Config.journalAt(statementsJournal, "2021-01-31")), want), "TUI posts the same batch the CLI previews")
	key(tcell.KeyEnter, 0)
	require.Equal(t, "2021-02-01", key(tcell.KeyRune, 'b').value)
}

func TestBillingPagerReadsBothSidesAndScrolls(t *testing.T) {
	list := billingListing{billingSpan: billingSpan{"2021-12-01", "2021-12-31"}, policy: &billingPolicy{BillingSettings: BillingSettings{BillFrom: "2021-12"}}}
	section := billingExpenseSection{month: "2021-12"}
	for i := 0; i < 80; i++ {
		section.rows = append(section.rows, billingReviewRow{
			fmt.Sprintf("Expense:615.000:Meter-%02d", i), billable, billingRollforward{movement: 100, debits: 1},
		})
	}
	section.rows[1].billingRollforward = billingRollforward{movement: -7900, credits: 1}
	section.rows = append(section.rows, billingReviewRow{"Expense:426.000:Other", notBilled, billingRollforward{movement: 200, debits: 1}})
	list.expenses = []billingExpenseSection{section}
	list.balances = []billingReviewRow{{"Liability:231.001:Treatment", reviewOnly, billingRollforward{opening: -100, movement: 150, closing: 50}}}
	require.NoError(t, list.selectExpenses())
	var app *tview.Application
	frame, key := registryTestTerminal(t, nil, func(ui *terminal) {
		app = ui.app
		list.showPager(app, "; No applied billing cutoff.\n", true, laptopShortcuts)
	})
	require.Contains(t, frame.text, "Ctrl-G Help")
	require.Contains(t, frame.text, "Meter-00")
	require.Contains(t, frame.text, "79.00 Cr")
	require.Contains(t, frame.text, "1.00 Dr")
	require.NotContains(t, frame.text, "All posted expenses")
	table := app.GetFocus().(*tview.Table)
	dr, _, _ := table.GetCell(2, 2).Style.Decompose()
	cr, _, _ := table.GetCell(3, 2).Style.Decompose()
	require.NotEqual(t, dr, cr)
	require.NotContains(t, key(tcell.KeyPgDn, 0).text, "Meter-00")
	require.Contains(t, key(tcell.KeyPgUp, 0).text, "Meter-00")
	frame = key(tcell.KeyEnd, 0)
	require.Contains(t, frame.text, "Meter-79")
	require.NotContains(t, frame.text, "Expense:426.000:Other")
	frame = key(tcell.KeyRune, '2')
	require.Contains(t, frame.text, "Opening USD")
	require.Contains(t, frame.text, "0.50 Dr")
	require.Contains(t, frame.text, "review only")
	frame = key(tcell.KeyRune, '3')
	require.Contains(t, frame.text, "No applied billing cutoff")
	require.Contains(t, frame.text, "has a debit balance at cutoff")
	require.Contains(t, key(tcell.KeyRune, '1').text, "Meter-79")
}
