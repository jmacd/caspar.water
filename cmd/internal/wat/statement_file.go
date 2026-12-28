package wat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const extractSuffix = "-extract.json"

// The filename identifies the original PDF. Pending PDFs stay in memory
// until the parser returns verified rows.
type statementFile struct {
	source             string
	Hash               string          `json:"pdf_sha256"`
	RowsHash           string          `json:"rows_sha256,omitempty"`
	Extraction         json.RawMessage `json:"extraction,omitempty"`
	CheckPayees        json.RawMessage `json:"check_payees,omitempty"`
	AccountSuggestions json.RawMessage `json:"account_suggestions,omitempty"`
}

func isStatementFile(name string) bool {
	pdf, ok := strings.CutSuffix(name, extractSuffix)
	return ok && strings.EqualFold(filepath.Ext(pdf), ".pdf")
}

func (b *Books) statementPath(source string) string {
	return filepath.Join(b.Config.root, filepath.FromSlash(source)) + extractSuffix
}

func (b *Books) readStatementFile(source string) (*statementFile, error) {
	if !validReceiptPath(source) || !strings.EqualFold(filepath.Ext(source), ".pdf") {
		return nil, fmt.Errorf("invalid statement PDF path: %q", source)
	}
	path := b.statementPath(source)
	file := &statementFile{source: source}
	if err := decodeJSONFile(path, file); err != nil {
		return nil, fmt.Errorf("read statement extraction %s: %w", path, err)
	}
	if !validStatementHash(file.Hash) {
		return nil, fmt.Errorf("%s: invalid PDF fingerprint", path)
	}
	if file.Extraction == nil {
		if file.RowsHash != "" || file.CheckPayees != nil || file.AccountSuggestions != nil {
			return nil, fmt.Errorf("%s: statement cache is incomplete: missing extraction", path)
		}
	} else if !validStatementHash(file.RowsHash) {
		return nil, fmt.Errorf("%s: missing or invalid extracted row fingerprint", path)
	}
	return file, nil
}

// Scan only saved extractions. Pending PDFs come from the bank inbox,
// never from the other receipts in the same tree.
func (b *Books) statementFiles() (map[string]*statementFile, error) {
	files := make(map[string]*statementFile)
	root := filepath.Join(b.Config.root, receiptDir)
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("receipts is not a regular directory: %s", root)
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".") || !isStatementFile(entry.Name()) {
			return nil
		}
		rel, err := filepath.Rel(b.Config.root, path)
		if err != nil {
			return err
		}
		source := filepath.ToSlash(strings.TrimSuffix(rel, extractSuffix))
		file, err := b.readStatementFile(source)
		if err != nil {
			return err
		}
		if prior := files[file.Hash]; prior != nil {
			return fmt.Errorf("duplicate statement extractions for %s and %s", prior.source, source)
		}
		files[file.Hash] = file
		return nil
	})
	return files, err
}

// Even an unfinished statement commits its extracted account identifier
// to the bank account chosen at extraction time.
func (b *Books) verifyStatementAccounts() error {
	files, err := b.statementFiles()
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.Extraction == nil {
			continue
		}
		if _, err := b.decodeStatement(file.Extraction, file.Hash, file.source); err != nil {
			return fmt.Errorf("%s: %w", file.source, err)
		}
	}
	return nil
}

func (b *Books) verifyStatementPDF(source, hash string) error {
	_, err := b.checkedStatementHash(source, hash)
	return err
}

func (b *Books) checkedStatementHash(source, fingerprint string) (string, error) {
	data, err := b.readReceipt(source)
	if err != nil {
		return "", err
	}
	full := statementHash(data)
	if !bytes.HasPrefix(data, []byte("%PDF-")) || (fingerprint != full && fingerprint != receiptFingerprint(full)) {
		return "", fmt.Errorf("statement PDF does not match its fingerprint: %s", source)
	}
	return full, nil
}

func (b *Books) findStatement(files map[string]*statementFile, path string) (*statementFile, error) {
	source, hash, err := b.statementInput(path)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.source == source && file.Hash != hash {
			return nil, fmt.Errorf("statement PDF does not match its fingerprint: %s", source)
		}
	}
	if file := files[hash]; file != nil {
		if file.source != source {
			if err := b.verifyStatementPDF(file.source, hash); err != nil {
				return nil, err
			}
		}
		return file, nil
	}
	file := &statementFile{source: source, Hash: hash}
	files[hash] = file
	return file, nil
}

func (b *Books) availableStatements() (map[string]*statementFile, error) {
	files, err := b.statementFiles()
	if err != nil {
		return nil, err
	}
	for hash, source := range b.statementInbox {
		if files[hash] == nil {
			files[hash] = &statementFile{source: source, Hash: hash}
		}
	}
	return files, nil
}

func (b *Books) statementFileByHash(hash string) (*statementFile, error) {
	if !validStatementHash(hash) {
		return nil, fmt.Errorf("invalid statement fingerprint")
	}
	files, err := b.availableStatements()
	if err != nil {
		return nil, err
	}
	file := files[hash]
	if file == nil {
		return nil, fmt.Errorf("missing statement extraction for %s under receipts/", hash)
	}
	return file, nil
}

func (b *Books) verifiedStatementFile(source, fingerprint string) (*statementFile, error) {
	full, err := b.checkedStatementHash(source, fingerprint)
	if err != nil {
		return nil, err
	}
	file, err := b.readStatementFile(source)
	if err != nil {
		return nil, err
	}
	if file.Hash != full {
		return nil, fmt.Errorf("statement extraction does not match the PDF fingerprint: %s", source)
	}
	return file, nil
}

