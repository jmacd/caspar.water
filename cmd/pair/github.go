package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var githubURL = regexp.MustCompile(`^(?:https://github\.com/|(?:ssh://)?git@github\.com[:/])([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/?$`)

const query = `query($owner:String!, $name:String!, $branch:String!, $ref:String!, $head:String!, $after:String) {
  repository(owner:$owner, name:$name) {
    nameWithOwner
    parent { nameWithOwner }
    local:object(expression:$head) { oid }
    main:ref(qualifiedName:"refs/heads/main") {
      target { oid ... on Commit {
        submodules(first:100, after:$after) {
          nodes { path subprojectCommitOid }
          pageInfo { hasNextPage endCursor }
        }
      } }
    }
    topic:ref(qualifiedName:$ref) { target { oid } }
    pullRequests(headRefName:$branch, first:5, orderBy:{field:UPDATED_AT,direction:DESC}) {
      nodes { number state isDraft headRefOid baseRefName mergeCommit { oid } headRepository { nameWithOwner } }
    }
  }
}`

// Look up the published merge, not a branch name or a possibly private HEAD.
const squashQuery = `query($owner:String!, $name:String!, $after:String) {
  repository(owner:$owner, name:$name) {
    nameWithOwner
    main:ref(qualifiedName:"refs/heads/main") {
      target { oid ... on Commit {
        parents(first:1) { totalCount }
        associatedPullRequests(first:100, after:$after) {
          nodes { number state baseRefName headRefOid mergeCommit { oid } baseRepository { nameWithOwner } }
          pageInfo { hasNextPage endCursor }
        }
      } }
    }
  }
}`

type pullRequest struct {
	Number         int
	State          string
	IsDraft        bool
	HeadRefOID     string
	BaseRefName    string
	MergeCommit    struct{ OID string }
	HeadRepository struct{ NameWithOwner string }
	BaseRepository struct{ NameWithOwner string }
	upstream       string
}

func (pr pullRequest) ref() string {
	return fmt.Sprintf("%s#%d", pr.upstream, pr.Number)
}

type remote struct {
	main, topic, knownHead string
	upstream, forkMain     string
	pins                   map[string]string
	prs                    []pullRequest
	next                   string
}

type pageInfo struct {
	HasNextPage bool
	EndCursor   string
}

type githubRef struct {
	Target struct {
		OID                    string
		Parents                struct{ TotalCount int }
		AssociatedPullRequests struct {
			Nodes    []pullRequest
			PageInfo pageInfo
		}
		Submodules struct {
			Nodes []struct {
				Path, SubprojectCommitOID string
			}
			PageInfo pageInfo
		}
	}
}

func (r *repo) squashPR() (int, error) {
	parts := githubURL.FindStringSubmatch(r.origin)
	if parts == nil {
		return 0, nil
	}
	owner, name := parts[1], strings.TrimSuffix(parts[2], ".git")
	slug := owner + "/" + name
	base := []string{"graphql", "-f", "query=" + squashQuery, "-f", "owner=" + owner, "-f", "name=" + name}
	cursor := ""
	for {
		args := base
		if cursor != "" {
			args = append(args, "-f", "after="+cursor)
		}
		data, err := githubAPI(args...)
		if err != nil {
			return 0, err
		}
		var result struct {
			Data struct {
				Repository struct {
					NameWithOwner string
					Main          githubRef
				}
			}
			Errors []struct{ Message string }
		}
		if err := json.Unmarshal(data, &result); err != nil {
			return 0, err
		}
		if len(result.Errors) > 0 {
			return 0, errors.New(result.Errors[0].Message)
		}
		gh := result.Data.Repository
		tip := gh.Main.Target
		if !strings.EqualFold(gh.NameWithOwner, slug) || tip.OID != r.base || tip.Parents.TotalCount != 1 {
			return 0, nil
		}
		prs := tip.AssociatedPullRequests
		for _, pr := range prs.Nodes {
			if pr.Number > 0 && pr.State == "MERGED" && pr.BaseRefName == "main" &&
				strings.EqualFold(pr.BaseRepository.NameWithOwner, slug) &&
				pr.HeadRefOID == r.head && pr.MergeCommit.OID == r.base {
				return pr.Number, nil
			}
		}
		if !prs.PageInfo.HasNextPage {
			return 0, nil
		}
		if prs.PageInfo.EndCursor == "" || prs.PageInfo.EndCursor == cursor {
			return 0, errors.New("invalid GitHub pull request cursor")
		}
		cursor = prs.PageInfo.EndCursor
	}
}

