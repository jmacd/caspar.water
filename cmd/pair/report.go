package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

func short(oid string) string {
	if oid == "" {
		return "none"
	}
	return oid[:min(8, len(oid))]
}

func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

func paths(names []string) string {
	shown := names[:min(3, len(names))]
	s := printable(strings.Join(shown, ", "))
	if more := len(names) - len(shown); more > 0 {
		s += fmt.Sprintf(" (+%d more)", more)
	}
	return s
}

func (r *repo) name() string {
	if r.relative != "" {
		return printable(r.relative)
	}
	name := filepath.Base(r.dir)
	if parts := githubURL.FindStringSubmatch(r.origin); parts != nil {
		name = strings.TrimSuffix(parts[2], ".git")
	}
	return printable(name)
}

func (r *repo) editPaths() string {
	files := slices.Concat(r.staged, r.unstaged, r.untracked)
	slices.Sort(files)
	return paths(slices.Compact(files))
}

func (r *repo) summarize(out *strings.Builder) {
	for _, name := range r.linkPaths() {
		p := r.links[name]
		if p.conflicted() {
			fmt.Fprintf(out, "  %s: Resolve the %s pin conflict before switching branches.\n", r.name(), printable(name))
		} else if p.staged() {
			fmt.Fprintf(out, "  %s: A change to the %s pin is staged.\n", r.name(), printable(name))
		}
	}
	if r.merge != "" || len(r.conflicts) > 0 {
		fmt.Fprintf(out, "  %s: A merge or conflict still needs attention.\n", r.name())
	} else if r.edited() {
		fmt.Fprintf(out, "  %s: Uncommitted changes: %s\n", r.name(), r.editPaths())
	}
}

func (r *repo) overview(out io.Writer, name string, main *distance, pr review) {
	branch := r.branch
	pinned := branch == "(detached)" && r.head != "" && r.head == r.parentPin
	if pinned {
		branch = "(pinned)"
	}
	var changes []string
	staged, conflict := r.pinChanges()
	switch {
	case conflict || len(r.conflicts) > 0:
		changes = append(changes, "conflict")
	case r.merge != "":
		changes = append(changes, "merging")
	case r.edited():
		changes = append(changes, "uncommitted")
	}
	if staged {
		changes = append(changes, "staged pin")
	}
	// A squash leaves the entire original branch ahead by ancestry. Only
	// work after the reviewed tip belongs in the changes column.
	if pr.mergedHead != "" {
		if pr.later > 0 {
			changes = append(changes, fmt.Sprintf("%d %s since PR", pr.later, plural(pr.later, "commit")))
		}
	} else if !pinned && main != nil && main.ahead > 0 {
		changes = append(changes, fmt.Sprintf("%d %s", main.ahead, plural(main.ahead, "commit")))
	}
	if len(changes) == 0 {
		if main == nil && pr.mergedHead == "" && !pinned {
			changes = append(changes, "no file edits")
		} else {
			changes = append(changes, "none")
		}
	}
	behind := "no"
	if main == nil {
		behind = "unknown"
	} else if main.behind > 0 {
		behind = fmt.Sprintf("%d %s", main.behind, plural(main.behind, "commit"))
	}
	fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", name, branch, strings.Join(changes, " + "), behind, pr.status)
}

// mainTip returns GitHub's main when this clone has fetched it, or empty.
func (r *repo) mainTip() (string, error) {
	if r.github == nil {
		return "", nil
	}
	tip := r.github.main
	if tip == r.base || tip == r.head {
		return tip, nil
	}
	return git(r.dir, "rev-parse", "--verify", "--quiet", "--end-of-options", tip+"^{commit}")
}

func (r *repo) mainDistance() (*distance, error) {
	if r.head == "" {
		return nil, nil
	}
	tip, err := r.mainTip()
	if err != nil {
		return nil, err
	}
	if tip == "" {
		if r.github == nil {
			return nil, nil
		}
		return r.compareOnGitHub()
	}
	d, err := compare(r.dir, r.head, tip)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *repo) report(table io.Writer, work, details *strings.Builder) error {
	name := r.name()
	if r.current {
		name += " (here)"
	}
	pr := r.review()
	main, compareErr := r.mainDistance()
	r.overview(table, name, main, pr)
	if work == nil {
		return nil
	}
	r.summarize(work)
	if r.github != nil && r.github.upstream != "" {
		fmt.Fprintf(work, "  %s: Comparing with %s main; pair main uses origin/main.\n", r.name(), r.github.upstream)
	}
	if r.lookupErr != nil {
		fmt.Fprintf(work, "  %s: GitHub unknown: %s\n", r.name(), printable(r.lookupErr.Error()))
	}
	if compareErr != nil {
		fmt.Fprintf(work, "  %s: Could not check GitHub main: %s\n", r.name(), printable(compareErr.Error()))
	}
	var publication string
	if r.github != nil && r.branch != "(detached)" && r.branch != "main" {
		var unpushed bool
		publication, unpushed = r.publication()
		switch {
		case pr.mergedHead != "":
			if pr.later != 0 {
				fmt.Fprintf(work, "  %s: %s.\n", r.name(), pr.detail)
			}
		case main != nil && main.ahead > 0 && r.github.topic == "":
			fmt.Fprintf(work, "  %s: %d %s on %s; this branch is local only.\n", r.name(), main.ahead, plural(main.ahead, "commit"), r.branch)
		case unpushed:
			fmt.Fprintf(work, "  %s: %s on %s.\n", r.name(), publication, r.branch)
		}
	}
	if details == nil {
		return nil
	}
	return r.details(details, name, pr, publication, main)
}

