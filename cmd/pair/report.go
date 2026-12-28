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
	name := filepath.Base(r.dir)
	if parts := githubURL.FindStringSubmatch(r.origin); parts != nil {
		name = strings.TrimSuffix(parts[2], ".git")
	}
	return printable(name)
}

func (r *repo) summarize(out *strings.Builder) {
	switch {
	case r.pin.conflicted():
		fmt.Fprintf(out, "  %s: Resolve the %s pin conflict before switching branches.\n", r.name(), r.child)
	case r.merge != "" || len(r.conflicts) > 0:
		fmt.Fprintf(out, "  %s: A merge or conflict still needs attention.\n", r.name())
	case r.edited():
		files := slices.Concat(r.staged, r.unstaged, r.untracked)
		slices.Sort(files)
		fmt.Fprintf(out, "  %s: Uncommitted changes: %s\n", r.name(), paths(slices.Compact(files)))
	}
	if !r.pin.conflicted() && r.pin.stage[0] != r.pin.head {
		fmt.Fprintf(out, "  %s: A change to the %s pin is staged.\n", r.name(), r.child)
	}
}

func (r *repo) overview(out io.Writer, name string, d distance, pr review) {
	var changes []string
	switch {
	case r.pin.conflicted() || len(r.conflicts) > 0:
		changes = append(changes, "conflict")
	case r.merge != "":
		changes = append(changes, "merging")
	case r.edited():
		changes = append(changes, "uncommitted")
	}
	if !r.pin.conflicted() && r.pin.stage[0] != r.pin.head {
		changes = append(changes, "staged pin")
	}
	// A squash leaves the entire original branch ahead by ancestry. Only
	// work after the reviewed tip belongs in the changes column.
	if pr.mergedHead != "" {
		if pr.later > 0 {
			changes = append(changes, fmt.Sprintf("%d %s since PR", pr.later, plural(pr.later, "commit")))
		}
	} else if d.ahead > 0 {
		changes = append(changes, fmt.Sprintf("%d %s", d.ahead, plural(d.ahead, "commit")))
	}
	if len(changes) == 0 {
		if r.head == "" || r.base == "" {
			changes = append(changes, "no file edits")
		} else {
			changes = append(changes, "none")
		}
	}
	behind := "no"
	if r.head == "" || r.base == "" {
		behind = "unknown"
	} else if d.behind > 0 {
		behind = fmt.Sprintf("%d %s", d.behind, plural(d.behind, "commit"))
	}
	if r.github != nil && r.base != "" && r.github.main != r.base {
		behind += " (GitHub differs)"
	}
	fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", name, r.branch, strings.Join(changes, " + "), behind, pr.status)
}

func (r *repo) report(table io.Writer, work, details *strings.Builder) error {
	name := r.name()
	if r.current {
		name += " (here)"
	}
	var d distance
	if r.head != "" && r.base != "" {
		var err error
		d, err = compare(r.dir, r.head, r.base)
		if err != nil {
			return err
		}
	}
	pr := r.review()
	r.overview(table, name, d, pr)
	if work == nil {
		return nil
	}
	r.summarize(work)
	if r.lookupErr != nil {
		fmt.Fprintf(work, "  %s: GitHub unknown: %s\n", r.name(), printable(r.lookupErr.Error()))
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
		case d.ahead > 0 && r.github.topic == "" && r.github.main == r.base:
			fmt.Fprintf(work, "  %s: %d %s on %s; this branch is local only.\n", r.name(), d.ahead, plural(d.ahead, "commit"), r.branch)
		case unpushed:
			fmt.Fprintf(work, "  %s: %s on %s.\n", r.name(), publication, r.branch)
		}
	}
	if details == nil {
		return nil
	}
	return r.details(details, name, d, pr, publication)
}

