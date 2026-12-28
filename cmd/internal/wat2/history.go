package wat2

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"gopkg.in/yaml.v3"
)

const historyFile = "history.yaml"

type historyIndex struct {
	Sources map[string]string        `yaml:"sources"`
	Reviews map[string]historyReview `yaml:"reviews"`
}

type historyReview struct {
	PDF     string `yaml:"pdf,omitempty"`
	Paper   string `yaml:"paper,omitempty"`
	Month   string `yaml:"service_month,omitempty"`
	Payable string `yaml:"payable,omitempty"`
}

type historyEntry struct {
	wat.SourceTransaction
	hash string
}

func historyPath(hash string) string { return "sources/" + hash + "/original.journal" }

func (e historyEntry) key() string { return fmt.Sprintf("H-%s-%d", e.hash[:16], e.Line) }

func (b *Books) historyEvidence(hash string) bool {
	for _, r := range b.history.Reviews {
		if r.PDF != "" && r.PDF == hash {
			return true
		}
	}
	return false
}

var transactionStart = regexp.MustCompile(`^[0-9]{4}[-/.][0-9]{1,2}[-/.][0-9]{1,2}\b`)
var includeDirective = regexp.MustCompile(`(?i)^!?\s*include\b`)

// Only transaction journals are inputs. In particular, never let hledger
// follow an include from a master journal into a different workspace.
func parseHistory(hash, text string) ([]historyEntry, error) {
	if !utf8.ValidString(text) {
		return nil, errors.New("expected UTF-8 journal text")
	}
	headers := map[int]bool{}
	for n, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case trim == "", strings.HasPrefix(trim, ";"), strings.HasPrefix(trim, "#"):
		case includeDirective.MatchString(trim):
			return nil, fmt.Errorf("line %d: includes and directives are not supported; use a standalone transaction journal", n+1)
		case line[0] == ' ', line[0] == '\t':
		case transactionStart.MatchString(line):
			headers[n+1] = true
		default:
			return nil, fmt.Errorf("line %d: expected a dated transaction, not a directive or master journal", n+1)
		}
	}
	if len(headers) == 0 {
		return nil, errors.New("journal has no dated transactions")
	}
	output, err := runHledger(text, "print", "--output-format=json")
	if err != nil {
		return nil, err
	}
	txs, err := wat.DecodeSourceJournal([]byte(text), output)
	if err != nil {
		return nil, err
	}
	entries := make([]historyEntry, 0, len(txs))
	for _, tx := range txs {
		if !headers[tx.Line] || !validDate(tx.Date) || len(tx.Postings) < 2 {
			return nil, fmt.Errorf("line %d: incomplete or unexpected transaction", tx.Line)
		}
		delete(headers, tx.Line)
		entries = append(entries, historyEntry{SourceTransaction: tx, hash: hash})
	}
	if len(headers) != 0 {
		return nil, fmt.Errorf("unaccounted journal lines: %v", slices.Sorted(maps.Keys(headers)))
	}
	return entries, nil
}

func checkOverlap(entries []historyEntry) error {
	ids := map[string]string{}
	seen := map[string]historyEntry{}
	for _, e := range entries {
		if e.ID != "" {
			if other := ids[e.ID]; other != "" {
				return fmt.Errorf("duplicate transaction id %q in %s and %s", e.ID, other, e.key())
			}
			ids[e.ID] = e.key()
		}
		key := strings.TrimSpace(strings.ReplaceAll(e.Text, "\r\n", "\n"))
		if other, ok := seen[key]; ok && other.hash != e.hash {
			return fmt.Errorf("overlapping journals: %s repeats %s; select disjoint sources", e.key(), other.key())
		}
		seen[key] = e
	}
	return nil
}

