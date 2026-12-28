package wat

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

type recognitionRule struct {
	asset, expense, liability string
	months                    int
}

func (r recognitionRule) isPlantTax() bool { return r.months == 6 }

func recognitionFor(asset string) (recognitionRule, bool) {
	const prefix = "Asset:174.001:Prepaid:Taxes:Plant:"
	if parcel, ok := strings.CutPrefix(asset, prefix); ok && parcel != "" {
		return recognitionRule{asset, "Expense:408.101:Tax:Property:Plant:" + parcel, "Liability:236.001:Tax:Accrued:Plant:" + parcel, 6}, true
	}
	if asset == "Asset:174.001:Prepaid:Insurance" {
		return recognitionRule{asset, "Expense:684.000:Insurance:General", "", 12}, true
	}
	return recognitionRule{}, false
}

type recognitionLine struct {
	date, debit, credit, purpose string
	cents                        int64
}

// A clearing retires the accrued liability. It is never a thirteenth
// insurance month or a seventh tax month.
func (r recognitionRule) installment(line recognitionLine, month *int) (int, string) {
	if line.debit == r.liability {
		return 0, "clear"
	}
	*month++
	return *month, fmt.Sprintf("%d/%d", *month, r.months)
}

func (r recognitionRule) schedule(date, coverage, method string, cents int64) (billingSpan, []recognitionLine, error) {
	month := coverage
	if r.isPlantTax() {
		year, half, ok := strings.Cut(coverage, "-")
		if !ok || (half != "H1" && half != "H2") {
			return billingSpan{}, nil, fmt.Errorf("select calendar tax coverage YYYY-H1 or YYYY-H2")
		}
		month = year + "-01"
		if half == "H2" {
			month = year + "-07"
		}
	}
	start, err := parseBillingMonth(month)
	if err != nil {
		return billingSpan{}, nil, err
	}
	span := billingSpan{start.Format(time.DateOnly), start.AddDate(0, r.months, -1).Format(time.DateOnly)}
	if !span.valid() {
		return span, nil, fmt.Errorf("unsupported coverage dates")
	}
	if cents < int64(r.months) {
		return span, nil, fmt.Errorf("the selected debit must cover at least one cent per month")
	}
	if method == "accrual" && r.liability == "" {
		return span, nil, fmt.Errorf("insurance accrual requires a payable: declare Liability:231.002:Payable:Insurance in ledger_accounts and set liability: Liability:231.002:Payable:Insurance on the insurance recognition rule in wat.yaml, then run wat check")
	}
	if method != "asset" && method != "accrual" {
		return span, nil, fmt.Errorf("unknown recognition method %q; use asset or accrual", method)
	}
	var lines []recognitionLine
	var accrued int64
	for i := 0; i < r.months; i++ {
		end := start.AddDate(0, i+1, -1).Format(time.DateOnly)
		n := cents / int64(r.months)
		if int64(i) < cents%int64(r.months) {
			n++
		}
		credit := r.asset
		if method == "accrual" && end < date {
			accrued += n
			credit = r.liability
		}
		lines = append(lines, recognitionLine{end, r.expense, credit, "Monthly amortization", n})
	}
	if accrued > 0 {
		lines = append(lines, recognitionLine{date, r.liability, r.asset, "Clear recognized accrual", accrued})
	}
	slices.SortStableFunc(lines, func(a, b recognitionLine) int { return cmp.Compare(a.date, b.date) })
	return span, lines, nil
}

type recognitionSource struct {
	draft     *Draft
	txs       []journalTransaction
	tx        journalTransaction
	id        string
	digest    string
	schedules map[int]int // Current posting position -> verified schedule ID.
}

