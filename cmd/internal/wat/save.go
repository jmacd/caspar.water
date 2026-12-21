package wat

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type fileState struct {
	data []byte
	mode os.FileMode
}

type Draft struct {
	books         *Books
	files         map[string]fileState
	inputs        map[string]fileState
	accounts      []string
	payees        []string
	accountSearch map[string]string
	history       completionHistory
	id            string
	text          string
	saved         bool
	statement     *statementDraft
	revision      *entryRevision
	target        string
}

func (b *Books) snapshot() (map[string]fileState, error) {
	text, err := b.run(b.Config.Journal, "files")
	if err != nil {
		return nil, err
	}
	files := make(map[string]fileState)
	for _, path := range strings.Split(strings.TrimSpace(text), "\n") {
		if !filepath.IsAbs(path) {
			path = filepath.Join(b.Config.root, path)
		}
		path = filepath.Clean(path)
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("resolve journal: %w", err)
		}
		if !within(b.Config.root, path) || path != real {
			return nil, fmt.Errorf("journals must be nonsymlink files inside the configuration directory: %s", path)
		}
		if ext := filepath.Ext(path); ext != ".journal" && ext != ".ledger" {
			return nil, fmt.Errorf("wat supports journal inputs only (.journal or .ledger): %s", path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("not a regular journal file: %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		files[path] = fileState{data: data, mode: info.Mode().Perm()}
	}
	for _, target := range b.Config.writableJournals() {
		if _, ok := files[target]; !ok {
			return nil, fmt.Errorf("writable journal must exist and be included in journal: %s", target)
		}
	}
	return files, nil
}

func (b *Books) NewDraft() (*Draft, error) {
	return b.newDraft(b.Config.ManualJournal)
}

func (b *Books) newDraft(target string) (*Draft, error) {
	if err := b.checkInputs(); err != nil {
		return nil, err
	}
	if !b.Config.writableJournal(target) {
		return nil, fmt.Errorf("draft target is not a configured writable journal: %s", target)
	}
	files, err := b.snapshot()
	if err != nil {
		return nil, err
	}
	if err := b.checkSyntax(b.Config.Journal); err != nil {
		return nil, err
	}
	postingAccounts, err := b.PostingAccounts()
	if err != nil {
		return nil, err
	}
	accounts := make([]string, 0, len(postingAccounts))
	accountSearch := make(map[string]string, len(postingAccounts))
	for _, account := range postingAccounts {
		accounts = append(accounts, account.Name)
		accountSearch[account.Name] = strings.Join(
			[]string{
				account.FormalCategory,
				account.Number,
				strings.ReplaceAll(account.FormalName, "-", " "),
				account.FormalComment,
			},
			" ",
		)
	}
	if b.registry != nil {
		for _, service := range b.registry.Services {
			label := b.registry.serviceLabel(service)
			for _, account := range service.accounts() {
				accountSearch[account] += " " + label
			}
		}
	}
	history, err := b.completionHistory()
	if err != nil {
		return nil, err
	}
	payees, err := b.declaredPayees()
	if err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	return &Draft{
		books: b, files: files, accounts: accounts, accountSearch: accountSearch,
		history: history, payees: payees, id: id, target: target, inputs: b.inputStates(),
	}, nil
}

func (d *Draft) Preview(entry Entry) (string, error) {
	d.text = ""
	if d.saved {
		return "", fmt.Errorf("this transaction has already been saved")
	}
	if d.revision == nil {
		entry.Payee = d.books.canonicalPayee(entry.Payee)
	}
	text, err := entry.render(d.accounts, d.id)
	if err != nil {
		return "", err
	}
	if d.statement != nil || d.revision != nil {
		if err := d.PreviewText(text); err != nil {
			return "", err
		}
	} else if err := d.requirePayee(strings.TrimSpace(entry.Payee)); err != nil {
		return "", err
	}
	d.text = text
	return text, nil
}

func (d *Draft) unchanged() error {
	if d.books.registryError != nil {
		return d.books.registryError
	}
	if err := unchangedInputs(d.inputs, d.books.Config.ChartDefs); err != nil {
		return err
	}
	current, err := d.books.snapshot()
	if err != nil {
		return err
	}
	if len(current) != len(d.files) {
		return fmt.Errorf("included journals changed; cancel and reopen the transaction")
	}
	for path, original := range d.files {
		state, ok := current[path]
		if !ok || state.mode != original.mode || !bytes.Equal(state.data, original.data) {
			return fmt.Errorf("journal changed: %s; cancel and reopen the transaction", path)
		}
	}
	return nil
}

func (d *Draft) proposed() []byte {
	return d.proposedText(d.text)
}

func (d *Draft) proposedText(text string) []byte {
	original := d.files[d.target].data
	if d.revision != nil {
		data := append([]byte{}, original[:d.revision.start]...)
		data = append(data, text...)
		return append(data, original[d.revision.end:]...)
	}
	separator := "\n"
	if len(original) != 0 && original[len(original)-1] != '\n' {
		separator = "\n\n"
	}
	return append(append(append([]byte{}, original...), separator...), text...)
}

func (d *Draft) validate(data []byte) error {
	return d.validateBooks(data, true)
}

func (d *Draft) withProposedBooks(proposed map[string][]byte, check func(string) error) (err error) {
	for path := range proposed {
		if _, ok := d.files[path]; !ok {
			return fmt.Errorf("proposed journal is not included in the books: %s", path)
		}
	}
	root, err := os.MkdirTemp("", "wat-validate-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	root = resolvedRoot
	staged := make(map[string]bool)
	var journal string
	for path, state := range d.files {
		relative, err := filepath.Rel(d.books.Config.root, path)
		if err != nil {
			return err
		}
		target := filepath.Join(root, relative)
		staged[target] = true
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		content := state.data
		if data, ok := proposed[path]; ok {
			content = data
		}
		if err := os.WriteFile(target, content, 0600); err != nil {
			return err
		}
		if path == d.books.Config.Journal {
			journal = target
		}
	}
	// Let hledger resolve includes; do not implement a second journal parser.
	// Absolute or escaping includes must not validate against the live books.
	listing, err := d.books.run(journal, "files")
	if err != nil {
		return err
	}
	included := make(map[string]bool)
	for _, path := range strings.Split(strings.TrimSpace(listing), "\n") {
		path = filepath.Clean(path)
		if !staged[path] {
			return fmt.Errorf("include escapes the validation workspace: %s; use relative journal includes", path)
		}
		included[path] = true
	}
	if len(included) != len(staged) {
		return fmt.Errorf("journal include set changed in validation")
	}
	return check(journal)
}

func (d *Draft) validateBooks(data []byte, requireDetail bool) error {
	return d.withProposedBooks(map[string][]byte{d.target: data}, func(journal string) error {
		if err := d.books.checkSyntax(journal); err != nil {
			return err
		}
		if !requireDetail {
			return nil
		}
		transactions, err := d.books.transactions(journal)
		if err != nil {
			return err
		}
		if d.books.Config.EvidenceVersion == readableEvidenceVersion {
			if err := d.books.validateReadableRecords(transactions, false); err != nil {
				return err
			}
		} else if hasFinalAssessment(transactions) {
			if _, _, err := d.books.billingRecords(transactions); err != nil {
				return err
			}
		}
		var selected []journalTransaction
		ids := 0
		for _, tx := range transactions {
			for _, tag := range tx.Tags {
				if tag[0] == "id" && tag[1] == d.id {
					ids++
					selected = append(selected, tx)
				}
			}
		}
		if ids != 1 {
			return fmt.Errorf("proposed books must contain exactly one entry with ID %q; found %d", d.id, ids)
		}
		if err := d.checkStatement(selected[0]); err != nil {
			return err
		}
		if err := d.requirePayee(selected[0].payee()); err != nil {
			return err
		}
		if err := checkServiceTransactions(d.books.registry, selected); err != nil {
			return err
		}
		return checkPostingAccounts(selected, d.accounts)
	})
}

func writeSynced(path string, data []byte, mode os.FileMode) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func (d *Draft) Save() (backup string, err error) {
	if d.saved || d.text == "" {
		return "", fmt.Errorf("preview an unsaved transaction before saving")
	}
	backup, d.saved, err = saveSingleFile(d.target, d.files[d.target], d.proposed(), d.unchanged, func() error {
		return d.validate(d.proposed())
	})
	return backup, err
}

func saveSingleFile(target string, state fileState, data []byte, unchanged, validate func() error) (backup string, saved bool, err error) {
	lockPath := target + ".wat-lock"
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", false, fmt.Errorf("acquire file lock (another wat writer or a stale lock): %w", err)
	}
	if err := lock.Close(); err != nil {
		return "", false, errors.Join(err, os.Remove(lockPath))
	}
	defer func() {
		if removeErr := os.Remove(lockPath); removeErr != nil {
			if saved {
				removeErr = fmt.Errorf("file saved, but lock cleanup failed: %w", removeErr)
			}
			err = errors.Join(err, removeErr)
		}
	}()
	if err := unchanged(); err != nil {
		return "", false, err
	}
	if err := validate(); err != nil {
		return "", false, fmt.Errorf("proposed books failed validation: %w", err)
	}
	directory := filepath.Dir(target)
	temporary, err := os.CreateTemp(directory, ".wat-save-")
	if err != nil {
		return "", false, err
	}
	tempPath := temporary.Name()
	if err := temporary.Close(); err != nil {
		return "", false, errors.Join(err, os.Remove(tempPath))
	}
	defer func() {
		if !saved {
			err = errors.Join(err, os.Remove(tempPath))
		}
	}()
	if err := writeSynced(tempPath, data, state.mode); err != nil {
		return "", false, err
	}
	previous, err := os.CreateTemp(directory, ".wat-backup-")
	if err != nil {
		return "", false, err
	}
	backup = previous.Name()
	if err := previous.Close(); err != nil {
		return backup, false, err
	}
	if err := writeSynced(backup, state.data, 0600); err != nil {
		return backup, false, fmt.Errorf("write recovery copy: %w", err)
	}
	if err := unchanged(); err != nil {
		return backup, false, err
	}
	if err := os.Rename(tempPath, target); err != nil {
		return backup, false, fmt.Errorf("replace file: %w", err)
	}
	saved = true
	dir, err := os.Open(directory)
	if err != nil {
		return backup, true, fmt.Errorf("file saved, but directory sync failed: %w", err)
	}
	syncErr := dir.Sync()
	closeErr := dir.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return backup, true, fmt.Errorf("file saved, but directory sync failed: %w", err)
	}
	return backup, true, nil
}
