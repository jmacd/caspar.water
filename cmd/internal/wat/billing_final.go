package wat

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// A binding assessment covers one service, not a system-wide billing cutoff.
type finalAssessment struct {
	service Service
	span    billingSpan
	income  string
	cents   int64
	ref     string
}

func (f finalAssessment) evidence() string {
	return fmt.Sprintf("%s  %s  %s  %s  %s", f.span.key(), formatCents(f.cents), f.service.ReceivableAccount, f.income, f.ref)
}

type moveAllocation struct {
	final            finalAssessment
	days, total      int64
	normal, variance int64
}

func (p *billingClosePlan) hasMoves() bool {
	return slices.ContainsFunc(p.shares, func(s billShare) bool { return s.move != nil })
}

func (s billingSpan) days() int64 {
	first, _ := time.Parse(time.DateOnly, s.first)
	last, _ := time.Parse(time.DateOnly, s.last)
	return (last.Unix()-first.Unix())/86400 + 1
}

func (s *billShare) assignServices(occupants []Service, period billingSpan, finals map[string]finalAssessment) error {
	slices.SortFunc(occupants, func(a, b Service) int { return strings.Compare(a.ServiceFrom, b.ServiceFrom) })
	first := occupants[0]
	if f, ok := finals[first.ID]; ok {
		if f.span.first != period.first || f.span.last > period.last {
			return fmt.Errorf("%s: binding assessment %s does not cover the start of %s", first.ID, f.span.key(), period.key())
		}
		s.move = &moveAllocation{final: f, days: f.span.days(), total: period.days()}
		if f.span.last == period.last {
			return nil
		}
		next := billingDay(f.span.last, 1)
		if len(occupants) != 2 || occupants[1].ServiceFrom != next ||
			(occupants[1].ServiceThrough != nil && *occupants[1].ServiceThrough < period.last) {
			return fmt.Errorf("%s: need one successor covering %s through %s; review occupancy or split the cutoff", s.key, next, period.last)
		}
		s.service = occupants[1]
		if _, ok := finals[s.service.ID]; ok {
			return fmt.Errorf("%s: multiple binding assessments; split the cutoff at %s", s.key, f.span.last)
		}
		return nil
	}
	if first.ServiceFrom > period.first || (first.ServiceThrough != nil && *first.ServiceThrough < period.last) {
		date := billingDay(first.ServiceFrom, -1)
		if first.ServiceFrom <= period.first {
			date = *first.ServiceThrough
		}
		return fmt.Errorf("%s changes service within this interval; split at the move (try --through %s), rather than billing the wrong occupant", s.key, date)
	}
	s.service = first
	return nil
}

func (m *moveAllocation) prorate(cents int64) error {
	parts := []billShare{{units: m.days}, {units: m.total - m.days}}
	distributeWeighted(cents, parts, m.total)
	m.normal = parts[0].cents
	var err error
	m.variance, err = addBillingCents(m.final.cents, -m.normal)
	return err
}

func (p BillingSettings) revenueFor(r *AccountRegistry, connection, class string) string {
	if r.BillingClasses != nil {
		return r.BillingClasses[class]
	}
	if override, ok := p.ConnectionIncome[connection]; ok {
		return override
	}
	return p.Revenue
}

func (b *Books) finalTerms(id string, spans []billingSpan) (finalAssessment, error) {
	var f finalAssessment
	if b.registry == nil || b.Config.Billing == nil {
		return f, fmt.Errorf("binding assessments require the account registry and billing settings in wat.yaml")
	}
	s, err := b.registry.Service(id)
	if err != nil {
		return f, err
	}
	if s.ServiceThrough == nil {
		return f, fmt.Errorf("%s: close service before recording a binding assessment", id)
	}
	c, err := b.registry.Connection(s.Connection)
	if err != nil {
		return f, err
	}
	p := b.Config.Billing
	if _, err := parseBillingMonth(p.BillFrom); err != nil {
		return f, fmt.Errorf("billing.bill_from: %w", err)
	}
	f.service, f.income = s, p.revenueFor(b.registry, c.ID, c.BillingClass)
	f.span = billingSpan{max(s.ServiceFrom, c.BillingStart, p.BillFrom+"-01"), *s.ServiceThrough}
	for _, prior := range spans {
		if prior.last < f.span.last {
			f.span.first = max(f.span.first, billingDay(prior.last, 1))
		}
	}
	if c.BillingStart == "" || !f.span.valid() || !strings.HasPrefix(f.income, "Income:") {
		return f, fmt.Errorf("%s: check billing enrollment, service dates and revenue account", id)
	}
	return f, nil
}

