package wat

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"math/big"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type BillingSettings struct {
	BillFrom         string            `yaml:"bill_from"`
	Revenue          string            `yaml:"revenue_account"`
	ConnectionIncome map[string]string `yaml:"revenue_by_connection,omitempty"`
}

type billingPolicy struct {
	BillingSettings `yaml:",inline"`
	Version         int      `yaml:"version"`
	Expenses        []string `yaml:"billable_expenses"`
	Review          []string `yaml:"review_accounts,omitempty"`
	Excluded        []string `yaml:"excluded_accounts,omitempty"`
	workspace       bool
}

type BillingOptions struct {
	Policy, MarginPercent, Output, Apply string
}

const billingShareCount = 14

type billingPolicySource struct {
	policy billingPolicy
	path   string
	state  fileState
}

func (b *Books) resolveBillingPolicy(override string, closing bool) (*billingPolicySource, error) {
	cfg := b.Config
	if override != "" {
		path, err := filepath.Abs(override)
		if err != nil {
			return nil, err
		}
		state, err := readNonsymlinkFileState(path, "billing policy")
		if err != nil {
			return nil, err
		}
		p, err := b.billingPolicy(state.data)
		if err != nil {
			return nil, err
		}
		return &billingPolicySource{p, path, state}, nil
	}
	if !closing && cfg.BillableExpenses == nil && cfg.Billing == nil {
		return nil, nil // Legacy, unclassified worksheet.
	}
	p := billingPolicy{Version: 1, Expenses: cfg.BillableExpenses, workspace: true}
	if cfg.Billing != nil {
		p.BillingSettings = *cfg.Billing
	}
	if closing && (len(p.Expenses) == 0 || p.BillFrom == "") {
		return nil, fmt.Errorf("to close, configure billable_expenses and billing.bill_from in wat.yaml, or pass --policy")
	}
	if err := b.validateBillingPolicy(p, closing); err != nil {
		return nil, fmt.Errorf("billing settings in %s: %w", cfg.configPath, err)
	}
	return &billingPolicySource{p, cfg.configPath, cfg.configState}, nil
}

func (b *Books) billingPolicy(data []byte) (billingPolicy, error) {
	var p billingPolicy
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&p); err != nil {
		return p, fmt.Errorf("billing policy: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return p, fmt.Errorf("billing policy must contain exactly one YAML document")
	}
	if p.Version != 1 || len(p.Expenses) == 0 {
		return p, fmt.Errorf("billing policy requires version 1 and nonempty billable_expenses")
	}
	return p, b.validateBillingPolicy(p, true)
}

func (b *Books) validateBillingPolicy(p billingPolicy, requireSettings bool) error {
	if requireSettings || p.BillFrom != "" {
		if _, err := parseBillingMonth(p.BillFrom); err != nil {
			return fmt.Errorf("bill_from: %w", err)
		}
	}
	configured := b.Config.postingAccounts()
	seen := map[string]string{}
	for _, list := range []struct {
		name     string
		accounts []string
	}{{"billable_expenses", p.Expenses}, {"review_accounts", p.Review}, {"excluded_accounts", p.Excluded}} {
		for _, account := range list.accounts {
			if prior, ok := seen[account]; ok {
				return fmt.Errorf("%s: %q already listed in %s", list.name, account, prior)
			}
			if !slices.Contains(configured, account) {
				return fmt.Errorf("%s: expected an exact configured posting account, got %q", list.name, account)
			}
			expense := strings.HasPrefix(account, "Expense:")
			if list.name == "billable_expenses" && !expense {
				return fmt.Errorf("billable_expenses requires an Expense account, got %q", account)
			}
			if !expense && !strings.HasPrefix(account, "Asset:") && !strings.HasPrefix(account, "Liability:") {
				return fmt.Errorf("%s: %q is not an expense, nonbank asset or liability", list.name, account)
			}
			if list.name == "review_accounts" && strings.HasPrefix(account, "Asset:3") {
				return fmt.Errorf("review_accounts: 3xx plant account %q is outside the billing worksheet", account)
			}
			seen[account] = list.name
		}
	}
	if b.registry != nil && b.registry.BillingClasses != nil {
		if p.Revenue != "" || len(p.ConnectionIncome) != 0 {
			return fmt.Errorf("registry billing_classes already define revenue; remove revenue_account and revenue_by_connection from the billing settings or policy")
		}
		return nil
	}
	validateRevenue := func(name string) error {
		a, ok := parsePostingAccount(name)
		if !ok || a.Category != "Income" {
			return fmt.Errorf("billing revenue must be a CPUC Income posting account: %q", name)
		}
		_, err := b.chart.resolve(a)
		return err
	}
	if requireSettings && p.Revenue == "" {
		return fmt.Errorf("no billing revenue defined: configure billing_classes in registry.yaml or supply a legacy revenue_account")
	}
	if p.Revenue != "" {
		if err := validateRevenue(p.Revenue); err != nil {
			return err
		}
	}
	for id, account := range p.ConnectionIncome {
		if b.registry == nil {
			return fmt.Errorf("revenue_by_connection requires the account registry")
		}
		c, err := b.registry.Connection(id)
		if err != nil || c.ID != id {
			return fmt.Errorf("unknown connection ID in revenue_by_connection: %q", id)
		}
		if err := validateRevenue(account); err != nil {
			return err
		}
	}
	return nil
}

