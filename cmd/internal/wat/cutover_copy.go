package wat

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

func cutoverGit(root string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "--no-optional-locks", "-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-C", root}, args...)...)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
	data, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(data)))
	}
	return strings.TrimSpace(string(data)), nil
}

type copyFile struct {
	sum        [sha256.Size]byte
	executable bool
}

// Compare the actual workspace, not just the tracked journals. No links to
// source files or other worktrees may escape the review copy.
func copyManifest(root string) (map[string]copyFile, error) {
	files := map[string]copyFile{}
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == ".git" && d.IsDir() {
			return fs.SkipDir
		}
		if d.Name() == ".git" {
			return fmt.Errorf("unsupported nested or linked Git workspace: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("cannot copy nonregular file %s", path)
		}
		f, err := os.Open(filepath.Join(root, path))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		files[path] = copyFile{[sha256.Size]byte(h.Sum(nil)), info.Mode().Perm()&0111 != 0}
		return nil
	})
	return files, err
}

func compareManifest(want, got map[string]copyFile) error {
	for _, p := range slices.Sorted(maps.Keys(want)) {
		if v, ok := got[p]; !ok || v != want[p] {
			return fmt.Errorf("missing or changed workspace file: %s", p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[p]; !ok {
			return fmt.Errorf("unexpected workspace file: %s", p)
		}
	}
	return nil
}

// Check every parsed transaction in order, not just the trial balance. The
// file comparison separately constrains the exact bytes of changed annotations.
func (p *evidenceCandidate) checkParsedCopy(b *Books) error {
	listing, err := b.run(b.Config.Journal, "files")
	if err != nil {
		return err
	}
	var journals []string
	for name := range strings.Lines(listing) {
		path := strings.TrimSpace(name)
		if !filepath.IsAbs(path) {
			path = filepath.Join(b.Config.root, path)
		}
		rel, err := filepath.Rel(b.Config.root, path)
		if err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("candidate journal resolves outside the copy: %s", path)
		}
		journals = append(journals, rel)
	}
	slices.Sort(journals)
	if !slices.Equal(p.journals, journals) {
		return fmt.Errorf("candidate includes a different set of journals")
	}
	got, err := b.transactions(b.Config.Journal, "--strict")
	if err != nil {
		return err
	}
	if len(p.txs) != len(got) {
		return fmt.Errorf("transaction count changed from %d to %d", len(p.txs), len(got))
	}
	for i, want := range p.txs {
		actual := got[i]
		want.Source, actual.Source = nil, nil
		if transactionTag(want, "billing-close") != "" || transactionTag(want, "recognition-source") != "" {
			// Only these records have standalone evidence comments replaced.
			want.Comment, actual.Comment = "", ""
			isEvidence := func(t [2]string) bool {
				return t[0] == "recognition-digest" || t[0] == "recognition-evidence-version" || t[0] == "billing-expenses" || t[0] == "billing-evidence-version" || strings.HasPrefix(t[0], "billing-expense-")
			}
			id := transactionTag(want, "id")
			var parsed [][2]string
			for _, tag := range actual.Tags {
				if isEvidence(tag) {
					parsed = append(parsed, tag)
				}
			}
			if !slices.Equal(parsed, p.evidence[id]) {
				return fmt.Errorf("candidate evidence for %s did not round-trip", id)
			}
			want.Tags = slices.DeleteFunc(slices.Clone(want.Tags), isEvidence)
			actual.Tags = slices.DeleteFunc(slices.Clone(actual.Tags), isEvidence)
		}
		if !reflect.DeepEqual(want, actual) {
			return fmt.Errorf("candidate transaction %d (%s %s) differs from baseline", i+1, want.Date, transactionTag(want, "id"))
		}
	}
	if len(p.sources) > 0 {
		expected, err := b.transactions(filepath.Join(b.Config.root, recognitionSourcesFile))
		if err != nil {
			return err
		}
		if len(expected) != len(p.sources) {
			return fmt.Errorf("unexpected number of recognition payment sources")
		}
		byID := map[string]journalTransaction{}
		for _, tx := range expected {
			tx.Source = nil
			byID[transactionTag(tx, "id")] = tx
		}
		for _, tx := range p.sources {
			id := transactionTag(tx, "id")
			tx.Source = nil
			if !reflect.DeepEqual(tx, byID[id]) {
				return fmt.Errorf("recognition evidence for source %s did not round-trip", id)
			}
		}
	}
	return nil
}

// ReviewEvidenceCopy verifies a review copy against a clean private baseline;
// create may only write into a newly and exclusively created directory.
func (b *Books) ReviewEvidenceCopy(destination string, create bool) (string, error) {
	root := b.Config.root
	top, err := cutoverGit(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if filepath.Clean(top) != root {
		return "", fmt.Errorf("source must be the root of its own private Git repository")
	}
	status, err := cutoverGit(root, "status", "--porcelain", "--untracked-files=all", "--ignored")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", fmt.Errorf("source workspace must be fully checkpointed, with no untracked or ignored files; review git status in %s first", root)
	}
	head, err := cutoverGit(root, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(destination)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	dest := filepath.Join(parent, filepath.Base(abs))
	if within(root, dest) || within(dest, root) {
		return "", fmt.Errorf("candidate must be separate from the source workspace")
	}
	if info, err := os.Lstat(dest); err == nil {
		if create {
			return "", fmt.Errorf("candidate already exists; refusing to overwrite %s", dest)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("candidate must be an independent nonsymlink directory")
		}
	} else if !os.IsNotExist(err) || !create {
		return "", err
	}
	baseline, err := copyManifest(root)
	if err != nil {
		return "", err
	}
	if _, exists := baseline[recognitionSourcesFile]; exists {
		return "", fmt.Errorf("evidence file %s already exists in baseline", recognitionSourcesFile)
	}
	p, err := b.evidenceCandidate()
	if err != nil {
		return "", err
	}
	if create {
		if err := os.Mkdir(dest, 0700); err != nil {
			return "", err
		}
		// No shared objects, worktree, hooks or writable upstream back to the source.
		if _, err := cutoverGit(root, "clone", "--quiet", "--no-local", "--no-recurse-submodules", "--template=", "--", root, dest); err != nil {
			return "", err
		}
		if _, err := cutoverGit(dest, "remote", "remove", "origin"); err != nil {
			return "", err
		}
	}
	destTop, err := cutoverGit(dest, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if destTop != dest {
		return "", fmt.Errorf("destination is not its own Git worktree")
	}
	destHead, err := cutoverGit(dest, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if destHead != head {
		return "", fmt.Errorf("candidate HEAD differs from the source baseline")
	}
	if create {
		cloned, err := copyManifest(dest)
		if err != nil {
			return "", err
		}
		if err := compareManifest(baseline, cloned); err != nil {
			return "", fmt.Errorf("clone is not byte-identical to source: %w", err)
		}
	}
	// Relocate only read paths used by hledger for independent verification.
	copyBooks := *b
	copyBooks.Config.root = dest
	copyBooks.Config.Journal = filepath.Join(dest, booksDirectory, masterJournal)
	copyBooks.Config.LocalAccounts = filepath.Join(dest, booksDirectory, accountsJournal)
	want := maps.Clone(baseline)
	for _, rel := range slices.Sorted(maps.Keys(p.changes)) {
		data := p.changes[rel]
		if !filepath.IsLocal(rel) {
			return "", fmt.Errorf("nonlocal change path %q", rel)
		}
		w := want[rel]
		w.sum = sha256.Sum256(data)
		want[rel] = w
		if !create {
			continue
		}
		path := filepath.Join(dest, rel)
		if _, exists := baseline[rel]; exists {
			info, err := os.Lstat(path)
			if err != nil {
				return "", err
			}
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("refusing to replace %s", rel)
			}
			if err := writeSynced(path, data, info.Mode().Perm()); err != nil {
				return "", err
			}
		} else if err := createExclusiveFile(path, data); err != nil {
			return "", err
		}
	}
	got, err := copyManifest(dest)
	if err != nil {
		return "", err
	}
	if err := compareManifest(want, got); err != nil {
		return "", fmt.Errorf("candidate differs from proposed conversion: %w", err)
	}
	if err := p.checkParsedCopy(&copyBooks); err != nil {
		return "", err
	}
	again, err := copyManifest(root)
	if err != nil {
		return "", err
	}
	if err := compareManifest(baseline, again); err != nil {
		return "", fmt.Errorf("source changed during review: %w", err)
	}
	if create && len(p.sources) > 0 {
		// Intent-to-add makes the *new* evidence visible in ordinary git diff.
		if _, err := cutoverGit(dest, "add", "--intent-to-add", "--", recognitionSourcesFile); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("Verified review copy: %s\nBaseline: %s\n%d transactions preserved; %d cutoff(s), %d expense rows; %d recognition schedule(s), %d entries, %d source payment(s).\nReview only: do not replace the live books with this copy.\n", dest, head, len(p.txs), p.cutoffs, p.rows, p.schedules, p.lines, len(p.sources)), nil
}
