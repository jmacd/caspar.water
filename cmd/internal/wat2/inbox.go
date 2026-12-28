package wat2

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

type Document struct {
	Name, Hash, InvoiceID, Problem string
	Journal                        bool
}

func (d Document) ID() string {
	if d.Hash == "" {
		return "UNREADABLE"
	}
	return "DOC-" + d.Hash[:16]
}

func sourcePath(hash string) string { return "sources/" + hash + "/original.pdf" }

func (b *Books) Inbox() ([]Document, error) {
	files, err := fs.ReadDir(b.root.FS(), "inbox")
	if err != nil {
		return nil, err
	}
	var docs []Document
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Name()))
		d := Document{Name: f.Name(), Journal: ext == ".journal" || ext == ".ledger"}
		switch {
		case !f.Type().IsRegular() || !d.Journal && ext != ".pdf":
			d.Problem = "expected a regular PDF or journal"
		default:
			data, err := b.root.ReadFile("inbox/" + d.Name)
			if err != nil {
				d.Problem = err.Error()
			} else if !d.Journal && !bytes.HasPrefix(data, []byte("%PDF-")) {
				d.Problem = "missing PDF header"
			} else {
				d.Hash = digest(data)
				for _, i := range b.invoices {
					if i.Document == d.Hash {
						d.InvoiceID = i.ID
					}
				}
			}
		}
		docs = append(docs, d)
	}
	return docs, nil
}

func (b *Books) ListInbox() (string, error) {
	docs, err := b.Inbox()
	if err != nil {
		return "", err
	}
	if len(docs) == 0 {
		return "Inbox empty.\n", nil
	}
	var out strings.Builder
	seen := map[string]string{}
	for _, d := range docs {
		state := "NEW"
		switch {
		case d.Problem != "":
			state = d.Problem + "; correct the file and rescan"
		case b.history.Sources[d.Hash] != "":
			state = "HISTORY (staged)"
		case b.historyEvidence(d.Hash):
			state = "HISTORY EVIDENCE"
		case d.InvoiceID != "":
			state = b.label(b.invoices[d.InvoiceID])
		case seen[d.Hash] != "":
			state = fmt.Sprintf("duplicate of %q", seen[d.Hash])
		default:
			seen[d.Hash] = d.Name
		}
		fmt.Fprintf(&out, "%s  %q  %s\n", d.ID(), d.Name, state)
	}
	return out.String(), nil
}

func pdfText(pdf []byte) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-", "-")
	cmd.Stdin = bytes.NewReader(pdf)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("pdftotext: %w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("extract locally with pdftotext: %w", err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return "", errors.New("no readable PDF text; use paper entry with a source reference or retry with a text PDF")
	}
	return text, nil
}

func (b *Books) Source(i Invoice) (string, error) {
	if i.Document == "" {
		return "Paper record: " + i.Entry.Source, nil
	}
	data, err := b.root.ReadFile(sourcePath(i.Document))
	if err != nil {
		return "", err
	}
	if digest(data) != i.Document {
		return "", fmt.Errorf("%s: original PDF changed", i.ID)
	}
	return pdfText(data)
}

func (b *Books) Paper(locator string) *Invoice {
	id := fmt.Sprintf("INV-%04d", len(b.invoices)+1)
	for next := len(b.invoices) + 2; b.invoices[id] != nil; next++ {
		id = fmt.Sprintf("INV-%04d", next)
	}
	i := &Invoice{ID: id, Forward: "0.00", Credits: "0.00"}
	i.Entry.Source = locator
	i.Entry.Postings = []wat.Posting{{}, {Account: b.chart.Payable}}
	return i
}

var monthLabel = regexp.MustCompile(`(?i)\b(January|February|March|April|May|June|July|August|September|October|November|December) [0-9]{4}\b`)
var chargeLine = regexp.MustCompile(`^\$\s*([0-9]+(?:,[0-9]{3})*\.[0-9]{2})\s+(.+)$`)
var negativeCharge = regexp.MustCompile(`(?:[-(]\s*\$|\$\s*[-(])\s*\d`)

