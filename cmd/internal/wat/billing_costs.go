package wat

import (
	"fmt"
	"slices"
)

// CostReport is the entire interface between private books and the site.
// Never export posting paths, descriptions, chart comments or registry labels.
type CostReport struct {
	From       string                      `json:"from"`
	Through    string                      `json:"through"`
	Months     map[string]map[string]int64 `json:"monthly_cents"`
	Statements []financialStatement        `json:"statements,omitempty"`
}

// BillingCosts applies today's billable expense selection to closed coverage.
// This is not a reconstruction of historical rates, markups or receipts.
func (b *Books) BillingCosts(allowed []string) (*CostReport, error) {
	return b.billingCosts(allowed, false)
}

// FinancialReport also includes aggregate P&L and balance sheet data from
// the same journal snapshot. These amounts are not part of the cost export.
func (b *Books) FinancialReport(allowed []string) (*CostReport, error) {
	return b.billingCosts(allowed, true)
}

func (b *Books) billingCosts(allowed []string, includeStatements bool) (*CostReport, error) {
	files, err := b.snapshot()
	if err != nil {
		return nil, err
	}
	snapshot := Draft{books: b, files: files, inputs: b.inputStates()}
	// Like billing review, this is a worksheet, not a full-book certification.
	if err := b.checkInputs(); err != nil {
		return nil, err
	}
	source, err := b.resolveBillingPolicy("", false)
	if err != nil {
		return nil, err
	}
	if source == nil || len(source.policy.Expenses) == 0 {
		return nil, fmt.Errorf("configure billable_expenses before reporting costs")
	}
	policy := source.policy
	codes := make(map[string]string)
	for _, path := range policy.Expenses {
		account, ok := parsePostingAccount(path)
		if !ok {
			return nil, fmt.Errorf("invalid billable account %q", path)
		}
		resolved, err := b.chart.resolve(account)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(allowed, resolved.FormalNumber) {
			return nil, fmt.Errorf("billable CPUC account %s is outside the report allowlist; review before including it", resolved.FormalNumber)
		}
		codes[path] = resolved.FormalNumber
	}
	txs, err := b.transactions(b.Config.Journal)
	if err != nil {
		return nil, err
	}
	spans, err := appliedBillingSpans(txs, b.Config.EvidenceVersion)
	if err != nil {
		return nil, err
	}
	if len(spans) == 0 {
		return nil, fmt.Errorf("no closed billing periods to report")
	}
	warnings, err := priorBillingWarnings(txs, b.Config.EvidenceVersion)
	if err != nil {
		return nil, err
	}
	if warnings != "" {
		return nil, fmt.Errorf("closed expense evidence has changed; review the billing differences before reporting")
	}
	span := billingSpan{spans[0].first, spans[len(spans)-1].last}
	worksheet, err := billingTotals(span, txs)
	if err != nil {
		return nil, err
	}
	report := &CostReport{From: span.first, Through: span.last, Months: make(map[string]map[string]int64)}
	var total int64
	for _, month := range monthsInSpan(span) {
		values := make(map[string]int64)
		for _, path := range policy.Expenses {
			var amount int64
			if m := worksheet.months[month]; m != nil {
				amount = m.accounts[path].movement
			}
			code := codes[path]
			values[code], err = addBillingCents(values[code], amount)
			if err != nil {
				return nil, err
			}
		}
		for _, amount := range values {
			total, err = addBillingCents(total, amount)
			if err != nil {
				return nil, err
			}
		}
		report.Months[month] = values
	}
	expected, err := policy.cost(worksheet.expenses)
	if err != nil {
		return nil, err
	}
	if total != expected {
		return nil, fmt.Errorf("monthly cost report does not reconcile to the billing worksheet")
	}
	if includeStatements {
		for _, period := range spans {
			statement, err := period.statement(txs, codes)
			if err != nil {
				return nil, err
			}
			report.Statements = append(report.Statements, statement)
		}
	}
	return report, snapshot.unchanged()
}
