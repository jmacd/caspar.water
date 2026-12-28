package wat2

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

func (r historyReview) evidence() string {
	if r.PDF != "" {
		return sourcePath(r.PDF)
	}
	return r.Paper
}

func (e historyEntry) inMonth(month string, r historyReview) bool {
	if strings.HasPrefix(e.Date, month) || r.Month == month {
		return true
	}
	for _, p := range e.Postings {
		if strings.HasPrefix(p.Date, month) || p.ServiceMonth == month {
			return true
		}
	}
	return false
}

func (e historyEntry) status(r historyReview) string {
	var flags []string
	if r.evidence() == "" && e.Source == "" && e.BankRow == "" {
		flags = append(flags, "Find evidence")
	}
	bankOnly := r.evidence() == "" && e.BankRow != ""
	for _, p := range e.Postings {
		if !strings.HasPrefix(p.Account, "Expense:") {
			continue
		}
		if bankOnly {
			flags = append(flags, "Find expense evidence")
			bankOnly = false
		}
		switch {
		case r.Month != "" && !strings.HasPrefix(p.Date, r.Month):
			flags = append(flags, "Accrued "+r.Month)
		case r.Month != "":
			continue
		case p.ServiceMonth != "" && !strings.HasPrefix(p.Date, p.ServiceMonth):
			flags = append(flags, "Review accrual for "+p.ServiceMonth)
		case p.ServiceMonth == "" && p.Date == e.Date:
			flags = append(flags, "Check service month")
		default:
			continue
		}
		break
	}
	return strings.Join(flags, " | ")
}

func (b *Books) historyMonth(out *strings.Builder, month string, all bool) {
	if len(b.entries) == 0 {
		return
	}
	var rows strings.Builder
	count, unchanged := 0, 0
	for _, e := range b.entries {
		r := b.history.Reviews[e.key()]
		if !e.inMonth(month, r) {
			continue
		}
		count++
		status := e.status(r)
		if status == "" {
			unchanged++
			if !all {
				continue
			}
			status = "Unchanged"
		}
		fmt.Fprintf(&rows, "%s  %s  %s  %s\n", e.key(), e.Date, e.Description, status)
		for _, p := range e.Postings {
			if strings.HasPrefix(p.Account, "Expense:") {
				fmt.Fprintf(&rows, "  %s  $%s\n", p.Account, wat.FormatCents(p.Cents))
			}
		}
	}
	fmt.Fprintf(out, "%s | Staged history: %d entries, %d unchanged (use --all to list)\n", month, count, unchanged)
	out.WriteString(rows.String())
}

// Preserve the paid entry verbatim. Accrue the cost at the service month
// end, then reverse only the expense against 231 on the payment date.
func (b *Books) adjustment(e historyEntry, r historyReview) (string, error) {
	if r.PDF != "" {
		if !documentHash.MatchString(r.PDF) || r.Paper != "" {
			return "", errors.New("expected one original PDF or paper locator")
		}
		for _, i := range b.invoices {
			if i.Document == r.PDF && i.posted {
				return "", fmt.Errorf("PDF already backs posted invoice %s; reconcile it separately", i.ID)
			}
		}
	}
	if !cleanText(r.Paper) || strings.Contains(r.Paper, ",") {
		return "", errors.New("use a single-line paper locator without journal delimiters")
	}
	if r.Month == "" {
		return "", nil
	}
	start, err := time.Parse("2006-01", r.Month)
	if err != nil || start.Year() == 0 {
		return "", errors.New("use --service-month YYYY-MM")
	}
	evidence := r.evidence()
	if evidence == "" && e.BankRow == "" {
		evidence = e.Source
	}
	if evidence == "" || !cleanText(evidence) {
		return "", errors.New("link the supporting PDF or paper record before confirming the service month")
	}
	var expenses []wat.SourcePosting
	for _, p := range e.Postings {
		if !strings.HasPrefix(p.Account, "Expense:") {
			continue
		}
		if p.ServiceMonth != "" && p.ServiceMonth != r.Month {
			return "", fmt.Errorf("existing service month %s conflicts with %s; review the original", p.ServiceMonth, r.Month)
		}
		if p.Date != e.Date && !strings.HasPrefix(p.Date, r.Month) {
			return "", fmt.Errorf("posting already has effective date %s; review separately", p.Date)
		}
		expenses = append(expenses, p)
	}
	if len(expenses) == 0 {
		return "", errors.New("no expense posting to recognize")
	}
	if r.Month == e.Date[:7] {
		return "", nil
	}
	if r.Month > e.Date[:7] {
		return "", errors.New("payment before service needs prepaid review")
	}
	if r.Payable != b.chart.Payable {
		return "", errors.New("reviewed payable differs from chart.yaml; review the account change before reconstructing")
	}
	if len(e.Postings) != len(expenses)+1 {
		return "", errors.New("review mixed payments separately")
	}
	var paid, total int64
	for _, p := range e.Postings {
		if p.Date != e.Date {
			return "", errors.New("entry already has effective posting dates; review separately")
		}
		switch p.Account {
		case b.chart.Operator, b.chart.Testing, b.chart.Chlorine:
			if p.Cents <= 0 {
				return "", errors.New("only positive treatment expenses can be accrued here")
			}
			total, err = add(total, p.Cents)
			if err != nil {
				return "", err
			}
		default:
			if p.Cents >= 0 || !(strings.HasPrefix(p.Account, "Bank:131.") ||
				strings.HasPrefix(p.Account, "Asset:131.") || strings.HasPrefix(p.Account, "Equity:218.")) {
				return "", fmt.Errorf("review %s separately; expected a direct bank or owner payment for treatment", p.Account)
			}
			paid = p.Cents
		}
	}
	if total == 0 || paid != -total {
		return "", errors.New("expense debits must equal the single payment")
	}
	var out strings.Builder
	for _, leg := range []struct {
		date, role string
		sign       int64
	}{
		{start.AddDate(0, 1, -1).Format(time.DateOnly), "accrue", 1},
		{e.Date, "reverse", -1},
	} {
		fmt.Fprintf(&out, "\n%s %s\n    ; id: %s-%s\n    ; history-entry: %s\n    ; source: %s\n",
			leg.date, e.Description, leg.role, e.key(), e.key(), evidence)
		for _, p := range expenses {
			fmt.Fprintf(&out, "    %s  $%s\n", p.Account, wat.FormatCents(leg.sign*p.Cents))
		}
		fmt.Fprintf(&out, "    %s  $%s\n", r.Payable, wat.FormatCents(leg.sign*paid))
	}
	return out.String(), nil
}

