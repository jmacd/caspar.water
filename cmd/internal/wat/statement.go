package wat

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

//go:embed statement_parser.py
var statementParser string

var errStatementAzureUnauthorized = errors.New("Azure rejected both attempts (401 Unauthorized). Quit Wat and restart with a fresh Azure token. If you use wat/run.sh, run bash wat/run.sh again.")

func (s statementAISettings) runReader(ctx context.Context, progress io.Writer, input []byte, script, path string, extra ...string) ([]byte, error) {
	args := append([]string{"-c", script, path, s.APIBase, s.APIVersion, s.Model}, extra...)
	for attempt := 1; ; attempt++ {
		cmd := exec.CommandContext(ctx, s.Python, args...)
		cmd.Stdin = bytes.NewReader(input)
		cmd.Stderr = progress
		data, err := cmd.Output()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Both readers use exit 77 only for an explicit Azure HTTP 401.
		// Don't replay a timeout (unknown delivery) or a rejected bank result.
		var exit *exec.ExitError
		if s.Provider != "azure" || !errors.As(err, &exit) || exit.ExitCode() != 77 {
			return data, err
		}
		if attempt == 2 {
			return nil, errStatementAzureUnauthorized
		}
		fmt.Fprintln(progress, "Azure returned 401. Retrying this step once.")
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

type Statement struct {
	Hash, Source             string
	BankAccount              string
	Period                   *StatementPeriod
	OpeningCents             int64
	ClosingCents             int64
	Rows                     []StatementRow
	Warnings                 []string
	checkPayees              map[int]statementCheckPayee
	checkPayeesLoaded        bool
	accountSuggestions       map[int]statementAccountSuggestion
	accountSuggestionsLoaded bool
}

type StatementPeriod struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type StatementRow struct {
	Date, Description string
	Cents             int64
	Reference         string
}

type StatementOptions struct {
	Extraction string
}

type PendingStatement struct {
	Hash, Name, Source string
}

type statementSourceMetadata struct {
	Name string `json:"name"`
}

func (b *Books) ImportStatementInbox(path string, progress io.Writer) error {
	if progress == nil {
		progress = io.Discard
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("open statement inbox: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("statement inbox is not a regular directory: %s", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("read statement inbox: %w", err)
	}
	for _, entry := range entries {
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".pdf") {
			continue
		}
		entryInfo, err := entry.Info()
		if err != nil {
			return fmt.Errorf("inspect statement inbox file %q: %w", entry.Name(), err)
		}
		if !entryInfo.Mode().IsRegular() || entryInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("statement inbox PDF is not a regular file: %s", filepath.Join(path, entry.Name()))
		}
		statementPath := filepath.Join(path, entry.Name())
		imported, err := b.importPendingStatement(statementPath, entry.Name())
		if err != nil {
			return fmt.Errorf("import statement inbox file %q: %w", entry.Name(), err)
		}
		if imported {
			fmt.Fprintln(progress, "Copied statement inbox file into accounting storage:", entry.Name())
		}
	}
	return nil
}

func (b *Books) importPendingStatement(path, name string) (bool, error) {
	pdf, err := readStatementPDF(path)
	if err != nil {
		return false, err
	}
	hash := statementHash(pdf)
	root, err := b.prepareStatementCacheRoot()
	if err != nil {
		return false, err
	}
	dir := filepath.Join(root, hash)
	if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("statement cache is not a regular directory: %s", dir)
		}
		if _, err := validatedStatementPDF(dir, hash); err != nil {
			return false, err
		}
		extracted := filepath.Join(dir, "extracted.json")
		if info, err := os.Lstat(extracted); err == nil {
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return false, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", dir)
			}
			return false, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
		if _, err := b.pendingStatement(hash); err != nil {
			return false, err
		}
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	stage, err := os.MkdirTemp(root, ".import-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(stage)
	if err := createSyncedFile(filepath.Join(stage, "original.pdf"), pdf, 0600); err != nil {
		return false, err
	}
	metadata, err := json.Marshal(statementSourceMetadata{Name: name})
	if err != nil {
		return false, err
	}
	metadata = append(metadata, '\n')
	if err := createSyncedFile(filepath.Join(stage, "source.json"), metadata, 0600); err != nil {
		return false, err
	}
	stageDir, err := os.Open(stage)
	if err != nil {
		return false, err
	}
	if err := errors.Join(stageDir.Sync(), stageDir.Close()); err != nil {
		return false, err
	}
	if err := os.Rename(stage, dir); err != nil {
		return false, fmt.Errorf("publish pending statement: %w", err)
	}
	parent, err := os.Open(root)
	if err != nil {
		return false, err
	}
	if err := errors.Join(parent.Sync(), parent.Close()); err != nil {
		return false, fmt.Errorf("statement imported but directory sync failed: %w", err)
	}
	return true, nil
}

func (s *Statement) key(index int) string {
	return fmt.Sprintf("%s/%d", s.Hash, index+1)
}

func descriptionKey(text string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(text), " "))))
	return hex.EncodeToString(sum[:])
}

