package wat

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const readableEvidenceVersion = 2

func compareExpenseRows(a, b billingExpenseRow) int {
	return cmp.Or(strings.Compare(a.date, b.date), strings.Compare(a.account, b.account), cmp.Compare(a.cents, b.cents))
}

func (r billingExpenseRow) label() string {
	return fmt.Sprintf("%s  %s  %s", r.date, r.account, formatCents(r.cents))
}

func renderExpenseEvidence(m *billingWorksheet) (string, error) {
	var out strings.Builder
	out.WriteString("    ; billing-evidence-version: 2\n")
	rows := slices.Clone(m.expenseRows)
	slices.SortFunc(rows, compareExpenseRows)
	for i, r := range rows {
		account, ok := parsePostingAccount(r.account)
		if !ok || account.Category != "Expense" {
			return "", fmt.Errorf("cutoff %s: cannot encode expense posting account %q", m.key(), r.account)
		}

		fmt.Fprintf(&out, "    ; billing-expense-%04d: %s\n", i+1, r.label())
	}
	return out.String(), nil
}

func cutoffCosts(m *billingWorksheet) string {
	rows := slices.Clone(m.expenseRows)
	slices.SortFunc(rows, compareExpenseRows)
	var out strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&out, "    ; cost: %s\n", r.label())
	}
	return out.String()
}

func readExpenseEvidence(s billingSpan, tags map[string]string) ([]billingExpenseRow, error) {
	if v, ok := tags["billing-evidence-version"]; ok && v != "2" {
		return nil, fmt.Errorf("cutoff %s: expected billing-evidence-version: 2", s.key())
	}
	rows := map[int]billingExpenseRow{}
	for key, value := range tags {
		switch key {
		case "billing-evidence-version", "billing-close", "billing-count":
			continue
		}
		num, _ := strings.CutPrefix(key, "billing-expense-")
		n, err := strconv.Atoi(num)
		if err != nil || n < 1 || key != fmt.Sprintf("billing-expense-%04d", n) {
			return nil, fmt.Errorf("cutoff %s: unexpected evidence tag %s", s.key(), key)
		}
		fields := strings.Fields(value)
		if len(fields) != 3 || !validServiceDate(fields[0]) || fields[0] < s.first || fields[0] > s.last {
			return nil, fmt.Errorf("cutoff %s: invalid row in %s", s.key(), key)
		}
		acc, ok := parsePostingAccount(fields[1])
		cents, err := ParseCents(fields[2])
		if !ok || acc.Category != "Expense" || err != nil || formatCents(cents) != fields[2] {
			return nil, fmt.Errorf("cutoff %s: invalid expense or signed USD amount in %s", s.key(), key)
		}
		rows[n] = billingExpenseRow{fields[0], fields[1], cents}
	}
	out := make([]billingExpenseRow, 0, len(rows))
	for i := 1; i <= len(rows); i++ {
		r, ok := rows[i]
		if !ok {
			return nil, fmt.Errorf("cutoff %s: missing billing-expense-%04d", s.key(), i)
		}
		out = append(out, r)
	}
	return out, nil
}

func expenseDifference(expected, actual []billingExpenseRow) string {
	delta := map[billingExpenseRow]int{}
	for _, r := range expected {
		delta[r]--
	}
	for _, r := range actual {
		delta[r]++
	}
	var changed []billingExpenseRow
	for r, n := range delta {
		if n != 0 {
			changed = append(changed, r)
		}
	}
	slices.SortFunc(changed, compareExpenseRows)
	var out strings.Builder
	for _, r := range changed {
		label, n := "unexpected", delta[r]
		if n < 0 {
			label, n = "missing", -n
		}
		fmt.Fprintf(&out, ";   %s: %s (%d posting(s))\n", label, r.label(), n)
	}
	return out.String()
}
