// Command pair explains the current development chain and previews a return to main.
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
	local := flags.Bool("local", false, "use local Git refs only; skip GitHub")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: pair [whereami | status] [--local]\n       pair main [--dry-run]\nShow the branch table. Use whereami for work summaries or status for Git details.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q; use pair whereami [--local]", flags.Arg(0))
	}

	repos, err := discover()
	if err != nil {
		return err
	}
	if !*local {
		var wg sync.WaitGroup
		for _, r := range repos {
			wg.Go(func() { r.github, r.lookupErr = lookup(r) })
		}
		wg.Wait()
	}
	report, err := formatReport(repos, mode, *local)
	if err != nil {
		return err
	}
	_, err = fmt.Print(report)
	return err
}

func formatReport(repos []*repo, mode string, local bool) (string, error) {
	var out strings.Builder
	var work, details *strings.Builder
	if mode != "" {
		work = new(strings.Builder)
		fmt.Fprintln(&out, printable(repos[0].dir))
		if local {
			fmt.Fprintln(&out, "Local refs only. GitHub not checked.")
		}
		fmt.Fprintln(&out)
	}
	if mode == "status" {
		details = new(strings.Builder)
	}
	table := tabwriter.NewWriter(&out, 0, 0, 3, ' ', 0)
	main := "main"
	if local {
		main = "origin/main"
	}
	fmt.Fprintf(table, "Repository\tBranch\tChanges\tBehind %s\tPR\n", main)
	for _, r := range repos {
		if err := r.report(table, work, details, local); err != nil {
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

// Follow only the two direct development links. In particular, Sprintr's
// tools/watertown is a dependency, not another active Watertown checkout.
func discover() ([]*repo, error) {
	current, err := git(".", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	root := current
	for developmentLink(filepath.Base(root)) {
		parent, err := git(root, "rev-parse", "--show-superproject-working-tree")
		if err != nil {
			return nil, err
		}
		if parent == "" || filepath.Dir(root) != parent {
			break
		}
		root = parent
	}
	var repos []*repo
	for {
		r, err := inspect(root)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", root, err)
		}
		r.current = root == current
		if len(repos) > 0 {
			repos[len(repos)-1].checkout = r
		}
		repos = append(repos, r)
		if r.child == "" {
			break
		}
		root = filepath.Join(root, r.child)
		// An empty submodule directory would otherwise resolve to its parent.
		if info, err := os.Lstat(root); os.IsNotExist(err) {
			break
		} else if err != nil {
			return nil, err
		} else if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a submodule directory", root)
		}
		if _, err := os.Stat(filepath.Join(root, ".git")); os.IsNotExist(err) {
			break
		} else if err != nil {
			return nil, err
		}
		top, err := git(root, "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, err
		}
		if top != root {
			return nil, fmt.Errorf("%s resolves to a different worktree: %s", root, top)
		}
	}
	return repos, nil
}

func developmentLink(path string) bool {
	return path == "watertown" || path == "sprintr"
}
