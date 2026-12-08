package wat

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const recognitionSourcesFile = "recognition-sources.journal"

type RecognitionRuleConfig struct {
	Kind         string `yaml:"kind"`
	Asset        string `yaml:"asset"`
	Expense      string `yaml:"expense"`
	Liability    string `yaml:"liability,omitempty"`
	BillingCheck string `yaml:"billing_check,omitempty"`
}

type evidenceCandidate struct {
	// Relative paths and their complete replacement bytes.
	changes                         map[string][]byte
	journals                        []string
	evidence                        map[string][][2]string
	txs                             []journalTransaction
	sources                         []journalTransaction
	cutoffs, rows, schedules, lines int
}

type evidenceEdit struct {
	start, end int
	text       []byte
}

// Patch only a standalone evidence annotation inside hledger's range for this ID.
func annotationEdit(tx journalTransaction, data []byte, key, replacement string) (evidenceEdit, error) {
	start, end, err := entryOffsets(tx, data)
	if err != nil {
		return evidenceEdit{}, err
	}
	want := "; " + key + ": " + transactionTag(tx, key)
	var found bool
	var edit evidenceEdit
	offset := start
	for line := range bytes.SplitAfterSeq(data[start:end], []byte("\n")) {
		lineStart := offset
		offset += len(line)
		if strings.TrimSpace(string(line)) != want {
			continue
		}
		if found {
			return edit, fmt.Errorf("%s: duplicate annotation %s", tx.Date, key)
		}
		found = true
		eol := "\n"
		if bytes.HasSuffix(line, []byte("\r\n")) {
			eol = "\r\n"
		}
		text := strings.ReplaceAll(strings.TrimSuffix(replacement, "\n"), "\n", eol)
		if bytes.HasSuffix(line, []byte("\n")) {
			text += eol
		}
		edit = evidenceEdit{lineStart, offset, []byte(text)}
	}
	if !found {
		return edit, fmt.Errorf("%s %s: no standalone %s annotation in source", tx.Date, transactionTag(tx, "id"), key)
	}
	return edit, nil
}

