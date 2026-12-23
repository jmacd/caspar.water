package wat2

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

type Invoice struct {
	ID, Document, Month, Issued, Due string
	Forward, Credits, Total, Hold    string
	Entry                            wat.Entry
	reviewed, posted                 bool
}

func add(total, amount int64) (int64, error) {
	if amount < 0 || total > math.MaxInt64-amount {
		return 0, errors.New("unsupported invoice amount or total exceeds USD range")
	}
	return total + amount, nil
}

func validDate(text string) bool {
	_, err := time.Parse(time.DateOnly, text)
	return err == nil && !strings.HasPrefix(text, "0000")
}

func (i Invoice) draftPath() string  { return "review/" + i.ID + ".draft" }
func (i Invoice) recordPath() string { return "review/" + i.ID + ".posted" }
func (i Invoice) target() string     { return "books/" + i.Entry.Date[:4] + "/invoices.journal" }

func (i *Invoice) fields() []wat.EntryField {
	return []wat.EntryField{
		{Label: "Service (YYYY-MM)", Value: &i.Month},
		{Label: "Invoice date", Value: &i.Issued},
		{Label: "Due date", Value: &i.Due},
		{Label: "Balance forward", Value: &i.Forward},
		{Label: "Credits", Value: &i.Credits},
		{Label: "Total due (USD)", Value: &i.Total},
	}
}

func (b *Books) validate(i Invoice) (int64, error) {
	e := i.Entry
	if i.Hold != "" {
		return 0, errors.New(i.Hold)
	}
	if !validDate(e.Date) || i.Month != e.Date[:7] {
		return 0, errors.New("enter a recognition date within the service month (YYYY-MM)")
	}
	if (i.Issued != "" && !validDate(i.Issued)) || (i.Due != "" && !validDate(i.Due)) ||
		(i.Due != "" && i.Issued != "" && i.Due < i.Issued) {
		return 0, errors.New("use YYYY-MM-DD for invoice and due dates, in order, or leave unknown dates blank")
	}
	if !slices.Contains(b.vendors, e.Payee) {
		return 0, fmt.Errorf("select a declared vendor in vendors.yaml, got %q", e.Payee)
	}
	if !cleanText(e.Description) || e.Description == "" || !cleanText(e.Reference) || !cleanText(e.Source) ||
		e.Source == "" || strings.ContainsAny(e.Reference+e.Source, ",") {
		return 0, errors.New("provide a description and source reference; use single lines without journal delimiters")
	}
	if i.Document != "" && e.Source != sourcePath(i.Document) {
		return 0, errors.New("keep the original invoice PDF source reference")
	}
	total, err := wat.ParseCents(i.Total)
	if err != nil || total <= 0 {
		return 0, errors.New("enter the positive total due from the invoice")
	}
	forward, err := wat.ParseCents(i.Forward)
	if err != nil || forward < 0 {
		return 0, errors.New("enter the nonnegative balance forward")
	}
	credits, err := wat.ParseCents(i.Credits)
	if err != nil || credits != 0 {
		return 0, errors.New("invoice credits require separate review; leave this invoice pending")
	}
	if forward >= total {
		return 0, errors.New("balance forward leaves no positive current charges")
	}
	current := total - forward
	var debit int64
	payable := false
	for row, p := range e.Postings {
		if strings.TrimSpace(p.Account) == "" {
			return 0, fmt.Errorf("posting %d: choose an account", row+1)
		}
		if strings.TrimSpace(p.Amount) == "" {
			return 0, fmt.Errorf("posting %d: enter the USD amount for %s", row+1, p.Account)
		}
		n, err := wat.ParseCents(p.Amount)
		if err != nil {
			return 0, fmt.Errorf("posting %d: %w", row+1, err)
		}
		switch p.Account {
		case b.chart.Operator, b.chart.Chlorine, b.chart.Testing:
			if n <= 0 {
				return 0, fmt.Errorf("expected a positive expense debit to %s", p.Account)
			}
			debit, err = add(debit, n)
			if err != nil {
				return 0, err
			}
		case b.chart.Payable:
			if payable || n != -current {
				return 0, fmt.Errorf("credit %s once for current charges only: -%s", b.chart.Payable, wat.FormatCents(current))
			}
			payable = true
		default:
			return 0, fmt.Errorf("choose a supported account from chart.yaml, got %q", p.Account)
		}
	}
	if !payable || debit != current {
		return 0, fmt.Errorf("debits and payable must each equal current charges $%s (total less balance forward)", wat.FormatCents(current))
	}
	return current, nil
}