func (r *repo) details(out *strings.Builder, name string, d distance, pr review, publication string) error {
	base := r.base
	fmt.Fprintf(out, "\n%s   %s @ %s", name, r.branch, short(r.head))
	switch {
	case r.head == "":
		fmt.Fprintln(out, "   no commits yet")
	case base == "":
		fmt.Fprintln(out, "   no local origin/main")
	case r.head == base:
		fmt.Fprintln(out, "   same commit as origin/main")
	default:
		fmt.Fprintf(out, "   vs origin/main: %s\n", d)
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
	if r.github != nil && r.github.main != base {
		fmt.Fprintf(out, "  GitHub main is %s; origin/main is %s. Counts use local refs.\n", short(r.github.main), short(base))
	}
	if r.branch != "(detached)" && r.branch != "main" {
		if r.github != nil {
			fmt.Fprintf(out, "  GitHub: %s; %s\n", publication, pr.detail)
			if pr.mergedHead != "" {
				base = pr.mergedHead
			}
		} else if r.upstream == "" {
			fmt.Fprintln(out, "  No tracking branch configured.")
		} else {
			fmt.Fprintf(out, "  Tracking %s %s\n", r.upstream, r.tracking)
		}
	}
	if base != "" && r.head != "" && r.head != base {
		if err := r.history(out, base); err != nil {
			fmt.Fprintf(out, "  Could not summarize branch changes: %s\n", printable(err.Error()))
		}
	}
	if r.child != "" {
		r.showPin(out)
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
	if !r.edited() && r.merge == "" && !r.pin.conflicted() {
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
			if file != "" && file != r.child {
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

func (r *repo) history(out *strings.Builder, base string) error {
	log, err := git(r.dir, "log", "--no-decorate", "--format=%h %s", "-3", base+".."+r.head, "--")
	if err != nil || log == "" {
		return err
	}
	label := "Branch changes"
	if base != r.base {
		label = "Since the merged PR"
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", "--name-only", "-z"}
	diff, err := git(r.dir, append(args, base+"..."+r.head, "--")...)
	if err != nil {
		return err
	}
	switch {
	case diff == "":
		fmt.Fprintf(out, "  %s: no net file changes since the common ancestor.\n", label)
	case r.child != "" && diff == r.child+"\x00":
		fmt.Fprintf(out, "  %s: only the %s pin.\n", label, r.child)
	default:
		fmt.Fprintf(out, "  %s: %s\n", label, paths(strings.Split(strings.TrimSuffix(diff, "\x00"), "\x00")))
	}
	if diff != "" && r.base != "" {
		delta, err := git(r.dir, append(args, r.base, r.head, "--")...)
		if err != nil {
			return err
		}
		if !overlap(diff, delta) {
			fmt.Fprintln(out, "  All paths changed on this branch already match origin/main.")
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

func (r *repo) showPin(out *strings.Builder) {
	p := r.pin
	child := r.checkout
	index := p.stage[0]
	fmt.Fprintf(out, "  %s pin: %s", r.child, short(p.head))
	if r.base != "" && p.main != p.head {
		fmt.Fprintf(out, " (origin/main: %s)", short(p.main))
	}
	if r.github != nil && r.github.pin != p.main {
		fmt.Fprintf(out, " (GitHub main: %s)", short(r.github.pin))
	}
	if p.conflicted() {
		fmt.Fprintf(out, "\n  PIN CONFLICT: base %s, ours %s, incoming %s\n",
			short(p.stage[1]), short(p.stage[2]), short(p.stage[3]))
	} else if index != p.head {
		fmt.Fprintf(out, " -> %s staged", short(index))
	}
	if child == nil {
		fmt.Fprintln(out, "  checkout unavailable (not initialized)")
		return
	}
	if p.conflicted() {
		fmt.Fprintf(out, "  Checked out: %s. ", short(child.head))
		fmt.Fprintln(out, pinConflict(child, p.stage[2], p.stage[3]))
		if r.github != nil && r.github.pin != "" && r.github.pin == p.stage[2] {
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
			fmt.Fprint(out, "; changes are inside ", r.child)
		}
		fmt.Fprintln(out)
	case index == "":
		fmt.Fprintln(out, "; pin removed from index")
	default:
		fmt.Fprintf(out, "; checkout %s", short(child.head))
		if d, err := compare(child.dir, child.head, index); err == nil {
			fmt.Fprintf(out, " is %s", d)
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
