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

const recognitionLockPrefix = "recognition-lock-"

func isRecognitionLock(tag [2]string) bool {
	return strings.HasPrefix(tag[0], recognitionLockPrefix)
}

type recognitionMarker struct {
	number int
	value  string
}

func (m recognitionMarker) name() string {
	return recognitionLockPrefix + strconv.Itoa(m.number)
}

func (m recognitionMarker) comment() string {
	return "    ; " + m.name() + ": " + m.value
}

func spreadKey(id string, number int) string {
	return fmt.Sprintf("spread-%x-%d", sha256.Sum256([]byte(id)), number)
}

// Hash parsed financial facts, not the text being annotated. In particular,
// another spread on a different posting must not invalidate the first one.
func recognitionMarkerFor(tx journalTransaction, number int, coverage, method string, lines []recognitionLine) (recognitionMarker, error) {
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
	h := sha256.New()
	fmt.Fprintf(h, "wat-recognition-1 %q %q %q %q %d %q %q\n",
		id, tx.Date, date(tx.Date2), transactionTag(tx, "bank-row"), number, coverage, method)
	for i, p := range tx.Postings {
		cents, err := recognitionCents(tx, i)
		if err != nil {
			return recognitionMarker{}, fmt.Errorf("%s posting %d: %w", id, i+1, err)
		}
		fmt.Fprintf(h, "payment %q %q %q %d\n", p.Account, date(p.Date), date(p.Date2), cents)
	}
	key := spreadKey(id, number)
	for i, line := range lines {
		fmt.Fprintf(h, "%s-%02d %s %q %q %d\n", key, i+1, line.date, line.debit, line.credit, line.cents)
	}
	return recognitionMarker{number, fmt.Sprintf("%s %s %x", coverage, method, h.Sum(nil))}, nil
}

// Insert after the existing id line, preserving the payment bytes and line endings.
func markerInsertion(tx journalTransaction, data []byte, markers []recognitionMarker) (evidenceEdit, error) {
	id, err := annotationEdit(tx, data, "id", "")
	if err != nil {
		return evidenceEdit{}, err
	}
	eol := "\n"
	if bytes.HasSuffix(data[id.start:id.end], []byte("\r\n")) {
		eol = "\r\n"
	}
	var text strings.Builder
	for _, m := range markers {
		text.WriteString(m.comment() + eol)
	}
	return evidenceEdit{start: id.end, end: id.end, text: []byte(text.String())}, nil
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
func (b *Books) RecognitionMarkers() (string, error) {
	if b.Config.EvidenceVersion != readableEvidenceVersion {
		return "", fmt.Errorf("recognition markers require evidence_version: 2")
	}
	d, err := b.NewDraft()
	if err != nil {
		return "", err
	}
	txs, err := b.transactions(b.Config.Journal, "--strict")
	if err != nil {
		return "", err
	}
	sources, state, err := b.recognitionEvidence()
	if err != nil {
		return "", err
	}
	if state != nil {
		d.inputs[filepath.Join(b.Config.root, recognitionSourcesFile)] = *state
	}
	locked, err := b.lockedTransactions()
	if err != nil {
		return "", err
	}
	seen := map[string]bool{}
	var instructions []string
	err = b.verifyRecognition(txs, sources, func(tx journalTransaction, entries []journalTransaction, m recognitionMarker) error {
		id := transactionTag(tx, "id")
		seen[id] = true
		if transactionTag(tx, m.name()) != "" {
			return nil
		}
		if locked[id] != nil {
			return fmt.Errorf("%s: payment %s is locked by finished reconciliation; reopen before adding a marker", b.transactionLocation(tx), id)
		}
		data := d.files[b.transactionFile(tx)].data
		edit, err := markerInsertion(tx, data, []recognitionMarker{m})
		if err != nil {
			return err
		}
		line := bytes.Count(data[:edit.start], []byte("\n"))
		path, err := filepath.Rel(b.Config.root, b.transactionFile(tx))
		if err != nil {
			return err
		}
		instructions = append(instructions, fmt.Sprintf("%s:%d  %s  posting %d (%d entries)\nAfter ; id: %s\n%s\n",
			filepath.ToSlash(path), line, tx.Date, m.number, len(entries), id, m.comment()))
		return nil
	})
	if err != nil {
		return "", err
	}
	for id := range sources {
		if !seen[id] {
			return "", fmt.Errorf("saved payment %s has no recognition schedule; review it before retiring %s", id, recognitionSourcesFile)
		}
	}
	if err := d.unchanged(); err != nil {
		return "", err
	}
	slices.Sort(instructions)
	if len(instructions) == 0 {
		return "No missing recognition markers. No files changed.\n", nil
	}
	return fmt.Sprintf("%d missing recognition marker(s). No files changed.\nInsert each line under its payment ID, before the postings. Rerun this command before archiving %s outside the workspace.\n\n%s",
		len(instructions), recognitionSourcesFile, strings.Join(instructions, "\n")), nil
}
