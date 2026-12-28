package wat2

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/stretchr/testify/require"
)

const priorJournal = `; Earlier books
2021-01-15 Example Operator | Paid personally
    ; id: first-treatment
    Expense:650.200:Operations:Operator  $200.00
    Expense:618.000:Chemical:Chlorine  $30.00
    Equity:218.402:Owner:Cash  $-230.00

2021-01-16 Example Laboratory
    ; source: January binder page 3
    Expense:650.100:Testing:Lab  $50.00  ; service-month: 2021-01
    Liability:231.001:Payable:Treatment  $-50.00
`

func putInbox(t *testing.T, b *Books, name, text string) string {
	t.Helper()
	require.NoError(t, b.root.WriteFile("inbox/"+name, []byte(text), 0600))
	docs, err := b.Inbox()
	require.NoError(t, err)
	for _, d := range docs {
		if d.Name == name {
			require.Empty(t, d.Problem)
			return d.ID()
		}
	}
	t.Fatalf("missing inbox document %q", name)
	return ""
}

func TestHistoryReconstruction(t *testing.T) {
	b, dir := freshBooks(t)
	doc := putInbox(t, b, "2021.journal", priorJournal)
	preview, err := b.Accept(doc, false, false)
	require.NoError(t, err)
	require.Contains(t, preview, "2021-01  2")
	require.NoFileExists(t, filepath.Join(dir, historyFile))
	_, err = b.Accept(doc, false, true)
	require.NoError(t, err)
	renamed := putInbox(t, b, "copy.ledger", priorJournal)
	repeat, err := b.Accept(renamed, false, true)
	require.NoError(t, err)
	require.Contains(t, repeat, "Already staged")
	require.Len(t, b.entries, 2)
	key := b.entries[0].key()
	month, err := b.Month("2021-01", false)
	require.NoError(t, err)
	require.Contains(t, month, key)
	require.Contains(t, month, "Find evidence")
	require.NotContains(t, month, "Example Laboratory")
	all, err := b.Month("2021-01", true)
	require.NoError(t, err)
	require.Contains(t, all, "Example Laboratory")
	_, err = b.ReviewHistory(key, HistoryOptions{Month: "2020-12", Apply: true})
	require.ErrorContains(t, err, "link the supporting")
	pdf := putInbox(t, b, "operator.pdf", "%PDF-1.7\nsynthetic")
	opt := HistoryOptions{Month: "2020-12", PDF: pdf}
	preview, err = b.ReviewHistory(key, opt)
	require.NoError(t, err)
	require.Contains(t, preview, "2020-12-31 Example Operator")
	require.Empty(t, b.history.Reviews)
	opt.Apply = true
	_, err = b.ReviewHistory(key, opt)
	require.NoError(t, err)
	_, err = b.ReviewHistory(key, opt)
	require.NoError(t, err)
	require.NoError(t, b.root.Remove("inbox/operator.pdf"))
	reopened := openBooks(t, dir)
	month, err = reopened.Month("2020-12", false)
	require.NoError(t, err)
	require.Contains(t, month, key)
	require.Contains(t, month, "Accrued 2020-12")
	journal, err := reopened.HistoryJournal()
	require.NoError(t, err)
	require.Contains(t, journal, "2021-01-16 Example Laboratory")
	require.Contains(t, journal, "2021.journal")
	require.Equal(t, 1, strings.Count(journal, "id: first-treatment"))
	require.Equal(t, 1, strings.Count(journal, "Equity:218.402:Owner:Cash"))
	json, err := runHledger(journal, "print", "--output-format=json")
	require.NoError(t, err)
	txs, err := wat.DecodeSourceJournal([]byte(journal), json)
	require.NoError(t, err)
	require.Len(t, txs, 4)
	balances := map[string]int64{}
	for _, tx := range txs {
		for _, p := range tx.Postings {
			balances[p.Date[:7]+" "+p.Account] += p.Cents
		}
	}
	require.Equal(t, int64(20000), balances["2020-12 "+b.chart.Operator])
	require.Equal(t, int64(3000), balances["2020-12 "+b.chart.Chlorine])
	require.Equal(t, int64(-23000), balances["2020-12 "+b.chart.Payable])
	require.Zero(t, balances["2021-01 "+b.chart.Operator])
	require.Zero(t, balances["2021-01 "+b.chart.Chlorine])
	require.Equal(t, int64(18000), balances["2021-01 "+b.chart.Payable])
	require.Equal(t, int64(-23000), balances["2021-01 Equity:218.402:Owner:Cash"])
	require.Empty(t, reopened.years)
	require.Empty(t, reopened.invoices)
	original, err := os.ReadFile(filepath.Join(dir, "inbox", "2021.journal"))
	require.NoError(t, err)
	require.Equal(t, priorJournal, string(original))
	require.NoError(t, reopened.root.Remove(sourcePath(reopened.history.Reviews[key].PDF)))
	_, err = Open(dir)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestHistoricalSourcesAndTimingGuards(t *testing.T) {
	b, dir := freshBooks(t)
	master := putInbox(t, b, "master.journal", "include ../outside.journal\n"+priorJournal)
	_, err := b.Accept(master, false, true)
	require.ErrorContains(t, err, "includes")
	id := putInbox(t, b, "manual.journal", priorJournal)
	_, err = b.Accept(id, false, true)
	require.NoError(t, err)
	overlap := putInbox(t, b, "revision.journal", strings.Replace(priorJournal, "Paid personally", "Another description", 1))
	_, err = b.Accept(overlap, false, true)
	require.ErrorContains(t, err, "duplicate transaction id")
	_, err = b.ReviewHistory(b.entries[0].key(), HistoryOptions{Month: "2021-02", Paper: "January binder", Apply: true})
	require.ErrorContains(t, err, "prepaid")
	_, err = b.ReviewHistory(b.entries[1].key(), HistoryOptions{Month: "2020-12", Apply: true})
	require.ErrorContains(t, err, "conflicts")
	require.Empty(t, b.history.Reviews)
	require.NoError(t, b.root.WriteFile(historyPath(b.entries[0].hash), []byte("changed"), 0600))
	_, err = Open(dir)
	require.ErrorContains(t, err, "changed historical source")
}
