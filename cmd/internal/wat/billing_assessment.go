package wat

import (
	"bytes"
	"cmp"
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

func (p BillingSettings) checkClassConflict() error {
	if p.Revenue != "" || len(p.ConnectionIncome) != 0 {
		return fmt.Errorf("wat.yaml billing_classes already define revenue; remove revenue_account and revenue_by_connection from the billing settings or policy")
	}
	return nil
}

func (p BillingSettings) revenueFor(classes map[string]string, connection, class string) string {
	if classes != nil {
		return classes[class]
	}
	if override, ok := p.ConnectionIncome[connection]; ok {
		return override
	}
	return p.Revenue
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
	if b.Config.BillingClasses != nil {
		return p.checkClassConflict()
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
		return fmt.Errorf("no billing revenue defined: configure billing_classes in wat.yaml or supply a legacy revenue_account")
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
	move                          *moveAllocation
}

type billingClosePlan struct {
	snapshot                     Draft
	span                         billingSpan
	journal, token               string
	shares                       []billShare
	cost, markup, pool, assessed int64
	replaced                     int64
	marginBPS, earlyCost         int64
	earlyThrough                 string
	count                        int
	warnings                     string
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

// An eligible connection gets one share until its first dated change.
func (c Connection) sharesAt(cutoff string) int64 {
	units := int64(1)
	latest := ""
	for date, count := range c.BillingShares {
		if date <= cutoff && date > latest {
			latest, units = date, int64(count)
		}
	}
	return units
}

func billingShares(registry *AccountRegistry, period billingSpan, finals map[string]finalAssessment) ([]billShare, error) {
	var result []billShare
	for _, c := range registry.Connections {
		share := billShare{key: c.ID, name: c.Name, class: c.BillingClass, start: c.BillingStart}
		switch {
		case c.BillingStart == "":
			share.skip = "No billing start"
		case c.BillingStart > period.last:
			share.skip = "Starts after cutoff"
		default:
			first := max(period.first, c.BillingStart)
			var occupants []Service
			for _, s := range registry.Services {
				if s.Connection != c.ID || s.ServiceFrom > period.last || (s.ServiceThrough != nil && *s.ServiceThrough < first) {
					continue
				}
				occupants = append(occupants, s)
			}
			if len(occupants) == 0 {
				share.skip = "No active service"
				break
			}
			share.units = c.sharesAt(period.last)
			if err := share.assignServices(occupants, billingSpan{first, period.last}, finals); err != nil {
				return nil, err
			}
		}
		result = append(result, share)
	}
	billed := billedShareCount(result)
	if billed > billingShareCount {
		return nil, fmt.Errorf("%d billed shares exceed the fixed %d at %s; check billing_shares, billing start dates and services", billed, billingShareCount, period.last)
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
	distributeWeighted(total, shares, billingShareCount)
}

func distributeWeighted(total int64, shares []billShare, denominator int64) {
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
		product.QuoRem(product, big.NewInt(denominator), rem)
		shares[i].cents = product.Int64()
		left -= shares[i].cents
		if rem.Sign() > 0 {
			remainders = append(remainders, remainder{i, rem.Int64()})
		}
	}
	// Ties follow connection ID order, or service date order within a connection.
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

func billedShareCount(shares []billShare) int64 {
	var n int64
	for _, s := range shares {
		if s.service.ID != "" || s.move != nil {
			n += s.units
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

func (plan *billingClosePlan) buildJournal(txs []journalTransaction, finals map[string]finalAssessment, policy billingPolicy, opt BillingOptions, reviewBasis io.Writer) (string, error) {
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
	plan.warnings, err = priorBillingWarnings(txs, b.Config.EvidenceVersion)
	if err != nil {
		return "", err
	}
	list, err := m.listing(&policy)
	if err != nil {
		return "", err
	}
	// The review token still covers the detailed worksheet, even though we
	// no longer print it above the entries.
	io.WriteString(reviewBasis, list.journalText())
	for _, row := range list.balances {
		if row.debitLiability() {
			plan.warnings += fmt.Sprintf("; WARNING: %s has a debit balance of %s at cutoff.\n", row.account, closeUSD(row.closing))
		}
	}
	billFrom := policy.BillFrom + "-01"
	for _, f := range finals {
		if f.span.last < s.first || f.span.first > s.last {
			continue
		}
		if f.span.first < max(s.first, billFrom) || f.span.last > s.last {
			return "", fmt.Errorf("%s: cutoff must include the entire binding final assessment %s", f.service.ID, f.span.key())
		}
	}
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
		plan.earlyThrough, plan.earlyCost = early.last, cost
		earlyExpenses = early.expenses
		if s.last >= billFrom {
			m, err = billingTotals(billingSpan{billFrom, s.last}, txs)
			if err != nil {
				return "", err
			}
			eligible = m.expenses
		} else {
			eligible = nil
		}
	}
	plan.expenses, err = compareCloseExpenses(allExpenses, earlyExpenses, eligible, policy.Expenses)
	if err != nil {
		return "", err
	}
	if s.last < billFrom {
		return marker(0), nil
	}
	cost, err := policy.cost(m.expenses)
	if err != nil {
		return "", err
	}
	shares, err := billingShares(b.registry, m.billingSpan, finals)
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
	for i := range shares {
		share := &shares[i]
		if move := share.move; move != nil {
			if err := move.prorate(share.cents); err != nil {
				return "", err
			}
			share.cents -= move.normal
			plan.replaced += move.normal
			basis += fmt.Sprintf("    ; applied-final-%s: %s\n", move.final.service.ID, move.final.evidence())
		}
	}
	plan.shares = shares
	if billedShareCount(shares) == 0 {
		plan.warnings += "; WARNING: No eligible connections. Check billing start dates and services before recording this cutoff.\n"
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
		fmt.Fprintf(reviewBasis, "%q %q %d %d %q %q %q\n", share.key, s.ID, share.units, share.cents, share.start, share.skip, share.class)
		if s.ID == "" || share.cents == 0 {
			continue
		}
		income := policy.revenueFor(b.Config.BillingClasses, share.key, share.class)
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
		if share.move != nil {
			entry.Description = "Water service assessment " + s.ServiceFrom + ".." + m.last + " " + s.ID
			entry.comments = append(entry.comments, "service-from: "+s.ServiceFrom)
		}
		if share.units > 1 {
			entry.Description += fmt.Sprintf(" (%d shares)", share.units)
		}
		text, err := entry.render(accounts, "billing-"+coverageKey+"-"+s.ID)
		if err != nil {
			return "", err
		}
		entries.WriteString("\n" + text)
		billed += share.cents // same sign; bounded by the validated pool
		count++
	}
	plan.cost, plan.markup, plan.pool = cost, markup, total
	plan.assessed, plan.count = billed, count
	var out strings.Builder
	for _, income := range slices.Sorted(maps.Keys(decls)) {
		fmt.Fprintf(&out, "\naccount %s\n", income)
	}
	out.WriteString(entries.String())
	out.WriteString(marker(count))
	return out.String(), nil
}

func (p *billingClosePlan) assessmentSummary() string {
	if len(p.shares) == 0 {
		return fmt.Sprintf("Before billing began. No charges allocated.\nSelected expenses left unbilled: %s", closeUSD(p.earlyCost))
	}
	n := billedShareCount(p.shares)
	label := fmt.Sprintf("Billed (%d)", n)
	if p.hasMoves() {
		label = "New assessments"
	}
	row := func(label string, amount int64, allocation string, value int64) string {
		return fmt.Sprintf("  %-17s %12s      %-18s %12s", label, closeUSD(amount), allocation, closeUSD(value))
	}
	lines := []string{
		fmt.Sprintf("%-38sAllocation (%d shares)", "Cost to share", billingShareCount),
		row("Billable expenses", p.cost, label, p.assessed),
		row("Markup ("+formatCents(p.marginBPS)+"%)", p.markup, fmt.Sprintf("Unbilled (%d)", billingShareCount-n), p.pool-p.assessed-p.replaced),
		row("Total", p.pool, "Approx. per share", p.roundedShare()),
	}
	for _, share := range p.shares {
		if m := share.move; m != nil {
			lines = append(lines, fmt.Sprintf("%s %s: %d/%d days | Normal %s | Final posted %s | Variance %s",
				share.key, m.final.service.ID, m.days, m.total, closeUSD(m.normal), closeUSD(m.final.cents), closeUSD(m.variance)))
			if share.service.ID != "" {
				lines = append(lines, fmt.Sprintf("%s %s: %d/%d days | New charge %s", share.key, share.service.ID, m.total-m.days, m.total, closeUSD(share.cents)))
			}
		}
	}
	if p.earlyThrough != "" {
		lines = append(lines, "", fmt.Sprintf("Before billing began: %s through %s, not carried forward.", closeUSD(p.earlyCost), p.earlyThrough))
	}
	return strings.Join(lines, "\n")
}

func (p *billingClosePlan) assessmentJournal(entries string) string {
	comment := func(s string) string {
		return "; " + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n; ") + "\n"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "; Billing assessment | %s through %s\n;\n", p.span.first, p.span.last)
	out.WriteString(comment(p.assessmentSummary()))
	if r := p.readiness; r != nil {
		if r.ready() {
			out.WriteString(";\n; Billing checks passed.\n")
		} else {
			out.WriteString(";\n; POSTING BLOCKED\n")
			if hint := r.cutoffHint(); hint != "" {
				out.WriteString(comment(hint))
			}
			const limit = 4
			findings := 0
			for _, c := range r.Checks {
				if c.Status == checkYes {
					continue
				}
				findings++
				if findings <= limit {
					out.WriteString(comment(strings.TrimSpace(c.Month+" "+c.Condition) + ": " + c.finding()))
					if c.needsMonthTag {
						f := r.Facts[c.Refs[0]-1]
						out.WriteString(comment("  " + f.location()))
						out.WriteString(comment("  Expected one service-month: YYYY-MM on " + f.Account))
					}
				}
			}
			if findings > limit {
				fmt.Fprintf(&out, "; %d more. See billing checks --from %s --through %s.\n", findings-limit, p.span.first, p.span.last)
			}
			// A redirected blocked preview must not be a postable journal.
			entries = comment(entries)
		}
	}
	if p.warnings != "" {
		out.WriteString(";\n; Review before posting\n" + p.warnings)
	}
	out.WriteString(";\n; Journal entries\n" + entries)
	return out.String()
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
	snapshot := Draft{books: b, files: files, inputs: b.inputStates()}
	snapshot.inputs[source.path] = source.state
	s, spans, txs, err := b.billingInputs(d, true)
	if err != nil {
		return nil, err
	}
	snapshot.target = b.Config.journalAt(b.Config.assessmentJournal(), s.last)
	finals, err := b.readFinals(txs, spans)
	if err != nil {
		return nil, err
	}
	plan := &billingClosePlan{snapshot: snapshot, span: s, dates: d, options: opt}
	reviewBasis := sha256.New()
	entries, err := plan.buildJournal(txs, finals, source.policy, opt, reviewBasis)
	if err != nil {
		return nil, err
	}
	if b.Config.hasBillingChecks() {
		plan.readiness, err = b.localReadiness(s, txs)
		if err != nil {
			return nil, err
		}
		fmt.Fprintln(reviewBasis, plan.readiness.String())
	}
	if err := snapshot.unchanged(); err != nil {
		return nil, err
	}
	text := plan.assessmentJournal(entries) + fmt.Sprintf("\n; Policy SHA256: %x; bill from: %s\n", sha256.Sum256(source.state.data), source.policy.BillFrom)
	end := fmt.Sprintf("; End billing assessment | %s through %s\n", s.first, s.last)
	io.WriteString(reviewBasis, text)
	io.WriteString(reviewBasis, end)
	plan.token = fmt.Sprintf("%x", reviewBasis.Sum(nil)[:16])
	plan.journal = text + "; Review token: " + plan.token + "\n" + end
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
