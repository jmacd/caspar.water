package wat

import (
	"fmt"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
)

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
		list.showPager(app, "; No applied billing cutoff.\n", true)
	})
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
