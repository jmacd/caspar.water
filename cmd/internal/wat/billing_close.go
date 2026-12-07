package wat

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

func verifyBillingWorkspace(cfg Config) error {
	expected := map[string][]byte{cfg.Journal: generatedMaster(cfg), cfg.LocalAccounts: generatedAccounts(cfg)}
	if cfg.AccountRegistry {
		expected[cfg.AccountPayees] = generatedAccountPayees(cfg)
	}
	if cfg.PayeeRegistry {
		expected[cfg.Payees] = generatedPayees(cfg)
	}
	for path, content := range expected {
		state, err := readNonsymlinkFileState(path, "billing workspace")
		if err != nil {
			return err
		}
		if bytes.Equal(state.data, content) {
			continue
		}
		if path == cfg.LocalAccounts && sameAccountDeclarations(state.data, content) {
			continue
		}
		return fmt.Errorf("%s is stale; open Wat normally to refresh the workspace before reviewing billing", path)
	}
	return nil
}

// Moving an account between the two config lists can reorder declarations
// without changing the books. Read-only billing must not rewrite them.
func sameAccountDeclarations(actual, expected []byte) bool {
	const prefix = generatedHeader + "commodity $\n"
	a, okA := strings.CutPrefix(string(actual), prefix)
	b, okB := strings.CutPrefix(string(expected), prefix)
	if !okA || !okB {
		return false
	}
	lines := func(text string) []string {
		return slices.Sorted(strings.SplitAfterSeq(text, "\n"))
	}
	return slices.Equal(lines(a), lines(b))
}

type billingRollforward struct {
	opening, movement, closing int64
	debits, credits            int
}

func (r *billingRollforward) addMovement(n int64) error {
	total, err := addBillingCents(r.movement, n)
	if err != nil {
		return err
	}
	r.movement = total
	if n > 0 {
		r.debits++
	} else if n < 0 {
		r.credits++
	}
	return nil
}

type monthlyExpenses struct {
	accounts map[string]billingRollforward
	net      int64
}

type billingWorksheet struct {
	billingSpan
	expenses    map[string]billingRollforward
	months      map[string]*monthlyExpenses
	balances    map[string]billingRollforward
	expenseRows []billingExpenseRow
}

type billingExpenseRow struct {
	date, account string
	cents         int64
}

func (m *billingWorksheet) expenseDigest() string {
	// Match the existing marker byte-for-byte, including lexical cents ordering.
	lines := make([]string, len(m.expenseRows))
	for i, row := range m.expenseRows {
		lines[i] = fmt.Sprintf("%s\t%s\t%d", row.date, row.account, row.cents)
	}
	slices.Sort(lines)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(lines, "\n"))))
}

func addBillingCents(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < -math.MaxInt64-b) {
		return 0, fmt.Errorf("billing total exceeds supported USD range")
	}
	return a + b, nil
}

func parseBillingMonth(month string) (time.Time, error) {
	t, err := time.Parse("2006-01", month)
	if err != nil || t.Year() == 0 {
		return time.Time{}, fmt.Errorf("expected a calendar month YYYY-MM, got %q", month)
	}
	return t, nil
}

func (b *Books) billingInputs(d BillingDates, closing bool) (billingSpan, []billingSpan, []journalTransaction, error) {
	if err := b.checkInputs(); err != nil {
		return billingSpan{}, nil, nil, err
	}
	txs, err := b.transactions(b.Config.Journal)
	if err != nil {
		return billingSpan{}, nil, nil, err
	}
	applied, err := appliedBillingSpans(txs, b.Config.EvidenceVersion)
	if err != nil {
		return billingSpan{}, nil, nil, err
	}
	s, err := d.resolve(applied, closing)
	return s, applied, txs, err
}

func billingTotals(s billingSpan, txs []journalTransaction) (*billingWorksheet, error) {
	m := &billingWorksheet{billingSpan: s, expenses: map[string]billingRollforward{}, months: map[string]*monthlyExpenses{}, balances: map[string]billingRollforward{}}
	for _, tx := range txs {
		for _, p := range tx.Postings {
			if strings.HasPrefix(p.Account, "Asset:3") {
				continue // CPUC 3xx plant accounts are outside the billing worksheet.
			}
			expense := strings.HasPrefix(p.Account, "Expense:")
			if !expense && !strings.HasPrefix(p.Account, "Liability:") && !strings.HasPrefix(p.Account, "Asset:") {
				continue
			}
			date := tx.Date
			if p.Date != nil {
				date = *p.Date
			}
			if date > m.last || (expense && date < m.first) {
				continue
			}
			if p.Type != "RegularPosting" {
				return nil, fmt.Errorf("%s %s: billing review requires regular postings", date, p.Account)
			}
			for _, a := range p.Amounts {
				if presentJSON(a.Cost) || presentJSON(a.CostBasis) {
					return nil, fmt.Errorf("%s %s: commodity costs are not a USD billing basis", date, p.Account)
				}
			}
			n, err := usdAmountsCents(p.Amounts)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", date, p.Account, err)
			}
			bucket := m.balances
			if expense {
				bucket = m.expenses
				m.expenseRows = append(m.expenseRows, billingExpenseRow{date, p.Account, n})
				key := date[:len("2006-01")]
				month := m.months[key]
				if month == nil {
					month = &monthlyExpenses{accounts: map[string]billingRollforward{}}
					m.months[key] = month
				}
				r := month.accounts[p.Account]
				if err := r.addMovement(n); err != nil {
					return nil, err
				}
				month.accounts[p.Account] = r
				if month.net, err = addBillingCents(month.net, n); err != nil {
					return nil, err
				}
			}
			r := bucket[p.Account]
			if date < m.first {
				r.opening, err = addBillingCents(r.opening, n)
			} else {
				err = r.addMovement(n)
			}
			bucket[p.Account] = r
			if err != nil {
				return nil, err
			}
		}
	}
	for account, r := range m.balances {
		var err error
		r.closing, err = addBillingCents(r.opening, r.movement)
		if err != nil {
			return nil, err
		}
		m.balances[account] = r
	}
	return m, nil
}

