package wat

import (
	"context"
	"fmt"
	"regexp"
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
	if !validPayeeName(o.Payee) || !validRegistryText(o.Coverage) || !validRegistryText(o.Settlement) || o.FollowupDays < 0 || o.FollowupDays > 366 {
		return fmt.Errorf("billing_checks.operator requires a payee, single-line coverage and settlement conditions, and followup_days between 0 and 366")
	}
	if !strings.HasPrefix(o.Expense, "Expense:") || !slices.Contains(c.BillableExpenses, o.Expense) || !strings.HasPrefix(o.Payable, "Liability:") || !slices.Contains(c.Accounts, o.Payable) {
		return fmt.Errorf("billing_checks.operator: expected a declared billable expense and payable liability")
	}
	if o.OwnerPaid != "" && (!strings.HasPrefix(o.OwnerPaid, "Equity:") || !slices.Contains(c.Accounts, o.OwnerPaid)) {
		return fmt.Errorf("billing_checks.operator.owner_paid must name a declared equity account")
	}
	return nil
}

type readinessCheck struct {
	Key, Month, Condition, Status, Detail string
	Refs                                  []int `json:",omitempty"`
	Operator                              bool  `json:"-"`
}
type operatorFact struct {
	Ref                                             int
	Transaction                                     int // local evidence group, not a check number
	Date, Month, Description, Account, Amount, Flow string
	Funding                                         string `json:",omitempty"`
	Problem                                         string `json:",omitempty"`
	Extra                                           bool   `json:",omitempty"`
	cents                                           int64
}
type billingReadiness struct {
	span       billingSpan
	Checks     []readinessCheck
	Facts      []operatorFact
	aiPending  bool
	missing    []string
	followup   string
	cachePath  string
	cacheState fileState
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
func (r *billingReadiness) String() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Ready to bill? %s through %s\n", r.span.first, r.span.last)
	for _, c := range r.Checks {
		fmt.Fprintf(&out, "%s | ", c.Status)
		if c.Month != "" {
			fmt.Fprintf(&out, "%s | ", c.Month)
		}
		fmt.Fprintf(&out, "%s: %s", c.Condition, c.Detail)
		for _, id := range c.Refs {
			fmt.Fprintf(&out, " [O%d]", id)
		}
		out.WriteByte('\n')
	}
	if r.aiPending {
		out.WriteString("AI operator review not run for this evidence. Use A or billing checks --ai.\n")
	}
	if len(r.Facts) > 0 {
		fmt.Fprintf(&out, "\nOperator evidence (follow-up through %s; later postings are not part of the bill):\n", r.followup)
	}
	for _, f := range r.Facts {
		fmt.Fprintf(&out, "O%d  %s  %s  %s  %s  %s", f.Ref, f.Date, f.Amount, f.Account, f.Flow, f.Description)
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

var namedServiceMonth = regexp.MustCompile(`(?i)\b(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\.?\s+['’]?([0-9]{4}|[0-9]{2})\b`)
var isoServiceMonth = regexp.MustCompile(`\b[0-9]{4}-(?:0[1-9]|1[0-2])\b`)
var monthWord = regexp.MustCompile(`(?i)\b(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\b`)

// Dates of checks are not service months. Prefer a posting-specific tag or memo.
func serviceMonth(tags [][2]string, txTags [][2]string, comment, memo string, mixed bool) string {
	sets := [][][2]string{tags}
	if !mixed {
		sets = append(sets, txTags)
	}
	for _, set := range sets {
		if len(set) == 0 {
			continue
		}
		var tagged []string
		for _, t := range set {
			if t[0] == "service-month" {
				tagged = append(tagged, t[1])
			}
		}
		if len(tagged) > 0 {
			if len(tagged) != 1 {
				return ""
			}
			if _, err := parseBillingMonth(tagged[0]); err != nil {
				return ""
			}
			return tagged[0]
		}
	}
	find := func(text string) string {
		months := map[string]bool{}
		for _, pos := range isoServiceMonth.FindAllStringIndex(text, -1) {
			if strings.HasPrefix(text[pos[1]:], "-") {
				continue
			} // a full payment date is not a service-month label
			months[text[pos[0]:pos[1]]] = true
		}
		named := namedServiceMonth.FindAllStringSubmatch(text, -1)
		if len(named) != len(monthWord.FindAllString(text, -1)) {
			return ""
		} // "April and May 2022" is ambiguous
		for _, v := range named {
			m, _ := time.Parse("Jan", strings.ToUpper(v[1][:1])+strings.ToLower(v[1][1:3]))
			y := v[2]
			if len(y) == 2 {
				y = "20" + y
			}
			months[fmt.Sprintf("%s-%02d", y, m.Month())] = true
		}
		if len(months) == 1 {
			for m := range months {
				return m
			}
		}
		return ""
	}
	if m := find(comment); m != "" {
		return m
	}
	if mixed {
		return ""
	}
	return find(memo)
}

func (b *Books) operatorFacts(txs []journalTransaction, s billingSpan, o OperatorCheck) ([]operatorFact, error) {
	var facts []operatorFact
	last := billingDay(s.last, o.FollowupDays)
	statements := map[string]*Statement{}
	for ti, tx := range txs {
		if tx.Date < s.first || tx.Date > last {
			// billingTotals uses effective posting dates. Don't let a dated
			// operator posting enter this pool without appearing in the checks.
			for _, p := range tx.Postings {
				if (p.Account == o.Expense || p.Account == o.Payable) && p.Date != nil && *p.Date >= s.first && *p.Date <= last {
					facts = append(facts, operatorFact{Transaction: ti + 1, Date: *p.Date, Account: p.Account, Flow: "invalid", Problem: "operator posting has an effective date inside this period but a transaction date outside it"})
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
		bankCredits, ownerCredits, payableCredits, otherCredits, debits, components := 0, 0, 0, 0, 0, 0
		accountPostings := 0
		problem := ""
		var credits []string
		for i, p := range tx.Postings {
			n, err := usdAmountsCents(p.Amounts)
			if err != nil {
				return nil, fmt.Errorf("operator evidence %s: %w", tx.Date, err)
			}
			net[i] = n
			if p.Account == o.Expense || p.Account == o.Payable {
				accountPostings++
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
				case p.Account == o.OwnerPaid:
					ownerCredits++
				default:
					if _, ok := b.Config.bankAccount(p.Account); ok {
						bankCredits++
					} else {
						otherCredits++
					}
				}
			} else if n > 0 {
				if _, bank := b.Config.bankAccount(p.Account); bank {
					problem = "operator payment also debits a bank account; review the transfer"
				}
				debits++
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
			case payableCredits == 1 && debits == 1:
				funding = "payable"
			}
		}
		appendFact := func(f operatorFact) {
			f.Transaction = ti + 1
			f.Funding = strings.Join(credits, ", ")
			facts = append(facts, f)
		}
		for i, p := range tx.Postings {
			if p.Account != o.Expense && p.Account != o.Payable {
				continue
			}
			if p.Account == o.Payable && net[i] < 0 && components > 0 {
				continue
			} // described by the expense/accrual
			f := operatorFact{Date: tx.Date, Month: serviceMonth(p.Tags, tx.Tags, p.Comment, memo, components > 1), Description: strings.Join(strings.Fields(memo+" "+p.Comment), " "), Account: p.Account, Amount: formatCents(net[i]), cents: net[i], Problem: problem}
			for _, tag := range p.Tags {
				if tag[0] == "operator-extra" && tag[1] == "yes" {
					f.Extra = true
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
			}
			if f.Problem != "" {
				f.Flow = "invalid"
			}
			appendFact(f)
		}
		if accountPostings == 0 && isOperator {
			appendFact(operatorFact{Date: tx.Date, Month: serviceMonth(nil, tx.Tags, "", memo, false), Description: memo, Flow: "unclassified", Problem: "operator transaction has no identified service charge or payable clearing"})
		}
	}
	return facts, nil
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
		for _, tx := range txs {
			for _, p := range tx.Postings {
				if p.Account != rule.Expense {
					continue
				}
				date := tx.Date
				if p.Date != nil {
					date = *p.Date
				}
				if date < s.first || date > s.last {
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
				found[date[:7]] = append(found[date[:7]], date+" "+closeUSD(n))
				if n <= 0 || !paired || p.Type != "RegularPosting" {
					uncertain[date[:7]] = true
				}
			}
		}
		for _, m := range months {
			c := readinessCheck{Month: m, Condition: rule.Expense, Status: checkYes, Detail: strings.Join(found[m], ", ")}
			if len(found[m]) == 0 {
				c.Status, c.Detail = checkNo, "No posted monthly expense"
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
	// A payment inside the cycle can clear a previous month's accrual. Bring
	// in that month's evidence, but never its expense as current coverage.
	carry := map[string]bool{}
	earliest := months[0]
	for _, f := range facts {
		if f.Date <= s.last && f.Month != "" && f.Month < months[0] {
			carry[f.Month] = true
			earliest = min(earliest, f.Month)
		}
	}
	if len(carry) > 0 {
		priorRule := o
		priorRule.FollowupDays = 0
		prior, err := b.operatorFacts(txs, billingSpan{earliest + "-01", billingDay(s.first, -1)}, priorRule)
		if err != nil {
			return nil, err
		}
		prior = slices.DeleteFunc(prior, func(f operatorFact) bool { return !carry[f.Month] })
		facts = append(prior, facts...)
	}
	slices.SortStableFunc(facts, func(a, b operatorFact) int { return strings.Compare(a.Date, b.Date) })
	for i := range facts {
		facts[i].Ref = i + 1
	}
	r.Facts = facts
	unknown := false
	for _, f := range facts {
		if f.Month == "" {
			unknown = true
			detail := "Month unclear; add service-month: YYYY-MM to the posting"
			if f.Problem != "" {
				detail = f.Problem + "; " + detail
			}
			r.Checks = append(r.Checks, readinessCheck{Condition: "Operator service month", Status: checkReview, Detail: detail, Refs: []int{f.Ref}})
		} else if f.Month > months[len(months)-1] && f.Date <= s.last {
			r.Checks = append(r.Checks, readinessCheck{Condition: "Operator service month", Status: checkReview, Detail: "Posting for future service inside this bill", Refs: []int{f.Ref}})
		}
	}
	carryMonths := make([]string, 0, len(carry))
	for m := range carry {
		carryMonths = append(carryMonths, m)
	}
	slices.Sort(carryMonths)
	for _, m := range append(carryMonths, months...) {
		c := readinessCheck{Key: m + "/coverage", Month: m, Condition: "Operator coverage", Status: checkYes, Operator: true}
		p := readinessCheck{Key: m + "/settlement", Month: m, Condition: "Operator payment or open accrual", Status: checkYes, Operator: true}
		count := 0
		draftable := !unknown && !carry[m]
		var payable, atCutoff int64
		for _, f := range facts {
			if f.Month != m || carry[m] && f.Date > s.last {
				continue
			}
			p.Refs = append(p.Refs, f.Ref)
			// A later payment already debiting the payable is not itself an
			// expense. It can support a reviewed missing accrual at cutoff.
			if f.Date <= s.last || f.Problem != "" || !strings.HasPrefix(f.Flow, "cleared by ") {
				draftable = false
			}
			if f.Problem != "" {
				p.Status = checkNo
				p.Detail += f.Problem + "; "
			}
			if f.Account == o.Expense {
				if carry[m] && f.Date >= s.first {
					p.Status = checkNo
					p.Detail += "earlier service expensed in this cycle instead of clearing a payable; "
				}
				if f.Date <= s.last {
					c.Refs = append(c.Refs, f.Ref)
					if f.cents > 0 && !f.Extra {
						count++
					}
					if f.cents <= 0 || f.Problem != "" {
						c.Status = checkReview
					}
				} else {
					p.Status = checkNo
					p.Detail += "expense posted after cutoff, not a payable clearing; "
				}
			}
			switch f.Flow {
			case "accrued":
				payable, err = addBillingCents(payable, f.cents)
			case "cleared by bank", "cleared by owner":
				payable, err = addBillingCents(payable, -f.cents)
			}
			if err != nil {
				return nil, err
			}
			if payable < 0 {
				p.Status = checkNo
				p.Detail += "clearing exceeds this month's accrual; "
			}
			if f.Date <= s.last {
				atCutoff = payable
			}
		}
		c.Detail = fmt.Sprintf("%d regular service expense(s) posted by cutoff", count)
		if count != 1 {
			c.Status = checkNo
		}
		if draftable {
			r.missing = append(r.missing, m)
		}
		if len(p.Refs) == 0 {
			p.Status, p.Detail = checkNo, "No settlement or accrual evidence"
		} else if atCutoff > 0 {
			p.Detail += fmt.Sprintf("Open at cutoff: %s; after recorded follow-up: %s", closeUSD(atCutoff), closeUSD(payable))
		} else if p.Detail == "" {
			p.Detail = "Paid directly or payable cleared"
		}
		if carry[m] {
			p.Condition = "Prior service / payment in this cycle"
			r.Checks = append(r.Checks, p)
		} else {
			r.Checks = append(r.Checks, c, p)
		}
	}
	return r, nil
}

func (b *Books) BillingReadiness(ctx context.Context, d BillingDates, ai bool) (string, error) {
	s, _, txs, err := b.billingInputs(d, false)
	if err != nil {
		return "", err
	}
	if !b.Config.hasBillingChecks() {
		return "", fmt.Errorf("no billing checks configured")
	}
	r, err := b.reviewReadiness(ctx, s, txs, ai)
	if err != nil {
		return "", err
	}
	return r.String() + "\n", nil
}