func (r *repo) details(out *strings.Builder, name string, pr review, publication string, main *distance) error {
	fmt.Fprintf(out, "\n%s   %s @ %s", name, r.branch, short(r.head))
	switch {
	case r.head == "":
		fmt.Fprintln(out, "   no commits yet")
	case main == nil:
		fmt.Fprintln(out, "   main unknown")
	case *main == distance{}:
		fmt.Fprintln(out, "   same commit as main")
	default:
		fmt.Fprintf(out, "   vs main: %s\n", *main)
	}
	if r.merge != "" {
		fmt.Fprintf(out, "  MERGE IN PROGRESS with %s\n", short(r.merge))
	}
	if len(r.conflicts) != 0 {
		fmt.Fprintf(out, "  Unmerged: %s\n", paths(r.conflicts))
	}
	if err := r.files(out); err != nil {
		return err
	}
	// History needs local commits. When main has moved since the last fetch,
	// list the branch against the fetched copy and omit the main comparison.
	tip, err := r.mainTip()
	if err != nil {
		return err
	}
	base, current := tip, tip != ""
	if !current {
		if r.github != nil && r.github.upstream != "" {
			fmt.Fprintln(out, "  Upstream main is unavailable locally; omitting local comparison with main.")
		} else {
			base = r.base
		}
	}
	historyLabel := "Branch changes"
	if r.branch != "(detached)" && r.branch != "main" {
		if r.github != nil {
			fmt.Fprintf(out, "  GitHub: %s; %s\n", publication, pr.detail)
			if pr.mergedHead != "" {
				base, historyLabel = pr.mergedHead, "Since the merged PR"
			}
		} else if r.upstream == "" {
			fmt.Fprintln(out, "  No tracking branch configured.")
		} else {
			fmt.Fprintf(out, "  Tracking %s %s\n", r.upstream, r.tracking)
		}
	}
	if base != "" && r.head != "" && r.head != base {
		if err := r.history(out, base, historyLabel, tip); err != nil {
			fmt.Fprintf(out, "  Could not summarize branch changes: %s\n", printable(err.Error()))
		}
	}
	for _, path := range r.linkPaths() {
		r.showPin(out, path)
	}
	return nil
}

func (r *repo) publication() (description string, unpushed bool) {
	tip := r.github.topic
	switch {
	case tip == "":
		return "no branch by this name", false
	case tip == r.head:
		return "pushed", false
	case r.head != "":
		if d, err := compare(r.dir, r.head, tip); err == nil {
			if d.behind == 0 {
				return fmt.Sprintf("%d unpushed %s", d.ahead, plural(d.ahead, "commit")), true
			}
			return d.String() + " vs remote branch", false
		}
	}
	return "remote branch differs (" + short(tip) + ")", false
}

func (r *repo) files(out *strings.Builder) error {
	_, conflict := r.pinChanges()
	if !r.edited() && r.merge == "" && !conflict {
		fmt.Fprintln(out, "  No file edits.")
	}
	if len(r.staged) > 0 && r.merge != "" {
		// Compare the index to the actual incoming commit, not to a remote
		// tracking ref that may have moved since the pull.
		diff, err := git(r.dir, "diff", "--cached", "--no-ext-diff", "--no-textconv", "--name-only", "-z", r.merge, "--")
		if err != nil {
			return err
		}
		var different []string
		for file := range strings.SplitSeq(diff, "\x00") {
			if file != "" && r.links[file] == nil {
				different = append(different, file)
			}
		}
		if len(different) == 0 {
			fmt.Fprintf(out, "  Staged paths matching the incoming commit: %d\n", len(r.staged))
		} else {
			fmt.Fprintf(out, "  %d staged; paths differing from incoming: %s\n", len(r.staged), paths(different))
		}
	} else if len(r.staged) > 0 {
		fmt.Fprintf(out, "  Staged: %s\n", paths(r.staged))
	}
	if len(r.unstaged) > 0 {
		fmt.Fprintf(out, "  Modified: %s\n", paths(r.unstaged))
	}
	if len(r.untracked) > 0 {
		fmt.Fprintf(out, "  Untracked: %s\n", paths(r.untracked))
	}
	return nil
}