func (b *Books) ServiceFinalDraft(id, amount, reference string) (*Draft, string, error) {
	cents, err := ParseCents(amount)
	if err != nil || cents <= 0 {
		return nil, "", fmt.Errorf("enter a positive final charge in USD, excluding any previous balance")
	}
	if err := b.checkInputs(); err != nil {
		return nil, "", err
	}
	txs, err := b.transactions(b.Config.Journal)
	if err != nil {
		return nil, "", err
	}
	spans, finals, err := b.billingRecords(txs)
	if err != nil {
		return nil, "", err
	}
	if _, exists := finals[id]; exists {
		return nil, "", fmt.Errorf("%s already has a binding final assessment", id)
	}
	f, err := b.finalTerms(id, spans)
	if err != nil {
		return nil, "", err
	}
	if len(spans) > 0 && spans[len(spans)-1].last >= f.span.last {
		return nil, "", fmt.Errorf("%s: regular billing already covers %s", id, f.span.last)
	}
	draft, service, holder, err := b.serviceDraft(id, f.span.last, reference)
	if err != nil {
		return nil, "", err
	}
	draft.id = "final-assessment-" + id
	return previewServiceDraft(draft, Entry{
		Date: f.span.last, Payee: holder.Payee, Reference: reference,
		Description: "Binding final assessment " + id + " " + f.span.key(),
		comments:    []string{"final-assessment: " + id, "service-from: " + f.span.first, "service-through: " + f.span.last},
		Postings:    []Posting{{service.ReceivableAccount, formatCents(cents)}, {f.income, formatCents(-cents)}},
	})
}

func (b *Books) readFinal(tx journalTransaction, spans []billingSpan) (finalAssessment, error) {
	id := transactionTag(tx, "final-assessment")
	f, err := b.finalTerms(id, spans)
	if err != nil {
		return f, err
	}
	f.ref = transactionTag(tx, "reference")
	if len(tx.Tags) != 5 || transactionTag(tx, "id") != "final-assessment-"+id || !validRegistryText(f.ref) ||
		tx.Date != f.span.last || tx.Date2 != nil || transactionTag(tx, "service-from") != f.span.first ||
		transactionTag(tx, "service-through") != f.span.last {
		return f, fmt.Errorf("%s: invalid binding assessment evidence; expected coverage %s and an explicit reference", id, f.span.key())
	}
	if len(tx.Postings) != 2 || tx.Postings[0].Account != f.service.ReceivableAccount || tx.Postings[1].Account != f.income {
		return f, fmt.Errorf("%s: binding assessment must debit %s and credit %s", id, f.service.ReceivableAccount, f.income)
	}
	for i, p := range tx.Postings {
		n, err := billingPostingCents(p.Type, p.Amounts)
		if err != nil {
			return f, fmt.Errorf("%s: binding assessment: %w", id, err)
		}
		if p.Date != nil || p.Date2 != nil || (i == 0 && n <= 0) || (i == 1 && n != -f.cents) {
			return f, fmt.Errorf("%s: expected a positive balanced binding assessment on %s", id, f.span.last)
		}
		if i == 0 {
			f.cents = n
		}
	}
	return f, nil
}

func hasFinalAssessment(txs []journalTransaction) bool {
	for _, tx := range txs {
		for _, tag := range tx.Tags {
			if tag[0] == "final-assessment" || strings.HasPrefix(tag[0], "applied-final-") ||
				(tag[0] == "id" && strings.HasPrefix(tag[1], "final-assessment-")) {
				return true
			}
		}
	}
	return false
}

// Check both sides of the link: a removed final must not disappear silently
// from a closed interval, nor may a new one be backdated into it.
func (b *Books) billingRecords(txs []journalTransaction) ([]billingSpan, map[string]finalAssessment, error) {
	spans, err := appliedBillingSpans(txs, b.Config.EvidenceVersion)
	if err != nil {
		return nil, nil, err
	}
	finals, err := b.readFinals(txs, spans)
	return spans, finals, err
}

func (b *Books) readFinals(txs []journalTransaction, spans []billingSpan) (map[string]finalAssessment, error) {
	finals := map[string]finalAssessment{}
	used := map[string]string{}
	for _, tx := range txs {
		isFinal := false
		for _, tag := range tx.Tags {
			if tag[0] == "final-assessment" || (tag[0] == "id" && strings.HasPrefix(tag[1], "final-assessment-")) {
				isFinal = true
			}
			if id, ok := strings.CutPrefix(tag[0], "applied-final-"); ok {
				key := transactionTag(tx, "billing-close")
				if _, duplicate := used[id]; duplicate || key == "" || tag[1] == "" {
					return nil, fmt.Errorf("%s: invalid or duplicate applied final assessment", id)
				}
				used[id] = key + " " + tag[1]
			}
		}
		if !isFinal {
			continue
		}
		f, err := b.readFinal(tx, spans)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", tx.Date, err)
		}
		if _, exists := finals[f.service.ID]; exists {
			return nil, fmt.Errorf("%s: duplicate binding final assessment", f.service.ID)
		}
		finals[f.service.ID] = f
	}
	for id, f := range finals {
		for _, span := range spans {
			if span.last < f.span.last {
				continue
			}
			if span.first > f.span.first || used[id] != span.key()+" "+f.evidence() {
				return nil, fmt.Errorf("%s: binding final assessment for %s changed or missing at cutoff %s", id, f.span.key(), span.key())
			}
			for _, tx := range txs {
				if transactionTag(tx, "billing-period") == span.key() && f.service.touches(tx) {
					return nil, fmt.Errorf("%s: regular billing duplicates a binding final assessment", id)
				}
			}
			delete(used, id)
			break
		}
	}
	for id := range used {
		return nil, fmt.Errorf("%s: cutoff refers to a missing or misplaced binding final assessment", id)
	}
	return finals, nil
}