type billShare struct {
	key, name, class, start, skip string
	service                       Service
	units, cents                  int64
}

type billingClosePlan struct {
	snapshot                     Draft
	span                         billingSpan
	journal, token               string
	shares                       []billShare
	cost, markup, pool, assessed int64
	marginBPS, earlyCost         int64
	earlyThrough                 string
	count, warnings              int
	expenses                     closeExpenseComparison
	readiness                    *billingReadiness
	dates                        BillingDates
	options                      BillingOptions
}

type closeExpense struct {
	account string
	cents   int64
}

type closeExpenseComparison struct {
	included, outside   []closeExpense
	posted, outsideCost int64
}

// Use the same signed account totals and effective dates as the assessment.
// A selected account may appear on both sides if the interval starts before bill_from.
func compareCloseExpenses(full, early, eligible map[string]billingRollforward, selected []string) (closeExpenseComparison, error) {
	var c closeExpenseComparison
	for _, name := range selected {
		c.included = append(c.included, closeExpense{name, eligible[name].movement})
	}
	for _, name := range slices.Sorted(maps.Keys(full)) {
		n := full[name].movement
		var err error
		if c.posted, err = addBillingCents(c.posted, n); err != nil {
			return c, err
		}
		if slices.Contains(selected, name) {
			prior, ok := early[name]
			if !ok {
				continue
			}
			n, name = prior.movement, name+" (before billing)"
		}
		c.outside = append(c.outside, closeExpense{name, n})
		if c.outsideCost, err = addBillingCents(c.outsideCost, n); err != nil {
			return c, err
		}
	}
	for _, side := range [][]closeExpense{c.included, c.outside} {
		slices.SortFunc(side, func(a, b closeExpense) int {
			return cmp.Or(cmp.Compare(b.cents, a.cents), strings.Compare(a.account, b.account))
		})
	}
	return c, nil
}

func billingShares(registry *AccountRegistry, period billingSpan) ([]billShare, error) {
	var result []billShare
	var billed int64
	for _, c := range registry.Connections {
		share := billShare{key: c.ID, name: c.Name, class: c.BillingClass, start: c.BillingStart}
		switch {
		case c.BillingStart == "":
			share.skip = "No billing start"
		case c.BillingStart > period.last:
			share.skip = "Starts after cutoff"
		default:
			// The first share is not prorated. Check responsibility only from
			// enrollment onward; an earlier occupant does not owe this charge.
			first := max(period.first, c.BillingStart)
			for _, s := range registry.Services {
				if s.Connection != c.ID || s.ServiceFrom > period.last || (s.ServiceThrough != nil && *s.ServiceThrough < first) {
					continue
				}
				if s.ServiceFrom > first || (s.ServiceThrough != nil && *s.ServiceThrough < period.last) {
					date := billingDay(s.ServiceFrom, -1)
					if s.ServiceFrom <= first {
						date = *s.ServiceThrough
					}
					return nil, fmt.Errorf("%s changes service within this interval; split at the move (try --through %s), rather than billing the wrong occupant", c.ID, date)
				}
				share.service = s
				share.units = 1
				billed++
				break // validated registry service periods do not overlap
			}
			if share.service.ID == "" {
				share.skip = "No active service"
			}
		}
		result = append(result, share)
	}
	if billed > billingShareCount {
		return nil, fmt.Errorf("%d eligible connections exceed the fixed %d billing shares at %s; check the connection billing start dates and services", billed, billingShareCount, period.last)
	}
	if billed < billingShareCount {
		result = append(result, billShare{key: "unbilled", units: billingShareCount - billed})
	}
	slices.SortFunc(result, func(a, b billShare) int { return strings.Compare(a.key, b.key) })
	return result, nil
}

