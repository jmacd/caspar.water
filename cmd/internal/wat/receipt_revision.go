package wat

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Handwritten entries can lack an ID or use posting features the form
// cannot round-trip. Keep the exact checked transaction and edit only
// standalone receipt comments within its hledger source range.
type receiptRevision struct {
	original *journalTransaction
	index    int
	links    []receipt
}

func (b *Books) receiptDraft(tx *journalTransaction) (*Draft, error) {
	if err := checkWorkingEntry(*tx); err != nil {
		return nil, err
	}
	target := b.transactionFile(*tx)
	if !b.Config.writableJournal(target) {
		return nil, fmt.Errorf("this journal is read-only")
	}
	d, err := b.newDraft(target)
	if err != nil {
		return nil, err
	}
	txs, err := b.transactions(b.Config.Journal)
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(txs, func(current journalTransaction) bool {
		return reflect.DeepEqual(current, *tx)
	})
	if index < 0 {
		return nil, fmt.Errorf("the checked transaction changed; run the checks again")
	}
	d.id = ""
	if len(tagValues(tx.Tags, "id")) != 0 {
		d.id, err = transactionID(*tx)
		if err != nil {
			return nil, err
		}
		for i, other := range txs {
			if i != index && slices.Contains(tagValues(other.Tags, "id"), d.id) {
				return nil, fmt.Errorf("duplicate transaction ID %q; resolve it before revising", d.id)
			}
		}
	}
	if err := b.checkRevisionLock(d.id); err != nil {
		return nil, err
	}
	start, end, err := entryOffsets(*tx, d.files[target].data)
	if err != nil {
		return nil, err
	}
	d.revision = &entryRevision{start: start, end: end, receiptOnly: &receiptRevision{original: tx, index: index}}
	if err := d.unchanged(); err != nil {
		return nil, err
	}
	return d, nil
}

func sameReceiptLinks(a, b []receipt) bool {
	if len(a) != len(b) {
		return false
	}
	for _, link := range a {
		if !slices.Contains(b, link) {
			return false
		}
	}
	return true
}

func (d *Draft) previewReceipts(links []receipt) (string, error) {
	d.text = ""
	r := d.revision.receiptOnly
	original := string(d.files[d.target].data[d.revision.start:d.revision.end])
	old := r.original.receipts
	if sameReceiptLinks(old, links) {
		return original, nil
	}
	if bankReceipt(old) != bankReceipt(links) {
		return "", fmt.Errorf("keep the statement receipt unchanged")
	}
	header, rest, ok := strings.Cut(original, "\n")
	if !ok {
		return "", fmt.Errorf("cannot locate the first posting")
	}
	eol := "\n"
	if strings.HasSuffix(header, "\r") {
		eol = "\r\n"
	}
	var out strings.Builder
	out.WriteString(header + "\n")
	for rest != "" {
		line, tail, _ := strings.Cut(rest, "\n")
		comment, ok := strings.CutPrefix(strings.TrimSpace(line), ";")
		if !ok {
			break
		}
		if value, ok := strings.CutPrefix(strings.TrimSpace(comment), "receipt:"); ok {
			link, err := parseReceipt(value)
			if err != nil {
				return "", err
			}
			if !slices.Contains(links, link) {
				rest = tail
				continue
			}
		}
		out.WriteString(line + "\n")
		rest = tail
	}
	for _, link := range links {
		if !slices.Contains(old, link) {
			out.WriteString("    ; receipt: " + link.String() + eol)
		}
	}
	out.WriteString(rest)
	r.links = slices.Clone(links)
	d.text = out.String()
	if d.text == original {
		d.text = ""
		return "", fmt.Errorf("only standalone receipt comments can be replaced here")
	}
	return d.text, nil
}

// Reparse the staged books under the journal lock. A receipt change cannot
// move the entry or change any posting, including its dates and comments.
func (r *receiptRevision) verify(txs []journalTransaction) error {
	if r.index >= len(txs) {
		return fmt.Errorf("checked transaction missing from proposed books")
	}
	tx := txs[r.index]
	if !sameReceiptLinks(tx.receipts, r.links) {
		return fmt.Errorf("receipt links differ from the selection; check for inline receipt comments")
	}
	otherTags := func(tx journalTransaction) [][2]string {
		var tags [][2]string
		for _, tag := range tx.Tags {
			if tag[0] != "receipt" {
				tags = append(tags, tag)
			}
		}
		return tags
	}
	before := *r.original
	before.Tags, tx.Tags = otherTags(before), otherTags(tx)
	tx.Comment, tx.receipts = before.Comment, before.receipts
	if !sameEvidenceTransaction(before, tx) {
		return fmt.Errorf("receipt edit would change other transaction data")
	}
	return nil
}
