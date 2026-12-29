// Command pair explains a Git checkout and previews a return to main.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"text/tabwriter"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pair:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "main" {
		return returnToMain(args[1:], os.Stdin, os.Stdout)
	}
	mode := ""
	if len(args) > 0 && (args[0] == "whereami" || args[0] == "status") {
		mode = args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet("pair", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: pair [whereami | status]\n       pair main [--dry-run]\nShow the branch table. Use whereami for work summaries or status for Git details.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q; use pair [whereami | status]", flags.Arg(0))
	}

	repos, err := discover(".")
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, r := range repos {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			r.github, r.lookupErr = lookup(r)
		})
	}
	wg.Wait()
	report, err := formatReport(repos, mode)
	if err != nil {
		return err
	}
	_, err = fmt.Print(report)
	return err
}

func formatReport(repos []*repo, mode string) (string, error) {
	var out strings.Builder
	var work, details *strings.Builder
	if mode != "" {
		work = new(strings.Builder)
		fmt.Fprintln(&out, printable(repos[0].dir))
		fmt.Fprintln(&out)
	}
	if mode == "status" {
		details = new(strings.Builder)
	}
	table := tabwriter.NewWriter(&out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "Repository\tBranch\tChanges\tBehind main\tPR")
	for _, r := range repos {
		if err := r.report(table, work, details); err != nil {
			return "", fmt.Errorf("%s: %w", r.dir, err)
		}
	}
	if err := table.Flush(); err != nil {
		return "", err
	}
	if work != nil && work.Len() > 0 {
		fmt.Fprintln(&out)
		out.WriteString(work.String())
	}
	if details != nil {
		out.WriteString(details.String())
	}
	return out.String(), nil
}

func superproject(dir string) (string, string, error) {
	parent, err := git(dir, "rev-parse", "--show-superproject-working-tree")
	if err != nil || parent == "" {
		return "", "", err
	}
	path, err := filepath.Rel(parent, dir)
	if err != nil || path == "." || !filepath.IsLocal(path) {
		return "", "", fmt.Errorf("%s is not inside its superproject %s", dir, parent)
	}
	return parent, filepath.ToSlash(path), nil
}

func discover(start string) ([]*repo, error) {
	current, err := git(start, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	root := current
	for {
		parent, _, err := superproject(root)
		if err != nil {
			return nil, err
		}
		if parent == "" {
			break
		}
		root = parent
	}
	var repos []*repo
	var visit func(string, string) (*repo, error)
	visit = func(dir, relative string) (*repo, error) {
		r, err := inspect(dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		r.current = dir == current
		r.relative = relative
		repos = append(repos, r)
		for _, name := range r.linkPaths() {
			p := r.links[name]
			if p.stage[0] == "" && !p.conflicted() {
				continue // staged removal
			}
			if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
				return nil, fmt.Errorf("invalid submodule path %q", name)
			}
			path := filepath.Join(dir, name)
			// Without its own .git an empty submodule resolves to its parent.
			resolved, err := filepath.EvalSymlinks(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if resolved != path {
				return nil, fmt.Errorf("refusing to follow submodule symlink at %s", path)
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			top, err := git(path, "rev-parse", "--show-toplevel")
			if err != nil {
				return nil, err
			}
			if top != path {
				return nil, fmt.Errorf("%s resolves to a different worktree: %s", path, top)
			}
			p.checkout, err = visit(path, filepath.ToSlash(filepath.Join(relative, name)))
			if err != nil {
				return nil, err
			}
			if p.unchanged() {
				p.checkout.parentPin = p.head
			}
		}
		return r, nil
	}
	if _, err := visit(root, ""); err != nil {
		return nil, err
	}
	return repos, nil
}