func lookup(r *repo) (*remote, error) {
	parts := githubURL.FindStringSubmatch(r.origin)
	if parts == nil {
		return nil, errors.New("no supported github.com origin")
	}
	slug := parts[1] + "/" + strings.TrimSuffix(parts[2], ".git")
	origin, err := lookupRepo(r, slug, "")
	if err != nil || origin.upstream == "" {
		return origin, err
	}
	upstream, err := lookupRepo(r, origin.upstream, slug)
	if err != nil {
		return nil, fmt.Errorf("upstream %s: %w", origin.upstream, err)
	}
	// The fork owns the topic and the fetch target. The upstream project
	// owns the comparison history and the pins shown by status.
	origin.forkMain, origin.main = origin.main, upstream.main
	origin.pins = upstream.pins
	origin.prs = append(upstream.prs, origin.prs...)
	return origin, nil
}

func lookupRepo(r *repo, slug, headRepo string) (*remote, error) {
	owner, name, _ := strings.Cut(slug, "/")
	base := []string{"graphql",
		"-f", "query=" + query, "-f", "owner=" + owner, "-f", "name=" + name, "-f", "head=" + r.head,
		"-f", "branch=" + r.branch, "-f", "ref=refs/heads/" + r.branch}
	var result *remote
	for {
		args := base
		if result != nil {
			args = append(args, "-f", "after="+result.next)
		}
		data, err := githubAPI(args...)
		if err != nil {
			return nil, err
		}
		page, err := decodeRemote(data, headRepo)
		if err != nil {
			return nil, err
		}
		if result == nil {
			result = page
		} else {
			if page.main != result.main || page.topic != result.topic || page.next == result.next {
				return nil, errors.New("inconsistent GitHub submodule pages")
			}
			for name, oid := range page.pins {
				result.pins[name] = oid
			}
			result.next = page.next
		}
		if result.next == "" {
			return result, nil
		}
	}
}

func githubAPI(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", append([]string{"api", "--hostname", "github.com"}, args...)...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			line, _, _ := strings.Cut(string(exit.Stderr), "\n")
			return nil, errors.New(line)
		}
		return nil, err
	}
	return data, nil
}