// Recognize itemized monthly treatment bills. Never infer a line item from
// the remainder of the payment. Unknown items require a human classification.
func (b *Books) suggest(text string) *Invoice {
	i := b.Paper("")
	var items []wat.Posting
	var month string
	var subtotals []string
	var forwards []string
	for raw := range strings.Lines(text) {
		line := strings.Join(strings.Fields(raw), " ")
		for _, label := range monthLabel.FindAllString(line, -1) {
			start, err := time.Parse("January 2006", label)
			if err != nil {
				continue
			}
			if i.Month != "" && i.Month != start.Format("2006-01") {
				i.Hold = "multiple service months require allocation"
				continue
			}
			month = strings.ToLower(start.Month().String())
			i.Month = start.Format("2006-01")
			i.Entry.Date = start.AddDate(0, 1, -1).Format(time.DateOnly)
		}
		if negativeCharge.MatchString(line) {
			i.Hold = "negative charges require separate review"
		}
		m := chargeLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		amount := strings.ReplaceAll(m[1], ",", "")
		label := strings.ToLower(m[2])
		p := wat.Posting{Amount: amount}
		switch {
		case label == "total due":
			if i.Total != "" {
				i.Hold = "multiple totals require separate review"
			}
			i.Total = amount
			continue
		case strings.HasSuffix(label, " due"):
			if label == month+" due" {
				subtotals = append(subtotals, amount)
			} else {
				forwards = append(forwards, amount)
			}
			continue
		case strings.Contains(label, "balance forward"):
			forwards = append(forwards, amount)
			continue
		case strings.Contains(label, "credit"):
			i.Credits = amount
			continue
		case label == "water treatment operation", label == "water treatment operations":
			p.Account = b.chart.Operator
			i.Entry.Description = "Water treatment"
		case strings.HasSuffix(label, "gallon chlorine"), strings.HasSuffix(label, "gallons chlorine"):
			p.Account = b.chart.Chlorine
		}
		items = append(items, p)
	}
	if len(forwards) > 1 || len(subtotals) > 1 {
		i.Hold = "multiple balances or service subtotals require separate review"
	}
	if len(forwards) == 1 {
		i.Forward = forwards[0]
	}
	if len(subtotals) == 1 && i.Total == "" && i.Forward == "0.00" {
		i.Total = subtotals[0]
	}
	for _, name := range b.vendors {
		if strings.Contains(strings.ToLower(text), strings.ToLower(name)) {
			if i.Entry.Payee != "" {
				i.Entry.Payee = ""
				break
			}
			i.Entry.Payee = name
		}
	}
	if len(items) == 0 {
		items = append(items, wat.Posting{})
	}
	payable := wat.Posting{Account: b.chart.Payable}
	total, totalErr := wat.ParseCents(i.Total)
	prior, priorErr := wat.ParseCents(i.Forward)
	if totalErr == nil && priorErr == nil && total > prior && i.Credits == "0.00" {
		payable.Amount = wat.FormatCents(prior - total)
		if len(subtotals) == 1 {
			current, err := wat.ParseCents(subtotals[0])
			if err != nil || current != total-prior {
				i.Hold = "service subtotal disagrees with total due less balance forward"
			}
		}
	}
	i.Entry.Postings = append(items, payable)
	return i
}

func (b *Books) document(id string) (Document, []byte, error) {
	docs, err := b.Inbox()
	if err != nil {
		return Document{}, nil, err
	}
	var doc Document
	for _, d := range docs {
		if d.ID() == id && d.Hash != "" {
			if doc.Hash != "" && doc.Hash != d.Hash {
				return Document{}, nil, fmt.Errorf("ambiguous document ID %s", id)
			}
			doc = d
		}
	}
	if doc.Hash == "" {
		return Document{}, nil, fmt.Errorf("no readable document %q; check the inbox and retry", id)
	}
	data, err := b.root.ReadFile("inbox/" + doc.Name)
	if err != nil {
		return Document{}, nil, err
	}
	if digest(data) != doc.Hash {
		return Document{}, nil, errors.New("inbox document changed; rescan")
	}
	return doc, data, nil
}

func (b *Books) storeSource(doc Document, data []byte) error {
	dir := "sources/" + doc.Hash
	if err := b.root.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := b.directory(dir); err != nil {
		return err
	}
	path := sourcePath(doc.Hash)
	if doc.Journal {
		path = historyPath(doc.Hash)
	}
	if _, err := b.root.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return b.write(path, string(data), false)
	} else if err != nil {
		return err
	}
	if _, err := b.read(path); err != nil {
		return err
	}
	if b.files[path] != doc.Hash {
		return fmt.Errorf("%s: cannot verify existing original; inspect before retrying", path)
	}
	return nil
}

func (b *Books) Accept(id string, manual, apply bool) (string, error) {
	doc, data, err := b.document(id)
	if err != nil {
		return "", err
	}
	if doc.Journal {
		if manual {
			return "", errors.New("--manual applies only to PDF invoices")
		}
		return b.acceptHistory(doc, data, apply)
	}
	if b.historyEvidence(doc.Hash) {
		return "Already linked as historical evidence. No new invoice.\n", nil
	}
	if doc.InvoiceID != "" {
		return "Already accepted: " + b.label(b.invoices[doc.InvoiceID]) + "\n", nil
	}
	i := b.Paper("")
	if !manual {
		text, err := pdfText(data)
		if err != nil {
			return "", fmt.Errorf("%s: %w; original left in inbox. Use --manual to transcribe this PDF", doc.Name, err)
		}
		i = b.suggest(text)
	}
	i.Document, i.Entry.Source = doc.Hash, sourcePath(doc.Hash)
	if !apply {
		return "PREVIEW ONLY - " + b.label(i) + "\n" + i.journal(false) + "\nUse --apply to file this PDF for review.\n", nil
	}
	err = b.update(func() error {
		if err := b.storeSource(doc, data); err != nil {
			return err
		}
		return b.write(i.draftPath(), i.journal(false), false)
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Accepted %s for review: %s\nRun invoice review %s. No posting made.\n", id, b.label(i), i.ID), nil
}
