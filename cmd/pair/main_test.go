package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Make unrelated histories and squash merges from unreferenced objects only.
// The tests never need to check out a branch or contact a remote.
func commits(t *testing.T) (string, func(string, string) string) {
	t.Helper()
	dir := t.TempDir()
	write := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Pair", "-c", "user.email=pair@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	write("init", "--quiet", "--initial-branch=main")
	tree := write("mktree")
	return dir, func(parent, subject string) string {
		args := []string{"commit-tree", tree, "-m", subject}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		return write(args...)
	}
}

func TestMergeWithNewerPinAlreadyOnGitHub(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "original")
	incoming := commit(base, "upstream")
	ours := commit(incoming, "latest")
	r := &repo{
		base: "cached", merge: "cached", github: &remote{main: "latest", pin: ours},
		checkout: &repo{dir: dir, head: ours},
	}
	if err := r.parseStatus("# branch.head work\x00u UU S.M. 160000 160000 160000 160000 " +
		base + " " + ours + " " + incoming + " watertown\x00"); err != nil {
		t.Fatal(err)
	}
	if err := r.parsePins(fmt.Sprintf("160000 %s 1\twatertown\x00160000 %s 2\twatertown\x00160000 %s 3\twatertown\x00",
		base, ours, incoming)); err != nil {
		t.Fatal(err)
	}
	r.pin.head, r.pin.main = ours, incoming
	var out strings.Builder
	r.showPin(&out, false)
	for _, want := range []string{"PIN CONFLICT", "Our pin contains the incoming pin", "GitHub main already records our pin"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if r.edited() {
		t.Fatal("a pin conflict was counted again as an ordinary file edit")
	}
	other := commit(base, "independent")
	if got := pinConflict(r.checkout, ours, other); !strings.Contains(got, "Neither pin contains") {
		t.Fatalf("divergent pins: %s", got)
	}
}

func TestSquashMergeAndLaterWork(t *testing.T) {
	dir, commit := commits(t)
	parent := commit("", "base")
	reviewed := commit(parent, "reviewed")
	squash := commit(parent, "squashed")
	data := fmt.Sprintf(`{"data":{"repository":{"nameWithOwner":"a/repo",
		"main":{"target":{"oid":%q,"tree":{"entries":[{"name":"sprintr","mode":57344,"oid":"pin"}]}}},
		"pullRequests":{"nodes":[
			{"number":12,"state":"OPEN","headRepository":{"nameWithOwner":"other/repo"}},
			{"number":11,"state":"MERGED","baseRefName":"main","headRefOid":%q,"mergeCommit":{"oid":%q},"headRepository":{"nameWithOwner":"a/repo"}}
		]}}}}`, squash, reviewed, squash)
	gh, err := decodeRemote([]byte(data), "sprintr")
	if err != nil {
		t.Fatal(err)
	}
	r := repo{dir: dir, branch: "work", base: squash, head: reviewed, github: gh}
	if got := r.review(); got.mergedHead != reviewed || !strings.Contains(got.detail, "PR #11 merged; no commits since") || gh.pin != "pin" {
		t.Fatalf("review: %+v, pin %s", got, gh.pin)
	}
	checkRow := func(want string, local bool) {
		t.Helper()
		var table, work, details strings.Builder
		if err := r.report(&table, &work, &details, local); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(table.String(), want+"\n") {
			t.Fatalf("expected row ending in %q, got %q", want, table.String())
		}
	}
	checkRow("work\tnone\t1 commit\tmerged #11", false)
	if reason, err := r.topicReason(r.review()); err != nil || reason != "" {
		t.Fatalf("reviewed tip should be eligible after a squash: %s, %v", reason, err)
	}
	gh.topic = commit(reviewed, "published later")
	if reason, err := r.topicReason(r.review()); err != nil || !strings.Contains(reason, "moved") {
		t.Fatalf("remote branch was reused: %s, %v", reason, err)
	}
	gh.topic = ""
	r.head = commit(reviewed, "new work")
	if reason, err := r.topicReason(r.review()); err != nil || !strings.Contains(reason, "subsequent") {
		t.Fatalf("must preserve commits after the reviewed tip: %s, %v", reason, err)
	}
	r.unstaged = []string{"README.md"}
	if got := r.review(); got.mergedHead != reviewed || !strings.Contains(got.detail, "1 subsequent commit") {
		t.Fatalf("follow-up: %+v", got)
	}
	checkRow("work\tuncommitted + 1 commit since PR\t1 commit\tmerged #11", false)
	r.head = commit(squash, "reuse branch name")
	if r.review().mergedHead != "" {
		t.Fatal("old PR was attributed to unrelated work")
	}
	checkRow("work\tuncommitted + 1 commit\tno\tunknown", false)
	r.github = nil
	checkRow("work\tuncommitted + 1 commit\tno\tnot checked", true)
}