func (b *Books) recognitionSource(id string) (*recognitionSource, error) {
	if id == "" || !singleLine(id) || strings.ContainsAny(id, ",;") {
		return nil, fmt.Errorf("spread requires one saved transaction with an unambiguous id")
	}
	d, err := b.NewDraft()
	if err != nil {
		return nil, err
	}
	txs, err := b.transactions(b.Config.Journal)
	if err != nil {
		return nil, err
	}
	schedules := map[int]int{}
	err = b.verifyRecognition(txs, nil, func(payment journalTransaction, _ []journalTransaction, marker recognitionMarker) error {
		if transactionTag(payment, "id") == id {
			schedules[marker.number] = marker.schedule
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var source *journalTransaction
	for i, tx := range txs {
		for _, t := range tx.Tags {
			if t[0] == "id" && t[1] == id {
				if _, err := transactionID(tx); err != nil || source != nil {
					return nil, fmt.Errorf("ambiguous transaction id %q", id)
				}
				source = &txs[i]
			}
		}
	}
	if source == nil {
		return nil, fmt.Errorf("saved transaction %q not found", id)
	}
	if !validServiceDate(source.Date) {
		return nil, fmt.Errorf("invalid recognition source date %q", source.Date)
	}
	d.target = b.Config.journalAt(syntheticJournal, source.Date)
	digest, err := transactionDigest(*source)
	if err != nil {
		return nil, err
	}
	if err := d.unchanged(); err != nil {
		return nil, err
	}
	return &recognitionSource{d, txs, *source, id, digest, schedules}, nil
}

func recognitionCents(tx journalTransaction, i int) (int64, error) {
	p := tx.Postings[i]
	if p.Type != "RegularPosting" || len(p.Amounts) != 1 || presentJSON(p.Amounts[0].Cost) || presentJSON(p.Amounts[0].CostBasis) {
		return 0, fmt.Errorf("%s %s: recognition requires a regular exact USD posting without commodity costs", tx.Date, p.Account)
	}
	return usdAmountsCents(p.Amounts)
}

// Crediting a payable establishes a debt; it is not payment of that debt.
func (cfg Config) recognitionMethod(tx journalTransaction, r recognitionRule, method string) (string, error) {
	bank, payable, funded := false, false, false
	for i, p := range tx.Postings {
		n, err := recognitionCents(tx, i)
		if err != nil {
			return "", err
		}
		if n >= 0 {
			continue
		}
		if p.Date != nil && *p.Date != tx.Date || p.Date2 != nil {
			return "", fmt.Errorf("funding credit to %s must be dated with the source entry on %s", p.Account, tx.Date)
		}
		if _, ok := cfg.bankAccount(p.Account); ok {
			bank = true
		} else if p.Account == r.liability {
			payable = true
		} else if !strings.HasPrefix(p.Account, "Equity:218.") {
			return "", fmt.Errorf("unsupported recognition funding %s for %s; use a configured bank, owner equity (218) or the rule's matching liability", p.Account, r.asset)
		}
		funded = true
	}
	if !funded {
		return "", fmt.Errorf("recognition requires a funding credit for %s", r.asset)
	}
	if !bank && bankReceipt(tx.receipts).key() != "" {
		return "", fmt.Errorf("a statement-linked source requires a credit to a configured bank account")
	}
	if method == "accrual" && payable && !r.isPlantTax() {
		return "", fmt.Errorf("the source credits %s; an insurance accrual must be cleared by a bank or owner payment, not by establishing another payable", r.liability)
	}
	if method == "accrual" && (payable || (!bank && r.isPlantTax())) {
		return "", fmt.Errorf("use --method asset for this source; the spread must not clear an outstanding payable")
	}
	if method == "" {
		method = "asset"
		if bank && !payable && r.isPlantTax() {
			method = "accrual"
		}
	}
	return method, nil
}

type recognitionPlan struct {
	snapshot                *Draft
	source                  journalTransaction
	marker                  recognitionMarker
	paymentEdit             evidenceEdit
	journal, preview, token string
	existing, warnings      bool
	span                    billingSpan
	lines                   []recognitionLine
	cents                   int64
	warningText             string
}

func (s *recognitionSource) plan(number int, coverage, method string) (*recognitionPlan, error) {
	if number < 1 || number > len(s.tx.Postings) {
		return nil, fmt.Errorf("select a posting number from 1 to %d", len(s.tx.Postings))
	}
	p := s.tx.Postings[number-1]
	r, ok := s.draft.books.Config.recognitionRule(p.Account)
	if !ok {
		return nil, fmt.Errorf("posting %d is not a supported prepaid insurance or plant property-tax asset", number)
	}
	cents, err := recognitionCents(s.tx, number-1)
	if err != nil {
		return nil, err
	}
	if cents <= 0 || p.Date != nil || p.Date2 != nil {
		return nil, fmt.Errorf("select a positive asset debit dated with the source entry")
	}
	schedule := s.schedules[number]
	if schedule == 0 {
		schedule = 1
		for _, used := range s.schedules {
			schedule = max(schedule, used+1)
		}
	}
	if strings.ContainsAny(s.id, " \t") {
		return nil, fmt.Errorf("amortization requires a transaction id without whitespace")
	}
	key := spreadKey(s.id, schedule)
	stored := map[string]journalTransaction{}
	compact := true
	for _, tx := range s.txs {
		id := transactionTag(tx, "id")
		sameSource := transactionTag(tx, "recognition-source") == s.id
		if sameSource && tx.installment == "" && s.draft.books.Config.EvidenceVersion != 2 && transactionTag(tx, "recognition-digest") != s.digest {
			return nil, fmt.Errorf("the saved source of an existing recognition schedule changed; reconcile it before creating another")
		}
		linked := transactionTag(tx, "recognition-schedule")
		if linked == "" {
			linked = transactionTag(tx, "recognition-posting")
		}
		if !strings.HasPrefix(id, key+"-") && !(sameSource && linked == strconv.Itoa(schedule)) {
			continue
		}
		if _, err := transactionID(tx); err != nil || !sameSource || linked != strconv.Itoa(schedule) {
			return nil, fmt.Errorf("conflicting recognition entry %q; nothing will be posted", id)
		}
		if _, dup := stored[id]; dup {
			return nil, fmt.Errorf("duplicate recognition entry %q", id)
		}
		priorCoverage, priorMethod := transactionTag(tx, "recognition-coverage"), transactionTag(tx, "recognition-method")
		compact = tx.installment != ""
		if tx.installment != "" {
			fields := strings.Fields(postingLock(s.tx, number))
			if len(fields) != 3 {
				return nil, fmt.Errorf("missing amortization marker for %s", s.id)
			}
			priorCoverage, priorMethod = fields[0], fields[1]
		}
		if len(stored) != 0 && (coverage != priorCoverage || method != priorMethod) {
			return nil, fmt.Errorf("existing schedule has inconsistent coverage or accounting method")
		}
		coverage, method = priorCoverage, priorMethod
		stored[id] = tx
	}
	// Previously recorded asset releases retain their original method and lock.
	if len(stored) == 0 && !r.isPlantTax() {
		first, err := monthSpan(coverage)
		if err != nil {
			return nil, err
		}
		if first.last < s.tx.Date {
			if method == "asset" && r.liability != "" {
				return nil, fmt.Errorf("insurance expense on %s precedes funding on %s; omit --method asset to accrue it", first.last, s.tx.Date)
			}
			if method == "" || method == "asset" {
				method = "accrual"
			}
		}
	}
	method, err = s.draft.books.Config.recognitionMethod(s.tx, r, method)
	if err != nil {
		return nil, err
	}
	span, lines, err := r.schedule(s.tx.Date, coverage, method, cents)
	if err != nil {
		return nil, err
	}
	plan := &recognitionPlan{snapshot: s.draft, source: s.tx, existing: len(stored) != 0, span: span, lines: lines, cents: cents}
	if plan.existing && len(stored) != len(lines) {
		return nil, fmt.Errorf("existing recognition schedule is incomplete; reconcile it rather than generating duplicates")
	}
	var out, journal strings.Builder
	fmt.Fprintf(&out, "Source %s on %s | %s  $%s\nCoverage %s through %s | accounting method: %s | %d months\n",
		s.id, s.tx.Date, r.asset, formatCents(cents), span.first, span.last, method, r.months)
	if method == "accrual" {
		fmt.Fprintf(&out, "Month ends before %s credit %s. On that date Wat clears the accrued amount against the prepaid asset (174), without a second expense or payment.\n", s.tx.Date, r.liability)
	}
	month := 0
	for i, l := range lines {
		number, part := r.installment(l, &month)
		if !compact {
			number = i + 1
		}
		id := fmt.Sprintf("%s-%02d", key, number)
		if plan.existing {
			tx, found := stored[id]
			if !found || !matchesRecognition(tx, l) {
				return nil, fmt.Errorf("existing recognition entry %s does not match the saved schedule; reconcile it manually", id)
			}
		}
		entry := Entry{Date: l.date, Payee: "Journal", Description: l.purpose + " " + coverage,
			comments: []string{fmt.Sprintf("amortizes: %s %d %s", s.id, schedule, part)},
			Postings: []Posting{{l.debit, formatCents(l.cents)}, {l.credit, formatCents(-l.cents)}}}
		text, err := entry.render(s.draft.accounts, "")
		if err != nil {
			return nil, err
		}
		journal.WriteString(text + "\n")
		fmt.Fprintf(&out, "%s  Dr %s  Cr %s  $%s\n", l.date, l.debit, l.credit, formatCents(l.cents))
	}
	if plan.existing {
		plan.preview = "Already recorded; no new entries.\n" + out.String()
		return plan, nil
	}
	if err := plan.checkPaymentWritable(); err != nil {
		return nil, err
	}
	plan.marker, err = recognitionMarkerFor(s.tx, number, schedule, coverage, method, lines, false)
	if err != nil {
		return nil, err
	}
	data := s.draft.files[s.draft.books.transactionFile(s.tx)].data
	plan.paymentEdit, err = markerInsertion(s.tx, data, plan.marker)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(&out, "\nWat will add this lock automatically below the prepaid posting in %s:\n%s\n", s.draft.books.transactionLocation(s.tx), plan.marker.comment())
	payees, err := s.draft.books.declaredPayees()
	if err != nil {
		return nil, err
	}
	if !slices.Contains(payees, "Journal") {
		return nil, fmt.Errorf("generated master is missing the built-in Journal label; restart Wat")
	}
	reviewHash := sha256.New()
	io.WriteString(reviewHash, s.digest) // ephemeral: a fresh review is required if the source changes
	var warningText strings.Builder
	plan.warnings, err = s.reviewWarnings(&warningText, reviewHash, r, span, lines)
	if err != nil {
		return nil, err
	}
	plan.warningText = warningText.String()
	fmt.Fprintf(&out, "Schedule target: %s\n", s.draft.target)
	if plan.warnings {
		out.WriteString("\n" + plan.warningText)
	}
	plan.journal, plan.preview = journal.String(), out.String()
	io.WriteString(reviewHash, plan.preview)
	io.WriteString(reviewHash, plan.journal)
	plan.token = fmt.Sprintf("%x", reviewHash.Sum(nil)[:16])
	return plan, nil
}

func matchesRecognition(tx journalTransaction, l recognitionLine) bool {
	if tx.Date != l.date || tx.Date2 != nil || len(tx.Postings) != 2 {
		return false
	}
	debit, credit := 0, 1
	if tx.Postings[0].Account == l.credit {
		debit, credit = 1, 0
	}
	if tx.Postings[debit].Account != l.debit || tx.Postings[credit].Account != l.credit {
		return false
	}
	for _, i := range []int{debit, credit} {
		want := l.cents
		if i == credit {
			want = -want
		}
		got, err := recognitionCents(tx, i)
		if err != nil || got != want || tx.Postings[i].Date != nil || tx.Postings[i].Date2 != nil {
			return false
		}
	}
	return true
}

func (s *recognitionSource) reviewWarnings(out *strings.Builder, evidence io.Writer, r recognitionRule, span billingSpan, lines []recognitionLine) (bool, error) {
	type activity struct {
		date, label, account string
		cents                int64
		proposed             bool
	}
	var events []activity
	first, last := min(span.first, s.tx.Date), max(span.last, s.tx.Date)
	for _, tx := range s.txs {
		for i, p := range tx.Postings {
			date := tx.Date
			if p.Date != nil {
				date = *p.Date
			}
			if date > last || (p.Account != r.asset && p.Account != r.liability && !(p.Account == r.expense && date >= first)) {
				continue
			}
			n, err := recognitionCents(tx, i)
			if err != nil {
				return false, err
			}
			// The source credit establishes the payable; it is not a prior expense.
			if p.Account == r.liability && n < 0 && transactionTag(tx, "id") == s.id {
				continue
			}
			events = append(events, activity{date, tx.Description, p.Account, n, false})
		}
	}
	for _, l := range lines {
		if l.debit == r.liability {
			events = append(events, activity{l.date, l.purpose, l.debit, l.cents, true})
		}
		events = append(events, activity{l.date, l.purpose, l.credit, -l.cents, true})
	}
	slices.SortStableFunc(events, func(a, b activity) int { return cmp.Compare(a.date, b.date) })
	spans, err := appliedBillingSpans(s.txs, s.draft.books.Config.EvidenceVersion)
	if err != nil {
		return false, err
	}
	warn := false
	for _, billed := range spans {
		if billed.first <= span.last && billed.last >= span.first {
			fmt.Fprintf(out, "WARNING: applied billing %s overlaps coverage. Check the expenses already billed. This spread will not update those bills.\n", billed.key())
			warn = true
		}
	}
	bal := map[string]int64{}
	var priorCount int
	var firstPrior, firstNegative string
	var negativeBalance int64
	for _, e := range events {
		// Bind the review token to booked activity, even when a change leaves the warning text identical.
		if !e.proposed {
			fmt.Fprintf(evidence, "%q %q %q %d\n", e.date, e.account, e.label, e.cents)
		}
		if e.account == r.asset || e.account == r.liability {
			bal[e.account], err = addBillingCents(bal[e.account], e.cents)
			if err != nil {
				return false, err
			}
		}
		if e.date < first {
			continue
		}
		if !e.proposed && (e.account == r.expense || (e.account == r.asset && e.cents < 0) || e.account == r.liability) {
			priorCount++
			if firstPrior == "" {
				firstPrior = fmt.Sprintf("%s %s %s (%s)", e.date, e.account, closeUSD(e.cents), e.label)
			}
		}
		if e.proposed && bal[r.asset] < 0 && firstNegative == "" {
			firstNegative = e.date
			negativeBalance = bal[r.asset]
		}
	}
	if priorCount > 0 {
		fmt.Fprintf(out, "WARNING: check for prior recognition (postings: %d; first: %s). Do not apply if these costs were already recognized.\n", priorCount, firstPrior)
	}
	if firstNegative != "" {
		fmt.Fprintf(out, "WARNING: the prepaid asset would have a credit balance on %s (%s). ", firstNegative, closeUSD(negativeBalance))
		if firstNegative < s.tx.Date {
			fmt.Fprintf(out, "Recognition starts before the source entry on %s. Verify the coverage start and source date.\n", s.tx.Date)
		} else {
			out.WriteString("Check the prepaid amount and earlier releases against the source entry.\n")
		}
	}
	return warn || priorCount > 0 || firstNegative != "", nil
}

func (p *recognitionPlan) apply(token string, acknowledged bool) (string, error) {
	if p.existing || p.token == "" || token != p.token {
		return "", fmt.Errorf("preview the current unsaved schedule and confirm its review token")
	}
	if p.warnings && !acknowledged {
		return "", fmt.Errorf("review and explicitly acknowledge the schedule warnings before applying")
	}
	return p.applyMarked()
}

// SpreadPosting resolves the named account against the same source snapshot
// used to plan the spread. A later apply never reuses a preview's row number.
func (b *Books) SpreadPosting(id, account, coverage, method string, apply, acknowledge bool) (string, error) {
	s, err := b.recognitionSource(id)
	if err != nil {
		return "", err
	}
	number := 0
	var assets []string
	for i, posting := range s.tx.Postings {
		if _, ok := b.Config.recognitionRule(posting.Account); !ok {
			continue
		}
		assets = append(assets, posting.Account)
		if posting.Account != account {
			continue
		}
		if number != 0 {
			return "", fmt.Errorf("transaction %s has multiple postings to %s; use %s in journal history to select the specific debit", id, account, b.Config.Shortcuts.label(listAmortize))
		}
		number = i + 1
	}
	if number == 0 {
		if len(assets) == 0 {
			return "", fmt.Errorf("transaction %s has no supported prepaid account", id)
		}
		return "", fmt.Errorf("transaction %s has no prepaid posting matching --account %q; use the full account name:\n  %s", id, account, strings.Join(assets, "\n  "))
	}
	p, err := s.plan(number, coverage, method)
	if err != nil {
		return "", err
	}
	if p.existing {
		return p.preview, nil
	}
	if !apply {
		next := "No warnings. To save the schedule, rerun this command with --apply."
		if p.warnings {
			next = "Review the warnings above. If the schedule is correct, rerun this command with --apply --acknowledge."
		}
		return "PREVIEW ONLY - No files changed.\n\n" + p.preview + "\n" + next + "\n", nil
	}
	if p.warnings && !acknowledge {
		return "", fmt.Errorf("schedule not saved. No files changed.\n%sReview the warnings before using --apply --acknowledge.", p.warningText)
	}
	backup, err := p.apply(p.token, acknowledge)
	if err != nil {
		return "", err
	}
	return "Saved amortization schedule. Recovery copy: " + backup + "\n", nil
}
