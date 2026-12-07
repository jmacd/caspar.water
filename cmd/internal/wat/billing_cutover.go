package wat

import (
	"fmt"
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

type cutoffReplacement struct {
	span        billingSpan
	tx          journalTransaction
	count       int
	annotations string
}

func verifiedBillingCutoffs(txs []journalTransaction) ([]cutoffReplacement, error) {
	markers := map[string]journalTransaction{}
	for _, tx := range txs {
		key := transactionTag(tx, "billing-close")
		for _, t := range tx.Tags {
			switch t[0] {
			case "billing-close", "billing-count", "billing-expenses", "billing-period":
			case "billing-month":
				return nil, fmt.Errorf("%s: legacy billing-month %q has no expense fingerprint to verify", tx.Date, t[1])
			default:
				if strings.HasPrefix(t[0], "billing-") {
					return nil, fmt.Errorf("%s: unexpected tag %q in pre-cutover books", tx.Date, t[0])
				}
			}
		}
		if key != "" {
			markers[key] = tx
		} else if id := transactionTag(tx, "id"); strings.HasPrefix(id, "billing-") && transactionTag(tx, "billing-period") == "" {
			return nil, fmt.Errorf("%s: %s has no billing coverage tag", tx.Date, id)
		}
	}
	spans, err := appliedBillingSpans(txs, 0) // pre-cutover baseline
	if err != nil {
		return nil, err
	}
	var result []cutoffReplacement
	for _, s := range spans {
		marker := markers[s.key()]
		m, err := billingTotals(s, txs)
		if err != nil {
			return nil, fmt.Errorf("cutoff %s: %w", s.key(), err)
		}
		if m.expenseDigest() != transactionTag(marker, "billing-expenses") {
			return nil, fmt.Errorf("cutoff %s: expense fingerprint does not match the posted expenses; reconcile the baseline before conversion", s.key())
		}
		text, err := renderExpenseEvidence(m)
		if err != nil {
			return nil, err
		}
		result = append(result, cutoffReplacement{s, marker, len(m.expenseRows), text})
	}
	return result, nil
}

func previewBillingEvidence(txs []journalTransaction) (string, error) {
	cutoffs, err := verifiedBillingCutoffs(txs)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("; Billing cutoff evidence preview only. No books changed.\n")
	if len(cutoffs) == 0 {
		out.WriteString("; No applied billing cutoffs.\n")
	}
	for _, c := range cutoffs {
		fmt.Fprintf(&out, "\n; Verified cutoff %s | assessments: %s | expense rows: %d\n", c.span.key(), transactionTag(c.tx, "billing-count"), c.count)
		out.WriteString(c.annotations)
	}
	return out.String(), nil
}