func (b *Books) LoadStatement(path string, options StatementOptions, progress io.Writer) (*Statement, error) {
	statement, err := b.loadStatementRows(path, options, progress)
	if err != nil {
		return nil, err
	}
	if options.Extraction == "" {
		if err := b.EnsureStatementCheckPayees(statement, progress); err != nil {
			return nil, fmt.Errorf("verified bank rows are saved; check suggestions unavailable: %w", err)
		}
	}
	return statement, nil
}

func (b *Books) loadStatementRows(path string, options StatementOptions, progress io.Writer) (*Statement, error) {
	if progress == nil {
		progress = io.Discard
	}
	if len(b.Config.BankAccounts) == 0 {
		return nil, fmt.Errorf("configure at least one bank_accounts entry before opening a statement")
	}
	pdf, err := readStatementPDF(path)
	if err != nil {
		return nil, err
	}
	hash := statementHash(pdf)
	root, err := b.prepareStatementCacheRoot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, hash)
	if _, err := os.Lstat(dir); err == nil {
		if info, extractedErr := os.Lstat(filepath.Join(dir, "extracted.json")); extractedErr == nil {
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", dir)
			}
			if options.Extraction != "" {
				return nil, fmt.Errorf("statement already cached; omit --statement-extraction to reuse its stable row identities")
			}
			return b.cachedStatement(hash)
		} else if !os.IsNotExist(extractedErr) {
			return nil, extractedErr
		}
		if _, err := b.pendingStatement(hash); err != nil {
			return nil, err
		}
		return b.ExtractPendingStatement(hash, options, progress)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	stage, err := os.MkdirTemp(root, ".extract-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := os.RemoveAll(stage); err != nil {
			fmt.Fprintf(progress, "Statement temporary-file cleanup failed: %v\n", err)
		}
	}()
	pdfFile, err := os.CreateTemp(stage, ".source-")
	if err != nil {
		return nil, err
	}
	if err := pdfFile.Close(); err != nil {
		return nil, err
	}
	if err := writeSynced(pdfFile.Name(), pdf, 0600); err != nil {
		return nil, err
	}
	stagedPDF := filepath.Join(stage, "original.pdf")
	if err := os.Rename(pdfFile.Name(), stagedPDF); err != nil {
		return nil, err
	}
	data, err := b.extractStatement(stagedPDF, options, progress)
	if err != nil {
		return nil, err
	}
	statement, err := b.decodeStatement(data, hash, dir)
	if err != nil {
		return nil, err
	}
	data, err = bindStatementExtraction(data, statement.BankAccount)
	if err != nil {
		return nil, err
	}
	extractionFile, err := os.CreateTemp(stage, ".source-")
	if err != nil {
		return nil, err
	}
	if err := extractionFile.Close(); err != nil {
		return nil, err
	}
	if err := writeSynced(extractionFile.Name(), data, 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(extractionFile.Name(), filepath.Join(stage, "extracted.json")); err != nil {
		return nil, err
	}
	stageDir, err := os.Open(stage)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(stageDir.Sync(), stageDir.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(stage, dir); err != nil {
		return nil, fmt.Errorf("publish statement cache: %w", err)
	}
	parent, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(parent.Sync(), parent.Close()); err != nil {
		return nil, fmt.Errorf("statement cached but directory sync failed: %w", err)
	}
	return statement, nil
}

func readStatementPDF(path string) ([]byte, error) {
	pdf, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read statement PDF: %w", err)
	}
	if !strings.HasPrefix(string(pdf), "%PDF-") {
		return nil, fmt.Errorf("statement must be a PDF")
	}
	return pdf, nil
}

func createSyncedFile(path string, data []byte, mode os.FileMode) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func statementHash(pdf []byte) string {
	sum := sha256.Sum256(pdf)
	return hex.EncodeToString(sum[:])
}

func (b *Books) prepareStatementCacheRoot() (string, error) {
	root := filepath.Join(b.Config.Sources, "statements")
	relative, err := filepath.Rel(b.Config.root, root)
	if err != nil || !filepath.IsLocal(relative) {
		return "", fmt.Errorf("statement source directory must be inside the workspace")
	}
	current := b.Config.root
	for _, component := range strings.Split(relative, string(filepath.Separator)) {
		current = filepath.Join(current, component)
		if err := os.Mkdir(current, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err := os.Lstat(current)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("statement source path is not a regular directory: %s", current)
		}
	}
	return root, nil
}

