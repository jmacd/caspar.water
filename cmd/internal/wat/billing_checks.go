package wat

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	checkYes    = "Yes"
	checkNo     = "No"
	checkReview = "Needs review"
)

type BillingCheckSettings struct {
	RegularFrom string         `yaml:"regular_from,omitempty"`
	Operator    *OperatorCheck `yaml:"operator,omitempty"`
}

type OperatorCheck struct {
	Payee        string `yaml:"payee"`
	Expense      string `yaml:"expense"`
	Payable      string `yaml:"payable"`
	OwnerPaid    string `yaml:"owner_paid,omitempty"`
	FollowupDays int    `yaml:"followup_days"`
	Coverage     string `yaml:"coverage_condition"`
	Settlement   string `yaml:"settlement_condition"`
}

func (c Config) hasBillingChecks() bool {
	if c.BillingChecks != nil {
		return true
	}
	for _, r := range c.RecognitionRules {
		if r.BillingCheck != "" {
			return true
		}
	}
	return false
}

func (c Config) validateBillingChecks() error {
	for _, r := range c.RecognitionRules {
		if r.BillingCheck != "" && r.BillingCheck != "monthly_expense" {
			return fmt.Errorf("recognition rule %s: unknown billing_check %q", r.Asset, r.BillingCheck)
		}
	}
	s := c.BillingChecks
	if s == nil {
		return nil
	}
	if s.RegularFrom == "" && s.Operator == nil {
		return fmt.Errorf("empty billing_checks")
	}
	if s.RegularFrom != "" && (!validServiceDate(s.RegularFrom) || !strings.HasSuffix(s.RegularFrom, "-01")) {
		return fmt.Errorf("billing_checks.regular_from must be the first day of a month")
	}
	o := s.Operator
	if o == nil {
		return nil
	}
	if !validPayeeName(o.Payee) || (o.Coverage != "" && !validRegistryText(o.Coverage)) || (o.Settlement != "" && !validRegistryText(o.Settlement)) || o.FollowupDays < 0 || o.FollowupDays > 366 {
		return fmt.Errorf("billing_checks.operator requires a payee, followup_days between 0 and 366, and single-line conditions if supplied")
	}
	if !strings.HasPrefix(o.Expense, "Expense:") || !slices.Contains(c.BillableExpenses, o.Expense) || !strings.HasPrefix(o.Payable, "Liability:") || !slices.Contains(c.LedgerAccounts, o.Payable) {
		return fmt.Errorf("billing_checks.operator: expected a declared billable expense and payable liability")
	}
	if o.OwnerPaid != "" && (!strings.HasPrefix(o.OwnerPaid, "Equity:") || !slices.Contains(c.LedgerAccounts, o.OwnerPaid)) {
		return fmt.Errorf("billing_checks.operator.owner_paid must name a declared equity account")
	}
	return nil
}

type readinessCheck struct {
	Key, Month, Condition, Status, Detail string
	Refs                                  []int `json:",omitempty"`
	Operator                              bool  `json:"-"`
	headline, aiStatus, citations         string
	regularCharges                        int
	needsMonthTag                         bool
}
type operatorFact struct {
	Ref                                int
	Transaction                        int // local evidence group, not a check number
	Date, Month, Account, Amount, Flow string
	Description                        string `json:"-"` // optional display text; never evidence of a service month
	Funding                            string `json:",omitempty"`
	Problem                            string `json:",omitempty"`
	Extra                              bool   `json:",omitempty"`
	cents                              int64
	touchesPayable                     bool
	postings                           []string
	entry, payee, bankCredit           string
	posting                            int
}

func (f operatorFact) location() string {
	source := fmt.Sprintf("Transaction %d", f.Transaction)
	if f.entry != "" {
		source = "Entry starts at " + f.entry
	}
	if f.posting != 0 {
		source += fmt.Sprintf("  |  posting %d", f.posting)
	}
	return source
}

func (f operatorFact) timing(cutoff string) string {
	if f.Date > cutoff {
		return "After cutoff"
	}
	return "By cutoff"
}

func (f operatorFact) expenseAmount() string {
	if f.Amount == "" {
		return "-"
	}
	return closeUSD(f.cents)
}

