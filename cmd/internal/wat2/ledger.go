package wat2

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

var yearDir = regexp.MustCompile(`^[0-9]{4}$`)

func (b *Books) readInvoices() error {
	years, err := fs.ReadDir(b.root.FS(), "books")
	if err != nil {
		return err
	}
	for _, y := range years {
		dir := "books/" + y.Name()
		if !y.IsDir() || !yearDir.MatchString(y.Name()) {
			return fmt.Errorf("unexpected entry %s; expected a year directory", dir)
		}
		files, err := fs.ReadDir(b.root.FS(), dir)
		if err != nil {
			return err
		}
		for _, f := range files {
			path := dir + "/" + f.Name()
			if strings.HasPrefix(f.Name(), ".wat2-save-") {
				continue
			}
			if f.Name() != "invoices.journal" {
				return fmt.Errorf("unrecognized file %s; refusing to omit a journal", path)
			}
			data, err := b.read(path)
			if err != nil {
				return err
			}
			b.years[path] = data
			for _, block := range strings.Split(strings.TrimSuffix(data, "\n"), "\n\n") {
				i, err := parseInvoice(block+"\n", true)
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				if _, err := b.validate(*i); err != nil {
					return fmt.Errorf("%s %s: %w", path, i.ID, err)
				}
				if i.target() != path || b.invoices[i.ID] != nil {
					return fmt.Errorf("%s: duplicate or misplaced %s", path, i.ID)
				}
				b.invoices[i.ID] = i
			}
		}
	}
	records, err := fs.ReadDir(b.root.FS(), "review")
	if err != nil {
		return err
	}
	for _, d := range records {
		if strings.HasPrefix(d.Name(), ".") {
			continue
		}
		path := "review/" + d.Name()
		text, err := b.read(path)
		if err != nil {
			return err
		}
		i, err := parseInvoice(text, false)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if path != i.draftPath() && path != i.recordPath() {
			return fmt.Errorf("%s: unexpected invoice record name for %s", path, i.ID)
		}
		if posted := b.invoices[i.ID]; posted != nil {
			// A crash after publishing the journal may leave the approved
			// record under its draft name. It is still the same obligation.
			if !posted.posted || posted.journal(true) != text {
				return fmt.Errorf("%s conflicts with the posted invoice; review both files", path)
			}
			continue
		}
		if path == i.recordPath() {
			return fmt.Errorf("%s: posted invoice missing from the journals", path)
		}
		b.invoices[i.ID] = i
	}
	seen := map[string]string{}
	for _, i := range b.invoices {
		_, draft := b.files[i.draftPath()]
		_, filed := b.files[i.recordPath()]
		if i.posted && draft == filed {
			return fmt.Errorf("%s: expected exactly one matching review record", i.ID)
		}
		if i.Document == "" {
			continue
		}
		if prior := seen[i.Document]; prior != "" {
			return fmt.Errorf("%s and %s use the same original PDF", prior, i.ID)
		}
		seen[i.Document] = i.ID
		if err := b.directory("sources/" + i.Document); err != nil {
			return err
		}
		path := sourcePath(i.Document)
		if _, err := b.read(path); err != nil {
			return err
		}
		if b.files[path] != i.Document || i.Entry.Source != path {
			return fmt.Errorf("%s: changed original PDF or source reference", i.ID)
		}
	}
	return nil
}

func (b *Books) declarations() string {
	var text strings.Builder
	text.WriteString(masterHeader + "commodity $\n")
	for _, account := range b.chart.accounts() {
		fmt.Fprintln(&text, "account", account)
	}
	for _, vendor := range b.vendors {
		fmt.Fprintln(&text, "payee", vendor)
	}
	return text.String()
}

func (b *Books) master() string {
	text := b.declarations()
	for _, path := range slices.Sorted(maps.Keys(b.years)) {
		text += "include ../" + path + "\n"
	}
	return text
}

// Validate the same bytes we reviewed, including the proposed addition,
// without creating a year or refreshing the master during preview.
func (b *Books) strict(extra string) error {
	var input strings.Builder
	input.WriteString(b.declarations())
	for _, path := range slices.Sorted(maps.Keys(b.years)) {
		input.WriteString("\n" + b.years[path])
	}
	input.WriteString("\n" + extra)
	_, err := runHledger(input.String(), "check", "--strict", "payees")
	return err
}