// A reader may take minutes. Recheck both files and publish the new section
// only if another operation hasn't changed the sidecar in the meantime.
func (b *Books) updateStatementFile(before, after *statementFile) (err error) {
	path := b.statementPath(before.source)
	lock := path + ".wat-lock"
	if err := createExclusiveFile(lock, nil); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()
	if before.Extraction == nil {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if err := b.verifyStatementPDF(before.source, before.Hash); err != nil {
				return err
			}
			data, err := json.MarshalIndent(after, "", "  ")
			if err != nil {
				return err
			}
			return createExclusiveFile(path, append(data, '\n'))
		} else if err != nil {
			return err
		}
	}
	current, err := b.verifiedStatementFile(before.source, before.Hash)
	if err != nil {
		return err
	}
	if current.RowsHash != before.RowsHash || !bytes.Equal(current.Extraction, before.Extraction) ||
		!bytes.Equal(current.CheckPayees, before.CheckPayees) || !bytes.Equal(current.AccountSuggestions, before.AccountSuggestions) {
		return fmt.Errorf("statement data changed during review; reopen %s", path)
	}
	return writePrivateJSON(path, after)
}

func (b *Books) loadStatementRows(path string, options StatementOptions, progress io.Writer) (*Statement, error) {
	if len(b.Config.BankAccounts) == 0 {
		return nil, fmt.Errorf("configure at least one bank_accounts entry before opening a statement")
	}
	files, err := b.statementFiles()
	if err != nil {
		return nil, err
	}
	file, err := b.findStatement(files, path)
	if err != nil {
		return nil, err
	}
	return b.extractOrResume(file, options, progress)
}

func (b *Books) ExtractPendingStatement(hash string, options StatementOptions, progress io.Writer) (*Statement, error) {
	if len(b.Config.BankAccounts) == 0 {
		return nil, fmt.Errorf("configure at least one bank_accounts entry before opening a statement")
	}
	file, err := b.statementFileByHash(hash)
	if err != nil {
		return nil, err
	}
	return b.extractOrResume(file, options, progress)
}

func (b *Books) extractOrResume(file *statementFile, options StatementOptions, progress io.Writer) (*Statement, error) {
	if err := b.verifyStatementPDF(file.source, file.Hash); err != nil {
		return nil, err
	}
	if file.Extraction != nil {
		if options.Extraction != "" {
			return nil, fmt.Errorf("statement already cached; omit --statement-extraction to reuse its stable row identities")
		}
		return b.decodeStatementFile(file)
	}
	if progress == nil {
		progress = io.Discard
	}
	path := filepath.Join(b.Config.root, filepath.FromSlash(file.source))
	data, err := b.extractStatement(path, options, progress)
	if err != nil {
		return nil, err
	}
	s, err := b.decodeStatement(data, file.Hash, file.source)
	if err != nil {
		return nil, err
	}
	next := *file
	next.Extraction, err = bindStatementExtraction(data, s.BankAccount)
	if err != nil {
		return nil, err
	}
	next.RowsHash = statementRowsHash(s.Rows)
	if err := b.updateStatementFile(file, &next); err != nil {
		return nil, err
	}
	return s, nil
}

func (b *Books) decodeStatementFile(file *statementFile) (*Statement, error) {
	if file.Extraction == nil {
		return nil, fmt.Errorf("%s: statement has not been extracted", file.source)
	}
	s, err := b.decodeStatement(file.Extraction, file.Hash, file.source)
	if err != nil {
		return nil, err
	}
	if file.RowsHash != statementRowsHash(s.Rows) {
		return nil, fmt.Errorf("%s: extracted statement rows changed; review the saved extraction", file.source)
	}
	if err := b.loadStatementCheckPayees(s, file.CheckPayees); err != nil {
		return nil, err
	}
	if err := loadStatementAccountSuggestions(s, file.AccountSuggestions); err != nil {
		return nil, err
	}
	return s, nil
}

func (b *Books) statementAt(source, hash string) (*Statement, error) {
	file, err := b.verifiedStatementFile(source, hash)
	if err != nil {
		return nil, err
	}
	return b.decodeStatementFile(file)
}

func (b *Books) cachedStatement(hash string) (*Statement, error) {
	file, err := b.statementFileByHash(hash)
	if err != nil {
		return nil, err
	}
	if err := b.verifyStatementPDF(file.source, hash); err != nil {
		return nil, err
	}
	return b.decodeStatementFile(file)
}

func (b *Books) PendingStatements() ([]*PendingStatement, error) {
	files, err := b.availableStatements()
	if err != nil {
		return nil, err
	}
	var pending []*PendingStatement
	for _, file := range files {
		if file.Extraction != nil {
			continue
		}
		if err := b.verifyStatementPDF(file.source, file.Hash); err != nil {
			return nil, err
		}
		pending = append(pending, &PendingStatement{Hash: file.Hash, Name: filepath.Base(file.source), Source: file.source})
	}
	slices.SortFunc(pending, func(a, b *PendingStatement) int {
		if byName := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); byName != 0 {
			return byName
		}
		return strings.Compare(a.Hash, b.Hash)
	})
	return pending, nil
}

func (b *Books) CachedStatements() ([]*Statement, error) {
	files, err := b.statementFiles()
	if err != nil {
		return nil, err
	}
	var statements []*Statement
	for _, file := range files {
		if file.Extraction == nil {
			continue
		}
		if err := b.verifyStatementPDF(file.source, file.Hash); err != nil {
			return nil, err
		}
		s, err := b.decodeStatementFile(file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.source, err)
		}
		statements = append(statements, s)
	}
	slices.SortFunc(statements, func(a, b *Statement) int {
		if byDate := strings.Compare(a.sortDate(), b.sortDate()); byDate != 0 {
			return byDate
		}
		return strings.Compare(a.Source, b.Source)
	})
	return statements, nil
}