type billingTreatment string

const (
	billable     billingTreatment = "billable"
	reviewOnly   billingTreatment = "review only"
	excluded     billingTreatment = "excluded"
	notBilled    billingTreatment = "not billed"
	unclassified billingTreatment = "unclassified (not billed)"
)

func (t billingTreatment) label() string {
	if t == "" {
		return ""
	}
	return " " + string(t)
}

func (p *billingPolicy) treatment(account string) billingTreatment {
	switch {
	case p == nil:
		return ""
	case slices.Contains(p.Expenses, account):
		return billable
	case slices.Contains(p.Review, account):
		return reviewOnly
	case slices.Contains(p.Excluded, account):
		return excluded
	case p.workspace:
		return notBilled
	default:
		return unclassified
	}
}

type billingReviewRow struct {
	account string
	role    billingTreatment
	billingRollforward
}

type billingExpenseSection struct {
	month         string // empty for full-interval totals
	net, billable int64
	noPostings    bool
	rows          []billingReviewRow
}

type billingListing struct {
	billingSpan
	policy       *billingPolicy
	expenses     []billingExpenseSection
	balances     []billingReviewRow
	selectedOnly bool
}

// Filter only the review's expense table. Keep balance checks, cutoff evidence,
// and the worksheet used to generate and approve assessments independent of it.
func (list *billingListing) selectExpenses() error {
	list.selectedOnly = true
	totals := make(map[string]billingRollforward)
	for i := range list.expenses {
		s := &list.expenses[i]
		rows := s.rows[:0]
		for _, row := range s.rows {
			if row.role != billable {
				continue
			}
			if s.month == "" {
				total, ok := totals[row.account]
				if !ok {
					continue
				}
				row.billingRollforward = total
			} else {
				if s.month < list.policy.BillFrom || (row.debits == 0 && row.credits == 0) {
					continue
				}
				total := totals[row.account]
				var err error
				total.movement, err = addBillingCents(total.movement, row.movement)
				if err != nil {
					return err
				}
				total.debits += row.debits
				total.credits += row.credits
				totals[row.account] = total
			}
			rows = append(rows, row)
		}
		s.rows = rows
		s.noPostings = len(rows) == 0
	}
	return nil
}

func expenseReviewRows(rows map[string]billingRollforward, accounts []string, policy *billingPolicy) []billingReviewRow {
	var result []billingReviewRow
	for _, account := range accounts {
		role := policy.treatment(account)
		if role != excluded {
			result = append(result, billingReviewRow{account, role, rows[account]})
		}
	}
	return result
}

func (m billingWorksheet) listing(policy *billingPolicy) (*billingListing, error) {
	list := &billingListing{billingSpan: m.billingSpan, policy: policy}
	accounts := slices.Collect(maps.Keys(m.expenses))
	balances := slices.Collect(maps.Keys(m.balances))
	if policy != nil {
		accounts = append(accounts, policy.Expenses...)
		for _, name := range policy.Review {
			if strings.HasPrefix(name, "Expense:") {
				accounts = append(accounts, name)
			} else {
				balances = append(balances, name)
			}
		}
	}
	slices.Sort(accounts)
	accounts = slices.Compact(accounts)
	start, _ := time.Parse(time.DateOnly, m.first)
	end, _ := time.Parse(time.DateOnly, m.last)
	singleMonth := start.Year() == end.Year() && start.Month() == end.Month()
	for t := start.AddDate(0, 0, 1-start.Day()); !t.After(end); t = t.AddDate(0, 1, 0) {
		key := t.Format("2006-01")
		month := m.months[key]
		if month == nil {
			month = &monthlyExpenses{}
		}
		section := billingExpenseSection{month: key, net: month.net, noPostings: len(month.accounts) == 0}
		if policy != nil && key >= policy.BillFrom {
			var err error
			section.billable, err = policy.cost(month.accounts)
			if err != nil {
				return nil, err
			}
		}
		if singleMonth {
			section.rows = expenseReviewRows(month.accounts, accounts, policy)
		} else {
			section.rows = expenseReviewRows(month.accounts, slices.Sorted(maps.Keys(month.accounts)), policy)
		}
		list.expenses = append(list.expenses, section)
	}
	if !singleMonth {
		list.expenses = append(list.expenses, billingExpenseSection{rows: expenseReviewRows(m.expenses, accounts, policy)})
	}
	slices.Sort(balances)
	for _, account := range slices.Compact(balances) {
		r := m.balances[account]
		role := policy.treatment(account)
		if role == excluded {
			continue
		}
		if ((policy == nil || role == notBilled) && r.opening != 0) || role == reviewOnly || r.debits+r.credits > 0 {
			list.balances = append(list.balances, billingReviewRow{account, role, r})
		}
	}
	return list, nil
}