func runHledger(input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	flags := []string{"--no-conf", "-f", "-", "--color=no", "--pager=no"}
	cmd := exec.CommandContext(ctx, "hledger", append(flags, args...)...)
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("hledger %s: %w\n%s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func (b *Books) Check() (string, error) {
	if err := b.strict(""); err != nil {
		return "", err
	}
	if len(b.entries) != 0 {
		if _, err := b.HistoryJournal(); err != nil {
			return "", err
		}
	}
	posted := 0
	for _, i := range b.invoices {
		if i.posted {
			posted++
		}
	}
	if err := b.update(b.refreshMaster); err != nil {
		return "", err
	}
	return fmt.Sprintf("Books checked: %d posted invoices, %d pending. Drafts are excluded from balances.\n", posted, len(b.invoices)-posted) + b.historyNotice(), nil
}

func (b *Books) saveDraft(i Invoice, approve bool) error {
	if i.posted || !invoiceID.MatchString(i.ID) {
		return errors.New("expected an unposted invoice")
	}
	if i.Document == "" && (!cleanText(i.Entry.Source) || i.Entry.Source == "" || strings.HasPrefix(i.Entry.Source, "sources/")) {
		return errors.New("keep a paper locator for this invoice")
	}
	old := b.invoices[i.ID]
	if old != nil && (old.posted || old.Document != i.Document || old.Hold != i.Hold) {
		return errors.New("keep the invoice identity and source unchanged")
	}
	if i.Document != "" && (old == nil || i.Entry.Source != old.Entry.Source) {
		return errors.New("keep the original invoice PDF source reference")
	}
	if approve {
		if _, err := b.Preview(i); err != nil {
			return err
		}
	}
	text := i.journal(approve)
	decoded, err := parseInvoice(text, false)
	if err != nil || decoded.ID != i.ID || decoded.Entry.Date != i.Entry.Date ||
		decoded.Entry.Payee != i.Entry.Payee || !slices.Equal(decoded.Entry.Postings, i.Entry.Postings) {
		return errors.New("cannot save draft; use single-line fields and standard posting syntax")
	}
	return b.update(func() error {
		if old != nil && old.journal(old.reviewed) == text {
			return nil
		}
		return b.write(i.draftPath(), text, old != nil)
	})
}

func (b *Books) Preview(i Invoice) (string, error) {
	current, err := b.review(i)
	if err != nil {
		return "", err
	}
	if i.posted {
		return fmt.Sprintf("Already posted. Outstanding: $%s\n%s", wat.FormatCents(current), i.journal(true)), nil
	}
	text := i.journal(true)
	if err := b.strict(text); err != nil {
		return "", err
	}
	return fmt.Sprintf("PREVIEW ONLY - %s\nCurrent charges $%s + balance forward $%s = total due $%s\n\n%s",
		i.target(), wat.FormatCents(current), i.Forward, i.Total, text), nil
}

func (b *Books) Post(id string, apply bool) (string, error) {
	i, err := b.Invoice(id)
	if err != nil {
		return "", err
	}
	if !i.reviewed {
		return "", fmt.Errorf("%s has not been confirmed; run invoice review %s first", id, id)
	}
	preview, err := b.Preview(*i)
	if err != nil {
		return preview, err
	}
	if i.posted {
		if apply {
			err = b.update(func() error { return b.finishPost(i) })
		}
		return preview, err
	}
	if !apply {
		return preview + "\nTo post, rerun with --apply.\n", nil
	}
	err = b.update(func() error {
		if err := b.root.Mkdir("books/"+i.Entry.Date[:4], 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		path := i.target()
		data, exists := b.years[path]
		if exists {
			data = strings.TrimSuffix(data, "\n") + "\n\n"
		}
		data += i.journal(true)
		if err := b.write(path, data, exists); err != nil {
			return err
		}
		b.years[path] = data
		return b.finishPost(i)
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Posted %s to %s. No bank movement.\n", id, i.target()), nil
}

func (b *Books) finishPost(i *Invoice) error {
	if err := b.refreshMaster(); err != nil {
		return fmt.Errorf("%s posted but master refresh failed; retry invoice post --apply: %w", i.ID, err)
	}
	if b.files[i.draftPath()] != "" {
		if err := b.root.Rename(i.draftPath(), i.recordPath()); err != nil {
			return fmt.Errorf("%s posted but filing the review failed; retry invoice post --apply: %w", i.ID, err)
		}
	}
	return nil
}

func (b *Books) Invoice(id string) (*Invoice, error) {
	i := b.invoices[id]
	if i == nil {
		return nil, fmt.Errorf("unknown invoice %q", id)
	}
	copy := *i
	copy.Entry.Postings = slices.Clone(i.Entry.Postings)
	return &copy, nil
}

func (b *Books) items() []*Invoice {
	items := slices.Collect(maps.Values(b.invoices))
	slices.SortFunc(items, func(a, b *Invoice) int {
		return strings.Compare(a.Entry.Date+a.ID, b.Entry.Date+b.ID)
	})
	return items
}

func (b *Books) Month(month string, all bool) (string, error) {
	if _, err := time.Parse("2006-01", month); err != nil {
		return "", errors.New("use a calendar month YYYY-MM")
	}
	var out strings.Builder
	b.historyMonth(&out, month, all)
	fmt.Fprintf(&out, "%s | Vendor invoices\n", month)
	for _, i := range b.items() {
		if _, err := time.Parse("2006-01", i.Month); err == nil && i.Month != month {
			continue
		}
		fmt.Fprintln(&out, b.label(i))
	}
	return out.String(), nil
}

func (b *Books) label(i *Invoice) string {
	state := "REVIEW"
	if i.posted {
		state = "POSTED"
	} else if _, err := b.review(*i); err != nil {
		state = "REVIEW: " + err.Error()
	} else if i.reviewed {
		state = "READY TO POST"
	}
	return fmt.Sprintf("%s  %s  %s  total due %s  %s", i.ID, i.Month, i.Entry.Payee, i.Total, state)
}

func (b *Books) Payables(asOf string) (string, error) {
	if !validDate(asOf) {
		return "", errors.New("use --as-of YYYY-MM-DD")
	}
	if err := b.strict(""); err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Open invoices through %s | 231 Accounts Payable\n", asOf)
	out.WriteString(b.historyNotice())
	var owed, payable, expenses int64
	for _, i := range b.items() {
		if !i.posted || i.Entry.Date > asOf {
			continue
		}
		n, err := b.validate(*i)
		if err != nil {
			return "", err
		}
		owed, err = add(owed, n)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&out, "%s  %s  %s  $%s  %s\n", i.ID, i.Entry.Date, i.Entry.Payee, wat.FormatCents(n), i.Entry.Source)
		for _, p := range i.Entry.Postings {
			cents, err := wat.ParseCents(p.Amount)
			if err != nil {
				return "", err
			}
			if p.Account == b.chart.Payable {
				payable, err = add(payable, -cents)
				if err != nil {
					return "", err
				}
				continue
			}
			code, line := "650.2", 11
			switch p.Account {
			case b.chart.Chlorine:
				code, line = "618", 5
			case b.chart.Testing:
				code = "650.1"
			}
			fmt.Fprintf(&out, "  %s B-2 line %d  %s  $%s  %s\n", i.Entry.Date[:4], line, code, wat.FormatCents(cents), p.Account)
			if i.Entry.Date[:4] == asOf[:4] {
				expenses, err = add(expenses, cents)
				if err != nil {
					return "", err
				}
			}
		}
	}
	if owed != payable {
		return "", errors.New("open items disagree with the 231 journal balance")
	}
	fmt.Fprintf(&out, "%s balance: $%s\n", b.chart.Payable, wat.FormatCents(-payable))
	fmt.Fprintf(&out, "Owed (A line 17.2): $%s\n%s invoice expenses to date (B-2 line 32, B line 5): $%s\n",
		wat.FormatCents(owed), asOf[:4], wat.FormatCents(expenses))
	return out.String(), nil
}
