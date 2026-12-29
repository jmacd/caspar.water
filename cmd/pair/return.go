package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Snapshot both tips: the checked-out branch and local main can be different.
type mainStep struct {
	dir, origin, branch, head string
	local, target             string
	action, reason            string
}

func returnToMain(args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("pair main", flag.ContinueOnError)
	dry := flags.Bool("dry-run", false, "fetch origin/main and preview without changing checkouts")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q; use pair main [--dry-run]", flags.Arg(0))
	}
	repos, err := discover(".")
	if err != nil {
		return err
	}
	fmt.Fprintln(out, printable(repos[0].dir))
	fmt.Fprintln(out, "Fetching origin/main separately in each repository...")
	var steps []mainStep
	// Discovery visits parents first. Only steps offered in this preview
	// can change which pin a detached child will see.
	planned := make(map[string]mainStep)
	for _, r := range repos {
		if r.origin == "" {
			fmt.Fprintf(out, "  %s: No origin configured. Leave unchanged.\n", r.name())
			continue
		}
		// Ignore configured wildcard refspecs and pruning. Only refresh the
		// remote-tracking ref, never local main or a submodule checkout.
		_, err := git(r.dir, "fetch", "--no-recurse-submodules", "--no-tags", "--no-prune",
			"--no-write-fetch-head", "--no-auto-maintenance", "--refmap=", "origin",
			"refs/heads/main:refs/remotes/origin/main")
		if err != nil {
			return fmt.Errorf("%s: %w", r.name(), err)
		}
		step, err := previewMain(r.dir, planned)
		if err != nil {
			return fmt.Errorf("%s: %w", r.name(), err)
		}
		branch := step.branch
		if branch == "(detached)" {
			branch = "detached"
		}
		fmt.Fprintf(out, "  %s (%s): %s ", r.name(), printable(branch), printable(step.reason))
		if step.action == "" {
			fmt.Fprintln(out, "Leave unchanged.")
			continue
		}
		fmt.Fprintln(out, step.action)
		steps = append(steps, step)
		planned[r.dir] = step
	}
	if *dry || len(steps) == 0 {
		return nil
	}
	return confirmMain(steps, in, out)
}

func confirmMain(steps []mainStep, in io.Reader, out io.Writer) error {
	if _, err := fmt.Fprint(out, "Proceed? [y/N] "); err != nil {
		return err
	}
	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
	default:
		fmt.Fprintln(out, "No checkouts changed.")
		return nil
	}
	for _, step := range steps {
		if err := step.apply(); err != nil {
			return fmt.Errorf("%s: %w; stopped, run pair status to inspect", step.dir, err)
		}
		fmt.Fprintf(out, "  %s: main at %s\n", printable(step.dir), short(step.target))
	}
	return nil
}