type operatorBalance struct {
	Opening, AtCutoff, FollowupThrough, AtFollowup string
}
type billingReadiness struct {
	span     billingSpan
	Checks   []readinessCheck
	Facts    []operatorFact
	missing  []string
	followup string
	lateDay  string
	payable  *operatorBalance
}

// Mention a later posting in the same calendar month without changing the
// requested cutoff or suggesting the operator include the next cycle.
func (r *billingReadiness) noteLateDay(date string) {
	if date > r.span.last && date[:7] == r.span.last[:7] {
		r.lateDay = max(r.lateDay, date)
	}
}

func (r *billingReadiness) cutoffHint() string {
	if r.lateDay == "" {
		return ""
	}
	return fmt.Sprintf("Through is %s. To include the later postings, preview through %s.", r.span.last, r.lateDay)
}

func (r *billingReadiness) ready() bool {
	if r == nil {
		return true
	}
	for _, c := range r.Checks {
		if c.Status != checkYes {
			return false
		}
	}
	return len(r.Checks) > 0
}

// Group related findings without changing the detailed evidence bound to the review token.
func (r *billingReadiness) summary() string {
	var out strings.Builder
	var covered, gaps, findings []string
	var untagged []operatorFact
	passed := 0
	for _, c := range r.Checks {
		coverage := strings.HasSuffix(c.Key, "/coverage")
		switch {
		case c.Status == checkYes:
			passed++
			if coverage {
				covered = append(covered, c.Month)
			}
		case c.needsMonthTag:
			untagged = append(untagged, r.Facts[c.Refs[0]-1])
		case coverage && c.regularCharges == 0 && len(c.Refs) == 0:
			gaps = append(gaps, c.Month)
		default:
			findings = append(findings, fmt.Sprintf("%s | %s: %s", c.Status, strings.TrimSpace(c.Month+" "+c.Condition), c.Detail))
		}
	}
	status := "BLOCKED"
	if r.ready() {
		status = "READY"
	}
	fmt.Fprintf(&out, "%s  |  %s through %s  |  %d/%d checks passed\n", status, r.span.first, r.span.last, passed, len(r.Checks))
	if hint := r.cutoffHint(); hint != "" {
		fmt.Fprintln(&out, hint)
	}
	if len(gaps) > 0 || (len(untagged) > 0 && len(covered) > 0) {
		out.WriteString("\nOperator service by cutoff\n")
		if len(covered) > 0 {
			fmt.Fprintf(&out, "  Covered:           %s\n", strings.Join(covered, ", "))
		}
		if len(gaps) > 0 {
			fmt.Fprintf(&out, "  No tagged charge:  %s\n", strings.Join(gaps, ", "))
		}
	}
	if len(untagged) > 0 {
		fmt.Fprintf(&out, "\nMissing or invalid service month on %s\n", untagged[0].Account)
		fmt.Fprintf(&out, "  %-10s  %10s  %11s  %-12s  %s\n", "Posted", "Operator", "Bank total", "Timing", "Entry starts at")
		for _, f := range untagged {
			fmt.Fprintf(&out, "  %-10s  %10s  %11s  %-12s  %s\n", f.Date, f.expenseAmount(), f.bankCredit, f.timing(r.span.last), f.entry)
		}
		out.WriteString("\nVerify each invoice, then set service-month: YYYY-MM on the operator expense.\n")
		if untagged[len(untagged)-1].Date > r.span.last {
			out.WriteString("Tags cannot bring a later expense into this bill.\n")
		}
	}
	if len(findings) > 0 {
		fmt.Fprintln(&out, "\n"+strings.Join(findings, "\n"))
	}
	if !r.ready() {
		out.WriteString("\nUse --details for all checks and postings.\n")
	}
	return out.String()
}

