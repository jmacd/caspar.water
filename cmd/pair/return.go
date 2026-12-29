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
	repos, err := discover()
	if err != nil {
		return err
	}
	// Discovery stops at dependency boundaries such as sprintr/tools/watertown.
	parent, err := git(repos[0].dir, "rev-parse", "--show-superproject-working-tree")
	if err != nil {
		return err
	}
	if parent != "" || repos[0].child == "" {
		return errors.New("run pair main inside a development chain, not a standalone repository or dependency")
	}
	fmt.Fprintln(out, printable(repos[0].dir))
	fmt.Fprintln(out, "Fetching origin/main separately in each repository...")
	var steps []mainStep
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
		step, err := planMain(r.dir)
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
		fmt.Fprintf(out, "  %s: main at %s\n", filepath.Base(step.dir), short(step.target))
	}
	return nil
}

// Nested working-tree drift is normal. A staged gitlink belongs to the
// parent, so it blocks that transition just like a staged file.
func (r *repo) holdReason() (string, error) {
	switch {
	case r.head == "":
		return "No checked-out commit.", nil
	case r.merge != "" || r.pin.conflicted() || len(r.conflicts) != 0:
		return "Merge or conflict in progress.", nil
	case r.edited() || r.pin.stage[0] != r.pin.head:
		return "Uncommitted changes.", nil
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
		if s.reason, err = r.detachedReason(); err != nil || s.reason != "" {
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
		s.reason = pr.detail + "."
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
	if r.child != "" {
		localPin, err := r.treePin(s.local)
		if err != nil {
			return s, err
		}
		if localPin == "" || r.pin.main == "" {
			s.reason = "The " + r.child + " submodule layout would change."
			return s, nil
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
		if r.branch == "(detached)" {
			s.reason = "Detached checkout; origin/main matches the parent pin."
		}
		s.action = "Switch to main."
	}
	if d.behind != 0 {
		s.action = strings.TrimSpace(s.action + fmt.Sprintf(" Fast-forward main by %d %s to %s.", d.behind, plural(d.behind, "commit"), short(s.target)))
	}
	if r.pin.head != r.pin.main {
		s.action += fmt.Sprintf(" Main records %s at %s; no recursive update.", r.child, short(r.pin.main))
	}
	return s, nil
}

func (r *repo) detachedReason() (string, error) {
	parent, err := git(r.dir, "rev-parse", "--show-superproject-working-tree")
	if err != nil {
		return "", err
	}
	if parent == "" || filepath.Dir(r.dir) != parent || !developmentLink(filepath.Base(r.dir)) {
		return "Detached checkout outside a development submodule.", nil
	}
	p, err := inspect(parent)
	if err != nil {
		return "", err
	}
	if p.child != filepath.Base(r.dir) || p.pin.conflicted() || p.pin.stage[0] != p.pin.head {
		return "The parent submodule pin is unavailable or has uncommitted changes.", nil
	}
	if p.pin.head != r.base {
		return fmt.Sprintf("The parent pins %s, but origin/main is %s.", short(p.pin.head), short(r.base)), nil
	}
	d, err := compare(r.dir, r.head, r.base)
	if err != nil {
		return "", err
	}
	if d.ahead != 0 {
		return "Detached checkout has commits outside origin/main.", nil
	}
	return "", nil
}

func (r *repo) topicReason(pr review) (string, error) {
	if r.github.main != r.base {
		return "GitHub main differs from the fetched tip.", nil
	}
	for _, pr := range r.github.prs {
		if pr.State == "OPEN" {
			return fmt.Sprintf("PR #%d is still open.", pr.Number), nil
		}
	}
	if pr.mergedHead == "" {
		if r.github.topic == "" && len(r.github.prs) == 0 {
			d, err := compare(r.dir, r.head, r.base)
			if err != nil {
				return "", err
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
		if reason, err := r.detachedReason(); err != nil {
			return err
		} else if reason != "" {
			return errors.New(reason)
		}
	}
	return nil
}