func (b *Books) evidenceCandidate() (*evidenceCandidate, error) {
	if b.Config.EvidenceVersion != 0 {
		return nil, fmt.Errorf("expected the pre-cutover workspace, not a converted copy")
	}
	checkpoints, err := b.rawReconciliationCheckpoints()
	if err != nil {
		return nil, err
	}
	if len(checkpoints) > 0 {
		return nil, fmt.Errorf("cannot convert finished reconciliation %s yet; no candidate produced", checkpoints[0].StatementHash)
	}
	if b.registry != nil {
		for _, s := range b.registry.Services {
			if s.FinalBilling != nil {
				return nil, fmt.Errorf("cannot convert final billing confirmation for %s yet; no candidate produced", s.ID)
			}
		}
	}
	files, err := b.snapshot()
	if err != nil {
		return nil, err
	}
	before := Draft{books: b, files: files, inputs: b.inputStates()}
	txs, err := b.transactions(b.Config.Journal, "--strict")
	if err != nil {
		return nil, err
	}
	p := &evidenceCandidate{changes: map[string][]byte{}, evidence: map[string][][2]string{}, txs: txs}
	for path := range files {
		rel, err := filepath.Rel(b.Config.root, path)
		if err != nil {
			return nil, err
		}
		p.journals = append(p.journals, rel)
	}
	slices.Sort(p.journals)
	edits := map[string][]evidenceEdit{}
	patch := func(tx journalTransaction, key, text string) error {
		path := b.transactionFile(tx)
		state, ok := files[path]
		if !ok {
			return fmt.Errorf("unsupported evidence location for %s", transactionTag(tx, "id"))
		}
		edit, err := annotationEdit(tx, state.data, key, text)
		if err != nil {
			return err
		}
		edits[path] = append(edits[path], edit)
		id := transactionTag(tx, "id")
		for line := range strings.Lines(text) {
			tag, value, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "; "), ": ")
			if !ok {
				return fmt.Errorf("%s: invalid proposed evidence line", id)
			}
			p.evidence[id] = append(p.evidence[id], [2]string{tag, value})
		}
		return nil
	}
	cutoffs, err := verifiedBillingCutoffs(txs)
	if err != nil {
		return nil, err
	}
	for _, c := range cutoffs {
		if err := patch(c.tx, "billing-expenses", c.annotations); err != nil {
			return nil, err
		}
		p.cutoffs++
		p.rows += c.count
	}
	uniqueSources := map[string]journalTransaction{}
	err = b.verifyRecognition(txs, nil, func(source journalTransaction, entries []journalTransaction) error {
		for _, entry := range entries {
			if err := patch(entry, "recognition-digest", "    ; recognition-evidence-version: 2\n"); err != nil {
				return err
			}
		}
		uniqueSources[transactionTag(source, "id")] = source
		p.schedules++
		p.lines += len(entries)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := b.finishCandidateEdits(p, uniqueSources, files, edits); err != nil {
		return nil, err
	}
	if err := before.unchanged(); err != nil {
		return nil, err
	}
	return p, nil
}

func (b *Books) verifyRecognition(txs []journalTransaction, sources map[string]journalTransaction, visit func(journalTransaction, []journalTransaction) error) error {
	type scheduleKey struct {
		source string
		number int
	}
	groups := map[scheduleKey][]journalTransaction{}
	ids := map[string][]journalTransaction{}
	for _, tx := range txs {
		id := transactionTag(tx, "id")
		if id != "" {
			ids[id] = append(ids[id], tx)
		}
		seen := map[string]bool{}
		for _, tag := range tx.Tags {
			if !strings.HasPrefix(tag[0], "recognition-") {
				continue
			}
			switch tag[0] {
			case "recognition-source", "recognition-posting", "recognition-coverage", "recognition-method":
			case "recognition-digest", "recognition-evidence-version":
				if (tag[0] == "recognition-evidence-version") != (b.Config.EvidenceVersion == 2) {
					return fmt.Errorf("%s: mixed recognition evidence", id)
				}
			default:
				return fmt.Errorf("%s: unexpected tag %s", id, tag[0])
			}
			if seen[tag[0]] || tag[1] == "" {
				return fmt.Errorf("%s: empty or duplicate %s", id, tag[0])
			}
			seen[tag[0]] = true
		}
		if len(seen) == 0 && !strings.HasPrefix(id, "spread-") {
			continue
		}
		number := transactionTag(tx, "recognition-posting")
		n, err := strconv.Atoi(number)
		if err != nil || n < 1 || strconv.Itoa(n) != number || len(seen) != 5 {
			return fmt.Errorf("%s: incomplete recognition annotations", id)
		}
		if _, err := transactionID(tx); err != nil {
			return err
		}
		k := scheduleKey{transactionTag(tx, "recognition-source"), n}
		groups[k] = append(groups[k], tx)
	}
	for id, expected := range sources {
		if len(ids[id]) != 1 || !sameEvidenceTransaction(ids[id][0], expected) {
			return fmt.Errorf("recognition payment source %s changed or is missing", id)
		}
	}
	for k, entries := range groups {
		if len(ids[k.source]) != 1 {
			return fmt.Errorf("recognition source %s missing or ambiguous", k.source)
		}
		tx := ids[k.source][0]
		if _, err := transactionID(tx); err != nil {
			return err
		}
		if k.number > len(tx.Postings) {
			return fmt.Errorf("%s: posting %d out of range", k.source, k.number)
		}
		evidenceTag, expectedValue := "recognition-evidence-version", "2"
		if b.Config.EvidenceVersion == 2 {
			if _, ok := sources[k.source]; !ok {
				return fmt.Errorf("recognition source %s missing from %s", k.source, recognitionSourcesFile)
			}
		} else {
			var err error
			evidenceTag = "recognition-digest"
			expectedValue, err = transactionDigest(tx)
			if err != nil {
				return err
			}
		}
		payment := false
		for i, posting := range tx.Postings {
			if _, bank := b.Config.bankAccount(posting.Account); !bank {
				continue
			}
			n, err := recognitionCents(tx, i)
			if err != nil {
				return err
			}
			if n < 0 && (posting.Date == nil || *posting.Date == tx.Date) {
				payment = true
			}
		}
		posting := tx.Postings[k.number-1]
		r, ok := b.Config.recognitionRule(posting.Account)
		if !ok || !payment || posting.Date != nil || posting.Date2 != nil {
			return fmt.Errorf("%s posting %d: unsupported recognition source", k.source, k.number)
		}
		cents, err := recognitionCents(tx, k.number-1)
		if err != nil {
			return err
		}
		coverage, method := transactionTag(entries[0], "recognition-coverage"), transactionTag(entries[0], "recognition-method")
		_, lines, err := r.schedule(tx.Date, coverage, method, cents)
		if err != nil {
			return err
		}
		if len(lines) != len(entries) {
			return fmt.Errorf("%s posting %d: incomplete recognition schedule", k.source, k.number)
		}
		for i, line := range lines {
			id := fmt.Sprintf("spread-%x-%d-%02d", sha256.Sum256([]byte(k.source)), k.number, i+1)
			if len(ids[id]) != 1 {
				return fmt.Errorf("%s: missing or duplicate recognition entry", id)
			}
			entry := ids[id][0]
			if transactionTag(entry, "recognition-source") != k.source || transactionTag(entry, "recognition-posting") != strconv.Itoa(k.number) ||
				transactionTag(entry, "recognition-coverage") != coverage || transactionTag(entry, "recognition-method") != method ||
				transactionTag(entry, evidenceTag) != expectedValue || !matchesRecognition(entry, line) {
				return fmt.Errorf("%s: recognition source fingerprint or scheduled postings do not match", id)
			}
		}
		if visit != nil {
			if err := visit(tx, entries); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *Books) finishCandidateEdits(p *evidenceCandidate, uniqueSources map[string]journalTransaction, files map[string]fileState, edits map[string][]evidenceEdit) error {
	var sources bytes.Buffer
	for _, id := range slices.Sorted(maps.Keys(uniqueSources)) {
		tx := uniqueSources[id]
		state, ok := files[b.transactionFile(tx)]
		if !ok {
			return fmt.Errorf("%s: source outside included journals", id)
		}
		start, end, err := entryOffsets(tx, state.data)
		if err != nil {
			return err
		}
		sources.WriteString("\n")
		sources.Write(state.data[start:end])
		sources.WriteString("\n")
		p.sources = append(p.sources, tx)
	}
	if len(p.sources) > 0 {
		p.changes[recognitionSourcesFile] = append([]byte(sourceHeader), sources.Bytes()...)
	}
	for path, items := range edits {
		slices.SortFunc(items, func(a, b evidenceEdit) int { return cmp.Compare(a.start, b.start) })
		data := files[path].data
		var out bytes.Buffer
		last := 0
		for _, edit := range items {
			if edit.start < last {
				return fmt.Errorf("overlapping evidence edits in %s", path)
			}
			out.Write(data[last:edit.start])
			out.Write(edit.text)
			last = edit.end
		}
		out.Write(data[last:])
		rel, err := filepath.Rel(b.Config.root, path)
		if err != nil {
			return err
		}
		p.changes[rel] = out.Bytes()
	}
	var rules []RecognitionRuleConfig
	accounts := b.Config.postingAccounts()
	for _, name := range slices.Sorted(slices.Values(accounts)) {
		r, ok := recognitionFor(name)
		if !ok {
			continue
		}
		if !slices.Contains(accounts, r.expense) || r.liability != "" && !slices.Contains(accounts, r.liability) {
			return fmt.Errorf("recognition rule for %s has an undeclared expense or liability", name)
		}
		kind := "insurance"
		if r.liability != "" {
			kind = "plant_tax"
		}
		rules = append(rules, RecognitionRuleConfig{Kind: kind, Asset: r.asset, Expense: r.expense, Liability: r.liability})
	}
	extra, err := yaml.Marshal(struct {
		Version int                     `yaml:"evidence_version"`
		Rules   []RecognitionRuleConfig `yaml:"recognition_rules"`
	}{2, rules})
	if err != nil {
		return err
	}
	cfg := bytes.Join([][]byte{b.Config.configState.data, extra}, []byte("\n"))
	// Fail closed for e.g. a config with an explicit YAML document terminator.
	var decoded Config
	if err := yaml.Unmarshal(cfg, &decoded); err != nil {
		return err
	}
	if decoded.EvidenceVersion != 2 || !slices.Equal(decoded.RecognitionRules, rules) {
		return fmt.Errorf("cannot append evidence settings to this YAML document")
	}
	p.changes[filepath.Base(b.Config.configPath)] = cfg
	return nil
}
