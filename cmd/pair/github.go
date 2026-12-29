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

const query = `query($owner:String!, $name:String!, $branch:String!, $ref:String!) {
  repository(owner:$owner, name:$name) {
    nameWithOwner
    main:ref(qualifiedName:"refs/heads/main") {
      target { oid ... on Commit { tree { entries { name mode oid } } } }
    }
    topic:ref(qualifiedName:$ref) { target { oid } }
    pullRequests(headRefName:$branch, first:5, orderBy:{field:UPDATED_AT,direction:DESC}) {
      nodes { number state isDraft headRefOid baseRefName mergeCommit { oid } headRepository { nameWithOwner } }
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
}

type remote struct {
	main, pin, topic string
	prs              []pullRequest
}

type githubRef struct {
	Target struct {
		OID  string
		Tree struct {
			Entries []struct {
				Name, OID string
				Mode      int
			}
		}
	}
}

func lookup(r *repo) (*remote, error) {
	parts := githubURL.FindStringSubmatch(r.origin)
	if parts == nil {
		return nil, errors.New("no supported github.com origin")
	}
	data, err := githubAPI("graphql",
		"-f", "query="+query, "-f", "owner="+parts[1], "-f", "name="+strings.TrimSuffix(parts[2], ".git"),
		"-f", "branch="+r.branch, "-f", "ref=refs/heads/"+r.branch)
	if err != nil {
		return nil, err
	}
	return decodeRemote(data, r.child)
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

// GitHub can only compare commits it has. Unpushed commits cannot be on
// GitHub's main, so compare from the newest commit GitHub has, the pushed
// branch tip or else where the branch left main, and add the rest locally.
func (r *repo) compareOnGitHub() (*distance, error) {
	parts := githubURL.FindStringSubmatch(r.origin)
	if parts == nil {
		return nil, errors.New("no supported github.com origin")
	}
	anchor := r.github.topic
	if anchor != "" {
		if d, err := compare(r.dir, anchor, r.head); err != nil || d.ahead != 0 {
			anchor = ""
		}
	}
	if anchor == "" {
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
	path := fmt.Sprintf("repos/%s/%s/compare/%s...%s?per_page=1",
		parts[1], strings.TrimSuffix(parts[2], ".git"), r.github.main, anchor)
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

func decodeRemote(data []byte, child string) (*remote, error) {
	var result struct {
		Data struct {
			Repository struct {
				NameWithOwner string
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
	state := &remote{main: gh.Main.Target.OID, topic: gh.Topic.Target.OID}
	for _, entry := range gh.Main.Target.Tree.Entries {
		if entry.Name == child && entry.Mode == 0o160000 {
			state.pin = entry.OID
		}
	}
	for _, pr := range gh.PullRequests.Nodes {
		if strings.EqualFold(pr.HeadRepository.NameWithOwner, gh.NameWithOwner) {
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
		name := fmt.Sprintf("PR #%d", pr.Number)
		if pr.State == "OPEN" {
			state := "open"
			if pr.IsDraft {
				state = "draft"
			}
			return review{status: fmt.Sprintf("%s #%d", state, pr.Number), detail: name + " " + state + " to " + pr.BaseRefName}
		}
		if pr.HeadRefOID == "" || r.head == "" {
			continue
		}
		if pr.State == "MERGED" && pr.BaseRefName == "main" {
			d, err := compare(r.dir, r.head, pr.HeadRefOID)
			if err == nil && d.behind == 0 {
				result := review{
					status:      fmt.Sprintf("merged #%d", pr.Number),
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
			return review{status: fmt.Sprintf("%s #%d", state, pr.Number), detail: fmt.Sprintf("%s %s (base %s)", name, state, pr.BaseRefName)}
		}
	}
	if len(r.github.prs) > 0 {
		return review{status: "unknown", detail: "previous PR on this name; relationship to HEAD unknown"}
	}
	return review{status: "none", detail: "no PR found"}
}