func (b *Books) readHistory() error {
	b.history = historyIndex{Sources: map[string]string{}, Reviews: map[string]historyReview{}}
	if _, err := b.root.Lstat(historyFile); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := b.config(historyFile, &b.history); err != nil {
		return err
	}
	if len(b.history.Sources) == 0 || b.history.Reviews == nil {
		return errors.New("history.yaml: expected journal sources and reviews")
	}
	byKey := map[string]historyEntry{}
	for _, hash := range slices.Sorted(maps.Keys(b.history.Sources)) {
		if !documentHash.MatchString(hash) || b.history.Sources[hash] == "" {
			return fmt.Errorf("history.yaml: invalid journal source %q", hash)
		}
		text, err := b.historySource(hash, historyPath(hash))
		if err != nil {
			return err
		}
		entries, err := parseHistory(hash, text)
		if err != nil {
			return fmt.Errorf("%s: %w", historyPath(hash), err)
		}
		for _, e := range entries {
			if _, found := byKey[e.key()]; found {
				return fmt.Errorf("ambiguous source key %s", e.key())
			}
			byKey[e.key()] = e
		}
		b.entries = append(b.entries, entries...)
	}
	if err := checkOverlap(b.entries); err != nil {
		return err
	}
	slices.SortStableFunc(b.entries, func(a, c historyEntry) int {
		return strings.Compare(a.Date, c.Date)
	})
	for key, review := range b.history.Reviews {
		e, found := byKey[key]
		if !found {
			return fmt.Errorf("history.yaml: missing original entry for %s", key)
		}
		if _, err := b.adjustment(e, review); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if review.PDF != "" && b.files[sourcePath(review.PDF)] == "" {
			if _, err := b.historySource(review.PDF, sourcePath(review.PDF)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *Books) historySource(hash, path string) (string, error) {
	if err := b.directory("sources/" + hash); err != nil {
		return "", err
	}
	text, err := b.read(path)
	if err != nil {
		return "", err
	}
	if b.files[path] != hash {
		return "", fmt.Errorf("%s: changed historical source", path)
	}
	return text, nil
}

func (b *Books) saveHistory(index historyIndex, doc Document, data []byte) error {
	text, err := yaml.Marshal(index)
	if err != nil {
		return err
	}
	return b.update(func() error {
		if doc.Hash != "" {
			if err := b.storeSource(doc, data); err != nil {
				return err
			}
		}
		return b.write(historyFile, string(text), b.files[historyFile] != "")
	})
}

func (b *Books) acceptHistory(doc Document, data []byte, apply bool) (string, error) {
	if !utf8.ValidString(doc.Name) {
		return "", errors.New("rename the journal to a UTF-8 filename before staging")
	}
	if name := b.history.Sources[doc.Hash]; name != "" {
		return fmt.Sprintf("Already staged as %q. No changes.\n", name), nil
	}
	for hash, name := range b.history.Sources {
		if hash[:16] == doc.Hash[:16] || name == doc.Name {
			return "", fmt.Errorf("%q conflicts with an existing journal; review the original before adding a revision", doc.Name)
		}
	}
	entries, err := parseHistory(doc.Hash, string(data))
	if err != nil {
		return "", fmt.Errorf("%q: %w", doc.Name, err)
	}
	if err := checkOverlap(slices.Concat(b.entries, entries)); err != nil {
		return "", err
	}
	counts := map[string]int{}
	for _, e := range entries {
		counts[e.Date[:7]]++
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%q | %d original transactions | separate from posted invoices\n", doc.Name, len(entries))
	for _, month := range slices.Sorted(maps.Keys(counts)) {
		fmt.Fprintf(&out, "%s  %d\n", month, counts[month])
	}
	if !apply {
		return "PREVIEW ONLY - " + out.String() + "Use --apply to stage the journal for monthly review.\n", nil
	}
	index := b.history
	index.Sources = maps.Clone(index.Sources)
	index.Sources[doc.Hash] = doc.Name
	if err := b.saveHistory(index, doc, data); err != nil {
		return "", err
	}
	return "Staged " + out.String(), nil
}

func (b *Books) historyNotice() string {
	if len(b.entries) == 0 {
		return ""
	}
	return fmt.Sprintf("History: %d original transactions staged separately, excluded from posted balances.\n", len(b.entries))
}