// Nested working-tree drift is normal. A staged gitlink belongs to the
// parent, so it blocks that transition just like a staged file.
func (r *repo) holdReason() (string, error) {
	staged, conflict := r.pinChanges()
	switch {
	case r.head == "":
		return "No checked-out commit.", nil
	case r.merge != "" || conflict || len(r.conflicts) != 0:
		return "Merge or conflict in progress.", nil
	case staged:
		return "Staged submodule pin.", nil
	case r.edited():
		return "Uncommitted changes: " + r.editPaths() + ".", nil
	case r.base == "":
		return "Missing origin/main.", nil
	}
	dir, err := git(r.dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	for _, marker := range []string{"MERGE_HEAD", "rebase-apply", "rebase-merge", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer", "BISECT_START"} {
		if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
			return "Git operation in progress (" + marker + ").", nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	return "", nil
}

func planMain(dir string) (mainStep, error) {
	return previewMain(dir, nil)
}

func previewMain(dir string, planned map[string]mainStep) (mainStep, error) {
	r, err := inspect(dir)
	if err != nil {
		return mainStep{}, err
	}
	s := mainStep{dir: dir, origin: r.origin, branch: r.branch, head: r.head, target: r.base}
	if s.reason, err = r.holdReason(); err != nil || s.reason != "" {
		return s, err
	}
	switch r.branch {
	case "main":
	case "(detached)":
		if s.reason, err = r.detachedPinReason(planned); err != nil || s.reason != "" {
			return s, err
		}
		var eligible bool
		s.reason, eligible, err = r.detachedHistory()
		if err != nil || !eligible {
			return s, err
		}
	default:
		r.github, err = lookup(r)
		if err != nil {
			return s, fmt.Errorf("cannot verify PR: %w", err)
		}
		pr := r.review()
		if s.reason, err = r.topicReason(pr); err != nil || s.reason != "" {
			return s, err
		}
		if pr.mergedHead == "" {
			s.reason = "Local branch already contained in origin/main."
		} else {
			s.reason = pr.detail + "."
		}
	}
	s.local, err = git(dir, "rev-parse", "--verify", "--quiet", "refs/heads/main")
	if err != nil {
		return s, err
	}
	if s.local == "" {
		s.reason = "No local main branch."
		return s, nil
	}
	if r.branch != "main" {
		owner, err := git(dir, "for-each-ref", "--format=%(worktreepath)", "refs/heads/main")
		if err != nil {
			return s, err
		}
		if owner != "" {
			s.reason = "Local main is in use by another worktree."
			return s, nil
		}
	}
	if len(r.links) != 0 {
		local, err := treePins(dir, s.local)
		if err != nil {
			return s, err
		}
		for _, name := range r.linkPaths() {
			if local[name] == "" || r.links[name].main == "" {
				s.reason = "The " + name + " submodule layout would change."
				return s, nil
			}
		}
	}
	d, err := compare(dir, s.local, s.target)
	if err != nil {
		return s, err
	}
	if d.ahead != 0 {
		s.reason = "Local main has commits outside origin/main."
		return s, nil
	}
	if r.branch == "main" {
		if d.behind == 0 {
			s.reason = "Already current."
			return s, nil
		}
		s.reason = "On main."
	} else {
		s.action = "Switch to main."
	}
	if d.behind != 0 {
		s.action = strings.TrimSpace(s.action + fmt.Sprintf(" Fast-forward main by %d %s to %s.", d.behind, plural(d.behind, "commit"), short(s.target)))
	}
	for _, name := range r.linkPaths() {
		if p := r.links[name]; p.head != p.main {
			s.action += fmt.Sprintf(" Main will pin %s at %s.", printable(name), short(p.main))
		}
	}
	return s, nil
}

func (r *repo) detachedPinReason(planned map[string]mainStep) (string, error) {
	parent, path, err := superproject(r.dir)
	if err != nil {
		return "", err
	}
	if parent == "" {
		return "Detached checkout outside a submodule.", nil
	}
	p, err := inspect(parent)
	if err != nil {
		return "", err
	}
	pin := p.links[path]
	if !pin.unchanged() {
		return "The parent submodule pin is unavailable or has uncommitted changes.", nil
	}
	required, source := pin.head, "The parent pins"
	if step, ok := planned[parent]; ok {
		if p.head != step.head || p.branch != step.branch || p.base != step.target || p.origin != step.origin {
			return "", errors.New("parent changed during preview")
		}
		required, source = pin.main, "The parent will pin"
	}
	if required != r.base {
		return fmt.Sprintf("%s %s, but origin/main is %s.", source, short(required), short(r.base)), nil
	}
	return "", nil
}

func (r *repo) detachedHistory() (string, bool, error) {
	d, err := compare(r.dir, r.head, r.base)
	if err != nil {
		return "", false, err
	}
	if d.ahead == 0 {
		return "Detached checkout; origin/main matches the parent pin.", true, nil
	}
	const hold = "Detached checkout has commits outside origin/main."
	same, err := sameTree(r.dir, r.head, r.base)
	if err != nil {
		return "", false, fmt.Errorf("cannot compare detached checkout with origin/main: %w", err)
	}
	if !same {
		return hold, false, nil
	}
	number, err := r.squashPR()
	if err != nil {
		return "", false, fmt.Errorf("cannot verify detached squash merge: %w", err)
	}
	if number == 0 {
		return hold + " Identical files, but no verified squash merge.", false, nil
	}
	return fmt.Sprintf("Detached tip %s was merged in PR #%d; identical files at the parent pin %s.",
		short(r.head), number, short(r.base)), true, nil
}

func (r *repo) topicReason(pr review) (string, error) {
	originMain := r.github.main
	if r.github.upstream != "" {
		originMain = r.github.forkMain
	}
	if originMain != r.base {
		return "GitHub main differs from the fetched tip.", nil
	}
	for _, pr := range r.github.prs {
		if pr.State == "OPEN" {
			return fmt.Sprintf("PR %s is still open.", pr.ref()), nil
		}
	}
	if pr.mergedHead == "" {
		if r.github.topic == "" && len(r.github.prs) == 0 {
			d, err := compare(r.dir, r.head, r.base)
			if err != nil {
				return "", err
			}
			if d.ahead == 0 {
				return "", nil
			}
			return fmt.Sprintf("Local branch, %d %s ahead of origin/main. No PR found.", d.ahead, plural(d.ahead, "commit")), nil
		}
		return "No verified merge of this branch into main.", nil
	}
	if pr.mergedHead != r.head {
		return pr.detail + ".", nil
	}
	if r.github.topic != "" && r.github.topic != r.head {
		return "Remote branch has moved since the PR.", nil
	}
	if pr.mergeCommit == "" {
		return "Missing PR merge commit.", nil
	}
	d, err := compare(r.dir, pr.mergeCommit, r.base)
	if err != nil {
		return "", err
	}
	if d.ahead != 0 {
		return "PR merge commit is not in origin/main.", nil
	}
	return "", nil
}

func (s mainStep) apply() error {
	// Earlier steps have run. Recheck against the actual parent, never
	// the projected pin used to prepare the preview.
	now, err := planMain(s.dir)
	if err != nil {
		return err
	}
	if now != s || s.action == "" {
		return errors.New("state changed since the preview")
	}
	if s.branch != "main" {
		// The GitHub lookup can take seconds. Check the original checkout
		// again after the network call, immediately before switching.
		if err := s.checkCheckout(s.branch, s.head); err != nil {
			return err
		}
		if _, err := git(s.dir, "switch", "--no-guess", "--no-recurse-submodules", "--no-overwrite-ignore", "main"); err != nil {
			return err
		}
	}
	if s.local != s.target {
		if err := s.checkCheckout("main", s.local); err != nil {
			return err
		}
		if _, err := git(s.dir, "merge", "--ff-only", "--no-autostash", "--no-overwrite-ignore", s.target); err != nil {
			return err
		}
	}
	return s.checkCheckout("main", s.target)
}

func (s mainStep) checkCheckout(branch, want string) error {
	r, err := inspect(s.dir)
	if err != nil {
		return err
	}
	if r.branch != branch || r.head != want || r.base != s.target || r.origin != s.origin {
		return fmt.Errorf("expected %s at %s with origin/main at %s", branch, short(want), short(s.target))
	}
	if reason, err := r.holdReason(); err != nil {
		return err
	} else if reason != "" {
		return errors.New(reason)
	}
	if s.branch == "(detached)" {
		// apply reverified the history for these exact commits. Recheck
		// the actual parent pin locally after any GitHub round trip.
		if reason, err := r.detachedPinReason(nil); err != nil {
			return err
		} else if reason != "" {
			return errors.New(reason)
		}
	}
	return nil
}
