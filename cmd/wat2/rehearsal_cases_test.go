package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/jmacd/maroto/pkg/consts"
	"github.com/jmacd/maroto/pkg/pdf"
	"github.com/stretchr/testify/require"
)

func rehearseTerminal(t *testing.T) {
	r := newRehearsal(t)
	r.deliver("first-month.journal", fixture(t, "first-month.journal"))
	r.edit(func(k *keyboard) {
		k.expect("Monthly worklist")
		k.typeText("i")
		k.expect("first-month.journal")
		k.key(tcell.KeyEnter)
		k.expect("3 original transactions")
		k.key(tcell.KeyF2, tcell.KeyDown, tcell.KeyEnter)
		k.expect("Paid by owner")
		k.typeText("December binder p4")
		k.key(tcell.KeyTab)
		k.typeText("2021-12")
		k.key(tcell.KeyF2, tcell.KeyF2)
		k.expect("Review saved")
		k.exit(tcell.KeyEscape)
	})
	require.Contains(t, r.run("month", "2021-12"), "Accrued 2021-12")
}

func rehearseYear(t *testing.T) {
	reconstruct := func(first, second string) string {
		t.Helper()
		r := newRehearsal(t)
		for _, name := range []string{first, second} {
			doc := r.deliver(name, fixture(t, "year/"+name))
			r.run("inbox", "accept", doc, "--apply")
		}

		// Evidence can arrive after the bank row. Linking a same-month
		// power bill should clear the question without changing the charge.
		april := r.run("month", "2025-04")
		power := firstField(t, april, "Example Power")
		require.Contains(t, april, "Find expense evidence")
		r.run("history", "review", power, "--paper", "Power binder p4", "--apply")
		require.Contains(t, r.run("month", "2025-04"), "Check service month")
		r.run("history", "review", power, "--service-month", "2025-04", "--apply")
		require.NotContains(t, r.run("month", "2025-04"), power)
		require.Contains(t, r.run("month", "2025-04", "--all"), power)

		payment := firstField(t, r.run("month", "2026-01"), "Example Operator")
		args := []string{"history", "review", payment, "--service-month", "2025-12", "--apply"}
		_, err := r.execute(nil, args...)
		require.ErrorContains(t, err, "link the supporting PDF or paper record")
		require.NotContains(t, r.run("month", "2025-12"), payment)
		args = append(args, "--paper", "Treatment binder p12")
		r.run(args...)
		require.Contains(t, r.run(args...), "Already reviewed")
		require.Contains(t, r.run("month", "2025-12"), payment)
		require.Contains(t, r.run("month", "2026-01"), payment)
		r.run("check")
		return r.run("history", "journal")
	}

	journal := reconstruct("operations.journal", "january.journal")
	require.Equal(t, journal, reconstruct("january.journal", "operations.journal"))
	require.Equal(t, 1, strings.Count(journal, "id: january-payment"))

	// Ask hledger itself to check the dated balances, independently of
	// Wat's month labels and invoice reports. Keep assertions out of the books.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "hledger", "--no-conf", "-f", "-", "check", "assertions")
	cmd.Stdin = strings.NewReader(journal + "\n" + string(fixture(t, "year/expected.journal")))
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	t.Log("Both arrival orders: $3,040 through September, $4,180 through December; $230 owed at year-end, cleared January 15.")
}

func treatmentPDF(t *testing.T, lines ...string) []byte {
	t.Helper()
	m := pdf.NewMaroto(consts.Portrait, consts.Letter)
	for _, line := range append([]string{"Example Operator"}, lines...) {
		m.Row(8, func() {
			m.Col(12, func() { m.Text(line) })
		})
	}
	out, err := m.Output()
	require.NoError(t, err)
	return out.Bytes()
}

func rehearsePDF(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("PDF rehearsal requires Poppler's pdftotext")
	}
	r := newRehearsal(t)
	r.width, r.height = 80, 24
	later := treatmentPDF(t, "January 2026", "$240.00 Water treatment operations",
		"$230.00 Balance forward", "$470.00 Total due")
	doc := r.deliver("january.pdf", later)
	r.run("inbox", "accept", doc, "--apply")
	alias := r.deliver("second-copy.pdf", later)
	require.Contains(t, r.run("inbox", "accept", alias, "--apply"), "Already accepted")
	jan := firstField(t, r.run("month", "2026-01"), "Example Operator")
	for _, name := range []string{"january.pdf", "second-copy.pdf"} {
		require.NoError(t, os.Remove(filepath.Join(r.dir, "inbox", name)))
	}
	pending := r.edit(func(k *keyboard) {
		k.key(tcell.KeyF3)
		k.expect("$230.00 Balance forward")
		k.key(tcell.KeyEscape, tcell.KeyF2)
		k.expect("unexplained balance forward $230.00")
		k.exit(tcell.KeyF2)
	}, "invoice", "review", jan)
	require.Contains(t, pending, "pending review")
	_, err := r.execute(nil, "invoice", "post", jan, "--apply")
	require.ErrorContains(t, err, "not been confirmed")

	earlier := treatmentPDF(t, "December 2025", "$200.00 Water treatment operations",
		"$30.00 3 gallons chlorine", "$230.00 Total due")
	r.run("inbox", "accept", r.deliver("december.pdf", earlier), "--apply")
	dec := firstField(t, r.run("month", "2025-12"), "Example Operator")
	r.edit(func(k *keyboard) {
		k.expect("Balance: $0.00 | Balanced")
		k.key(tcell.KeyF2)
		k.expect("Confirm invoice")
		k.exit(tcell.KeyF2)
	}, "invoice", "review", dec)
	r.run("invoice", "post", dec, "--apply")

	// Discard a mistaken edit, then return to the original saved draft.
	cancelled := r.edit(func(k *keyboard) {
		k.replace("Total due (USD)", "470.01")
		k.key(tcell.KeyF2)
		k.expect("Posting blocked")
		k.expect("credit Liability:231")
		k.key(tcell.KeyEscape, tcell.KeyEscape)
		k.expect("Discard changes")
		k.exit(tcell.KeyF2)
	}, "invoice", "review", jan)
	require.Contains(t, cancelled, "No changes saved")
	r.edit(func(k *keyboard) {
		k.expect("470.00")
		k.key(tcell.KeyF2)
		k.expect("Current charges $240.00")
		k.exit(tcell.KeyF2)
	}, "invoice", "review", jan)
	r.run("invoice", "post", jan, "--apply")
	require.Contains(t, r.run("payables", "--as-of", "2025-12-31"), "Owed (A line 17.2): $230.00")
	report := r.run("payables", "--as-of", "2026-01-31")
	require.Contains(t, report, "Owed (A line 17.2): $470.00")
	require.Contains(t, report, "2026 invoice expenses to date (B-2 line 32, B line 5): $240.00")
	require.Contains(t, r.run("check"), "2 posted invoices, 0 pending")
}