func billingMarkup(cost, basisPoints int64) (int64, error) {
	// Round once on the monthly pool, half away from zero. Never use floats for money.
	product := new(big.Int).Mul(big.NewInt(cost), big.NewInt(basisPoints))
	product.Abs(product).Add(product, big.NewInt(5000)).Quo(product, big.NewInt(10000))
	if !product.IsInt64() {
		return 0, fmt.Errorf("billing markup exceeds supported USD range")
	}
	markup := product.Int64()
	if cost < 0 {
		markup = -markup
	}
	return markup, nil
}

func distributeBilling(total int64, shares []billShare) {
	magnitude := new(big.Int).Abs(big.NewInt(total))
	type remainder struct {
		index int
		value int64
	}
	var remainders []remainder
	left := magnitude.Int64()
	for i, s := range shares {
		product := new(big.Int).Mul(magnitude, big.NewInt(s.units))
		rem := new(big.Int)
		product.QuoRem(product, big.NewInt(billingShareCount), rem)
		shares[i].cents = product.Int64()
		left -= shares[i].cents
		if rem.Sign() > 0 {
			remainders = append(remainders, remainder{i, rem.Int64()})
		}
	}
	// Shares arrive in ID order, so equal remainders have a stable tiebreaker.
	slices.SortStableFunc(remainders, func(a, b remainder) int {
		return cmp.Compare(b.value, a.value)
	})
	for _, r := range remainders[:int(left)] {
		shares[r.index].cents++
	}
	if total < 0 {
		for i := range shares {
			shares[i].cents = -shares[i].cents
		}
	}
}

func (p *billingClosePlan) billedShares() int {
	var n int
	for _, s := range p.shares {
		if s.service.ID != "" {
			n++
		}
	}
	return n
}

func (p billingPolicy) cost(expenses map[string]billingRollforward) (int64, error) {
	var cost int64
	for _, a := range p.Expenses {
		var err error
		if cost, err = addBillingCents(cost, expenses[a].movement); err != nil {
			return 0, err
		}
	}
	return cost, nil
}

