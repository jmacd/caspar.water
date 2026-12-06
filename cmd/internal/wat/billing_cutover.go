package wat

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// PreviewBillingEvidenceCutover verifies the pre-cutover billing markers in one
// snapshot. It returns comments, never a postable transaction or a partial report.
func (b *Books) PreviewBillingEvidenceCutover() (string, error) {
	files, err := b.snapshot()
	if err != nil {
		return "", err
	}
	before := Draft{books: b, files: files, inputs: b.inputStates()}
	txs, err := b.transactions(b.Config.Journal, "--strict")
	if err != nil {
		return "", err
	}
	report, err := previewBillingEvidence(txs)
	if err != nil {
		return "", err
	}
	if err := before.unchanged(); err != nil {
		return "", err
	}
	return report, nil
}

func previewBillingEvidence(txs []journalTransaction) (string, error) {
	markers := map[string]journalTransaction{}
	for _, tx := range txs {
		key := transactionTag(tx, "billing-close")
		for _, t := range tx.Tags {
			switch t[0] {
			case "billing-close", "billing-count", "billing-expenses", "billing-period":
			case "billing-month":
				return "", fmt.Errorf("%s: legacy billing-month %q has no expense fingerprint to verify", tx.Date, t[1])
			default:
				if strings.HasPrefix(t[0], "billing-") {
					return "", fmt.Errorf("%s: unexpected tag %q in pre-cutover books", tx.Date, t[0])
				}
			}
		}
		if key != "" {
			markers[key] = tx
		} else if id := transactionTag(tx, "id"); strings.HasPrefix(id, "billing-") && transactionTag(tx, "billing-period") == "" {
			return "", fmt.Errorf("%s: %s has no billing coverage tag", tx.Date, id)
		}
	}
	spans, err := appliedBillingSpans(txs) // includes count, ID, gap and overlap checks
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("; Billing cutoff evidence preview only. No books changed.\n")
	if len(spans) == 0 {
		out.WriteString("; No applied billing cutoffs.\n")
	}
	for _, s := range spans {
		marker := markers[s.key()]
		m, err := billingTotals(s, txs)
		if err != nil {
			return "", fmt.Errorf("cutoff %s: %w", s.key(), err)
		}
		if m.expenseDigest() != transactionTag(marker, "billing-expenses") {
			return "", fmt.Errorf("cutoff %s: expense fingerprint does not match the posted expenses; reconcile the baseline before conversion", s.key())
		}
		fmt.Fprintf(&out, "\n; Verified cutoff %s | assessments: %s | expense rows: %d\n",
			s.key(), transactionTag(marker, "billing-count"), len(m.expenseRows))
		out.WriteString("    ; billing-evidence-version: 2\n")
		slices.SortFunc(m.expenseRows, func(a, b billingExpenseRow) int {
			return cmp.Or(strings.Compare(a.date, b.date), strings.Compare(a.account, b.account), cmp.Compare(a.cents, b.cents))
		})
		for i, row := range m.expenseRows {
			account, ok := parsePostingAccount(row.account)
			if !ok || account.Category != "Expense" {
				return "", fmt.Errorf("cutoff %s: cannot encode expense posting account %q", s.key(), row.account)
			}
			fmt.Fprintf(&out, "    ; billing-expense-%04d: %s  %s  %s\n", i+1, row.date, row.account, formatCents(row.cents))
		}
	}
	return out.String(), nil
}