// tip is the readable main commit for the "already match" note, or empty.
func (r *repo) history(out *strings.Builder, base, label, tip string) error {
	log, err := git(r.dir, "log", "--no-decorate", "--format=%h %s", "-3", base+".."+r.head, "--")
	if err != nil || log == "" {
		return err
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", "--name-only", "-z"}
	diff, err := git(r.dir, append(args, base+"..."+r.head, "--")...)
	if err != nil {
		return err
	}
	only := strings.TrimSuffix(diff, "\x00")
	switch {
	case diff == "":
		fmt.Fprintf(out, "  %s: no net file changes since the common ancestor.\n", label)
	case r.links[only] != nil:
		fmt.Fprintf(out, "  %s: only the %s pin.\n", label, printable(only))
	default:
		fmt.Fprintf(out, "  %s: %s\n", label, paths(strings.Split(strings.TrimSuffix(diff, "\x00"), "\x00")))
	}
	if diff != "" && tip != "" {
		delta, err := git(r.dir, append(args, tip, r.head, "--")...)
		if err != nil {
			return err
		}
		if delta == "" && r.head != tip {
			fmt.Fprintln(out, "  Compared with main: identical files, different history.")
		} else if !overlap(diff, delta) {
			fmt.Fprintln(out, "  All paths changed on this branch already match main.")
		}
	}
	for line := range strings.SplitSeq(log, "\n") {
		fmt.Fprintf(out, "    %s\n", printable(line))
	}
	return nil
}

// Compare final content, not commit IDs: a squash can preserve every file
// while leaving all the original commits outside main's history.
func overlap(a, b string) bool {
	set := make(map[string]bool)
	for file := range strings.SplitSeq(a, "\x00") {
		if file != "" {
			set[file] = true
		}
	}
	for file := range strings.SplitSeq(b, "\x00") {
		if set[file] {
			return true
		}
	}
	return false
}

// Compare the two committed snapshots, independently of working-tree edits.
// Equal trees explain a squash, but never authorize a checkout change.
func treeNote(dir, a, b string) string {
	trees, err := git(dir, "rev-parse", a+"^{tree}", b+"^{tree}")
	if err != nil {
		return "; file comparison unavailable"
	}
	first, second, ok := strings.Cut(trees, "\n")
	if !ok || first == "" || second == "" {
		return "; file comparison unavailable"
	}
	if first == second {
		return "; identical files, different history"
	}
	return ""
}

func (r *repo) showPin(out *strings.Builder, path string) {
	p := r.links[path]
	child := p.checkout
	index := p.stage[0]
	fmt.Fprintf(out, "  %s pin: %s", printable(path), short(p.head))
	if r.github != nil && r.github.pins[path] != p.head {
		main := r.github.pins[path]
		fmt.Fprintf(out, " (main: %s", short(main))
		if child != nil && main != "" && p.head != "" && child.head == p.head {
			fmt.Fprint(out, treeNote(child.dir, p.head, main))
		}
		fmt.Fprint(out, ")")
	}
	if p.conflicted() {
		fmt.Fprintf(out, "\n  PIN CONFLICT: base %s, ours %s, incoming %s\n",
			short(p.stage[1]), short(p.stage[2]), short(p.stage[3]))
	} else if index != p.head {
		fmt.Fprintf(out, " -> %s staged", short(index))
	}
	if !p.conflicted() && index == "" {
		fmt.Fprintln(out, "; pin removed from index")
		return
	}
	if child == nil {
		fmt.Fprintln(out, "  checkout unavailable (not initialized)")
		return
	}
	if p.conflicted() {
		fmt.Fprintf(out, "  Checked out: %s. ", short(child.head))
		fmt.Fprintln(out, pinConflict(child, p.stage[2], p.stage[3]))
		if r.github != nil && r.github.pins[path] != "" && r.github.pins[path] == p.stage[2] {
			fmt.Fprintln(out, "  GitHub main already records our pin. Review the unfinished merge before switching.")
		}
		return
	}
	switch {
	case child.head == "":
		fmt.Fprintln(out, "; checkout has no commits")
	case child.head == index:
		fmt.Fprint(out, " matches checkout")
		if child.modified() {
			fmt.Fprint(out, "; changes are inside ", printable(path))
		}
		fmt.Fprintln(out)
	default:
		fmt.Fprintf(out, "; checkout %s", short(child.head))
		if d, err := compare(child.dir, child.head, index); err == nil {
			fmt.Fprintf(out, " is %s%s", d, treeNote(child.dir, child.head, index))
		} else {
			fmt.Fprint(out, " differs (ancestry unavailable)")
		}
		if index == p.head {
			fmt.Fprintln(out, " (pin unchanged)")
		} else {
			fmt.Fprintln(out, " vs staged pin")
		}
	}
}

func pinConflict(child *repo, ours, theirs string) string {
	if ours == "" || theirs == "" {
		return "One side removed the pin. Review both sides."
	}
	d, err := compare(child.dir, ours, theirs)
	if err != nil {
		return "Cannot establish pin ancestry locally. Review both commits."
	}
	if d.ahead > 0 && d.behind > 0 {
		return "Neither pin contains the other in local history. Review both sides."
	}
	newer, relation := ours, "Our pin contains the incoming pin."
	if d.behind > 0 {
		newer, relation = theirs, "The incoming pin contains our pin."
	}
	if child.head == newer {
		return relation + " The checkout contains both; no merge inside " + filepath.Base(child.dir) + " is needed."
	}
	return relation + " The checkout differs; staging it would select " + short(child.head) + "."
}