func (plan *billingClosePlan) buildJournal(txs []journalTransaction, policy billingPolicy, opt BillingOptions, digest [32]byte) (string, error) {
	b, s := plan.snapshot.books, plan.span
	bps, err := ParseCents(opt.MarginPercent) // percent with two decimal places = basis points
	if err != nil || bps < 0 {
		return "", fmt.Errorf("margin-percent must be a nonnegative percentage with at most two decimal places")
	}
	plan.marginBPS = bps
	m, err := billingTotals(s, txs)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("; Water-service assessments. Not an issued invoice or a bank receipt.\n")
	fmt.Fprintf(&out, "; Policy SHA256: %x; bill from: %s\n", digest, policy.BillFrom)
	warnings, err := priorBillingWarnings(txs, b.Config.EvidenceVersion)
	if err != nil {
		return "", err
	}
	out.WriteString(warnings)
	list, err := m.listing(&policy)
	if err != nil {
		return "", err
	}
	out.WriteString(list.journalText())
	plan.warnings = strings.Count(warnings, "; WARNING:")
	for _, row := range list.balances {
		if row.debitLiability() {
			plan.warnings++
		}
	}
	billFrom := policy.BillFrom + "-01"
	var basis string
	if b.Config.EvidenceVersion == 2 {
		basis, err = renderExpenseEvidence(m)
		if err != nil {
			return "", err
		}
	} else {
		basis = fmt.Sprintf("    ; billing-expenses: %s\n", m.expenseDigest())
	}
	marker := func(count int) string {
		return fmt.Sprintf("\n%s Journal | Billing cutoff %s\n    ; id: billing-close-%s\n    ; billing-close: %s\n    ; billing-count: %d\n%s", s.last, s.key(), s.key(), s.key(), count, basis)
	}
	allExpenses, eligible := m.expenses, m.expenses
	var earlyExpenses map[string]billingRollforward
	if s.first < billFrom {
		early, err := billingTotals(billingSpan{s.first, min(s.last, billingDay(billFrom, -1))}, txs)
		if err != nil {
			return "", err
		}
		cost, err := policy.cost(early.expenses)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "; Before billing began (%s). Unassigned cost: %s; no markup or carry-forward.\n", early.key(), formatCents(cost))
		plan.earlyThrough, plan.earlyCost = early.last, cost
		earlyExpenses = early.expenses
		if s.last >= billFrom {
			m, err = billingTotals(billingSpan{billFrom, s.last}, txs)
			if err != nil {
				return "", err
			}
			eligible = m.expenses
			fmt.Fprintf(&out, "; Allocation covers %s only.\n", m.key())
		} else {
			eligible = nil
		}
	}
	plan.expenses, err = compareCloseExpenses(allExpenses, earlyExpenses, eligible, policy.Expenses)
	if err != nil {
		return "", err
	}
	if s.last < billFrom {
		return out.String() + marker(0), nil
	}
	cost, err := policy.cost(m.expenses)
	if err != nil {
		return "", err
	}
	shares, err := billingShares(b.registry, m.billingSpan)
	if err != nil {
		return "", err
	}
	markup, err := billingMarkup(cost, bps)
	if err != nil {
		return "", err
	}
	total, err := addBillingCents(cost, markup)
	if err != nil {
		return "", err
	}
	distributeBilling(total, shares)
	plan.shares = shares
	fmt.Fprintf(&out, "; Billable cost: %s; markup at %s%%: %s; pool: %s\n",
		formatCents(cost), formatCents(bps), formatCents(markup), formatCents(total))
	n := plan.billedShares()
	fmt.Fprintf(&out, "; Fixed shares: %d = %d billed + %d unbilled (by connection billing start through %s)\n", billingShareCount, n, billingShareCount-n, m.last)
	if n == 0 {
		out.WriteString("; WARNING: No eligible connections. Check billing start dates and services before recording this cutoff.\n")
		plan.warnings++
	}
	accounts, err := b.Accounts()
	if err != nil {
		return "", err
	}
	var entries strings.Builder
	decls := map[string]bool{}
	var billed int64
	count := 0
	coverageKey := s.key()
	for _, share := range shares {
		s := share.service
		label := s.ID
		if label == "" {
			label = "unassigned"
		}
		fmt.Fprintf(&out, ";   %s %s shares=%d  %s", share.key, label, share.units, formatCents(share.cents))
		if share.start != "" {
			fmt.Fprintf(&out, "  billing_start=%s", share.start)
		}
		if share.skip != "" {
			fmt.Fprintf(&out, "  %s", share.skip)
		}
		if share.class != "" {
			fmt.Fprintf(&out, "  class=%s", share.class)
		}
		out.WriteByte('\n')
		if s.ID == "" || share.cents == 0 {
			continue
		}
		income := policy.Revenue
		if b.registry.BillingClasses != nil {
			income = b.registry.BillingClasses[share.class]
		} else if override, ok := policy.ConnectionIncome[s.Connection]; ok {
			income = override
		}
		if !slices.Contains(accounts, income) {
			decls[income] = true
			accounts = append(accounts, income)
		}
		account, err := b.registry.Account(s.Account)
		if err != nil {
			return "", err
		}
		entry := Entry{Date: m.last, Payee: account.Payee, Description: "Water service assessment " + m.key() + " " + s.ID,
			comments: []string{"billing-period: " + coverageKey, "service-through: " + m.last},
			Postings: []Posting{{s.ReceivableAccount, formatCents(share.cents)}, {income, formatCents(-share.cents)}}}
		text, err := entry.render(accounts, "billing-"+coverageKey+"-"+s.ID)
		if err != nil {
			return "", err
		}
		entries.WriteString("\n" + text)
		billed += share.cents // same sign; bounded by the validated pool
		count++
	}
	fmt.Fprintf(&out, "; Assessed: %s; unassigned: %s\n", formatCents(billed), formatCents(total-billed))
	plan.cost, plan.markup, plan.pool = cost, markup, total
	plan.assessed, plan.count = billed, count
	for _, income := range slices.Sorted(maps.Keys(decls)) {
		fmt.Fprintf(&out, "\naccount %s\n", income)
	}
	out.WriteString(entries.String())
	out.WriteString(marker(count))
	return out.String(), nil
}

