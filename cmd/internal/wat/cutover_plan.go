package wat

import (
	"bytes"
	"cmp"
	"fmt"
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
	sourceCount                     int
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
	markers := map[string][]recognitionMarker{}
	err = b.verifyRecognition(txs, nil, func(source journalTransaction, entries []journalTransaction, marker recognitionMarker) error {
		for _, entry := range entries {
			if err := patch(entry, "recognition-digest", "    ; recognition-evidence-version: 2\n"); err != nil {
				return err
			}
		}
		id := transactionTag(source, "id")
		markers[id] = append(markers[id], marker)
		p.schedules++
		p.lines += len(entries)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, tx := range txs {
		id := transactionTag(tx, "id")
		if len(markers[id]) == 0 {
			continue
		}
		path := b.transactionFile(tx)
		if !b.Config.writableJournal(path) {
			return nil, fmt.Errorf("%s: cannot mark a read-only payment journal", b.transactionLocation(tx))
		}
		slices.SortFunc(markers[id], func(a, b recognitionMarker) int { return cmp.Compare(a.number, b.number) })
		for _, m := range markers[id] {
			edit, err := markerInsertion(tx, files[path].data, m)
			if err != nil {
				return nil, err
			}
			edits[path] = append(edits[path], edit)
			p.evidence[id] = append(p.evidence[id], [2]string{recognitionLock, m.value})
		}
		p.sourceCount++
	}
	if err := b.finishCandidateEdits(p, files, edits); err != nil {
		return nil, err
	}
	if err := before.unchanged(); err != nil {
		return nil, err
	}
	return p, nil
}

func (b *Books) verifyRecognition(txs []journalTransaction, migration *Draft, visit func(journalTransaction, []journalTransaction, recognitionMarker) error) error {
	type scheduleKey struct {
		source string
		number int
	}
	groups := map[scheduleKey][]journalTransaction{}
	locks := map[scheduleKey]string{}
	type postingKey struct {
		source string
		line   int
	}
	unmatched := map[postingKey]bool{}
	ids := map[string][]journalTransaction{}
	for _, tx := range txs {
		id := transactionTag(tx, "id")
		if id != "" {
			ids[id] = append(ids[id], tx)
		}
		seen := map[string]bool{}
		hasLock := false
		for i, p := range tx.Postings {
			for _, tag := range p.Tags {
				if tag[0] != recognitionLock && !strings.HasPrefix(tag[0], "recognition-") {
					continue
				}
				key := postingKey{id, i + 1}
				if _, err := transactionID(tx); err != nil ||
					tag[0] != recognitionLock || tag[1] == "" || unmatched[key] {
					return fmt.Errorf("%s: invalid or duplicate recognition marker on posting %d", b.transactionLocation(tx), i+1)
				}
				unmatched[key], hasLock = true, true
			}
		}
		if tx.installment != "" {
			n, err := strconv.Atoi(transactionTag(tx, "recognition-schedule"))
			if err != nil || hasLock || len(tx.Tags) != 4 || len(tx.Postings) != 2 {
				return fmt.Errorf("%s: invalid amortization entry", id)
			}
			k := scheduleKey{transactionTag(tx, "recognition-source"), n}
			groups[k] = append(groups[k], tx)
			continue
		}
		for _, tag := range tx.Tags {
			if !strings.HasPrefix(tag[0], "recognition-") {
				continue
			}
			if number, ok := strings.CutPrefix(tag[0], recognitionLockPrefix); ok {
				if migration == nil {
					return fmt.Errorf("%s: %s is a transaction-level lock; run wat recognition-markers to replace it with a prepaid posting lock", b.transactionLocation(tx), tag[0])
				}
				n, err := strconv.Atoi(number)
				if b.Config.EvidenceVersion != readableEvidenceVersion || err != nil || n < 1 || n > len(tx.Postings) || strconv.Itoa(n) != number || tag[1] == "" {
					return fmt.Errorf("%s: invalid recognition marker %q", b.transactionLocation(tx), tag[0])
				}
				if _, err := transactionID(tx); err != nil {
					return fmt.Errorf("%s: recognition marker: %w", b.transactionLocation(tx), err)
				}
				k := scheduleKey{id, n}
				if _, duplicate := locks[k]; duplicate {
					return fmt.Errorf("%s: duplicate %s on payment %s", b.transactionLocation(tx), tag[0], id)
				}
				locks[k], hasLock = tag[1], true
				continue
			}
			switch tag[0] {
			case "recognition-source", "recognition-posting", "recognition-coverage", "recognition-method":
			case "recognition-schedule":
				if b.Config.EvidenceVersion != readableEvidenceVersion {
					return fmt.Errorf("%s: unexpected recognition-schedule before evidence cutover", id)
				}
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
		if hasLock {
			return fmt.Errorf("%s: a scheduled entry cannot also carry a payment marker", id)
		}
		number := transactionTag(tx, "recognition-posting")
		if seen["recognition-schedule"] {
			number = transactionTag(tx, "recognition-schedule")
		}
		n, err := strconv.Atoi(number)
		if err != nil || n < 1 || strconv.Itoa(n) != number || len(seen) != 5 || seen["recognition-posting"] == seen["recognition-schedule"] {
			return fmt.Errorf("%s: incomplete recognition annotations", id)
		}
		if _, err := transactionID(tx); err != nil {
			return err
		}
		k := scheduleKey{transactionTag(tx, "recognition-source"), n}
		groups[k] = append(groups[k], tx)
	}
	var positions map[string][]int
	if migration != nil {
		sources, state, err := b.recognitionEvidence()
		if err != nil {
			return err
		}
		if state != nil {
			migration.inputs[filepath.Join(b.Config.root, recognitionSourcesFile)] = *state
		}
		positions, err = b.checkRecognitionPayments(sources, ids)
		if err != nil {
			return err
		}
		for k := range groups {
			delete(sources, k.source)
		}
		for id := range sources {
			return fmt.Errorf("saved payment %s has no recognition schedule; review it before retiring %s", id, recognitionSourcesFile)
		}
	}
	for k := range locks {
		if len(groups[k]) == 0 {
			return fmt.Errorf("%s: payment %s posting %d has a recognition marker but no schedule; review the interrupted spread and its recovery copy", b.transactionLocation(ids[k.source][0]), k.source, k.number)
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
		evidenceTag, expectedValue := "recognition-evidence-version", "2"
		if b.Config.EvidenceVersion != readableEvidenceVersion {
			var err error
			evidenceTag = "recognition-digest"
			expectedValue, err = transactionDigest(tx)
			if err != nil {
				return err
			}
		}
		link := "recognition-posting"
		if transactionTag(entries[0], "recognition-schedule") != "" {
			link = "recognition-schedule"
			if locks[k] != "" {
				return fmt.Errorf("%s: a numbered recognition marker cannot authenticate a new schedule", k.source)
			}
		}
		legacyPosting := 0
		if link == "recognition-posting" {
			if b.Config.EvidenceVersion != readableEvidenceVersion || locks[k] != "" {
				legacyPosting = k.number
			} else if order := positions[k.source]; k.number <= len(order) {
				legacyPosting = order[k.number-1]
			}
		}
		coverage, method := transactionTag(entries[0], "recognition-coverage"), transactionTag(entries[0], "recognition-method")
		marker, lines, err := b.resolveRecognition(tx, k.number, coverage, method, locks[k], legacyPosting)
		if err != nil {
			return err
		}
		if entries[0].installment != "" {
			fields := strings.Fields(marker.value)
			coverage, method = fields[0], fields[1]
		}
		rule, ok := b.Config.recognitionRule(tx.Postings[marker.number-1].Account)
		if !ok {
			return fmt.Errorf("%s: unsupported recognition posting %d", k.source, marker.number)
		}
		if _, err := b.Config.recognitionMethod(tx, rule, method); err != nil {
			return fmt.Errorf("%s: %w", k.source, err)
		}
		delete(unmatched, postingKey{k.source, marker.number})
		if len(lines) != len(entries) {
			return fmt.Errorf("%s: incomplete recognition schedule %d", k.source, k.number)
		}
		key := spreadKey(k.source, k.number)
		month := 0
		for i, line := range lines {
			number, part := i+1, ""
			if entries[0].installment != "" {
				number, part = rule.installment(line, &month)
			}
			id := fmt.Sprintf("%s-%02d", key, number)
			if len(ids[id]) != 1 {
				return fmt.Errorf("%s: missing or duplicate recognition entry", id)
			}
			entry := ids[id][0]
			if entries[0].installment != "" {
				if entry.installment != part || transactionTag(entry, "recognition-source") != k.source ||
					transactionTag(entry, "recognition-schedule") != strconv.Itoa(k.number) || !matchesRecognition(entry, line) {
					return fmt.Errorf("%s: amortization installment or scheduled postings do not match", id)
				}
				continue
			}
			if transactionTag(entry, "recognition-source") != k.source || transactionTag(entry, link) != strconv.Itoa(k.number) ||
				transactionTag(entry, "recognition-coverage") != coverage || transactionTag(entry, "recognition-method") != method ||
				transactionTag(entry, evidenceTag) != expectedValue || !matchesRecognition(entry, line) {
				return fmt.Errorf("%s: recognition source fingerprint or scheduled postings do not match", id)
			}
		}
		if visit != nil {
			if err := visit(tx, entries, marker); err != nil {
				return err
			}
		}
	}
	for k := range unmatched {
		return fmt.Errorf("%s: payment %s posting %d has a recognition marker but no schedule; review the interrupted spread and its recovery copy", b.transactionLocation(ids[k.source][0]), k.source, k.line)
	}
	return nil
}

func (b *Books) finishCandidateEdits(p *evidenceCandidate, files map[string]fileState, edits map[string][]evidenceEdit) error {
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
		if r.isPlantTax() {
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
