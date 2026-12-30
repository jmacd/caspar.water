package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMainOnlyIgnoresUnstagedChildDrift(t *testing.T) {
	dir, _ := commits(t)
	r := repo{dir: dir, branch: "main", head: "tip", base: "tip"}
	p := r.link("opentelemetry-mqtt-sparkplug")
	p.head, p.stage[0] = "pin", "pin"
	p.checkout = &repo{head: "newer", unstaged: []string{"inside.txt"}}
	if reason, err := r.holdReason(); reason != "" || err != nil {
		t.Fatalf("independent child work blocked the parent: %s, %v", reason, err)
	}
	p.stage[0] = "newer"
	if reason, err := r.holdReason(); reason == "" || err != nil {
		t.Fatalf("staged pin must block the parent: %s, %v", reason, err)
	}
	p.stage = [4]string{"", "base", "ours", "theirs"}
	if reason, err := r.holdReason(); !strings.Contains(reason, "conflict") || err != nil {
		t.Fatalf("conflicted pin must block the parent: %s, %v", reason, err)
	}
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	opts := []string{"-c", "user.name=Pair", "-c", "user.email=pair@example.org", "-c", "protocol.file.allow=always"}
	out, err := git(dir, append(opts, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDiscoverFromNestedCheckoutWithSiblings(t *testing.T) {
	root, _ := commits(t)
	parent, _ := commits(t)
	source, commit := commits(t)
	tip := commit("", "component")
	fixtureGit(t, source, "update-ref", "refs/heads/main", tip)
	fixtureGit(t, parent, "submodule", "add", source, "tools/child")
	fixtureGit(t, parent, "commit", "-m", "Nested component")
	fixtureGit(t, root, "submodule", "add", parent, "library")
	fixtureGit(t, root, "submodule", "add", source, "other/child")
	fixtureGit(t, root, "update-index", "--add", "--cacheinfo", "160000", tip, "uninitialized")
	fixtureGit(t, root, "commit", "-m", "Several components")
	fixtureGit(t, filepath.Join(root, "library"), "submodule", "update", "--init", "--", "tools/child")

	repos, err := discover(filepath.Join(root, "library", "tools", "child"))
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 4 || repos[0].dir != root || repos[1].name() != "library" ||
		!repos[2].current || repos[2].name() != "library/tools/child" || repos[3].name() != "other/child" {
		t.Fatalf("unexpected checkout tree: %+v", repos)
	}
	report, err := formatReport(repos, "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"library/tools/child (here)", "other/child pin:", "uninitialized pin:", "checkout unavailable (not initialized)"} {
		if !strings.Contains(report, want) {
			t.Errorf("missing %q in %s", want, report)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(report), " "), "library/tools/child (here) (pinned) none") {
		t.Fatalf("nested checkout not recognized as pinned:\n%s", report)
	}
}

func incomingPin(t *testing.T) (parent, child, old, tip string) {
	t.Helper()
	parent, _ = commits(t)
	source, commit := commits(t)
	old = commit("", "old")
	tip = commit(old, "new")
	fixtureGit(t, source, "update-ref", "refs/heads/main", tip)
	const path = "opentelemetry-mqtt-sparkplug"
	fixtureGit(t, parent, "submodule", "add", source, path)
	fixtureGit(t, parent, "update-index", "--cacheinfo", "160000", old, path)
	fixtureGit(t, parent, "commit", "-m", "Old main pin")
	fixtureGit(t, parent, "update-index", "--cacheinfo", "160000", tip, path)
	tree := fixtureGit(t, parent, "write-tree")
	target := fixtureGit(t, parent, "commit-tree", tree, "-p", "HEAD", "-m", "Merged pin")
	fixtureGit(t, parent, "update-ref", "refs/remotes/origin/main", target)
	if step, err := planMain(parent); err != nil || step.action != "" || !strings.Contains(step.reason, "Staged") {
		t.Fatalf("staged pin must hold main: %+v, %v", step, err)
	}
	// Switching back to the old main resets the index but leaves the child at tip.
	fixtureGit(t, parent, "read-tree", "HEAD")
	return parent, filepath.Join(parent, path), old, tip
}

func TestMainFastForwardsPastUnstagedSubmodulePin(t *testing.T) {
	parent, child, _, tip := incomingPin(t)
	step, err := planMain(parent)
	if err != nil || !strings.Contains(step.action, "Fast-forward") {
		t.Fatalf("checkout drift blocked main: %+v, %v", step, err)
	}
	if err := step.apply(); err != nil {
		t.Fatal(err)
	}
	if got := fixtureGit(t, child, "rev-parse", "HEAD"); got != tip {
		t.Fatalf("changed the child checkout to %s", got)
	}
}

func TestMainPlansDetachedChildWithParentButRechecksActualPin(t *testing.T) {
	parent, child, old, tip := incomingPin(t)
	fixtureGit(t, child, "update-ref", "--no-deref", "HEAD", old)
	fixtureGit(t, child, "update-ref", "refs/heads/main", old)
	if step, err := planMain(child); err != nil || step.action != "" || !strings.Contains(step.reason, "parent pins") {
		t.Fatalf("without a parent update the old pin must hold: %+v, %v", step, err)
	}
	outer, err := planMain(parent)
	if err != nil || outer.action == "" {
		t.Fatalf("expected a parent fast-forward: %+v, %v", outer, err)
	}
	inner, err := previewMain(child, map[string]mainStep{parent: outer})
	if err != nil || !strings.Contains(inner.action, "Switch to main. Fast-forward main") {
		t.Fatalf("missing child update from preview: %+v, %v", inner, err)
	}
	if err := inner.apply(); err == nil {
		t.Fatal("child accepted a projected pin before the parent advanced")
	}
	if err := confirmMain([]mainStep{outer, inner}, strings.NewReader("y\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := inner.checkCheckout("main", tip); err != nil {
		t.Fatal(err)
	}
}

func TestMainStandalonePreview(t *testing.T) {
	dir, _ := commits(t)
	remoteDir, commit := commits(t)
	tip := commit("", "base")
	fixtureGit(t, remoteDir, "update-ref", "refs/heads/main", tip)
	fixtureGit(t, dir, "remote", "add", "origin", remoteDir)
	fixtureGit(t, dir, "fetch", "origin")
	fixtureGit(t, dir, "update-ref", "refs/heads/main", tip)
	fixtureGit(t, remoteDir, "update-ref", "refs/heads/main", commit(tip, "next"))
	t.Chdir(dir)
	var out strings.Builder
	if err := returnToMain([]string{"--dry-run"}, strings.NewReader("yes\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Fast-forward main by 1 commit") || fixtureGit(t, dir, "rev-parse", "HEAD") != tip {
		t.Fatalf("expected preview only: %s", out.String())
	}
}

func TestMainLocalTopicAlreadyInMain(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "branch point")
	tip := commit(base, "main moved on")
	fixtureGit(t, dir, "update-ref", "refs/heads/main", base)
	fixtureGit(t, dir, "update-ref", "refs/heads/topic", base)
	fixtureGit(t, dir, "symbolic-ref", "HEAD", "refs/heads/topic")
	fixtureGit(t, dir, "update-ref", "refs/remotes/origin/main", tip)
	fixtureGit(t, dir, "remote", "add", "origin", "https://github.com/example/project")
	bin := t.TempDir()
	gh := `#!/bin/sh
printf '%s\n' '{"data":{"repository":{"nameWithOwner":"example/project","main":{"target":{"oid":"` + tip + `"}},"topic":null,"pullRequests":{"nodes":[]}}}}'
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	step, err := planMain(dir)
	if err != nil || !strings.Contains(step.action, "Switch to main. Fast-forward main") || !strings.Contains(step.reason, "already contained") {
		t.Fatalf("expected a safe local return: %+v, %v", step, err)
	}
	if err := step.apply(); err != nil {
		t.Fatal(err)
	}
	if err := step.checkCheckout("main", tip); err != nil {
		t.Fatal(err)
	}
	if got := fixtureGit(t, dir, "rev-parse", "refs/heads/topic"); got != base {
		t.Fatalf("local topic changed: %s", got)
	}
}

func TestMainPreservesUnreviewedWork(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "branch point")
	tip := commit(base, "main")
	r := repo{dir: dir, branch: "topic", base: tip, head: commit(base, "unpublished"), github: &remote{main: tip}}
	if reason, err := r.topicReason(r.review()); err != nil || !strings.Contains(reason, "1 commit ahead") {
		t.Fatalf("unpublished work: %s, %v", reason, err)
	}
	r.head, r.github.topic = base, base
	if reason, err := r.topicReason(r.review()); err != nil || reason == "" {
		t.Fatalf("published topic without a verified merge: %s, %v", reason, err)
	}
	r.github.topic = ""
	r.github.prs = []pullRequest{{Number: 9, State: "OPEN"}}
	if reason, err := r.topicReason(r.review()); err != nil || !strings.Contains(reason, "still open") {
		t.Fatalf("open PR: %s, %v", reason, err)
	}
}

func TestMainRequiresConfirmationAndUnchangedPlan(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "original")
	tip := commit(base, "next")
	setRef := func(ref, oid string) {
		t.Helper()
		if _, err := git(dir, "update-ref", ref, oid); err != nil {
			t.Fatal(err)
		}
	}
	setRef("refs/heads/main", base)
	setRef("refs/remotes/origin/main", tip)
	step, err := planMain(dir)
	if err != nil || step.action == "" {
		t.Fatalf("expected fast-forward: %+v, %v", step, err)
	}
	respond := func(answer string) error {
		return confirmMain([]mainStep{step}, strings.NewReader(answer), io.Discard)
	}
	for _, answer := range []string{"", "\n", "no\n"} {
		if err := respond(answer); err != nil {
			t.Fatal(err)
		}
		if err := step.checkCheckout("main", base); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "new.txt")
	if err := os.WriteFile(file, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := respond("y\n"); err == nil {
		t.Fatal("ignored new work since preview")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := respond("yes\n"); err != nil {
		t.Fatal(err)
	}
	if err := step.checkCheckout("main", tip); err != nil {
		t.Fatal(err)
	}
	setRef("refs/remotes/origin/main", commit(base, "different history"))
	if next, err := planMain(dir); err != nil || next.action != "" || !strings.Contains(next.reason, "outside") {
		t.Fatalf("diverged main must be preserved: %+v, %v", next, err)
	}
}

func TestMainRestoresDetachedSubmoduleAtParentPin(t *testing.T) {
	parent, _ := commits(t)
	source, commit := commits(t)
	base := commit("", "original")
	tip := commit(base, "current main")
	run := func(dir string, args ...string) string { return fixtureGit(t, dir, args...) }
	run(source, "update-ref", "refs/heads/main", tip)
	run(parent, "submodule", "add", source, "tools/example")
	run(parent, "commit", "-m", "Record a nested pin")
	dir := filepath.Join(parent, "tools", "example")
	run(dir, "update-ref", "--no-deref", "HEAD", base)
	run(dir, "update-ref", "refs/heads/main", base)
	step, err := planMain(dir)
	if err != nil || !strings.Contains(step.action, "Switch to main. Fast-forward main") {
		t.Fatalf("expected detached recovery: %+v, %v", step, err)
	}

	run(parent, "update-index", "--cacheinfo", "160000", base, "tools/example")
	if err := step.apply(); err == nil {
		t.Fatal("ignored staged pin change since preview")
	}
	run(parent, "update-index", "--cacheinfo", "160000", tip, "tools/example")
	private := run(dir, "commit-tree", tip+"^{tree}", "-p", base, "-m", "Detached work")
	run(dir, "update-ref", "--no-deref", "HEAD", private)
	if next, err := planMain(dir); err != nil || next.action != "" || !strings.Contains(next.reason, "commits outside origin/main") {
		t.Fatalf("detached work must be preserved: %+v, %v", next, err)
	}
	run(dir, "update-ref", "--no-deref", "HEAD", base)
	if err := confirmMain([]mainStep{step}, strings.NewReader("yes\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := step.checkCheckout("main", tip); err != nil {
		t.Fatal(err)
	}
}

func TestMainRecoversDetachedSquashOnlyAfterVerification(t *testing.T) {
	parent, _ := commits(t)
	source, commit := commits(t)
	base := commit("", "base")
	reviewed := commit(commit(base, "first"), "reviewed")
	squash := commit(base, "squashed")
	fixtureGit(t, source, "update-ref", "refs/heads/main", squash)
	fixtureGit(t, source, "update-ref", "refs/heads/reviewed", reviewed)
	fixtureGit(t, parent, "submodule", "add", source, "child")
	fixtureGit(t, parent, "commit", "-m", "Pin merged child")
	dir := filepath.Join(parent, "child")
	fixtureGit(t, dir, "remote", "set-url", "origin", "https://github.com/example/project.git")
	fixtureGit(t, dir, "update-ref", "--no-deref", "HEAD", reviewed)
	fixtureGit(t, dir, "update-ref", "refs/heads/main", base)

	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	respond := func(head, merge, target, repo, branch, state string) {
		t.Helper()
		gh := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' '{"data":{"repository":{"nameWithOwner":"example/project","main":{"target":{
  "oid":%q,"parents":{"totalCount":1},"associatedPullRequests":{"nodes":[{
    "number":4,"state":%q,"baseRefName":%q,"baseRepository":{"nameWithOwner":%q},
    "headRefOid":%q,"mergeCommit":{"oid":%q}
  }]}
}}}}}'
`, target, state, branch, repo, head, merge)
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	verified := func() { respond(reviewed, squash, squash, "example/project", "main", "MERGED") }
	verified()
	step, err := planMain(dir)
	if err != nil || !strings.Contains(step.reason, "PR #4") || !strings.Contains(step.action, "Switch to main. Fast-forward main") {
		t.Fatalf("missing verified squash recovery: %+v, %v", step, err)
	}
	for _, tc := range []struct{ head, merge, target, repo, branch, state string }{
		{base, squash, squash, "example/project", "main", "MERGED"},
		{reviewed, base, squash, "example/project", "main", "MERGED"},
		{reviewed, squash, base, "example/project", "main", "MERGED"},
		{reviewed, squash, squash, "other/project", "main", "MERGED"},
		{reviewed, squash, squash, "example/project", "release", "MERGED"},
		{reviewed, squash, squash, "example/project", "main", "CLOSED"},
	} {
		respond(tc.head, tc.merge, tc.target, tc.repo, tc.branch, tc.state)
		if next, err := planMain(dir); err != nil || next.action != "" || !strings.Contains(next.reason, "no verified squash") {
			t.Fatalf("wrong proof %+v: %+v, %v", tc, next, err)
		}
	}
	if err := step.apply(); err == nil {
		t.Fatal("used stale GitHub verification after confirmation")
	}
	if got := fixtureGit(t, dir, "rev-parse", "HEAD"); got != reviewed {
		t.Fatalf("unverified checkout moved to %s", got)
	}
	verified()
	if err := confirmMain([]mainStep{step}, strings.NewReader("yes\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := step.checkCheckout("main", squash); err != nil {
		t.Fatal(err)
	}
}

func TestDetachedSquashRequiresMatchingTrees(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "base")
	fixtureGit(t, dir, "update-index", "--add", "--cacheinfo", "160000", base, "different")
	tree := fixtureGit(t, dir, "write-tree")
	head := fixtureGit(t, dir, "commit-tree", tree, "-p", base, "-m", "private changes")
	r := repo{dir: dir, head: head, base: commit(base, "main"), origin: "https://github.com/example/project"}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if reason, eligible, err := r.detachedHistory(); err != nil || eligible || !strings.Contains(reason, "outside origin/main") {
		t.Fatalf("different trees must hold before a GitHub lookup: %q, %v, %v", reason, eligible, err)
	}
}
