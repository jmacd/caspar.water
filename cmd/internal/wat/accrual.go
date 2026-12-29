package wat

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type auditFinding struct {
	tx                              *journalTransaction
	location, date, subject, reason string
}

func (f auditFinding) heading() string {
	if f.tx == nil {
		return f.date + "  " + f.subject
	}
	return f.location + "  " + f.date + "  " + f.subject
}

func (f auditFinding) String() string {
	if f.tx == nil {
		return f.heading() + ": " + f.reason
	}
	return f.heading() + "\n  " + f.reason
}

type auditFindings []auditFinding

func (a auditFindings) Error() string {
	lines := make([]string, len(a))
	for i, f := range a {
		lines[i] = f.String()
	}
	slices.Sort(lines)
	return fmt.Sprintf("Accrual and receipt exceptions (%d)\n\n%s", len(a), strings.Join(lines, "\n\n"))
}

func tagValues(tags [][2]string, name string) []string {
	var values []string
	for _, tag := range tags {
		if tag[0] == name {
			values = append(values, tag[1])
		}
	}
	return values
}

func postingDate(tx journalTransaction, index int) string {
	if date := tx.Postings[index].Date; date != nil {
		return *date
	}
	return tx.Date
}

type monthlyCoverage map[string]map[string]bool

func (c Config) monthlyCoverage(txs []journalTransaction, span billingSpan) (monthlyCoverage, error) {
	covered := monthlyCoverage{}
	for _, account := range c.MonthlyExpenses {
		covered[account] = map[string]bool{}
	}
	if len(covered) == 0 {
		return covered, nil
	}
	for _, tx := range txs {
		for i, p := range tx.Postings {
			date := postingDate(tx, i)
			if date < span.first || date > span.last {
				continue
			}
			for account, months := range covered {
				if !accountOrChild(p.Account, account) {
					continue
				}
				n, err := billingPostingCents(p.Type, p.Amounts)
				if err != nil {
					return nil, fmt.Errorf("%s %s: %w", date, p.Account, err)
				}
				if n > 0 {
					months[date[:7]] = true
				}
			}
		}
	}
	return covered, nil
}

type payableMovement struct {
	date, account string
	finding       auditFinding
	cents         int64
}