func (p billingPolicy) reviewNote() string {
	if p.BillFrom == "" {
		return "Selected expenses only; no billing.bill_from set in wat.yaml. Configure the effective month before closing."
	}
	note := fmt.Sprintf("only billable expenses contribute to charges, starting %s.", p.BillFrom)
	if !p.workspace {
		note += " Unclassified activity is not billed."
	}
	return note
}

func (p billingPolicy) subtotalLabel() string {
	if p.BillFrom == "" {
		return "selected expenses"
	}
	return "billable before markup"
}

func (r billingReviewRow) debitLiability() bool {
	return r.closing > 0 && strings.HasPrefix(r.account, "Liability:")
}

func (list *billingListing) journalText() string {
	var out strings.Builder
	fmt.Fprintf(&out, "; Billing worksheet: %s through %s (inclusive, USD; counts are postings)\n", list.first, list.last)
	if list.policy != nil {
		fmt.Fprintf(&out, "; Policy: %s\n", list.policy.reviewNote())
	}
	for _, section := range list.expenses {
		if section.month == "" {
			out.WriteString("; Expense totals for the full interval:\n")
		} else if list.selectedOnly {
			fmt.Fprintf(&out, "; %s %s: %s\n", section.month, list.policy.subtotalLabel(), formatCents(section.billable))
		} else {
			fmt.Fprintf(&out, "; %s posted expenses, net of credits: %s", section.month, formatCents(section.net))
			if list.policy != nil {
				fmt.Fprintf(&out, " (all expenses); %s: %s", list.policy.subtotalLabel(), formatCents(section.billable))
			}
			out.WriteByte('\n')
			if section.noPostings {
				out.WriteString(";   No expense postings.\n")
			}
		}
		for _, r := range section.rows {
			fmt.Fprintf(&out, ";   %s  %s%s  (charges: %d, credits: %d)\n", r.account, formatCents(r.movement), r.role.label(), r.debits, r.credits)
		}
	}
	out.WriteString("; Nonbank assets (excluding 3xx plant) and liabilities: opening / change / closing (credit balances are negative)\n")
	for _, r := range list.balances {
		fmt.Fprintf(&out, ";   %s  %s / %s / %s%s  (debits: %d, credits: %d)\n", r.account, formatCents(r.opening), formatCents(r.movement), formatCents(r.closing), r.role.label(), r.debits, r.credits)
		if r.debitLiability() {
			fmt.Fprintf(&out, ";   Review: %s has a debit balance at cutoff.\n", r.account)
		}
	}
	out.WriteString("; Review missing accruals and prepayments before allocating. No accruals are inferred.\n")
	return out.String()
}

func (m billingWorksheet) review(policy *billingPolicy) (string, error) {
	list, err := m.listing(policy)
	if err != nil {
		return "", err
	}
	return list.journalText(), nil
}

func (b *Books) loadBillingReview(d BillingDates, policyPath string, allExpenses bool) (*billingListing, string, error) {
	source, err := b.resolveBillingPolicy(policyPath, false)
	if err != nil {
		return nil, "", err
	}
	var policy *billingPolicy
	if source != nil {
		policy = &source.policy
	}
	s, spans, txs, err := b.billingInputs(d, false)
	if err != nil {
		return nil, "", err
	}
	m, err := billingTotals(s, txs)
	if err != nil {
		return nil, "", err
	}
	status := "; No applied billing cutoff.\n"
	if len(spans) != 0 {
		status = fmt.Sprintf("; Applied coverage: %s through %s. Next unbilled day: %s.\n", spans[0].first, spans[len(spans)-1].last, billingDay(spans[len(spans)-1].last, 1))
	}
	warnings, err := priorBillingWarnings(txs, b.Config.EvidenceVersion)
	if err != nil {
		return nil, "", err
	}
	list, err := m.listing(policy)
	if err == nil && policy != nil && !allExpenses {
		err = list.selectExpenses()
	}
	return list, status + warnings, err
}

func (b *Books) BillingReview(d BillingDates, policyPath string, allExpenses bool) (string, error) {
	list, notices, err := b.loadBillingReview(d, policyPath, allExpenses)
	if err != nil {
		return "", err
	}
	return notices + list.journalText(), nil
}