func TestNestedCheckoutDriftAndStagedChanges(t *testing.T) {
	inner := &repo{head: "current", checkout: &repo{head: "new"}}
	if err := inner.parseStatus("# branch.head main\x001 .M SC.. 160000 160000 160000 old old sprintr\x00"); err != nil {
		t.Fatal(err)
	}
	if err := inner.parsePins("160000 old 0\tsprintr\x00160000 ignore 0\ttools/watertown\x00"); err != nil {
		t.Fatal(err)
	}
	inner.pin.head = "old"
	outer := repo{child: "watertown", checkout: inner, pin: pins{head: "current", stage: [4]string{"current"}}}
	var out strings.Builder
	outer.showPin(&out, false)
	if inner.edited() || inner.child != "sprintr" || !strings.Contains(out.String(), "matches checkout; changes are inside watertown") {
		t.Fatalf("nested drift: %s", out.String())
	}
	out.Reset()
	outer.summarize(&out)
	inner.summarize(&out)
	if out.Len() != 0 {
		t.Fatalf("checkout drift presented as work to commit: %s", out.String())
	}
	inner.base = inner.head
	inner.overview(&out, "watertown", &distance{}, inner.review())
	if got := out.String(); got != "watertown\tmain\tnone\tno\t-\n" {
		t.Fatalf("nested drift should not flag parent changes: %q", got)
	}
	if err := inner.parseStatus("1 MM N... 100644 100644 100644 a b file with spaces\x00? a\nb\x00"); err != nil {
		t.Fatal(err)
	}
	if inner.staged[0] != "file with spaces" || inner.unstaged[0] != inner.staged[0] || inner.untracked[0] != "a\nb" {
		t.Fatal("lost path boundaries or a staged edit")
	}
}

func TestDefaultReportOnlyShowsTable(t *testing.T) {
	r := &repo{dir: "/workspace/project", current: true, branch: "topic", head: "same", base: "same", untracked: []string{"new-file"}}
	report, err := formatReport([]*repo{r}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(report, "\n"), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "Repository Branch Changes Behind origin/main PR" ||
		strings.Join(strings.Fields(lines[1]), " ") != "project (here) topic uncommitted no not checked" {
		t.Fatalf("expected only the table header and one repository: %q", report)
	}
}

func TestStatusUsesCurrentMain(t *testing.T) {
	dir, commit := commits(t)
	cached := commit("", "old main")
	head := commit(cached, "published work")
	main := commit(head, "latest main")
	r := &repo{dir: dir, branch: "topic", head: head, base: cached, github: &remote{main: main}}
	for _, tc := range []struct {
		local bool
		want  string
	}{
		{false, "topic none 1 commit none"},
		{true, "topic 1 commit no not checked"},
	} {
		if tc.local {
			r.github = nil // --local skips the GitHub lookup.
		}
		out, err := formatReport([]*repo{r}, "", tc.local)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(strings.Join(strings.Fields(out), " "), tc.want) {
			t.Errorf("wanted %q, got %s", tc.want, out)
		}
	}
}

func TestStatusWhenCurrentMainIsNotFetched(t *testing.T) {
	dir, commit := commits(t)
	head := commit("", "old main")
	main := strings.Repeat("a", len(head))
	bin := t.TempDir()
	path := "repos/a/project/compare/" + main + "..." + head + "?per_page=1"
	gh := "#!/bin/sh\n[ \"$4\" = '" + path + "' ] || exit 1\n" +
		"printf '%s\\n' '{\"ahead_by\":0,\"behind_by\":2}'\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := &repo{dir: dir, origin: "git@github.com:a/project.git", branch: "topic",
		head: head, base: head, github: &remote{main: main}}
	out, err := formatReport([]*repo{r}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Join(strings.Fields(out), " "), "topic none 2 commits none") {
		t.Fatalf("wanted GitHub's live status, got %s", out)
	}
	// GitHub has only the pushed tip; the unpushed commit is counted locally.
	r.github.topic = head
	r.head = commit(head, "unpushed")
	out, err = formatReport([]*repo{r}, "status", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"topic 1 commit 2 commits none", "vs main: 1 ahead, 2 behind"} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestBriefReportKeepsWorkAndLookupFailures(t *testing.T) {
	r := repo{
		dir: "project", branch: "topic", base: "same", head: "same",
		unstaged: []string{"README.md"}, lookupErr: fmt.Errorf("offline"),
	}
	var table, work, details strings.Builder
	if err := r.report(&table, &work, nil, false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(table.String(), "uncommitted\tunknown\tunknown\n") {
		t.Fatalf("cached main must not count as live status: %s", table.String())
	}
	if !strings.Contains(work.String(), "Uncommitted changes: README.md") ||
		!strings.Contains(work.String(), "offline") || strings.Contains(work.String(), "Modified:") {
		t.Fatalf("brief output: %s", work.String())
	}
	if err := r.report(&table, &work, &details, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details.String(), "Modified: README.md") {
		t.Fatalf("missing file details: %s", details.String())
	}
}

func TestWorkSummaryReportsGitPaths(t *testing.T) {
	for _, tc := range []struct {
		name, changes, merge, want string
	}{
		{"untracked directory", "? new-dir/\x001 .M N... 100644 100644 100644 a a README.md\x00", "", "Uncommitted changes: README.md, new-dir/"},
		{"mixed", "1 A. N... 000000 100644 100644 a b cmd/other/main.go\x00? notes.txt\x00", "", "Uncommitted changes: cmd/other/main.go, notes.txt"},
		{"staged and modified", "1 MM N... 100644 100644 100644 a b file.txt\x00", "", "Uncommitted changes: file.txt"},
		{"incoming", "1 A. N... 000000 100644 100644 a b file.txt\x00", "incoming", "merge or conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := repo{dir: "repo", merge: tc.merge}
			if err := r.parseStatus("# branch.head topic\x00" + tc.changes); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			r.summarize(&out)
			if !strings.Contains(out.String(), tc.want) || strings.Count(out.String(), "\n") != 1 {
				t.Fatalf("wanted one line containing %q, got %q", tc.want, out.String())
			}
		})
	}
}