func (b *Books) extractStatement(path string, options StatementOptions, progress io.Writer) ([]byte, error) {
	if options.Extraction != "" {
		data, err := os.ReadFile(options.Extraction)
		if err != nil {
			return nil, fmt.Errorf("statement extraction failed: %w", err)
		}
		return data, nil
	}
	settings, err := b.statementAISettings()
	if err != nil {
		return nil, fmt.Errorf("uncached PDF: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	fmt.Fprintf(progress, "Extracting bank statement with configured %s model %s; no journal entries will be written.\n", settings.Provider, settings.Model)
	data, err := settings.runReader(ctx, progress, nil, statementParser, path)
	if err != nil {
		return nil, fmt.Errorf("statement extraction failed: %w", err)
	}
	return data, nil
}

func (b *Books) ExtractPendingStatement(hash string, options StatementOptions, progress io.Writer) (*Statement, error) {
	if progress == nil {
		progress = io.Discard
	}
	if len(b.Config.BankAccounts) == 0 {
		return nil, fmt.Errorf("configure at least one bank_accounts entry before opening a statement")
	}
	pending, err := b.pendingStatement(hash)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(b.Config.root, filepath.Dir(pending.Source))
	extracted := filepath.Join(dir, "extracted.json")
	if info, err := os.Lstat(extracted); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", dir)
		}
		if options.Extraction != "" {
			return nil, fmt.Errorf("statement already cached; omit extraction options to reuse its stable row identities")
		}
		return b.cachedStatement(hash)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	data, err := b.extractStatement(filepath.Join(dir, "original.pdf"), options, progress)
	if err != nil {
		return nil, err
	}
	statement, err := b.decodeStatement(data, hash, dir)
	if err != nil {
		return nil, err
	}
	data, err = bindStatementExtraction(data, statement.BankAccount)
	if err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(dir, ".extracted-")
	if err != nil {
		return nil, err
	}
	tempName := temp.Name()
	if err := temp.Close(); err != nil {
		return nil, err
	}
	defer os.Remove(tempName)
	if err := writeSynced(tempName, data, 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(tempName, extracted); err != nil {
		return nil, fmt.Errorf("publish statement extraction: %w", err)
	}
	cacheDir, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(cacheDir.Sync(), cacheDir.Close()); err != nil {
		return nil, fmt.Errorf("statement extracted but directory sync failed: %w", err)
	}
	return statement, nil
}

func (b *Books) statementCacheRoot() (string, error) {
	root := filepath.Join(b.Config.Sources, "statements")
	relative, err := filepath.Rel(b.Config.root, root)
	if err != nil || !filepath.IsLocal(relative) {
		return "", fmt.Errorf("statement source directory must be inside the workspace")
	}
	current := b.Config.root
	for _, component := range strings.Split(relative, string(filepath.Separator)) {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("statement source path is not a regular directory: %s", current)
		}
	}
	return root, nil
}

func validatedStatementPDF(dir, hash string) ([]byte, error) {
	path := filepath.Join(dir, "original.pdf")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", dir)
	}
	pdf, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read cached statement PDF: %w", err)
	}
	if statementHash(pdf) != hash {
		return nil, fmt.Errorf("cached statement PDF does not match its fingerprint: %s", dir)
	}
	return pdf, nil
}

func (b *Books) pendingStatement(hash string) (*PendingStatement, error) {
	fingerprint, err := hex.DecodeString(hash)
	if err != nil || len(fingerprint) != sha256.Size || hash != strings.ToLower(hash) {
		return nil, fmt.Errorf("invalid statement cache fingerprint")
	}
	root, err := b.statementCacheRoot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, hash)
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("statement cache is not a regular directory: %s", dir)
	}
	if _, err := validatedStatementPDF(dir, hash); err != nil {
		return nil, err
	}
	sourcePath := filepath.Join(dir, "source.json")
	info, err = os.Lstat(sourcePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", dir)
	}
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("read pending statement source: %w", err)
	}
	var metadata statementSourceMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("decode pending statement source: %w", err)
	}
	if metadata.Name == "" || filepath.Base(metadata.Name) != metadata.Name || !strings.EqualFold(filepath.Ext(metadata.Name), ".pdf") {
		return nil, fmt.Errorf("invalid pending statement source name: %s", sourcePath)
	}
	source, err := filepath.Rel(b.Config.root, filepath.Join(dir, "original.pdf"))
	if err != nil || !filepath.IsLocal(source) {
		return nil, fmt.Errorf("pending statement source must be inside the workspace")
	}
	return &PendingStatement{Hash: hash, Name: metadata.Name, Source: filepath.ToSlash(source)}, nil
}

