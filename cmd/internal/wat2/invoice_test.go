package wat2

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/stretchr/testify/require"
)

func openBooks(t *testing.T, dir string) *Books {
	t.Helper()
	b, err := Open(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, b.Close()) })
	return b
}

func freshBooks(t *testing.T) (*Books, string) {
	t.Helper()
	if _, err := exec.LookPath("hledger"); err != nil {
		t.Skip("hledger integration tests require hledger on PATH")
	}
	dir := t.TempDir()
	require.NoError(t, Init(dir, "Example Operator"))
	return openBooks(t, dir), dir
}

const december = `Example Operator
December 2025
$200.00 Water treatment operations
$30.00 3 gallons chlorine
$230.00 Total due
`

func TestDecemberInvoice(t *testing.T) {
	b, dir := freshBooks(t)
	_, err := b.Check()
	require.NoError(t, err)

	// Keep the converter boundary deterministic on CI hosts without Poppler.
	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "pdftotext"), []byte("#!/bin/sh\ncat <<'EOF'\n"+december+"EOF\n"), 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	pdf := []byte("%PDF-1.7\nsynthetic invoice\n")
	require.NoError(t, b.root.WriteFile("inbox/one.pdf", pdf, 0600))
	require.NoError(t, b.root.WriteFile("inbox/again.pdf", pdf, 0600))
	docs, err := b.Inbox()
	require.NoError(t, err)
	require.Len(t, docs, 2)
	require.Equal(t, docs[0].ID(), docs[1].ID())
	id := docs[0].ID()
	_, err = b.Accept(id, false, false)
	require.NoError(t, err)
	require.NoDirExists(t, filepath.Join(dir, "sources", digest(pdf)))
	_, err = b.Accept(id, false, true)
	require.NoError(t, err)
	repeat, err := b.Accept(id, false, true)
	require.NoError(t, err)
	require.Contains(t, repeat, "Already accepted: INV-0001")
	_, err = b.Post("INV-0001", true)
	require.ErrorContains(t, err, "not been confirmed")
	i, err := b.Invoice("INV-0001")
	require.NoError(t, err)
	require.Equal(t, "2025-12-31", i.Entry.Date)
	require.Equal(t, sourcePath(digest(pdf)), i.Entry.Source)
	require.NoError(t, b.saveDraft(*i, true))
	preview, err := b.Post(i.ID, false)
	require.NoError(t, err)
	require.Contains(t, preview, "Liability:231.001:Payable:Treatment  $-230.00")
	require.NoDirExists(t, filepath.Join(dir, "books", "2025"))
	_, err = b.Post(i.ID, true)
	require.NoError(t, err)

	reopened := openBooks(t, dir)
	retry, err := reopened.Post(i.ID, true)
	require.NoError(t, err)
	require.Contains(t, retry, "Already posted")
	before, err := reopened.Payables("2025-12-30")
	require.NoError(t, err)
	require.Contains(t, before, "Owed (A line 17.2): $0.00")
	report, err := reopened.Payables("2025-12-31")
	require.NoError(t, err)
	require.Contains(t, report, "2025 B-2 line 11  650.2  $200.00")
	require.Contains(t, report, "2025 B-2 line 5  618  $30.00")
	require.Contains(t, report, "Owed (A line 17.2): $230.00")
	require.Contains(t, report, "balance: $-230.00")
	require.Contains(t, report, i.Entry.Source)
	require.Equal(t, 1, strings.Count(report, i.ID))
	output, err := exec.Command("hledger", "--no-conf", "-f", filepath.Join(dir, masterPath), "check", "--strict", "payees").CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.NoError(t, b.root.WriteFile(i.Entry.Source, []byte("changed"), 0600))
	_, err = Open(dir)
	require.ErrorContains(t, err, "changed original PDF")
}

func TestBalanceForwardAndDuplicateReview(t *testing.T) {
	b, _ := freshBooks(t)
	jan := b.Paper("January folder p2")
	jan.Entry.Date, jan.Month, jan.Entry.Payee = "2026-01-31", "2026-01", "Example Operator"
	jan.Entry.Description = "January treatment"
	jan.Forward, jan.Total = "195.00", "435.00"
	jan.Entry.Postings = []wat.Posting{{Account: b.chart.Operator, Amount: "240.00"}, {Account: b.chart.Payable, Amount: "-240.00"}}
	require.ErrorContains(t, b.saveDraft(*jan, true), "unexplained balance forward")
	require.NoError(t, b.saveDraft(*jan, false))
	dec := b.suggest("Example Operator\nDecember 2025\n$195.00 Water treatment operation\n$195.00 December due\n")
	dec.Entry.Source = "December folder p1"
	require.NoError(t, b.saveDraft(*dec, true))
	_, err := b.Post(dec.ID, true)
	require.NoError(t, err)
	require.NoError(t, b.saveDraft(*jan, true))
	_, err = b.Post(jan.ID, true)
	require.NoError(t, err)
	report, err := b.Payables("2026-01-31")
	require.NoError(t, err)
	require.Contains(t, report, "Owed (A line 17.2): $435.00")
	require.Contains(t, report, "2026 invoice expenses to date (B-2 line 32, B line 5): $240.00")
	rescan := b.suggest(december)
	rescan.Entry.Source = "Another copy"
	require.ErrorContains(t, b.saveDraft(*rescan, true), "possible duplicate")
}

func TestInvoiceReviewGuards(t *testing.T) {
	b, dir := freshBooks(t)
	for _, text := range []string{
		december + "$5.00 Credit\n",
		december + "January 2026\n",
		december + "$229.99 December due\n",
		strings.Replace(december, "3 gallons chlorine", "Replacement pump", 1),
		strings.Replace(december, "230.00", "230.01", 1),
	} {
		i := b.suggest(text)
		i.Entry.Source = "Paper copy"
		_, err := b.Preview(*i)
		require.Error(t, err, "%s", text)
	}
	i := b.suggest(december)
	i.Entry.Source = "December folder p1"
	require.NoError(t, b.saveDraft(*i, true))
	other := openBooks(t, dir)
	i.Entry.Description = "Corrected description"
	require.NoError(t, other.saveDraft(*i, true))
	_, err := b.Post(i.ID, true)
	require.ErrorContains(t, err, "workspace changed")
	require.NoDirExists(t, filepath.Join(dir, "books", "2025"))
	_, err = other.Post(i.ID, true)
	require.NoError(t, err)
	// Simulate interruption after journal publication but before filing.
	require.NoError(t, other.root.Rename(i.recordPath(), i.draftPath()))
	require.NoError(t, other.root.Remove(masterPath))
	recovered := openBooks(t, dir)
	_, err = recovered.Post(i.ID, true)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(dir, masterPath))
	require.FileExists(t, filepath.Join(dir, i.recordPath()))
	require.NoError(t, recovered.root.Remove(i.target()))
	_, err = Open(dir)
	require.ErrorContains(t, err, "posted invoice missing")
}

func TestWorkspaceMustBeExplicitAndFresh(t *testing.T) {
	require.Error(t, Init("", ""))
	_, err := Open("")
	require.Error(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, "wat.yaml")
	require.NoError(t, os.WriteFile(path, []byte("version: 3\n"), 0600))
	require.ErrorContains(t, Init(dir, ""), "nonempty")
	_, err = Open(dir)
	require.Error(t, err)
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "version: 3\n", string(original))
	require.NoDirExists(t, filepath.Join(dir, "books"))
}
