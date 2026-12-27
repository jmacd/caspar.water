package wat

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	recognitionLock       = "amortization"
	recognitionLockPrefix = "recognition-lock-" // Former transaction-level locks.
)

func isRecognitionLock(tag [2]string) bool {
	return strings.HasPrefix(tag[0], recognitionLockPrefix)
}

func postingLock(tx journalTransaction, number int) string {
	for _, tag := range tx.Postings[number-1].Tags {
		if tag[0] == recognitionLock {
			return tag[1]
		}
	}
	return ""
}

type recognitionMarker struct {
	number   int // Current posting position, used only to locate the line.
	schedule int // Stable within this payment, including old synthetic entry IDs.
	value    string
}

func (m recognitionMarker) comment() string {
	return "        ; " + recognitionLock + ": " + m.value
}

func spreadKey(id string, schedule int) string {
	return fmt.Sprintf("spread-%x-%d", sha256.Sum256([]byte(id)), schedule)
}

// A legacy checksum is accepted only on the original numbered transaction tag.
// New checksums bind the marked debit and the multiset of all payment postings.
func recognitionMarkerFor(tx journalTransaction, number, schedule int, coverage, method string, lines []recognitionLine, legacy bool) (recognitionMarker, error) {
	id, err := transactionID(tx)
	if err != nil {
		return recognitionMarker{}, err
	}
	date := func(d *string) string {
		if d == nil {
			return ""
		}
		return *d
	}
	facts := make([]string, len(tx.Postings))
	for i, p := range tx.Postings {
		cents, err := recognitionCents(tx, i)
		if err != nil {
			return recognitionMarker{}, fmt.Errorf("%s posting %d: %w", id, i+1, err)
		}
		facts[i] = fmt.Sprintf("payment %q %q %q %d\n", p.Account, date(p.Date), date(p.Date2), cents)
	}
	h := sha256.New()
	version := 1
	if !legacy {
		version = 2
	}
	fmt.Fprintf(h, "wat-recognition-%d %q %q %q %q %d %q %q\n",
		version, id, tx.Date, date(tx.Date2), bankReceipt(tx.receipts).key(), schedule, coverage, method)
	if !legacy {
		fmt.Fprint(h, "selected ", facts[number-1])
		slices.Sort(facts)
	}
	for _, fact := range facts {
		fmt.Fprint(h, fact)
	}
	key := spreadKey(id, schedule)
	for i, line := range lines {
		fmt.Fprintf(h, "%s-%02d %s %q %q %d\n", key, i+1, line.date, line.debit, line.credit, line.cents)
	}
	return recognitionMarker{number, schedule, fmt.Sprintf("%s %s %x", coverage, method, h.Sum(nil))}, nil
}

