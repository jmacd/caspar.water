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
		base: "cached", merge: "cached", github: &remote{main: "latest", pins: map[string]string{"watertown": ours}},
	}
	if err := r.parseStatus("# branch.head work\x00u UU S.M. 160000 160000 160000 160000 " +
		base + " " + ours + " " + incoming + " watertown\x00"); err != nil {
		t.Fatal(err)
	}
	if err := r.parsePins(fmt.Sprintf("160000 %s 1\twatertown\x00160000 %s 2\twatertown\x00160000 %s 3\twatertown\x00",
		base, ours, incoming)); err != nil {
		t.Fatal(err)
	}
	p := r.links["watertown"]
	p.head, p.main = ours, incoming
	p.checkout = &repo{dir: dir, head: ours}
	var out strings.Builder
	r.showPin(&out, "watertown")
	for _, want := range []string{"PIN CONFLICT", "Our pin contains the incoming pin", "GitHub main already records our pin"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if r.edited() {
		t.Fatal("a pin conflict was counted again as an ordinary file edit")
	}
	other := commit(base, "independent")
	if got := pinConflict(p.checkout, ours, other); !strings.Contains(got, "Neither pin contains") {
		t.Fatalf("divergent pins: %s", got)
	}
}

func TestSquashMergeAndLaterWork(t *testing.T) {
	dir, commit := commits(t)
	parent := commit("", "base")
	reviewed := commit(parent, "reviewed")
	squash := commit(parent, "squashed")
	data := fmt.Sprintf(`{"data":{"repository":{"nameWithOwner":"a/repo",
		"main":{"target":{"oid":%q,"submodules":{"nodes":[{"path":"sprintr","subprojectCommitOid":"pin"},{"path":"tools/watertown","subprojectCommitOid":"other"}]}}},
		"pullRequests":{"nodes":[
			{"number":12,"state":"OPEN","headRepository":{"nameWithOwner":"other/repo"}},
			{"number":11,"state":"MERGED","baseRefName":"main","headRefOid":%q,"mergeCommit":{"oid":%q},"headRepository":{"nameWithOwner":"a/repo"}}
		]}}}}`, squash, reviewed, squash)
	gh, err := decodeRemote([]byte(data), "")
	if err != nil {
		t.Fatal(err)
	}
	r := repo{dir: dir, branch: "work", base: squash, head: reviewed, github: gh}
	if got := r.review(); got.mergedHead != reviewed || !strings.Contains(got.detail, "PR #11 merged; no commits since") ||
		gh.pins["sprintr"] != "pin" || gh.pins["tools/watertown"] != "other" {
		t.Fatalf("review: %+v, pins %v", got, gh.pins)
	}
	checkRow := func(want string) {
		t.Helper()
		var table, work, details strings.Builder
		if err := r.report(&table, &work, &details); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(table.String(), want+"\n") {
			t.Fatalf("expected row ending in %q, got %q", want, table.String())
		}
	}
	checkRow("work\tnone\t1 commit\tmerged #11")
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
	checkRow("work\tuncommitted + 1 commit since PR\t1 commit\tmerged #11")
	r.head = commit(squash, "reuse branch name")
	if r.review().mergedHead != "" {
		t.Fatal("old PR was attributed to unrelated work")
	}
	checkRow("work\tuncommitted + 1 commit\tno\tunknown")
	r.github = nil
	checkRow("work\tuncommitted\tunknown\tnot checked")
}

func TestNestedCheckoutDriftAndStagedChanges(t *testing.T) {
	inner := &repo{head: "current"}
	if err := inner.parseStatus("# branch.head main\x001 .M SC.. 160000 160000 160000 old old sprintr\x00"); err != nil {
		t.Fatal(err)
	}
	if err := inner.parsePins("160000 old 0\tsprintr\x00"); err != nil {
		t.Fatal(err)
	}
	inner.links["sprintr"].head = "old"
	inner.links["sprintr"].checkout = &repo{head: "new"}
	outer := repo{links: map[string]*pin{"watertown": {head: "current", stage: [4]string{"current"}, checkout: inner}}}
	var out strings.Builder
	outer.showPin(&out, "watertown")
	if inner.edited() || !strings.Contains(out.String(), "matches checkout; changes are inside watertown") {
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

func TestPinnedHistoryIsNotWorkToCommit(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "base")
	tip := commit(base, "main")
	head := commit(commit(base, "first"), "pinned")
	r := &repo{dir: dir, relative: "tools/child", branch: "(detached)", head: head,
		parentPin: head, base: tip, github: &remote{main: tip}}
	check := func(want string) {
		t.Helper()
		report, err := formatReport([]*repo{r}, "status")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(strings.Fields(report), " "), "tools/child "+want+" 1 commit -") ||
			!strings.Contains(report, "vs main: 2 ahead, 1 behind") {
			t.Fatalf("expected %q with full history in details:\n%s", want, report)
		}
	}
	check("(pinned) none")
	r.untracked = []string{"notes.txt"}
	check("(pinned) uncommitted")
	r.untracked = nil
	r.parentPin = base
	check("(detached) 2 commits")
	r.parentPin = head
	r.branch = "main"
	check("main 2 commits")
}