func (b *Books) historyText(e historyEntry, r historyReview) (string, error) {
	adjustment, err := b.adjustment(e, r)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "; %s  %s:%d  %q\n", e.key(), historyPath(e.hash), e.Line, b.history.Sources[e.hash])
	if r.evidence() != "" {
		fmt.Fprintln(&out, "; Evidence:", r.evidence())
	}
	if r.Month != "" {
		fmt.Fprintln(&out, "; Reviewed service month:", r.Month)
	}
	out.WriteString(e.Text)
	out.WriteString("\n" + adjustment + "\n")
	return out.String(), nil
}

func (b *Books) HistoryJournal() (string, error) {
	if len(b.entries) == 0 {
		return "", errors.New("no historical journals staged")
	}
	var out strings.Builder
	out.WriteString("; Historical reconstruction only. Excludes the separate Wat v2 invoice books.\n\n")
	for _, e := range b.entries {
		text, err := b.historyText(e, b.history.Reviews[e.key()])
		if err != nil {
			return "", fmt.Errorf("%s: %w", e.key(), err)
		}
		out.WriteString(text)
	}
	if _, err := runHledger(out.String(), "check"); err != nil {
		return "", err
	}
	return out.String(), nil
}

type HistoryOptions struct {
	PDF, Paper, Month string
	Apply             bool
}

func (b *Books) ReviewHistory(key string, opt HistoryOptions) (string, error) {
	var e historyEntry
	for _, item := range b.entries {
		if item.key() == key {
			e = item
			break
		}
	}
	if e.hash == "" {
		return "", fmt.Errorf("unknown history entry %q", key)
	}
	r := b.history.Reviews[key]
	if opt.PDF == "" && opt.Paper == "" && opt.Month == "" {
		if opt.Apply {
			return "", errors.New("specify evidence or a service month to apply")
		}
		return b.historyText(e, r)
	}
	var doc Document
	var data []byte
	if opt.PDF != "" {
		if opt.Paper != "" {
			return "", errors.New("choose --pdf or --paper")
		}
		var err error
		doc, data, err = b.document(opt.PDF)
		if err != nil {
			return "", err
		}
		if doc.Journal {
			return "", errors.New("--pdf requires an invoice or receipt PDF")
		}
		r.PDF, r.Paper = doc.Hash, ""
	} else if opt.Paper != "" {
		r.Paper, r.PDF = opt.Paper, ""
	}
	if opt.Month != "" {
		r.Month = opt.Month
		r.Payable = ""
		if r.Month < e.Date[:7] {
			r.Payable = b.chart.Payable
		}
	}
	text, err := b.historyText(e, r)
	if err != nil {
		return "", err
	}
	candidate := *b
	candidate.history.Reviews = maps.Clone(b.history.Reviews)
	candidate.history.Reviews[key] = r
	if _, err := candidate.HistoryJournal(); err != nil {
		return "", err
	}
	if !opt.Apply {
		return "PREVIEW ONLY - staged history\n" + text + "Use --apply to save this review.\n", nil
	}
	if b.history.Reviews[key] == r {
		return "Already reviewed. No changes.\n", nil
	}
	if err := b.saveHistory(candidate.history, doc, data); err != nil {
		return "", err
	}
	return "Saved historical review. Original entry and live invoice books unchanged.\n" + text, nil
}