// Match the schedule by its checksum, never by the order of the marked
// postings. Old synthetic journals retain their original schedule IDs.
func (b *Books) resolveRecognition(tx journalTransaction, schedule int, coverage, method, oldLock string, legacyPosting int) (recognitionMarker, []recognitionLine, error) {
	id := transactionTag(tx, "id")
	var matched recognitionMarker
	var lines []recognitionLine
	hasMarker := false
	for i, p := range tx.Postings {
		value := postingLock(tx, i+1)
		if value == "" {
			continue
		}
		hasMarker = true
		r, ok := b.Config.recognitionRule(p.Account)
		if !ok || p.Date != nil || p.Date2 != nil {
			return matched, nil, fmt.Errorf("%s: recognition marker on unsupported posting %s", id, p.Account)
		}
		cents, err := recognitionCents(tx, i)
		if err != nil {
			return matched, nil, err
		}
		start, mode := coverage, method
		if start == "" {
			fields := strings.Fields(value)
			if len(fields) != 3 {
				return matched, nil, fmt.Errorf("%s: invalid amortization marker", id)
			}
			start, mode = fields[0], fields[1]
		}
		_, proposed, err := r.schedule(tx.Date, start, mode, cents)
		if err != nil {
			continue // A different kind of schedule on the same payment.
		}
		m, err := recognitionMarkerFor(tx, i+1, schedule, start, mode, proposed, false)
		if err != nil {
			return matched, nil, err
		}
		if m.value != value {
			continue
		}
		if matched.number != 0 || oldLock != "" {
			return matched, nil, fmt.Errorf("%s: duplicate recognition marker for schedule %d", id, schedule)
		}
		matched, lines = m, proposed
	}
	if matched.number != 0 {
		return matched, lines, nil
	}
	if legacyPosting == 0 {
		if hasMarker {
			return matched, nil, fmt.Errorf("%s: payment %s schedule %d recognition checksum mismatch; review the marked posting and schedule", b.transactionLocation(tx), id, schedule)
		}
		return matched, nil, fmt.Errorf("%s: payment %s schedule %d is missing its recognition marker; restore the prepaid posting lock or run wat recognition-markers to migrate existing evidence", b.transactionLocation(tx), id, schedule)
	}
	// The digest, numbered lock or exact pre-migration payment still
	// authenticates the original position. Verify it before offering a new lock.
	if legacyPosting > len(tx.Postings) {
		return matched, nil, fmt.Errorf("%s: posting %d out of range", id, legacyPosting)
	}
	p := tx.Postings[legacyPosting-1]
	r, ok := b.Config.recognitionRule(p.Account)
	if !ok || p.Date != nil || p.Date2 != nil {
		return matched, nil, fmt.Errorf("%s posting %d: unsupported recognition source", id, legacyPosting)
	}
	if postingLock(tx, legacyPosting) != "" {
		return matched, nil, fmt.Errorf("%s posting %d: recognition checksum mismatch", id, legacyPosting)
	}
	cents, err := recognitionCents(tx, legacyPosting-1)
	if err != nil {
		return matched, nil, err
	}
	_, lines, err = r.schedule(tx.Date, coverage, method, cents)
	if err != nil {
		return matched, nil, err
	}
	if oldLock != "" {
		legacy, err := recognitionMarkerFor(tx, schedule, schedule, coverage, method, lines, true)
		if err != nil {
			return matched, nil, err
		}
		if oldLock != legacy.value {
			return matched, nil, fmt.Errorf("%s: payment %s posting %d recognition checksum mismatch", b.transactionLocation(tx), id, schedule)
		}
	}
	m, err := recognitionMarkerFor(tx, legacyPosting, schedule, coverage, method, lines, false)
	return m, lines, err
}

// hledger supplies a transaction range, not posting ranges. Locate the
// selected line within that range; the staged reparse verifies attachment.
func markerInsertion(tx journalTransaction, data []byte, m recognitionMarker) (evidenceEdit, error) {
	start, end, err := entryOffsets(tx, data)
	if err != nil {
		return evidenceEdit{}, err
	}
	offset, number := start, 0
	for line := range bytes.SplitAfterSeq(data[start:end], []byte("\n")) {
		offset += len(line)
		text := strings.TrimSpace(string(line))
		if text == "" || strings.HasPrefix(text, ";") || (line[0] != ' ' && line[0] != '\t') {
			continue
		}
		number++
		if number != m.number {
			continue
		}
		account := tx.Postings[number-1].Account
		text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "* "), "! "))
		if text != account && !strings.HasPrefix(text, account+"  ") && !strings.HasPrefix(text, account+"\t") {
			break
		}
		eol := "\n"
		if bytes.HasSuffix(line, []byte("\r\n")) {
			eol = "\r\n"
		}
		insert := m.comment() + eol
		if !bytes.HasSuffix(line, []byte("\n")) {
			insert = eol + m.comment()
		}
		return evidenceEdit{offset, offset, []byte(insert)}, nil
	}
	return evidenceEdit{}, fmt.Errorf("%s: cannot safely locate prepaid posting %d in the original payment", transactionTag(tx, "id"), m.number)
}

func (p *recognitionPlan) checkPaymentWritable() error {
	b := p.snapshot.books
	if !b.Config.writableJournal(b.transactionFile(p.source)) {
		return fmt.Errorf("%s: payment journal is read-only; cannot add a recognition marker", b.transactionLocation(p.source))
	}
	locked, err := b.lockedTransactions()
	if err != nil {
		return err
	}
	if locked[transactionTag(p.source, "id")] != nil {
		return fmt.Errorf("%s: payment is locked by finished reconciliation; reopen before adding a recognition marker", b.transactionLocation(p.source))
	}
	return nil
}

