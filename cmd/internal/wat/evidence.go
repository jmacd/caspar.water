package wat

import (
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const receiptDir = "receipts"
const receiptFingerprintChars = 16 * 2 // 16 bytes in lowercase hexadecimal

func validReceiptPath(path string) bool {
	return strings.HasPrefix(path, receiptDir+"/") && !isStatementFile(strings.TrimSuffix(path, ".wat-lock")) && fs.ValidPath(path) &&
		singleLine(path) && strings.TrimSpace(path) == path && !strings.ContainsAny(path, `\,;|`)
}

func (b *Books) readReceipt(path string) ([]byte, error) {
	if !validReceiptPath(path) {
		return nil, fmt.Errorf("use a workspace-relative receipts/ path without commas, semicolons, pipes or traversal: %q", path)
	}
	file, err := readNonsymlinkFileState(filepath.Join(b.Config.root, filepath.FromSlash(path)), "receipt")
	if err != nil {
		return nil, err
	}
	return file.data, nil
}

// Bank statements are not receipt evidence: skip PDFs with a saved extraction
// or waiting in this run's statement inbox.
func (b *Books) receiptPaths() ([]string, error) {
	root := filepath.Join(b.Config.root, receiptDir)
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	statements := map[string]bool{}
	for _, source := range b.statementInbox {
		statements[source] = true
	}
	var paths []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(b.Config.root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if isStatementFile(strings.TrimSuffix(path, ".wat-lock")) {
			statements[strings.TrimSuffix(strings.TrimSuffix(rel, ".wat-lock"), extractSuffix)] = true
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("not a regular receipt file: %s", path)
		}
		paths = append(paths, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(paths, func(path string) bool { return statements[path] }), nil
}

type receipt struct {
	path, hash string
	row        int
}

func receiptFingerprint(full string) string {
	return full[:min(len(full), receiptFingerprintChars)]
}

func validReceiptFingerprint(text string) bool {
	if len(text) != receiptFingerprintChars {
		return false
	}
	_, err := hex.DecodeString(text)
	return err == nil && text == strings.ToLower(text)
}

func (r receipt) matchesStatement(s *Statement) bool {
	return r.path == s.Source && r.hash == receiptFingerprint(s.Hash)
}

func (r receipt) matchesRow(s *Statement, index int) bool {
	return r.row == index+1 && r.matchesStatement(s)
}

func (r receipt) key() string {
	if r.row == 0 {
		return ""
	}
	return r.hash + "/" + strconv.Itoa(r.row)
}

func (r receipt) String() string {
	text := r.path
	if strings.ContainsFunc(text, unicode.IsSpace) || strings.Contains(text, `"`) {
		text = strconv.Quote(text)
	}
	if r.hash != "" {
		text += " " + r.hash
	}
	if r.row != 0 {
		text += " row=" + strconv.Itoa(r.row)
	}
	return text
}

func parseReceipt(text string) (receipt, error) {
	var r receipt
	tail := strings.TrimSpace(text)
	if strings.HasPrefix(tail, `"`) {
		quoted, err := strconv.QuotedPrefix(tail)
		if err != nil {
			return r, fmt.Errorf("invalid quoted receipt: %w", err)
		}
		r.path, err = strconv.Unquote(quoted)
		if err != nil {
			return r, err
		}
		tail = tail[len(quoted):]
		if tail != "" && !strings.HasPrefix(tail, " ") && !strings.HasPrefix(tail, "\t") {
			return r, fmt.Errorf("expected a space after the quoted receipt path")
		}
	} else {
		r.path = tail
		tail = ""
		// Peel off only recognizable trailing fields. A hand-written path
		// may contain spaces; Wat always quotes it when writing.
		for {
			i := strings.LastIndexFunc(r.path, unicode.IsSpace)
			if i < 0 {
				break
			}
			field := strings.TrimSpace(r.path[i:])
			// Recognize a full digest as a field so it fails validation below
			// instead of silently becoming part of an unquoted filename.
			lower := strings.ToLower(field)
			if !validReceiptFingerprint(lower) && !validStatementHash(lower) && !strings.HasPrefix(field, "row=") {
				break
			}
			tail = field + " " + tail
			r.path = strings.TrimSpace(r.path[:i])
		}
		if strings.Contains(r.path, " row=") || strings.Contains(r.path, `"`) {
			return r, fmt.Errorf("invalid receipt arguments; quote the path and put row=N last")
		}
	}
	if !validReceiptPath(r.path) {
		return r, fmt.Errorf("invalid receipt path %q; use receipts/ relative to wat.yaml", r.path)
	}
	fields := strings.Fields(tail)
	if len(fields) > 0 {
		if !validReceiptFingerprint(fields[0]) || len(fields) > 2 {
			return r, fmt.Errorf("expected receipt: PATH [SHA256 [row=N]]; use exactly 32 lowercase hex characters for the fingerprint")
		}
		r.hash = fields[0]
	}
	if len(fields) == 2 {
		n, err := strconv.Atoi(strings.TrimPrefix(fields[1], "row="))
		if err != nil || n < 1 || fields[1] != "row="+strconv.Itoa(n) {
			return r, fmt.Errorf("invalid receipt row %q", fields[1])
		}
		r.row = n
	}
	return r, nil
}

func receiptLinks(tags [][2]string) ([]receipt, error) {
	var links []receipt
	bank := false
	for _, tag := range tags {
		if tag[0] != "receipt" {
			continue
		}
		r, err := parseReceipt(tag[1])
		if err != nil {
			return nil, err
		}
		if r.row != 0 && bank {
			return nil, fmt.Errorf("multiple statement rows on one transaction")
		}
		if slices.ContainsFunc(links, func(other receipt) bool { return r.path == other.path }) {
			return nil, fmt.Errorf("duplicate receipt: %s", r.path)
		}
		links = append(links, r)
		bank = bank || r.row != 0
	}
	return links, nil
}

func bankReceipt(links []receipt) receipt {
	for _, r := range links {
		if r.row != 0 {
			return r
		}
	}
	return receipt{}
}

func (e *Entry) hasReceipt(path string) bool {
	return e.Source == path || slices.ContainsFunc(e.receipts, func(r receipt) bool { return r.path == path })
}

func (b *Books) toggleReceipt(e *Entry, path string) error {
	for i, link := range e.receipts {
		if link.path == path {
			if link.row != 0 {
				return fmt.Errorf("the statement receipt must stay attached")
			}
			e.receipts = slices.Delete(e.receipts, i, i+1)
			return nil
		}
	}
	if e.Source == path {
		e.Source = ""
		return nil
	}
	data, err := b.readReceipt(path)
	if err != nil {
		return err
	}
	e.receipts = append(e.receipts, receipt{path: path, hash: receiptFingerprint(statementHash(data))})
	return nil
}

type receiptReader struct {
	books  *Books
	hashes map[string]string
}

func (r *receiptReader) fingerprint(path string) (string, error) {
	if hash := r.hashes[path]; hash != "" {
		return hash, nil
	}
	data, err := r.books.readReceipt(path)
	if err != nil {
		return "", err
	}
	if r.hashes == nil {
		r.hashes = make(map[string]string)
	}
	r.hashes[path] = statementHash(data)
	return r.hashes[path], nil
}

func (r *receiptReader) check(tx journalTransaction) []string {
	var issues []string
	for _, link := range tx.receipts {
		hash, err := r.fingerprint(link.path)
		if err != nil {
			issues = append(issues, err.Error())
			continue
		}
		if link.hash != "" && link.hash != receiptFingerprint(hash) {
			issues = append(issues, "receipt fingerprint changed: "+link.path)
		}
	}
	slices.Sort(issues)
	return issues
}
