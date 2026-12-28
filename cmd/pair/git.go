package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type repo struct {
	dir, origin, head, branch, upstream, tracking string
	base, merge, child                            string
	checkout                                      *repo
	pin                                           pins
	staged, unstaged, untracked, conflicts        []string
	current                                       bool
	github                                        *remote
	lookupErr                                     error
}

type pins struct {
	head, main string
	// Stage zero is the index normally; 1/2/3 are base/ours/theirs in a conflict.
	stage [4]string
}

func (p pins) conflicted() bool {
	return p.stage[1] != "" || p.stage[2] != "" || p.stage[3] != ""
}

func (r *repo) edited() bool {
	return len(r.staged)+len(r.unstaged)+len(r.untracked)+len(r.conflicts) > 0
}

func (r *repo) modified() bool {
	return r.edited() || r.pin.conflicted() || r.pin.stage[0] != r.pin.head ||
		r.checkout != nil && (r.checkout.head != r.pin.stage[0] || r.checkout.modified())
}

func git(dir string, args ...string) (string, error) {
	timeout := 15 * time.Second
	if args[0] == "fetch" {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// Compare commits in their own repository, without the commit-graph
	// shortcut that failed to find an ancestor during a submodule merge.
	opts := []string{"--no-pager", "--no-optional-locks", "-c", "core.commitGraph=false",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "submodule.recurse=false", "-C", dir}
	cmd := exec.CommandContext(ctx, "git", append(opts, args...)...)
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch key {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
			continue
		}
		cmd.Env = append(cmd.Env, v)
	}
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if exit.ExitCode() == 1 && len(exit.Stderr) == 0 && (args[0] == "config" || args[0] == "rev-parse" && args[1] == "--verify") {
				return "", nil
			}
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func inspect(dir string) (*repo, error) {
	r := &repo{dir: dir}
	raw, err := git(dir, "status", "--porcelain=v2", "--branch", "-z", "--no-renames",
		"--untracked-files=normal", "--ignore-submodules=dirty")
	if err != nil {
		return nil, err
	}
	if err := r.parseStatus(raw); err != nil {
		return nil, err
	}
	if r.origin, err = git(dir, "config", "--get", "remote.origin.url"); err != nil {
		return nil, err
	}
	if r.base, err = git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/main"); err != nil {
		return nil, err
	}
	if r.merge, err = git(dir, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err != nil {
		return nil, err
	}
	// A clean gitlink is absent from status. Read the index as well, even
	// during a conflict, when there is no single staged value.
	index, err := git(dir, "ls-files", "--stage", "-z", "--", "watertown", "sprintr")
	if err != nil {
		return nil, err
	}
	if err := r.parsePins(index); err != nil {
		return nil, err
	}
	if r.child != "" {
		if r.pin.head, err = r.treePin(r.head); err != nil {
			return nil, err
		}
		if r.pin.main, err = r.treePin(r.base); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *repo) parsePins(index string) error {
	for entry := range strings.SplitSeq(index, "\x00") {
		meta, name, _ := strings.Cut(entry, "\t")
		if !developmentLink(name) || !strings.HasPrefix(meta, "160000 ") {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 || len(fields[2]) != 1 || fields[2][0] < '0' || fields[2][0] > '3' {
			return fmt.Errorf("unexpected Git index entry for %s", name)
		}
		if r.child != "" && name != r.child {
			return fmt.Errorf("more than one development submodule in %s", r.dir)
		}
		r.child = name
		r.pin.stage[fields[2][0]-'0'] = fields[1]
	}
	return nil
}

func (r *repo) treePin(commit string) (string, error) {
	if commit == "" {
		return "", nil
	}
	line, err := git(r.dir, "ls-tree", commit, "--", r.child)
	if err != nil || !strings.HasPrefix(line, "160000 commit ") {
		return "", err
	}
	return strings.Fields(line)[2], nil
}

func (r *repo) parseStatus(raw string) error {
	for line := range strings.SplitSeq(raw, "\x00") {
		switch {
		case line == "":
		case strings.HasPrefix(line, "# "):
			k, v, _ := strings.Cut(line[2:], " ")
			switch k {
			case "branch.head":
				r.branch = v
			case "branch.oid":
				if v != "(initial)" {
					r.head = v
				}
			case "branch.upstream":
				r.upstream = v
			case "branch.ab":
				r.tracking = v
			}
		case strings.HasPrefix(line, "? "):
			r.untracked = append(r.untracked, line[2:])
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "u "):
			n := 9
			if line[0] == 'u' {
				n = 11
			}
			f := strings.SplitN(line, " ", n)
			if len(f) != n || len(f[1]) != 2 {
				return fmt.Errorf("unexpected git status entry %q", line)
			}
			name := f[n-1]
			if developmentLink(name) && strings.HasPrefix(f[2], "S") {
				r.child = name
				continue
			}
			if line[0] == 'u' {
				r.conflicts = append(r.conflicts, name)
				continue
			}
			if f[1][0] != '.' {
				r.staged = append(r.staged, name)
			}
			if f[1][1] != '.' {
				r.unstaged = append(r.unstaged, name)
			}
		default:
			return fmt.Errorf("unexpected git status entry %q", line)
		}
	}
	if r.branch == "" {
		return errors.New("git status did not report the current branch")
	}
	return nil
}

type distance struct{ ahead, behind int }

func compare(dir, head, base string) (distance, error) {
	if head == base {
		return distance{}, nil
	}
	s, err := git(dir, "rev-list", "--left-right", "--count", head+"..."+base)
	if err != nil {
		return distance{}, err
	}
	var d distance
	_, err = fmt.Sscan(s, &d.ahead, &d.behind)
	return d, err
}

func (d distance) String() string {
	switch {
	case d.ahead == 0 && d.behind == 0:
		return "even"
	case d.ahead == 0:
		return fmt.Sprintf("%d behind", d.behind)
	case d.behind == 0:
		return fmt.Sprintf("%d ahead", d.ahead)
	default:
		return fmt.Sprintf("%d ahead, %d behind", d.ahead, d.behind)
	}
}