func (b *Books) PendingStatements() ([]*PendingStatement, error) {
	root, err := b.statementCacheRoot()
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("list pending statements: %w", err)
	}
	var statements []*PendingStatement
	for _, entry := range dirs {
		hash := entry.Name()
		fingerprint, err := hex.DecodeString(hash)
		if err != nil || len(fingerprint) != sha256.Size || hash != strings.ToLower(hash) {
			continue
		}
		if info, err := os.Lstat(filepath.Join(root, hash, "extracted.json")); err == nil {
			if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", filepath.Join(root, hash))
			}
			continue
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		statement, err := b.pendingStatement(hash)
		if err != nil {
			return nil, fmt.Errorf("pending statement %s: %w", hash, err)
		}
		statements = append(statements, statement)
	}
	slices.SortStableFunc(statements, func(a, b *PendingStatement) int {
		if byName := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); byName != 0 {
			return byName
		}
		return strings.Compare(a.Hash, b.Hash)
	})
	return statements, nil
}

func (b *Books) cachedStatement(hash string) (*Statement, error) {
	if len(b.Config.BankAccounts) == 0 {
		return nil, fmt.Errorf("configure at least one bank_accounts entry before opening a statement")
	}
	fingerprint, err := hex.DecodeString(hash)
	if err != nil || len(fingerprint) != sha256.Size || hash != strings.ToLower(hash) {
		return nil, fmt.Errorf("invalid statement cache fingerprint")
	}
	root, err := b.statementCacheRoot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, hash)
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("statement cache is not a regular directory: %s", dir)
	}
	if _, err := validatedStatementPDF(dir, hash); err != nil {
		return nil, err
	}
	extracted := filepath.Join(dir, "extracted.json")
	info, err = os.Lstat(extracted)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("statement cache is incomplete or contains nonregular files: %s", dir)
	}
	data, err := os.ReadFile(extracted)
	if err != nil {
		return nil, fmt.Errorf("read cached statement: %w", err)
	}
	statement, err := b.decodeStatement(data, hash, dir)
	if err != nil {
		return nil, err
	}
	if err := b.loadStatementCheckPayees(statement, dir); err != nil {
		return nil, err
	}
	if err := loadStatementAccountSuggestions(statement, dir); err != nil {
		return nil, err
	}
	return statement, nil
}

func (s *Statement) sortDate() string {
	if s.Period != nil {
		return s.Period.Start
	}
	first := ""
	for _, row := range s.Rows {
		if first == "" || row.Date < first {
			first = row.Date
		}
	}
	return first
}

func (b *Books) CachedStatements() ([]*Statement, error) {
	root, err := b.statementCacheRoot()
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("list cached statements: %w", err)
	}
	var statements []*Statement
	for _, dir := range dirs {
		hash := dir.Name()
		fingerprint, err := hex.DecodeString(hash)
		if err != nil || len(fingerprint) != sha256.Size || hash != strings.ToLower(hash) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, hash, "extracted.json")); os.IsNotExist(err) {
			if _, err := b.pendingStatement(hash); err != nil {
				return nil, fmt.Errorf("pending statement %s: %w", hash, err)
			}
			continue
		} else if err != nil {
			return nil, err
		}
		statement, err := b.cachedStatement(hash)
		if err != nil {
			return nil, fmt.Errorf("cached statement %s: %w", hash, err)
		}
		statements = append(statements, statement)
	}
	slices.SortStableFunc(statements, func(a, b *Statement) int {
		return strings.Compare(a.sortDate(), b.sortDate())
	})
	return statements, nil
}