// Prefer the checkout itself, even if the remote branch has advanced.
// For unpublished work, only add commits beyond a known ancestor.
func (r *repo) compareOnGitHub() (*distance, error) {
	parts := githubURL.FindStringSubmatch(r.origin)
	if parts == nil {
		return nil, errors.New("no supported github.com origin")
	}
	slug := parts[1] + "/" + strings.TrimSuffix(parts[2], ".git")
	if r.github.upstream != "" {
		slug = r.github.upstream
	}
	anchor := r.github.knownHead
	if anchor == "" && r.github.topic != "" {
		anchor = r.github.topic
		if d, err := compare(r.dir, anchor, r.head); err != nil || d.ahead != 0 {
			anchor = ""
		}
	}
	if anchor == "" {
		if r.github.upstream != "" {
			return nil, errors.New("no published ancestor to compare with upstream main")
		}
		if r.base == "" {
			return nil, errors.New("no fetched main to compare from")
		}
		var err error
		if anchor, err = git(r.dir, "merge-base", r.head, r.base); err != nil {
			return nil, err
		}
	}
	local, err := compare(r.dir, r.head, anchor)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("repos/%s/compare/%s...%s?per_page=1", slug, r.github.main, anchor)
	data, err := githubAPI(path)
	if err != nil {
		return nil, err
	}
	var result struct {
		Ahead  *int `json:"ahead_by"`
		Behind *int `json:"behind_by"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.Ahead == nil || result.Behind == nil {
		return nil, errors.New("GitHub comparison did not include commit counts")
	}
	return &distance{ahead: *result.Ahead + local.ahead, behind: *result.Behind}, nil
}

func decodeRemote(data []byte, headRepo string) (*remote, error) {
	var result struct {
		Data struct {
			Repository struct {
				NameWithOwner string
				Parent        struct{ NameWithOwner string }
				Local         struct{ OID string }
				Main, Topic   githubRef
				PullRequests  struct{ Nodes []pullRequest }
			}
		}
		Errors []struct{ Message string }
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if len(result.Errors) != 0 {
		return nil, errors.New(result.Errors[0].Message)
	}
	gh := result.Data.Repository
	if gh.Main.Target.OID == "" {
		return nil, errors.New("could not read GitHub main")
	}
	state := &remote{
		main: gh.Main.Target.OID, topic: gh.Topic.Target.OID, knownHead: gh.Local.OID,
		upstream: gh.Parent.NameWithOwner, pins: make(map[string]string),
	}
	modules := gh.Main.Target.Submodules
	for _, entry := range modules.Nodes {
		state.pins[entry.Path] = entry.SubprojectCommitOID
	}
	if modules.PageInfo.HasNextPage {
		state.next = modules.PageInfo.EndCursor
		if state.next == "" {
			return nil, errors.New("missing GitHub submodule cursor")
		}
	}
	var upstream string
	if headRepo == "" {
		headRepo = gh.NameWithOwner
	} else {
		upstream = gh.NameWithOwner
	}
	for _, pr := range gh.PullRequests.Nodes {
		if strings.EqualFold(pr.HeadRepository.NameWithOwner, headRepo) {
			pr.upstream = upstream
			state.prs = append(state.prs, pr)
		}
	}
	return state, nil
}

type review struct {
	status      string // Short enough for the cross-repository overview.
	detail      string
	mergedHead  string
	mergeCommit string
	later       int
}

// The head at merge, not the squash commit, identifies the reviewed work.
// An old PR may have the same branch name but unrelated history.
func (r *repo) review() review {
	if r.branch == "main" || r.branch == "(detached)" {
		return review{status: "-"}
	}
	if r.lookupErr != nil {
		return review{status: "unknown"}
	}
	if r.github == nil {
		return review{status: "not checked"}
	}
	for _, pr := range r.github.prs {
		if pr.State == "OPEN" {
			state := "open"
			if pr.IsDraft {
				state = "draft"
			}
			return review{status: state + " " + pr.ref(), detail: "PR " + pr.ref() + " " + state + " to " + pr.BaseRefName}
		}
	}
	for _, pr := range r.github.prs {
		name := "PR " + pr.ref()
		if pr.HeadRefOID == "" || r.head == "" {
			continue
		}
		if pr.State == "MERGED" && pr.BaseRefName == "main" {
			d, err := compare(r.dir, r.head, pr.HeadRefOID)
			if err == nil && d.behind == 0 {
				result := review{
					status:      "merged " + pr.ref(),
					detail:      name + " merged; no commits since the reviewed tip",
					mergedHead:  pr.HeadRefOID,
					mergeCommit: pr.MergeCommit.OID,
					later:       d.ahead,
				}
				if d.ahead > 0 {
					result.detail = fmt.Sprintf("%s merged; %d subsequent %s", name, d.ahead, plural(d.ahead, "commit"))
				}
				return result
			}
		}
		if pr.HeadRefOID == r.head {
			state := strings.ToLower(pr.State)
			return review{status: state + " " + pr.ref(), detail: fmt.Sprintf("%s %s (base %s)", name, state, pr.BaseRefName)}
		}
	}
	if len(r.github.prs) > 0 {
		return review{status: "unknown", detail: "previous PR on this name; relationship to HEAD unknown"}
	}
	return review{status: "none", detail: "no PR found"}
}
