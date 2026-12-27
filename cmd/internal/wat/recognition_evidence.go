package wat

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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
				roles = append(roles, struct{ name, path, prefix string }{"liability", r.Liability, "Liability:231."})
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

// Remove just the added lines for comparisons against a pre-marker payment.
// hledger starts a standalone posting comment with an empty inline comment.
func withoutPostingLocks(tx journalTransaction) journalTransaction {
	tx.Postings = slices.Clone(tx.Postings)
	for i := range tx.Postings {
		value := postingLock(tx, i+1)
		if value == "" {
			continue
		}
		p := &tx.Postings[i]
		p.Tags = slices.DeleteFunc(slices.Clone(p.Tags), func(t [2]string) bool { return t[0] == recognitionLock })
		var rest strings.Builder
		for line := range strings.Lines(p.Comment) {
			if strings.TrimSpace(line) != recognitionLock+": "+value {
				rest.WriteString(line)
			}
		}
		p.Comment = rest.String()
		if p.Comment == "\n" {
			p.Comment = ""
		}
	}
	return tx
}

func (b *Books) checkRecognitionPayments(sources map[string]journalTransaction, ids map[string][]journalTransaction) (map[string][]int, error) {
	var problems []error
	missing := false
	positions := make(map[string][]int)
	for _, id := range slices.Sorted(maps.Keys(sources)) {
		expected := sources[id]
		switch matches := ids[id]; len(matches) {
		case 0:
			missing = true
			problems = append(problems, fmt.Errorf("recognition payment source %s is missing: %s %q saved at %s",
				id, expected.Date, expected.Description, b.transactionLocation(expected)))
		case 1:
			current := withoutPostingLocks(matches[0])
			// During a manual migration the old copy and the new markers
			// coexist. Compare the old evidence without the added lock lines.
			if slices.ContainsFunc(current.Tags, isRecognitionLock) {
				current.Tags = slices.DeleteFunc(slices.Clone(current.Tags), isRecognitionLock)
				var comment strings.Builder
				for line := range strings.Lines(current.Comment) {
					if !strings.HasPrefix(strings.TrimSpace(line), recognitionLockPrefix) {
						comment.WriteString(line)
					}
				}
				current.Comment = comment.String()
			}
			// Match each saved posting exactly once. An unmarked schedule
			// still refers to its position in the saved copy, not the live file.
			if len(current.Postings) == len(expected.Postings) {
				order := make([]int, len(current.Postings))
				for i := range order {
					order[i] = i + 1
				}
				for i, want := range expected.Postings {
					for j := i; j < len(current.Postings); j++ {
						if reflect.DeepEqual(want, current.Postings[j]) {
							current.Postings[i], current.Postings[j] = current.Postings[j], current.Postings[i]
							order[i], order[j] = order[j], order[i]
							break
						}
					}
				}
				positions[id] = order
			}
			if !sameEvidenceTransaction(expected, current) {
				problems = append(problems, b.recognitionPaymentChange(id, expected, current))
			}
		default:
			var locations []string
			for _, match := range matches {
				locations = append(locations, b.transactionLocation(match))
			}
			problems = append(problems, fmt.Errorf("recognition payment source %s is ambiguous: %s", id, strings.Join(locations, ", ")))
		}
	}
	if missing {
		problems = append(problems, errors.New("The missing IDs above are from saved evidence, not the live books.\n"+
			"Find each original ; id: in books/ and check its journal is included in generated/books.journal.\n"+
			"Correct any moved files or paths in wat.yaml, then run wat check before retrying.\n"+
			"Do not include recognition-sources.journal or post the payments again."))
	}
	return positions, errors.Join(problems...)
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
	for _, tx := range txs {
		if b.transactionFile(tx) == filepath.Join(b.Config.root, recognitionSourcesFile) {
			return fmt.Errorf("%s must not be included in the books", recognitionSourcesFile)
		}
	}
	if err := b.verifyRecognition(txs, nil, nil); err != nil {
		return err
	}
	if strictBilling {
		warn, err := priorBillingWarnings(txs, b.Config.EvidenceVersion)
		if err != nil {
			return err
		}
		if warn != "" {
			return fmt.Errorf("billing evidence: %s", strings.TrimSpace(warn))
		}
	}
	return nil
}
