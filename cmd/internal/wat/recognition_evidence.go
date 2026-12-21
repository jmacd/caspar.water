package wat

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

func (cfg Config) validateRecognitionRules() error {
	seen := map[string]bool{}
	for _, r := range cfg.RecognitionRules {
		if seen[r.Asset] {
			return fmt.Errorf("repeated recognition asset %q", r.Asset)
		}
		seen[r.Asset] = true
		roles := []struct{ name, path, prefix string }{{"asset", r.Asset, "Asset:174."}, {"expense", r.Expense, "Expense:"}}
		switch r.Kind {
		case "insurance":
			roles[1].prefix = "Expense:684."
			if r.Liability != "" {
				return fmt.Errorf("insurance recognition rule must not have a liability")
			}
		case "plant_tax":
			roles[1].prefix = "Expense:408.1"
			roles = append(roles, struct{ name, path, prefix string }{"liability", r.Liability, "Liability:236."})
		default:
			return fmt.Errorf("unrecognized recognition_rules kind %q", r.Kind)
		}
		for _, role := range roles {
			if !strings.HasPrefix(role.path, role.prefix) || !slices.Contains(cfg.postingAccounts(), role.path) {
				return fmt.Errorf("%s recognition %s %q must be a declared %s account", r.Kind, role.name, role.path, role.prefix)
			}
		}
	}
	return nil
}

func (cfg Config) recognitionRule(asset string) (recognitionRule, bool) {
	if cfg.EvidenceVersion != readableEvidenceVersion {
		return recognitionFor(asset)
	}
	for _, r := range cfg.RecognitionRules {
		if r.Asset == asset {
			n := 12
			if r.Kind == "plant_tax" {
				n = 6
			}
			return recognitionRule{r.Asset, r.Expense, r.Liability, n}, true
		}
	}
	return recognitionRule{}, false
}

func sameEvidenceTransaction(a, b journalTransaction) bool {
	a.Source, b.Source = nil, nil
	return reflect.DeepEqual(a, b)
}

func (b *Books) checkRecognitionPayments(sources map[string]journalTransaction, ids map[string][]journalTransaction) error {
	var problems []error
	for _, id := range slices.Sorted(maps.Keys(sources)) {
		expected := sources[id]
		switch matches := ids[id]; len(matches) {
		case 0:
			problems = append(problems, fmt.Errorf("recognition payment source %s is missing: %s %q saved at %s",
				id, expected.Date, expected.Description, b.transactionLocation(expected)))
		case 1:
			if !sameEvidenceTransaction(expected, matches[0]) {
				problems = append(problems, b.recognitionPaymentChange(id, expected, matches[0]))
			}
		default:
			var locations []string
			for _, match := range matches {
				locations = append(locations, b.transactionLocation(match))
			}
			problems = append(problems, fmt.Errorf("recognition payment source %s is ambiguous: %s", id, strings.Join(locations, ", ")))
		}
	}
	return errors.Join(problems...)
}

func (b *Books) recognitionPaymentChange(id string, saved, current journalTransaction) error {
	changes := []string{}
	if saved.Date != current.Date {
		changes = append(changes, "date")
	}
	if saved.Description != current.Description {
		changes = append(changes, "payee or memo")
	}
	if !reflect.DeepEqual(saved.Postings, current.Postings) {
		changes = append(changes, "postings")
	}
	detail := fmt.Sprintf("  Saved:   %s %q  (%s)\n  Current: %s %q  (%s)",
		saved.Date, saved.Description, b.transactionLocation(saved),
		current.Date, current.Description, b.transactionLocation(current))
	// Compare copies only to explain the mismatch, never to accept a revised payment.
	other := current
	other.Date, other.Description, other.Postings = saved.Date, saved.Description, saved.Postings
	if !sameEvidenceTransaction(saved, other) {
		changes = append(changes, "transaction metadata")
	}
	if len(changes) == 1 && saved.payee() != current.payee() &&
		strings.TrimPrefix(saved.Description, saved.payee()) == strings.TrimPrefix(current.Description, current.payee()) {
		changes[0] = "payee only"
		if b.Config.PayeeRegistry {
			detail += "\nFor a name correction, restore the saved payee in the live journal and declare the old spelling as an alias in payees.yaml."
		}
	}
	return fmt.Errorf("recognition payment source %s changed (%s)\n%s", id, strings.Join(changes, ", "), detail)
}

const sourceNotice = "; Expected payment sources for recognition. Evidence only: do not include in the books.\n"

// hledger inherits the Bank type tag onto payment postings. Keep the same
// two-line preamble length so saved source locations remain exact.
const sourceHeader = "commodity $  ; Recognition evidence only. Do not include in the books.\n" + bankDeclaration

func (b *Books) recognitionEvidence() (map[string]journalTransaction, *fileState, error) {
	path := filepath.Join(b.Config.root, recognitionSourcesFile)
	state, err := readNonsymlinkFileState(path, "recognition evidence")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	records, err := b.parseRecognitionSources(state.data)
	return records, &state, err
}