// Stage both changes before either is published. In direct-file mode the
// payment and schedule may require two independent, recoverable saves.
func (p *recognitionPlan) applyMarked() (string, error) {
	d := p.snapshot
	b := d.books
	path := b.transactionFile(p.source)
	original := d.files[path]
	edit := p.paymentEdit
	marked := slices.Insert(slices.Clone(original.data), edit.start, edit.text...)
	schedule := d.proposedText(p.journal)
	proposed := map[string][]byte{path: marked}
	if path == d.target {
		proposed[path] = slices.Insert(schedule, edit.start, edit.text...)
	} else {
		proposed[d.target] = schedule
	}
	validate := func() error {
		return d.withProposedBooks(proposed, func(journal string) error {
			if err := b.checkSyntax(journal); err != nil {
				return err
			}
			txs, err := b.transactions(journal)
			if err != nil {
				return err
			}
			return b.validateReadableRecords(txs, false)
		})
	}
	paymentBackup, saved, err := saveSingleFile(path, original, proposed[path], d.unchanged, func() error {
		if err := p.checkPaymentWritable(); err != nil {
			return err
		}
		return validate()
	})
	if path == d.target {
		return paymentBackup, err
	}
	if !saved {
		return "", err
	}
	if err == nil {
		d.files[path] = fileState{data: marked, mode: original.mode}
		var scheduleBackup string
		scheduleBackup, saved, err = d.saveJournal(schedule, validate)
		if saved {
			backups := paymentBackup + " (payment)\n" + scheduleBackup + " (schedule)"
			if err != nil {
				return backups, fmt.Errorf("payment marker and schedule saved; do not reapply. Recovery copies: %s: %w", backups, err)
			}
			return backups, nil
		}
	}
	return paymentBackup, fmt.Errorf("incomplete spread: marker saved in %s but schedule not saved in %s; review and restore the payment from %s before retrying: %w", path, d.target, paymentBackup, err)
}

// RecognitionMarkers produces instructions only. Verification must complete
// before reporting any marker or recommending retirement of the old file.
func RecognitionMarkers(cfg Config) (string, error) {
	if cfg.EvidenceVersion != readableEvidenceVersion {
		return "", fmt.Errorf("recognition markers require evidence_version: 2")
	}
	b, err := openBooks(cfg, markerMigration)
	if err != nil {
		return "", err
	}
	d, err := b.NewDraft()
	if err != nil {
		return "", err
	}
	txs, err := b.transactions(b.Config.Journal, "--strict")
	if err != nil {
		return "", err
	}
	if _, _, err := b.billingRecords(txs); err != nil {
		return "", err
	}
	locked, err := b.lockedTransactions()
	if err != nil {
		return "", err
	}
	var instructions []string
	err = b.verifyRecognition(txs, d, func(tx journalTransaction, entries []journalTransaction, m recognitionMarker) error {
		id := transactionTag(tx, "id")
		if postingLock(tx, m.number) != "" {
			return nil
		}
		if locked[id] != nil {
			return fmt.Errorf("%s: payment %s is locked by finished reconciliation; reopen before adding a marker", b.transactionLocation(tx), id)
		}
		data := d.files[b.transactionFile(tx)].data
		edit, err := markerInsertion(tx, data, m)
		if err != nil {
			return err
		}
		line := 1 + bytes.Count(bytes.TrimRight(data[:edit.start], "\r\n"), []byte("\n"))
		path, err := filepath.Rel(b.Config.root, b.transactionFile(tx))
		if err != nil {
			return err
		}
		remove := ""
		old := recognitionLockPrefix + strconv.Itoa(m.schedule)
		if transactionTag(tx, old) != "" {
			remove = "Remove the old ; " + old + ": line from this payment.\n"
		}
		cents, err := recognitionCents(tx, m.number-1)
		if err != nil {
			return err
		}
		instructions = append(instructions, fmt.Sprintf("%s:%d  %s  id: %s (%d entries)\n%sAfter %s  $%s\n%s\n",
			filepath.ToSlash(path), line, tx.Date, id, len(entries), remove, tx.Postings[m.number-1].Account, formatCents(cents), m.comment()))
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := d.unchanged(); err != nil {
		return "", err
	}
	slices.Sort(instructions)
	if len(instructions) == 0 {
		return "No missing recognition markers. No files changed.\n", nil
	}
	return fmt.Sprintf("%d missing recognition marker(s). No files changed.\nInsert each indented comment directly below its prepaid posting, not under the payment ID. Leave synthetic entries unchanged. Rerun before archiving any %s outside the workspace.\n\n%s",
		len(instructions), recognitionSourcesFile, strings.Join(instructions, "\n")), nil
}