func (b *Books) decodeStatement(data []byte, hash, dir string) (*Statement, error) {
	var raw struct {
		Period       *StatementPeriod `json:"wat_statement_period"`
		BankAccount  string           `json:"wat_bank_account"`
		Transactions []struct {
			Date        string `json:"booking_date"`
			Description string `json:"description"`
			Currency    string `json:"currency"`
			Amount      string `json:"amount"`
			AccountID   string `json:"account_id"`
			Reference   string `json:"reference"`
		} `json:"transactions"`
		Verification *struct {
			Opening string `json:"opening_balance"`
			Closing string `json:"closing_balance"`
		} `json:"verification"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode statement extraction: %w", err)
	}
	if raw.Verification == nil || len(raw.Transactions) == 0 {
		return nil, fmt.Errorf("statement must contain transactions and opening/closing balances")
	}
	if raw.Period != nil {
		start, startErr := time.Parse("2006-01-02", raw.Period.Start)
		end, endErr := time.Parse("2006-01-02", raw.Period.End)
		if startErr != nil || endErr != nil || end.Before(start) {
			return nil, fmt.Errorf("statement period requires valid YYYY-MM-DD start/end dates in order")
		}
	}
	opening, err := ParseCents(raw.Verification.Opening)
	if err != nil {
		return nil, fmt.Errorf("statement opening balance: %w", err)
	}
	closing, err := ParseCents(raw.Verification.Closing)
	if err != nil {
		return nil, fmt.Errorf("statement closing balance: %w", err)
	}
	source, err := filepath.Rel(b.Config.root, filepath.Join(dir, "original.pdf"))
	if err != nil {
		return nil, err
	}
	extractedAccountID := ""
	for _, tx := range raw.Transactions {
		identifier := normalizeAccountIdentifier(tx.AccountID)
		if identifier == "" {
			return nil, fmt.Errorf("statement extraction did not identify its bank account")
		}
		if extractedAccountID != "" && extractedAccountID != identifier {
			return nil, fmt.Errorf("statement extraction returned inconsistent bank account identifiers")
		}
		extractedAccountID = identifier
	}
	bankAccount, err := b.statementBankAccount(raw.BankAccount, extractedAccountID)
	if err != nil {
		return nil, err
	}
	result := &Statement{
		Hash: hash, Source: filepath.ToSlash(source), BankAccount: bankAccount.Account, Period: raw.Period,
		OpeningCents: opening, ClosingCents: closing, Warnings: raw.Warnings,
	}
	total := big.NewInt(opening)
	zeroRows := 0
	for i, tx := range raw.Transactions {
		_, dateErr := time.Parse("2006-01-02", tx.Date)
		cents, amountErr := ParseCents(tx.Amount)
		if dateErr != nil {
			return nil, fmt.Errorf("statement row %d must have a valid YYYY-MM-DD date", i+1)
		}
		if raw.Period != nil && (tx.Date < raw.Period.Start || tx.Date > raw.Period.End) {
			return nil, fmt.Errorf("statement row %d is outside its statement period", i+1)
		}
		if amountErr != nil {
			return nil, fmt.Errorf("statement row %d requires an exact decimal amount", i+1)
		}
		if cents == 0 {
			zeroRows++
			continue
		}
		if tx.Currency != "USD" {
			return nil, fmt.Errorf("statement row %d requires USD currency", i+1)
		}
		if strings.TrimSpace(tx.Description) == "" || !singleLine(tx.Description) || strings.ContainsAny(tx.Description, ";|") {
			return nil, fmt.Errorf("statement row %d requires a single-line description without journal delimiters ';' or '|'", i+1)
		}
		if !singleLine(tx.Reference) || strings.Contains(tx.Reference, ",") {
			return nil, fmt.Errorf("statement row %d requires a single-line reference without commas", i+1)
		}
		total.Add(total, big.NewInt(cents))
		result.Rows = append(result.Rows, StatementRow{
			Date: tx.Date, Description: tx.Description, Cents: cents, Reference: strings.TrimSpace(tx.Reference),
		})
	}
	if total.Cmp(big.NewInt(closing)) != 0 {
		return nil, fmt.Errorf("statement transactions do not match opening and closing balances; review the extraction against the PDF")
	}
	if zeroRows != 0 {
		label := "rows"
		if zeroRows == 1 {
			label = "row"
		}
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Ignored %d zero-amount statement %s; no ledger posting is required.",
			zeroRows, label,
		))
	}
	return result, nil
}

func normalizeAccountIdentifier(text string) string {
	var normalized strings.Builder
	for _, r := range strings.ToUpper(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			normalized.WriteRune(r)
		}
	}
	return normalized.String()
}

func (b *Books) statementBankAccount(bound, extractedIdentifier string) (BankAccountConfig, error) {
	var matches []BankAccountConfig
	for _, bank := range b.Config.BankAccounts {
		suffix := normalizeAccountIdentifier(bank.Account[strings.LastIndex(bank.Account, ":")+1:])
		if strings.HasSuffix(extractedIdentifier, suffix) {
			matches = append(matches, bank)
		}
	}
	if len(matches) != 1 {
		return BankAccountConfig{}, fmt.Errorf("statement account identifier must match exactly one configured bank account; matched %d", len(matches))
	}
	if bound != "" && bound != matches[0].Account {
		return BankAccountConfig{}, fmt.Errorf("statement cache is bound to bank account %q but its extracted identifier matches %q", bound, matches[0].Account)
	}
	return matches[0], nil
}

func bindStatementExtraction(data []byte, bankAccount string) ([]byte, error) {
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decode statement extraction for account binding: %w", err)
	}
	if existing, ok := document["wat_bank_account"]; ok && existing != bankAccount {
		return nil, fmt.Errorf("statement extraction is already bound to a different bank account")
	}
	document["wat_bank_account"] = bankAccount
	bound, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode statement account binding: %w", err)
	}
	return append(bound, '\n'), nil
}

func bankAmount(tx journalTransaction, account string) (int64, error) {
	var amounts []ledgerAmount
	for _, posting := range tx.Postings {
		if posting.Account != account {
			continue
		}
		if posting.Type != "RegularPosting" {
			return 0, fmt.Errorf("bank posting must be a regular posting")
		}
		amounts = append(amounts, posting.Amounts...)
	}
	cents, err := usdAmountsCents(amounts)
	if err != nil {
		return 0, fmt.Errorf("bank posting %w", err)
	}
	return cents, nil
}

func usdAmountsCents(amounts []ledgerAmount) (int64, error) {
	total := new(big.Int)
	for _, amount := range amounts {
		if amount.Commodity != "$" || amount.Quantity.Places < 0 || amount.Quantity.Places > 1000 {
			return 0, fmt.Errorf("must use exact USD amounts")
		}
		value, valid := new(big.Int).SetString(amount.Quantity.Mantissa.String(), 10)
		if !valid {
			return 0, fmt.Errorf("has an invalid USD quantity")
		}
		scale := amount.Quantity.Places - 2
		factor := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(scale))), nil)
		if scale > 0 {
			remainder := new(big.Int)
			value.QuoRem(value, factor, remainder)
			if remainder.Sign() != 0 {
				return 0, fmt.Errorf("has fractional cents")
			}
		} else {
			value.Mul(value, factor)
		}
		total.Add(total, value)
	}
	if !total.IsInt64() {
		return 0, fmt.Errorf("exceeds supported USD range")
	}
	return total.Int64(), nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func transactionTag(tx journalTransaction, name string) string {
	for _, tag := range tx.Tags {
		if tag[0] == name {
			return tag[1]
		}
	}
	return ""
}

type StatementStatus struct {
	Recorded               bool
	RecordedPayee          string
	RecordedCounteraccount string
	PossibleMatch          bool
	Suggestion             string
	RegisterAccount        string
	QuickBooksEvidence     string
	CheckPayeeEvidence     string
	AIAccountEvidence      string
	checkRule              bool
	rulePostings           []statementSuggestedPosting
}

func singleCounteraccount(tx journalTransaction, bank string) string {
	var other string
	for _, posting := range tx.Postings {
		if posting.Account == bank {
			continue
		}
		if other != "" && other != posting.Account {
			return ""
		}
		other = posting.Account
	}
	return other
}

func (b *Books) StatementStatuses(s *Statement) ([]StatementStatus, error) {
	if _, ok := b.Config.bankAccount(s.BankAccount); !ok {
		return nil, fmt.Errorf("statement bank account is no longer configured: %s", s.BankAccount)
	}
	transactions, err := b.transactions(b.Config.Journal, "--strict")
	if err != nil {
		return nil, err
	}
	accounts, err := b.Accounts()
	if err != nil {
		return nil, err
	}
	rules, err := b.canonicalTransactionPrompts()
	if err != nil {
		return nil, err
	}
	statuses := make([]StatementStatus, len(s.Rows))
	for index, row := range s.Rows {
		register, err := b.statementRegisterDefault(row)
		if err != nil {
			return nil, err
		}
		check := s.checkPayees[index]
		if len(rules) != 0 && statementRowIsCheck(row) {
			payee := b.statementRowPayee(row, check, register)
			statuses[index].checkRule = slices.ContainsFunc(rules, func(rule StatementTransactionPrompt) bool { return rule.Payee == payee })
			if statuses[index].checkRule && payee == b.canonicalPayee(check.Payee) {
				statuses[index].rulePostings = check.Postings
			}
		}
		choices := make(map[string]bool)
		learn := !statuses[index].checkRule && statementAccountHasIdentity(row.Description) && statementAccountHasIdentity(b.canonicalDescription(row.Description))
		for _, tx := range transactions {
			for _, name := range []string{"bank-row", "bank-description"} {
				count := 0
				for _, tag := range tx.Tags {
					if tag[0] == name {
						count++
					}
				}
				if count > 1 {
					return nil, fmt.Errorf("journal contains duplicate %s tags", name)
				}
			}
			amount, err := bankAmount(tx, s.BankAccount)
			if err != nil {
				return nil, err
			}
			payee, _, _ := strings.Cut(tx.Description, "|")
			payee = strings.TrimSpace(payee)
			if transactionTag(tx, "bank-row") == s.key(index) {
				if statuses[index].Recorded {
					return nil, fmt.Errorf("statement row %d is recorded more than once", index+1)
				}
				if tx.Date != row.Date || amount != row.Cents || transactionTag(tx, "bank-description") != descriptionKey(row.Description) {
					return nil, b.statementRowMismatchError(index, row, tx, amount)
				}
				statuses[index].Recorded = true
				statuses[index].RecordedPayee = payee
				statuses[index].RecordedCounteraccount = singleCounteraccount(tx, s.BankAccount)
			}
			if tx.Date == row.Date && amount == row.Cents {
				statuses[index].PossibleMatch = true
			}
			if !learn ||
				amount == 0 || (amount < 0) != (row.Cents < 0) ||
				(transactionTag(tx, "bank-description") != descriptionKey(row.Description) &&
					descriptionKey(b.canonicalPayee(payee)) != descriptionKey(b.canonicalPayee(row.Description))) {
				continue
			}
			other := singleCounteraccount(tx, s.BankAccount)
			if other != "" && slices.Contains(accounts, other) {
				choices[other] = true
			}
		}
		if len(choices) == 1 {
			for account := range choices {
				statuses[index].Suggestion = account
			}
		}
		statuses[index].QuickBooksEvidence = register.hint()
		statuses[index].RegisterAccount = register.Account
		if !statuses[index].Recorded && !statuses[index].checkRule && statuses[index].Suggestion == "" && register.Account == "" {
			statuses[index].AIAccountEvidence = s.accountSuggestions[index].rowHint()
		}
		if suggestion, ok := s.checkPayees[index]; ok {
			statuses[index].CheckPayeeEvidence = fmt.Sprintf(
				"%s (%.0f%%)",
				suggestion.Payee,
				suggestion.Confidence*100,
			)
		}
	}
	return statuses, nil
}

type statementDraft struct {
	statement         *Statement
	index             int
	bankAccount       string
	accountSuggestion statementAccountSuggestion
	accountNotice     string
}

func (b *Books) statementRowMismatchError(
	index int,
	row StatementRow,
	tx journalTransaction,
	amount int64,
) error {
	var mismatches []string
	if tx.Date != row.Date {
		mismatches = append(mismatches, "date")
	}
	if amount != row.Cents {
		mismatches = append(mismatches, "bank amount")
	}
	if transactionTag(tx, "bank-description") != descriptionKey(row.Description) {
		mismatches = append(mismatches, "original bank description link")
	}
	id := transactionTag(tx, "id")
	if id == "" {
		id = "(missing id)"
	}
	location := ""
	if path := b.transactionFile(tx); path != "" && len(tx.Source) != 0 {
		if relative, err := filepath.Rel(b.Config.root, path); err == nil && filepath.IsLocal(relative) {
			path = filepath.ToSlash(relative)
		}
		location = fmt.Sprintf(" at %s:%d", path, tx.Source[0].Line)
	}
	return fmt.Errorf(
		"recorded statement row %d does not match linked journal transaction %q%s\n"+
			"statement row: %s | %s | %s USD\n"+
			"journal entry: %s | %s | %s USD\n"+
			"mismatched evidence: %s",
		index+1,
		id,
		location,
		row.Date,
		row.Description,
		formatCents(row.Cents),
		tx.Date,
		tx.Description,
		formatCents(amount),
		strings.Join(mismatches, ", "),
	)
}

func (b *Books) StatementDraft(s *Statement, index int) (*Draft, Entry, error) {
	if index < 0 || index >= len(s.Rows) {
		return nil, Entry{}, fmt.Errorf("statement row is out of range")
	}
	statuses, err := b.StatementStatuses(s)
	if err != nil {
		return nil, Entry{}, err
	}
	if statuses[index].Recorded {
		return nil, Entry{}, fmt.Errorf("statement row is already recorded")
	}
	bank, ok := b.Config.bankAccount(s.BankAccount)
	if !ok {
		return nil, Entry{}, fmt.Errorf("statement bank account is no longer configured: %s", s.BankAccount)
	}
	date := s.Rows[index].Date
	if !validServiceDate(date) {
		return nil, Entry{}, fmt.Errorf("invalid statement booking date %q", date)
	}
	draft, err := b.newDraft(b.Config.journalAt(bankJournalFilename(bank.Account), date))
	if err != nil {
		return nil, Entry{}, err
	}
	draft.statement = &statementDraft{statement: s, index: index, bankAccount: s.BankAccount}
	entry, notice, err := b.statementEntry(s, index, statuses[index], draft.accounts)
	if err != nil {
		return nil, Entry{}, err
	}
	if notice != "" {
		draft.statement.accountNotice = notice
	} else if len(entry.Postings) == 2 && entry.Postings[1].Account == "" {
		if statuses[index].checkRule {
			draft.statement.accountNotice = "No allocation from the payee rule. Choose the account or split for this check."
			return draft, entry, nil
		}
		suggestion := s.accountSuggestions[index]
		if suggestion.Account != "" && !slices.Contains(draft.accounts, suggestion.Account) {
			if b.Config.EvidenceVersion == readableEvidenceVersion {
				draft.statement.accountNotice = fmt.Sprintf("Old suggestion %q is no longer declared. Choose the account or re-run suggestions.", suggestion.Account)
				return draft, entry, nil
			}
			return nil, Entry{}, fmt.Errorf("cached AI suggestion references undeclared account %q", suggestion.Account)
		}
		entry.Postings[1].Account = suggestion.Account
		draft.statement.accountSuggestion = suggestion
	}
	return draft, entry, nil
}

func (b *Books) statementRowPayee(row StatementRow, suggestion statementCheckPayee, register statementRegisterDefault) string {
	payee := b.canonicalPayee(row.Description)
	knownPayee := b.payeeRegistry != nil && b.payeeRegistry.names[payeeKey(row.Description)] != ""
	if suggestion.Payee != "" && !knownPayee {
		payee = suggestion.Payee
	}
	if register.exact() && register.Payee != "" {
		payee = register.Payee
	}
	return b.canonicalPayee(payee)
}

func (b *Books) statementEntry(s *Statement, index int, status StatementStatus, accounts []string) (Entry, string, error) {
	row := s.Rows[index]
	register, err := b.statementRegisterDefault(row)
	if err != nil {
		return Entry{}, "", err
	}
	counteraccount := status.Suggestion
	if register.Account != "" {
		counteraccount = register.Account
	}
	suggestion, hasSuggestion := s.checkPayees[index]
	payee := b.statementRowPayee(row, suggestion, register)
	description, reference := "", statementRowReference(row)
	applyInstructions := hasSuggestion && payee == b.canonicalPayee(suggestion.Payee)
	if applyInstructions {
		description = suggestion.Memo
	}
	if register.exact() {
		if register.Description != "" {
			description = register.Description
		}
		if register.Reference != "" {
			reference = register.Reference
		}
	}
	postings := []Posting{
		{s.BankAccount, formatCents(row.Cents)},
		{counteraccount, formatCents(-row.Cents)},
	}
	notice := ""
	if applyInstructions && len(suggestion.Postings) != 0 {
		postings = []Posting{{s.BankAccount, formatCents(row.Cents)}}
		for _, posting := range suggestion.Postings {
			if !slices.Contains(accounts, posting.Account) {
				if b.Config.EvidenceVersion == readableEvidenceVersion {
					notice = fmt.Sprintf("Old split uses undeclared account %q. No split applied; classify manually or re-run suggestions.", posting.Account)
					postings = []Posting{{s.BankAccount, formatCents(row.Cents)}, {"", formatCents(-row.Cents)}}
					break
				}
				return Entry{}, "", fmt.Errorf(
					"cached AI split references undeclared account %q",
					posting.Account,
				)
			}
			postings = append(postings, Posting{posting.Account, posting.Amount})
		}
	}
	entry := Entry{Date: row.Date, Payee: payee, Description: description, Reference: reference, Source: s.Source,
		BankRow: s.key(index), BankDescription: descriptionKey(row.Description),
		Postings: postings}
	return entry, notice, nil
}

func (d *Draft) checkStatement(tx journalTransaction) error {
	if d.statement == nil {
		return nil
	}
	source := d.statement
	if d.revision != nil {
		// Finish can lock an open draft without changing any journal bytes.
		checkpoint, err := d.books.loadCheckpoint(source.statement)
		if err != nil {
			return err
		}
		if checkpoint != nil {
			return fmt.Errorf("transaction is locked by finished bank reconciliation %s to %s", checkpoint.Period.Start, checkpoint.Period.End)
		}
	}
	row := source.statement.Rows[source.index]
	for name, expected := range map[string]string{
		"bank-row": source.statement.key(source.index), "bank-description": descriptionKey(row.Description),
	} {
		count := 0
		for _, tag := range tx.Tags {
			if tag[0] == name {
				count++
				if tag[1] != expected {
					return fmt.Errorf("keep statement provenance tag %s unchanged", name)
				}
			}
		}
		if count != 1 {
			return fmt.Errorf("keep exactly one statement provenance tag %s", name)
		}
	}
	amount, err := bankAmount(tx, source.bankAccount)
	if err != nil {
		return err
	}
	if tx.Date != row.Date || amount != row.Cents {
		return fmt.Errorf("keep the statement's bank account, date and signed bank amount unchanged; edit only the counterpostings")
	}
	return nil
}