func (b *Books) checkAccruals(txs []journalTransaction) error {
	var findings auditFindings
	checks := b.Config.AccrualChecks
	receipts := receiptReader{books: b}
	bankRows := make(map[string]string)
	statements := make(map[string]*Statement)
	var movements []payableMovement
	var span billingSpan
	for i, tx := range txs {
		entry := auditFinding{tx: &txs[i], location: b.transactionLocation(tx), date: tx.Date, subject: tx.payee()}
		report := func(reason string) {
			f := entry
			f.reason = reason
			findings = append(findings, f)
		}
		for _, problem := range receipts.check(tx) {
			report(problem)
		}
		for _, tag := range tx.Tags {
			switch tag[0] {
			case "reference", "source", "evidence", "receipt-sha256", "bank-row", "bank-description", "settles", "service-month", "operator-extra":
				report("retired annotation: " + tag[0] + "; review the original transaction")
			}
		}
		bank := bankReceipt(tx.receipts)
		if key := bank.key(); key != "" {
			if prior := bankRows[key]; prior != "" {
				report("bank row already recorded at " + prior)
			}
			bankRows[key] = entry.heading()
			if err := b.verifyBankRow(tx, bank, statements); err != nil {
				report(err.Error())
			}
		}
		var withdrawal, prepaid, payable, newDebt bool
		var expenses []string
		file := filepath.Base(b.transactionFile(tx))
		generated := file == syntheticJournal && transactionTag(tx, "recognition-source") != ""
		// These findings name only the tag, so one fix to the entry clears
		// every posting that carries it.
		annotated := make(map[string]bool)
		for n, p := range tx.Postings {
			date := postingDate(tx, n)
			if file != capitalJournal {
				if span.first == "" || date < span.first {
					span.first = date
				}
				span.last = max(span.last, date)
			}
			for _, tag := range p.Tags {
				if annotated[tag[0]] {
					continue
				}
				annotated[tag[0]] = true
				switch tag[0] {
				case "receipt", "memo", "approval":
					report(tag[0] + " belongs above the first posting, on the transaction")
				case "service-month", "settles", "operator-extra":
					report("retired posting annotation: " + tag[0] + "; use the effective expense date and account")
				}
			}
			cents, err := billingPostingCents(p.Type, p.Amounts)
			if err != nil {
				report(fmt.Sprintf("%s: %v", p.Account, err))
				continue
			}
			switch {
			case strings.HasPrefix(p.Account, "Bank:") && cents < 0:
				withdrawal = true
			case strings.HasPrefix(p.Account, "Expense:") && cents > 0:
				expenses = append(expenses, p.Account+"  $"+formatCents(cents))
			case cents > 0 && matchesAccountSelector(p.Account, checks.Prepayments):
				prepaid = true
			case cents != 0 && matchesAccountSelector(p.Account, checks.Payables):
				payable = true
				newDebt = newDebt || cents < 0
				movements = append(movements, payableMovement{date, p.Account, entry, cents})
			}
		}
		if withdrawal {
			for _, line := range expenses {
				report(line + ": direct bank expense; recognize the charge separately and clear the payable on payment")
			}
		}
		if generated {
			continue
		}
		missingSupport := len(tx.receipts) == 0 || (len(tx.receipts) == 1 && bank.row != 0)
		switch {
		case len(expenses) != 0 && missingSupport:
			report("missing expense evidence; attach the invoice or receipt")
		case prepaid && missingSupport:
			report("missing prepayment evidence; attach the invoice or receipt")
		case payable && (len(tx.receipts) == 0 || newDebt && missingSupport):
			report("missing payable evidence; attach the invoice or payment record")
		}
	}
	// Check the account at the end of each effective day, independently of
	// journal order or which invoices the payment was intended to cover.
	slices.SortStableFunc(movements, func(a, b payableMovement) int {
		if a.date != b.date {
			return strings.Compare(a.date, b.date)
		}
		return strings.Compare(a.account, b.account)
	})
	balances := map[string]int64{}
	for i, m := range movements {
		n, err := addBillingCents(balances[m.account], m.cents)
		if err != nil {
			return fmt.Errorf("%s: %w", m.finding.heading(), err)
		}
		balances[m.account] = n
		if n > 0 && (i+1 == len(movements) || movements[i+1].account != m.account || movements[i+1].date != m.date) {
			m.finding.reason = fmt.Sprintf("%s: payments exceed accrued balance by $%s on %s", m.account, formatCents(n), m.date)
			findings = append(findings, m.finding)
		}
	}
	// Do not require charges in an unfinished calendar month or in future
	// months that only exist because a policy was amortized in advance.
	current := time.Now().Format("2006-01")
	span.last = min(span.last, current+"-01")
	if span.valid() && len(b.Config.MonthlyExpenses) != 0 {
		coverage, err := b.Config.monthlyCoverage(txs, span)
		if err != nil {
			return err
		}
		accounts := slices.Sorted(maps.Keys(coverage))
		for _, month := range monthsInSpan(span) {
			if month >= current {
				break
			}
			for _, account := range accounts {
				if !coverage[account][month] {
					findings = append(findings, auditFinding{date: month, subject: account, reason: "missing monthly expense"})
				}
			}
		}
	}
	if len(findings) > 0 {
		slices.SortStableFunc(findings, func(a, b auditFinding) int { return strings.Compare(a.date, b.date) })
		return findings
	}
	return nil
}

func (b *Books) verifyBankRow(tx journalTransaction, link receipt, cache map[string]*Statement) error {
	s := cache[link.path]
	if s == nil {
		var err error
		s, err = b.statementAt(link.path, link.hash)
		if err != nil {
			return err
		}
		cache[link.path] = s
	}
	if link.row > len(s.Rows) {
		return fmt.Errorf("invalid statement receipt: %s", link)
	}
	source := statementDraft{statement: s, index: link.row - 1, bankAccount: s.BankAccount}
	return source.checkRow(tx)
}