func (r *billingReadiness) String() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Ready to bill? %s through %s\n", r.span.first, r.span.last)
	if hint := r.cutoffHint(); hint != "" {
		fmt.Fprintln(&out, hint)
	}
	for _, c := range r.Checks {
		fmt.Fprintf(&out, "%s | ", c.Status)
		if c.Month != "" {
			fmt.Fprintf(&out, "%s | ", c.Month)
		}
		fmt.Fprintf(&out, "%s: %s", c.Condition, c.Detail)
		if c.aiStatus != "" {
			fmt.Fprintf(&out, "; AI advice: %s (%s)", c.aiStatus, c.citations)
		}
		for _, id := range c.Refs {
			fmt.Fprintf(&out, " [O%d]", id)
		}
		out.WriteByte('\n')
	}
	if len(r.Facts) > 0 {
		fmt.Fprintf(&out, "\nOperator evidence (follow-up through %s; later postings are not part of the bill):\n", r.followup)
	}
	for _, f := range r.Facts {
		fmt.Fprintf(&out, "O%d  %s  %s  %s  %s  %s", f.Ref, f.Date, f.Amount, f.Account, f.Flow, f.Description)
		if f.Month != "" {
			fmt.Fprintf(&out, " | service month: %s", f.Month)
		}
		if f.Funding != "" {
			fmt.Fprintf(&out, " | %s", f.Funding)
		}
		if f.Problem != "" {
			fmt.Fprintf(&out, " | %s", f.Problem)
		}
		out.WriteByte('\n')
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func monthsInSpan(s billingSpan) []string {
	first, _ := parseBillingMonth(s.first[:7])
	last, _ := parseBillingMonth(s.last[:7])
	var months []string
	for m := first; !m.After(last); m = m.AddDate(0, 1, 0) {
		months = append(months, m.Format("2006-01"))
	}
	return months
}

// A transaction tag can describe a single expense, including in a check
// that also clears a payable. Multiple expenses must each carry their own tag.
func expenseServiceMonth(posting, transaction [][2]string, expenseCount int) string {
	sets := [][][2]string{posting}
	if expenseCount == 1 {
		sets = append(sets, transaction)
	}
	month := ""
	for _, set := range sets {
		found := false
		for _, tag := range set {
			if tag[0] != "service-month" {
				continue
			}
			if found || (month != "" && month != tag[1]) {
				return ""
			}
			if _, err := parseBillingMonth(tag[1]); err != nil {
				return ""
			}
			month, found = tag[1], true
		}
	}
	return month
}

func (b *Books) operatorFacts(txs []journalTransaction, s billingSpan, o OperatorCheck) ([]operatorFact, error) {
	var facts []operatorFact
	last := billingDay(s.last, o.FollowupDays)
	statements := map[string]*Statement{}
	for ti, tx := range txs {
		if tx.Date < s.first || tx.Date > last {
			// billingTotals uses effective posting dates. Don't let a dated
			// operator posting enter this pool without appearing in the checks.
			for i, p := range tx.Postings {
				if (p.Account == o.Expense || p.Account == o.Payable) && p.Date != nil && *p.Date >= s.first && *p.Date <= last {
					facts = append(facts, operatorFact{Transaction: ti + 1, posting: i + 1, Date: *p.Date, Account: p.Account, Flow: "invalid", Problem: "operator posting has an effective date inside this period but a transaction date outside it"})
				}
			}
			continue
		}
		payee, memo, _ := strings.Cut(tx.Description, " | ")
		isOperator := b.canonicalPayee(payee) == b.canonicalPayee(o.Payee)
		relevant := isOperator
		for _, p := range tx.Postings {
			relevant = relevant || p.Account == o.Expense || p.Account == o.Payable
		}
		if !relevant {
			continue
		}
		net := make([]int64, len(tx.Postings))
		bankCredits, ownerCredits, payableCredits, otherCredits, components := 0, 0, 0, 0, 0
		var bankCredit string
		var expenseDebits, payableCredit int64
		var nonExpenseDebit string
		accountPostings, expenseCount := 0, 0
		touchesPayable := false
		problem := ""
		var credits, postingLines, companionExpenses []string
		for i, p := range tx.Postings {
			n, err := usdAmountsCents(p.Amounts)
			if err != nil {
				return nil, fmt.Errorf("operator evidence %s: %w", tx.Date, err)
			}
			net[i] = n
			side, magnitude := "Debit", n
			if n < 0 {
				side, magnitude = "Credit", -n
			}
			postingLines = append(postingLines, fmt.Sprintf("%-6s %s  %s", side, closeUSD(magnitude), p.Account))
			if p.Account == o.Expense || p.Account == o.Payable {
				accountPostings++
			}
			if p.Account == o.Expense {
				expenseCount++
			}
			if p.Account == o.Payable {
				touchesPayable = true
			}
			for _, a := range p.Amounts {
				if presentJSON(a.Cost) || presentJSON(a.CostBasis) {
					problem = "commodity cost on operator posting; review the entry"
				}
			}
			if p.Type != "RegularPosting" || p.Date2 != nil || (p.Date != nil && *p.Date != tx.Date) {
				problem = "nonstandard posting dates or type; review the operator entry"
			}
			if n < 0 {
				label := p.Account
				if _, bank := b.Config.bankAccount(p.Account); bank {
					label = "bank"
				}
				credits = append(credits, fmt.Sprintf("%s credit %s", label, closeUSD(-n)))
				switch {
				case p.Account == o.Payable:
					payableCredits++
					payableCredit = -n
				case p.Account == o.OwnerPaid:
					ownerCredits++
				default:
					if _, ok := b.Config.bankAccount(p.Account); ok {
						bankCredits++
						bankCredit = closeUSD(-n)
					} else {
						otherCredits++
					}
				}
			} else if n > 0 {
				if strings.HasPrefix(p.Account, "Expense:") {
					expenseDebits, err = addBillingCents(expenseDebits, n)
					if err != nil {
						return nil, fmt.Errorf("operator evidence %s: %w", tx.Date, err)
					}
					if p.Account != o.Expense {
						companionExpenses = append(companionExpenses, closeUSD(n)+" "+p.Account)
					}
				} else {
					nonExpenseDebit = p.Account
				}
				if _, bank := b.Config.bankAccount(p.Account); bank {
					problem = "operator payment also debits a bank account; review the transfer"
				}
				if p.Account == o.Expense || p.Account == o.Payable {
					components++
				}
			}
		}
		if !isOperator && payee != "Journal" {
			problem = "posting payee does not match the configured operator"
		}
		if link := transactionTag(tx, "bank-row"); link != "" {
			hash, rowNum, ok := strings.Cut(link, "/")
			i, err := strconv.Atoi(rowNum)
			if !ok || err != nil || i < 1 {
				return nil, fmt.Errorf("%s: invalid operator bank-row link", tx.Date)
			}
			st := statements[hash]
			if st == nil {
				st, err = b.cachedStatement(hash)
				if err != nil {
					return nil, fmt.Errorf("%s: cannot verify linked statement row: %w", tx.Date, err)
				}
				statements[hash] = st
			}
			if i > len(st.Rows) {
				return nil, fmt.Errorf("%s: missing operator statement row", tx.Date)
			}
			n, err := bankAmount(tx, st.BankAccount)
			if err != nil {
				return nil, err
			}
			row := st.Rows[i-1]
			if n != row.Cents || tx.Date != row.Date || transactionTag(tx, "bank-description") != descriptionKey(row.Description) {
				problem = fmt.Sprintf("linked bank statement shows %s on %s; journal bank posting is %s", closeUSD(row.Cents), row.Date, closeUSD(n))
			}
		}
		funding := ""
		if otherCredits == 0 && bankCredits+ownerCredits+payableCredits == 1 {
			switch {
			case bankCredits == 1:
				funding = "bank"
			case ownerCredits == 1:
				funding = "owner"
			case payableCredits == 1 && expenseCount > 0 && nonExpenseDebit == "" && expenseDebits == payableCredit:
				funding = "payable"
			}
		}
		appendFact := func(f operatorFact) {
			f.Transaction = ti + 1
			if bankCredits == 1 {
				f.bankCredit = bankCredit
			} else {
				f.bankCredit = "-"
			}
			f.postings = postingLines
			f.touchesPayable = touchesPayable
			f.Funding = strings.Join(credits, ", ")
			if funding == "payable" && len(companionExpenses) > 0 {
				f.Funding += "; also covers " + strings.Join(companionExpenses, ", ")
			}
			facts = append(facts, f)
		}
		for i, p := range tx.Postings {
			if p.Account != o.Expense && p.Account != o.Payable {
				continue
			}
			if p.Account == o.Payable && net[i] < 0 && components > 0 {
				continue
			} // described by the expense/accrual
			f := operatorFact{Date: tx.Date, posting: i + 1, Description: strings.Join(strings.Fields(memo+" "+p.Comment), " "), Account: p.Account, Amount: formatCents(net[i]), cents: net[i], Problem: problem}
			if p.Account == o.Expense {
				f.Month = expenseServiceMonth(p.Tags, tx.Tags, expenseCount)
				for _, tag := range p.Tags {
					if tag[0] == "operator-extra" && tag[1] == "yes" {
						f.Extra = true
					}
				}
			}
			switch {
			case net[i] <= 0:
				f.Flow = "unclassified"
			case p.Account == o.Expense && funding == "payable":
				f.Flow = "accrued"
			case p.Account == o.Expense && funding == "bank":
				f.Flow = "bank-paid"
			case p.Account == o.Expense && funding == "owner":
				f.Flow = "owner-paid"
			case p.Account == o.Payable && (funding == "bank" || funding == "owner"):
				f.Flow = "cleared by " + funding
			default:
				f.Flow = "unclassified"
			}
			if f.Flow == "unclassified" && f.Problem == "" {
				f.Problem = "no supported expense/payment or payable clearing matches this posting"
				if p.Account == o.Expense && net[i] > 0 && payableCredits == 1 && len(credits) == 1 && nonExpenseDebit != "" {
					f.Problem = "operator payable also funds a non-expense debit: " + nonExpenseDebit
				}
			}
			if f.Problem != "" {
				f.Flow = "invalid"
			}
			appendFact(f)
		}
		if accountPostings == 0 && isOperator {
			appendFact(operatorFact{Date: tx.Date, Description: memo, Flow: "unclassified", Problem: "operator transaction has no identified service charge or payable clearing"})
		}
	}
	return facts, nil
}

// Compute the payable independently of service-month assignments. A positive
// end-of-day debit balance means more was cleared than had been accrued.
func operatorPayable(txs []journalTransaction, account string, s billingSpan, through string) (operatorBalance, string, error) {
	var balance int64
	daily := map[string]int64{}
	for _, tx := range txs {
		for _, p := range tx.Postings {
			if p.Account != account {
				continue
			}
			date := tx.Date
			if p.Date != nil {
				date = *p.Date
			}
			if date > through {
				continue
			}
			if p.Type != "RegularPosting" {
				return operatorBalance{}, "", fmt.Errorf("%s %s: expected a regular payable posting", date, account)
			}
			n, err := usdAmountsCents(p.Amounts)
			if err == nil {
				if date < s.first {
					balance, err = addBillingCents(balance, n)
				} else {
					daily[date], err = addBillingCents(daily[date], n)
				}
			}
			if err != nil {
				return operatorBalance{}, "", fmt.Errorf("%s %s: %w", date, account, err)
			}
		}
	}
	bal := operatorBalance{Opening: closeUSD(-balance), AtCutoff: closeUSD(-balance), FollowupThrough: through}
	problem := ""
	if balance > 0 {
		problem = "Opening payable has a debit balance of " + closeUSD(balance)
	}
	for _, date := range slices.Sorted(maps.Keys(daily)) {
		var err error
		balance, err = addBillingCents(balance, daily[date])
		if err != nil {
			return operatorBalance{}, "", err
		}
		if balance > 0 && problem == "" {
			problem = fmt.Sprintf("Payable debits exceed available credits by %s on %s", closeUSD(balance), date)
		}
		if date <= s.last {
			bal.AtCutoff = closeUSD(-balance)
		}
	}
	bal.AtFollowup = closeUSD(-balance)
	return bal, problem, nil
}

func (b *Books) localReadiness(s billingSpan, txs []journalTransaction) (*billingReadiness, error) {
	r := &billingReadiness{span: s}
	months := monthsInSpan(s)
	settings := b.Config.BillingChecks
	if settings != nil && settings.RegularFrom != "" && s.last >= settings.RegularFrom {
		start, _ := parseBillingMonth(s.first[:7])
		anchor, _ := parseBillingMonth(settings.RegularFrom[:7])
		n := 12*(start.Year()-anchor.Year()) + int(start.Month()-anchor.Month())
		status := checkYes
		if n < 0 || n%6 != 0 || s.first != start.Format(time.DateOnly) || s.last != start.AddDate(0, 6, -1).Format(time.DateOnly) {
			status = checkNo
		}
		r.Checks = append(r.Checks, readinessCheck{Condition: "Six-month cycle", Status: status, Detail: "Regular cycles are six calendar months from " + settings.RegularFrom})
	} else if settings != nil && settings.RegularFrom != "" {
		r.Checks = append(r.Checks, readinessCheck{Condition: "Opening period", Status: checkYes, Detail: "Using actual dates before regular cycles began"})
	}
	for _, rule := range b.Config.RecognitionRules {
		if rule.BillingCheck == "" {
			continue
		}
		found := map[string][]string{}
		uncertain := map[string]bool{}
		var later []string
		var laterDay string
		for _, tx := range txs {
			for _, p := range tx.Postings {
				if p.Account != rule.Expense {
					continue
				}
				date := tx.Date
				if p.Date != nil {
					date = *p.Date
				}
				if date < s.first || date[:7] > s.last[:7] {
					continue
				}
				n, err := usdAmountsCents(p.Amounts)
				if err != nil {
					return nil, err
				}
				var paired bool
				for _, q := range tx.Postings {
					if q.Account != rule.Asset && (rule.Liability == "" || q.Account != rule.Liability) {
						continue
					}
					credit, err := usdAmountsCents(q.Amounts)
					if err != nil {
						return nil, err
					}
					qDate := tx.Date
					if q.Date != nil {
						qDate = *q.Date
					}
					if credit == -n && qDate == date && q.Type == "RegularPosting" {
						paired = true
					}
				}
				valid := n > 0 && paired && p.Type == "RegularPosting"
				if date > s.last {
					if valid {
						laterDay = max(laterDay, date)
						later = append(later, closeUSD(n)+" on "+date)
					}
					continue
				}
				found[date[:7]] = append(found[date[:7]], date+" "+closeUSD(n))
				if !valid {
					uncertain[date[:7]] = true
				}
			}
		}
		for _, m := range months {
			c := readinessCheck{Month: m, Condition: rule.Expense, Status: checkYes, Detail: strings.Join(found[m], ", ")}
			if len(found[m]) == 0 {
				c.Status, c.Detail = checkNo, "No posted monthly expense"
				if m == s.last[:7] && len(later) != 0 {
					c.Detail = fmt.Sprintf("Posted after cutoff: %s", strings.Join(later, ", "))
					r.noteLateDay(laterDay)
				}
			} else if len(found[m]) != 1 || uncertain[m] {
				c.Status = checkReview
				c.Detail += "; expected one expense debit against the configured asset or liability"
			}
			r.Checks = append(r.Checks, c)
		}
	}
	if settings == nil || settings.Operator == nil {
		return r, nil
	}
	o := *settings.Operator
	r.followup = billingDay(s.last, o.FollowupDays)
	facts, err := b.operatorFacts(txs, s, o)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(facts, func(a, b operatorFact) int { return strings.Compare(a.Date, b.Date) })
	for i := range facts {
		f := &facts[i]
		f.Ref = i + 1
		tx := txs[f.Transaction-1]
		f.payee, _, _ = strings.Cut(tx.Description, " | ")
		if path := b.transactionFile(tx); path != "" {
			if rel, err := filepath.Rel(b.Config.root, path); err == nil && filepath.IsLocal(rel) {
				path = rel
			}
			f.entry = fmt.Sprintf("%s:%d", filepath.ToSlash(path), tx.Source[0].Line)
		}
	}
	r.Facts = facts
	bal, problem, err := operatorPayable(txs, o.Payable, s, r.followup)
	if err != nil {
		return nil, err
	}
	r.payable = &bal
	p := readinessCheck{Key: "cycle/settlement", Condition: "Operator payments and payable", Status: checkYes, Operator: true,
		Detail: fmt.Sprintf("%s owed at opening: %s; at cutoff: %s; after recorded follow-up: %s", o.Payable, bal.Opening, bal.AtCutoff, bal.AtFollowup)}
	rejectPayment := func(detail string) {
		p.Status = checkNo
		p.Detail += "; " + detail
		if p.headline == "" {
			p.headline = detail
		}
	}
	if problem != "" {
		rejectPayment(problem)
	}
	unknown := false
	for _, f := range facts {
		coveredMonth := f.Month >= months[0] && f.Month <= months[len(months)-1]
		if f.Date <= s.last || f.touchesPayable || coveredMonth || f.Month == "" {
			p.Refs = append(p.Refs, f.Ref)
			if f.Problem != "" {
				rejectPayment(fmt.Sprintf("%s (O%d): %s", f.Date, f.Ref, f.Problem))
			}
			if f.Flow == "unclassified" || f.Flow == "invalid" {
				unknown = true
			}
		}
		if f.Account != o.Expense {
			continue
		}
		if f.Month == "" {
			unknown = true
			timing := f.timing(s.last)
			if f.Date > s.last {
				timing += " (not in bill)"
			}
			r.Checks = append(r.Checks, readinessCheck{Condition: "Operator service month", Status: checkReview, needsMonthTag: true,
				headline: fmt.Sprintf("%s  %s  %s  %s", f.Date, f.expenseAmount(), timing, f.payee),
				Detail:   "Expected one explicit service-month: YYYY-MM on the operator expense", Refs: []int{f.Ref}})
		} else if !coveredMonth && f.Date <= s.last {
			r.Checks = append(r.Checks, readinessCheck{Month: f.Month, Condition: "Operator service month", Status: checkReview,
				Detail: "Expense for service outside this cycle posted inside the bill", Refs: []int{f.Ref}})
		} else if coveredMonth && f.Date > s.last {
			rejectPayment(fmt.Sprintf("%s: %s expense posted after cutoff (O%d); same tagged %s charge, not a payment", f.Date, closeUSD(f.cents), f.Ref, f.Month))
		}
	}
	for _, m := range months {
		c := readinessCheck{Key: m + "/coverage", Month: m, Condition: "Operator coverage", Status: checkYes, Operator: true}
		count := 0
		var later []string
		draftable := !unknown
		for _, f := range facts {
			if f.Account != o.Expense || f.Month != m {
				continue
			}
			draftable = false // a later expense still needs review; never draft it again
			if f.Date <= s.last {
				c.Refs = append(c.Refs, f.Ref)
				if f.cents > 0 && !f.Extra {
					count++
				}
				if f.cents <= 0 || f.Problem != "" {
					c.Status = checkReview
					if c.headline == "" {
						c.headline = fmt.Sprintf("Month tagged; review %s posting O%d", f.Date, f.Ref)
					}
				}
			} else if f.cents > 0 && !f.Extra {
				later = append(later, fmt.Sprintf("O%d: %s on %s", f.Ref, closeUSD(f.cents), f.Date))
				c.Refs = append(c.Refs, f.Ref)
				r.noteLateDay(f.Date)
			}
		}
		c.Detail = fmt.Sprintf("%d regular service expense(s) posted by cutoff", count)
		c.regularCharges = count
		if count != 1 {
			c.Status = checkNo
			if count == 0 && len(later) > 0 {
				c.Detail = fmt.Sprintf("Tagged for %s but outside cutoff (%s)", m, strings.Join(later, ", "))
			}
		}
		if draftable {
			r.missing = append(r.missing, m)
		}
		r.Checks = append(r.Checks, c)
	}
	if len(p.Refs) == 0 {
		rejectPayment("no operator payment or accrual evidence")
	}
	r.Checks = append(r.Checks, p)
	return r, nil
}

func (b *Books) billingReadinessForDates(ctx context.Context, d BillingDates, ai bool) (*billingReadiness, error) {
	s, _, txs, err := b.billingInputs(d, false)
	if err != nil {
		return nil, err
	}
	if !b.Config.hasBillingChecks() {
		return nil, fmt.Errorf("no billing checks configured")
	}
	return b.reviewReadiness(ctx, s, txs, ai)
}

func (b *Books) BillingCheckSummary(ctx context.Context, d BillingDates) (string, error) {
	r, err := b.billingReadinessForDates(ctx, d, false)
	if err != nil {
		return "", err
	}
	return r.summary(), nil
}

func (b *Books) BillingReadiness(ctx context.Context, d BillingDates, ai bool) (string, error) {
	r, err := b.billingReadinessForDates(ctx, d, ai)
	if err != nil {
		return "", err
	}
	return r.String() + "\n", nil
}