// Replace the old declaration-only include in memory, preserving evidence
// bytes and line numbers. Never include the master: it contains live payments.
func (b *Books) parseRecognitionSources(data []byte) (map[string]journalTransaction, error) {
	const oldHeader = sourceNotice + "include books/accounts.journal\n"
	if rest, ok := bytes.CutPrefix(data, []byte(oldHeader)); ok {
		data = append([]byte(sourceHeader), rest...)
	}
	listing, err := b.runInput("-", data, "files")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", recognitionSourcesFile, err)
	}
	if strings.TrimSpace(listing) != "-" {
		return nil, fmt.Errorf("%s must not include other journals", recognitionSourcesFile)
	}
	out, err := b.runInput("-", data, "print", "--output-format=json")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", recognitionSourcesFile, err)
	}
	txs, err := decodeTransactions(out)
	if err != nil {
		return nil, err
	}
	all := map[string]journalTransaction{}
	for _, tx := range txs {
		id, err := transactionID(tx)
		if err != nil {
			return nil, err
		}
		if len(tx.Source) != 2 || tx.Source[0].Name != "-" || tx.Source[1].Name != "-" {
			return nil, fmt.Errorf("recognition evidence %s did not originate in %s", id, recognitionSourcesFile)
		}
		for i := range tx.Source {
			tx.Source[i].Name = filepath.Join(b.Config.root, recognitionSourcesFile)
		}
		if _, dup := all[id]; dup {
			return nil, fmt.Errorf("duplicate recognition evidence for %s", id)
		}
		all[id] = tx
	}
	return all, nil
}

func (b *Books) validateReadableRecords(txs []journalTransaction, strictBilling bool) error {
	if _, _, err := b.billingRecords(txs); err != nil {
		return err
	}
	sources, _, err := b.recognitionEvidence()
	if err != nil {
		return err
	}
	for _, tx := range txs {
		if b.transactionFile(tx) == filepath.Join(b.Config.root, recognitionSourcesFile) {
			return fmt.Errorf("%s must not be included in the books", recognitionSourcesFile)
		}
	}
	if err = b.verifyRecognition(txs, sources, nil); err != nil {
		return err
	}
	if strictBilling {
		warn, err := priorBillingWarnings(txs, readableEvidenceVersion)
		if err != nil {
			return err
		}
		if warn != "" {
			return fmt.Errorf("billing evidence: %s", strings.TrimSpace(warn))
		}
	}
	return nil
}

// Publish a source before the journal save. A failure between saves leaves
// only a verified evidence record, never a booked schedule without its source.
func (p *recognitionPlan) preserveSource() error {
	d := p.snapshot
	b := d.books
	path := filepath.Join(b.Config.root, recognitionSourcesFile)
	existing, state, err := b.recognitionEvidence()
	if err != nil {
		return err
	}
	id := transactionTag(p.source, "id")
	if prior, ok := existing[id]; ok {
		if !sameEvidenceTransaction(prior, p.source) {
			return b.recognitionPaymentChange(id, prior, p.source)
		}
		d.inputs[path] = *state
		return nil
	}
	data := d.files[b.transactionFile(p.source)].data
	start, end, err := entryOffsets(p.source, data)
	if err != nil {
		return err
	}
	base := []byte(sourceHeader)
	if state != nil {
		base = state.data
	}
	proposed := bytes.Join([][]byte{base, data[start:end], nil}, []byte("\n"))
	validate := func() error {
		return d.withProposedBooks(nil, func(journal string) error {
			staged := *b
			staged.Config.root = filepath.Dir(filepath.Dir(journal))
			if err := createExclusiveFile(filepath.Join(staged.Config.root, recognitionSourcesFile), proposed); err != nil {
				return err
			}
			records, _, err := staged.recognitionEvidence()
			if err != nil {
				return err
			}
			if len(records) != len(existing)+1 || !sameEvidenceTransaction(records[id], p.source) {
				return fmt.Errorf("recognition evidence for %s cannot be preserved", id)
			}
			for key, prior := range existing {
				if !sameEvidenceTransaction(prior, records[key]) {
					return fmt.Errorf("recognition evidence for %s would change", key)
				}
			}
			return nil
		})
	}
	if state == nil {
		if err := validate(); err != nil {
			return err
		}
		if err := d.unchanged(); err != nil {
			return err
		}
		// Publish the complete file atomically; never overwrite a racing writer.
		tmp, err := os.CreateTemp(b.Config.root, ".wat-recognition-")
		if err != nil {
			return err
		}
		name := tmp.Name()
		err = tmp.Close()
		if err == nil {
			err = writeSynced(name, proposed, 0600)
		}
		if err == nil {
			err = os.Link(name, path)
		}
		if err == nil {
			err = syncDirectory(b.Config.root)
		}
		if err = errors.Join(err, os.Remove(name)); err != nil {
			return err
		}
	} else {
		if prior, ok := d.inputs[path]; ok && !bytes.Equal(prior.data, state.data) {
			return fmt.Errorf("recognition evidence changed; reopen the spread preview")
		}
		d.inputs[path] = *state
		if _, _, err := saveSingleFile(path, *state, proposed, d.unchanged, validate); err != nil {
			return err
		}
	}
	existing, state, err = b.recognitionEvidence()
	if err != nil {
		return err
	}
	if state == nil || !bytes.Equal(state.data, proposed) || !sameEvidenceTransaction(existing[id], p.source) {
		return fmt.Errorf("recognition source %s did not round-trip; no schedule posted", id)
	}
	d.inputs[path] = *state
	return nil
}