func TestPinStatusDistinguishesSquashFromChangedFiles(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "base")
	reviewed := commit(commit(base, "first"), "reviewed")
	squash := commit(base, "squash")
	outer := repo{github: &remote{pins: map[string]string{"noyo": reviewed}}}
	p := outer.link("noyo")
	p.head, p.stage[0] = reviewed, reviewed
	p.checkout = &repo{dir: dir, head: squash}
	report := func() string {
		var out strings.Builder
		outer.showPin(&out, "noyo")
		return out.String()
	}
	const explanation = "identical files, different history"
	if got := report(); !strings.Contains(got, "1 ahead, 2 behind") || !strings.Contains(got, explanation) {
		t.Fatalf("squash checkout: %s", got)
	}
	p.head, p.stage[0] = squash, squash
	if got := report(); !strings.Contains(got, explanation) || !strings.Contains(got, "matches checkout") {
		t.Fatalf("updated parent pin vs main: %s", got)
	}
	fixtureGit(t, dir, "update-index", "--add", "--cacheinfo", "160000", base, "nested")
	changed := fixtureGit(t, dir, "commit-tree", fixtureGit(t, dir, "write-tree"), "-p", base, "-m", "different tree")
	p.checkout.head = changed
	if got := report(); strings.Contains(got, explanation) {
		t.Fatalf("different checkout: %s", got)
	}
}

func TestDefaultReportOnlyShowsTable(t *testing.T) {
	r := &repo{dir: "/workspace/project", current: true, branch: "topic", head: "same", base: "same", untracked: []string{"new-file"}}
	report, err := formatReport([]*repo{r}, "")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(report, "\n"), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "Repository Branch Changes Behind main PR" ||
		strings.Join(strings.Fields(lines[1]), " ") != "project (here) topic uncommitted unknown not checked" {
		t.Fatalf("expected only the table header and one repository: %q", report)
	}
}

func TestStatusUsesCurrentMain(t *testing.T) {
	dir, commit := commits(t)
	cached := commit("", "old main")
	head := commit(cached, "published work")
	main := commit(head, "latest main")
	r := &repo{dir: dir, branch: "topic", head: head, base: cached, github: &remote{main: main}}
	out, err := formatReport([]*repo{r}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "topic none 1 commit none"; !strings.HasSuffix(strings.Join(strings.Fields(out), " "), want) {
		t.Errorf("wanted %q, got %s", want, out)
	}
}

func TestForkReportsUpstreamAtCheckoutNotNewerTopic(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "fork main")
	head := commit(base, "checked out")
	topic := commit(head, "pushed elsewhere")
	upstream := strings.Repeat("a", len(head))
	bin := t.TempDir()
	gh := fmt.Sprintf(`#!/bin/sh
case "$4" in
  graphql)
    case "$*" in
      *owner=contributor*)
        echo '{"data":{"repository":{"nameWithOwner":"contributor/project","parent":{"nameWithOwner":"org/project"},"local":{"oid":"%s"},"main":{"target":{"oid":"%s"}},"topic":{"target":{"oid":"%s"}}}}}' ;;
      *owner=org*)
        echo '{"data":{"repository":{"nameWithOwner":"org/project","main":{"target":{"oid":"%s"}},"pullRequests":{"nodes":[
          {"number":3,"state":"OPEN","headRepository":{"nameWithOwner":"other/project"}},
          {"number":4,"state":"OPEN","isDraft":true,"baseRefName":"main","headRefOid":"%s","headRepository":{"nameWithOwner":"contributor/project"}}
        ]}}}}' ;;
      *) exit 1 ;;
    esac ;;
  'repos/org/project/compare/%s...%s?per_page=1')
    echo '{"ahead_by":1,"behind_by":20}' ;;
  *) exit 1 ;;
esac
`, head, base, topic, upstream, topic, upstream, head)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := &repo{dir: dir, origin: "git@github.com:contributor/project.git", branch: "work", head: head, base: base}
	var err error
	r.github, err = lookup(r)
	if err != nil {
		t.Fatal(err)
	}
	report, err := formatReport([]*repo{r}, "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"work 1 commit 20 commits draft org/project#4", "1 behind vs remote branch", "Comparing with org/project main"} {
		if !strings.Contains(strings.Join(strings.Fields(report), " "), want) {
			t.Errorf("missing %q in %s", want, report)
		}
	}
	if reason, err := r.topicReason(r.review()); err != nil || !strings.Contains(reason, "org/project#4 is still open") {
		t.Fatalf("fork PR must hold the branch: %s, %v", reason, err)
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
	out, err := formatReport([]*repo{r}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.Join(strings.Fields(out), " "), "topic none 2 commits none") {
		t.Fatalf("wanted GitHub's live status, got %s", out)
	}
	// GitHub has only the pushed tip; the unpushed commit is counted locally.
	r.github.topic = head
	r.head = commit(head, "unpushed")
	out, err = formatReport([]*repo{r}, "status")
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
	if err := r.report(&table, &work, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(table.String(), "uncommitted\tunknown\tunknown\n") {
		t.Fatalf("cached main must not count as live status: %s", table.String())
	}
	if !strings.Contains(work.String(), "Uncommitted changes: README.md") ||
		!strings.Contains(work.String(), "offline") || strings.Contains(work.String(), "Modified:") {
		t.Fatalf("brief output: %s", work.String())
	}
	if err := r.report(&table, &work, &details); err != nil {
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