// Until payment applications are available, only an exact match to the
// vendor's earlier recorded obligations can explain a balance forward.
func (b *Books) review(i Invoice) (int64, error) {
	if i.Document != "" && b.historyEvidence(i.Document) {
		return 0, errors.New("original PDF already linked as historical evidence; do not post a second expense")
	}
	current, err := b.validate(i)
	if err != nil || i.posted {
		return current, err
	}
	var prior int64
	for _, other := range b.items() {
		if other.ID == i.ID || !strings.EqualFold(i.Entry.Payee, other.Entry.Payee) {
			continue
		}
		sameRef := i.Entry.Reference != "" && strings.EqualFold(other.Entry.Reference, i.Entry.Reference)
		samePeriod := i.Month == other.Month && (i.Entry.Reference == "" || other.Entry.Reference == "")
		// A second scan stays pending without making the first unpostable.
		if (sameRef || samePeriod) && (other.posted || other.reviewed || other.ID < i.ID) {
			return 0, fmt.Errorf("possible duplicate of %s for %s; review the invoice numbers and service month", other.ID, i.Entry.Payee)
		}
		if other.posted && other.Entry.Date < i.Entry.Date {
			n, err := b.validate(*other)
			if err != nil {
				return 0, err
			}
			prior, err = add(prior, n)
			if err != nil {
				return 0, err
			}
		}
	}
	total, err := wat.ParseCents(i.Total)
	if err != nil {
		return 0, err
	}
	if forward := total - current; forward > 0 && forward != prior {
		return 0, fmt.Errorf("unexplained balance forward $%s; earlier open charges for this vendor total $%s. Review the opening items", wat.FormatCents(forward), wat.FormatCents(prior))
	}
	return current, nil
}

func (i Invoice) journal(locked bool) string {
	e := i.Entry
	var out strings.Builder
	fmt.Fprintf(&out, "%s %s | %s\n", e.Date, e.Payee, e.Description)
	fmt.Fprintf(&out, "    ; id: invoice-%s\n    ; invoice: %s\n", i.ID, i.ID)
	for _, tag := range [][2]string{
		{"source", e.Source}, {"document", i.Document}, {"reference", e.Reference}, {"hold", i.Hold},
		{"service-month", i.Month}, {"invoice-date", i.Issued}, {"due-date", i.Due},
		{"balance-forward", i.Forward}, {"credits", i.Credits}, {"total-due", i.Total},
	} {
		if tag[1] != "" {
			fmt.Fprintf(&out, "    ; %s: %s\n", tag[0], tag[1])
		}
	}
	for _, p := range e.Postings {
		fmt.Fprintf(&out, "    %s  $%s\n", p.Account, p.Amount)
	}
	text := out.String()
	if locked {
		header, body, _ := strings.Cut(text, "\n")
		text = header + "\n    ; invoice-lock: " + digest([]byte(text)) + "\n" + body
	}
	return text
}

var invoiceID = regexp.MustCompile(`^INV-[0-9]{4,}$`)
var documentHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Decode only Wat's own invoice template. Require a lossless round trip
// before using its fields; hledger separately validates the whole ledger.
func parseInvoice(text string, posted bool) (*Invoice, error) {
	i := &Invoice{posted: posted}
	header, body, _ := strings.Cut(text, "\n")
	i.reviewed = strings.HasPrefix(body, "    ; invoice-lock: ")
	header, i.Entry.Description, _ = strings.Cut(header, " | ")
	i.Entry.Date, i.Entry.Payee, _ = strings.Cut(header, " ")
	fields := map[string]*string{
		"invoice": &i.ID, "document": &i.Document, "reference": &i.Entry.Reference, "hold": &i.Hold,
		"source": &i.Entry.Source, "service-month": &i.Month, "invoice-date": &i.Issued,
		"due-date": &i.Due, "balance-forward": &i.Forward, "credits": &i.Credits, "total-due": &i.Total,
	}
	for line := range strings.Lines(body) {
		line = strings.TrimSuffix(strings.TrimPrefix(line, "    "), "\n")
		if comment, ok := strings.CutPrefix(line, "; "); ok {
			tag, value, _ := strings.Cut(comment, ": ")
			if field := fields[tag]; field != nil {
				*field = value
			}
			continue
		}
		name, amount, _ := strings.Cut(line, "  $")
		i.Entry.Postings = append(i.Entry.Postings, wat.Posting{Account: name, Amount: amount})
	}
	if !invoiceID.MatchString(i.ID) || (i.Document != "" && !documentHash.MatchString(i.Document)) ||
		len(i.Entry.Postings) < 2 || (posted && !i.reviewed) || text != i.journal(i.reviewed) {
		return nil, fmt.Errorf("invalid invoice format or changed invoice lock for %q; review the original and recovery copy", i.ID)
	}
	return i, nil
}