func (b *Books) BillingClose(month string, opt BillingOptions) (string, error) {
	return b.BillingClosePeriod(BillingDates{Month: month}, opt)
}

func (b *Books) previewBillingClose(d BillingDates, opt BillingOptions) (*billingClosePlan, error) {
	if b.registry == nil {
		return nil, fmt.Errorf("billing close requires the account registry")
	}
	source, err := b.resolveBillingPolicy(opt.Policy, true)
	if err != nil {
		return nil, err
	}
	files, err := b.snapshot()
	if err != nil {
		return nil, err
	}
	snapshot := Draft{books: b, files: files, inputs: b.inputStates(), target: b.Config.ManualJournal}
	snapshot.inputs[source.path] = source.state
	s, _, txs, err := b.billingInputs(d, true)
	if err != nil {
		return nil, err
	}
	plan := &billingClosePlan{snapshot: snapshot, span: s, dates: d, options: opt}
	text, err := plan.buildJournal(txs, source.policy, opt, sha256.Sum256(source.state.data))
	if err != nil {
		return nil, err
	}
	if b.Config.hasBillingChecks() {
		plan.readiness, err = b.reviewReadiness(context.Background(), s, txs, false)
		if err != nil {
			return nil, err
		}
		if r := plan.readiness; r.cachePath != "" {
			snapshot.inputs[r.cachePath] = r.cacheState
		}
		report := "; " + strings.ReplaceAll(plan.readiness.String(), "\n", "\n; ") + "\n"
		if !plan.readiness.ready() {
			// Even a redirected preview must not be usable as a postable journal.
			text = "; POSTING BLOCKED: every readiness check must be Yes.\n" + report + "; " + strings.ReplaceAll(text, "\n", "\n; ")
		} else {
			text = report + text
		}
	}
	if err := snapshot.unchanged(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(text))
	plan.token = fmt.Sprintf("%x", sum[:16])
	plan.journal = "; Review token: " + plan.token + "\n" + text
	return plan, nil
}

func (p *billingClosePlan) apply(token string) (string, error) {
	if !p.readiness.ready() {
		return "", fmt.Errorf("posting blocked: every billing check must be Yes; review Ready to bill")
	}
	if token != p.token || token == "" {
		return "", fmt.Errorf("review token does not match; preview the current charges and balances before applying")
	}
	if p.readiness != nil {
		if err := p.snapshot.unchanged(); err != nil {
			return "", err
		}
		current, err := p.snapshot.books.previewBillingClose(p.dates, p.options)
		if err != nil {
			return "", err
		}
		if !current.readiness.ready() || current.token != token {
			return "", fmt.Errorf("billing checks or source evidence changed; preview again")
		}
	}
	backup, err := p.snapshot.books.applyBilling(&p.snapshot, p.span, p.journal)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Applied billing %s. Next unbilled day: %s. Recovery copy: %s\n", p.span.key(), billingDay(p.span.last, 1), backup), nil
}

func (b *Books) BillingClosePeriod(d BillingDates, opt BillingOptions) (string, error) {
	if opt.Apply != "" && opt.Output != "" {
		return "", fmt.Errorf("choose either --apply or --output")
	}
	plan, err := b.previewBillingClose(d, opt)
	if err != nil {
		return "", err
	}
	if opt.Apply != "" {
		return plan.apply(opt.Apply)
	}
	if opt.Output != "" {
		if !plan.readiness.ready() {
			return "", fmt.Errorf("export blocked: every billing check must be Yes")
		}
		path, err := filepath.Abs(opt.Output)
		if err != nil {
			return "", err
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return "", err
		}
		path = filepath.Join(dir, filepath.Base(path))
		if within(b.Config.root, path) || filepath.Ext(path) != ".journal" {
			return "", fmt.Errorf("use a new .journal file outside the live workspace so includes cannot book a hypothetical charge")
		}
		if err := createExclusiveFile(path, []byte(plan.journal)); err != nil {
			return "", err
		}
	}
	return plan.journal, nil
}
