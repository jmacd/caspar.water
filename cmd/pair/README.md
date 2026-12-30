# Where am I?

From the root of `caspar.water`, install once with `go install ./cmd/pair`.
Put `go env GOBIN` (or `$(go env GOPATH)/bin` when unset) on your `PATH`.
For the Git spelling, put the same executable on `PATH` as `git-pair`.

```sh
pair                   # branch table only
pair whereami          # add the checkout path and short work summaries
pair status            # add file, commit, PR and submodule details
git pair whereami      # when installed as git-pair
pair main --dry-run    # refresh origin/main and preview the return
pair main              # preview, then ask before changing checkouts
```

Run it in any Git working tree, including a repository without submodules.
`(here)` marks the current repository. From inside a submodule, `pair`
climbs to the outermost superproject and lists every initialized checkout
recursively. Paths are relative to that root, so `watertown` and
`watertown/sprintr/tools/watertown` are distinct checkouts. `pair status`
also shows the pins of uninitialized submodules. The table, `whereami` and
`status` are read-only.

## After merging a PR

Run `pair main` yourself. It fetches only `origin/main` in each active
repository, then lists what it would do in each. `--dry-run` also refreshes
those remote-tracking refs, but stops at the preview. Press Enter to decline
or type `y` to apply the listed changes.

- A clean `main` can fast-forward. A local-only topic with no PR can
  return to `main` when its entire history is already in `origin/main`.
  The old topic branch stays available.
- For a published topic or one with a PR, GitHub must confirm that its
  exact tip was merged into `main` and the fetched history must include
  the merge commit. This works for squash merges even when the remote
  topic branch was deleted.
- A detached submodule can return to `main` when the parent pins the
  fetched `origin/main` and the local `main` can fast-forward to it.
  Normally the fetched tip must contain the detached commit. For a squash,
  the committed trees must be identical and GitHub must confirm that the
  detached commit was the exact PR head merged into that repository's
  `main` at the pinned commit. The preview names the PR and both commits.
- When the preview also advances the parent, it uses the incoming pin.
  Both steps appear in the same preview. After confirmation, `pair`
  verifies the history again and checks the actual pin before switching.
- Local edits, untracked files, staged pins, conflicts, a pending Git
  operation or work after the PR keep that repository in place. A local
  `main` with separate commits or in another worktree stays untouched.
- Each checkout qualifies independently. A child checked out at a different
  commit from its pin does not block the parent. Switching the parent
  leaves the child alone. Only a separately previewed step can advance
  the child. The command never initializes submodules, deletes the old
  branch, stashes or rebases.
- For a fork, `pair main` still fetches and fast-forwards against `origin/main`.
  An open PR to the upstream project keeps the branch in place. A merged PR
  must have reached the fork's `main` before it permits a return.

The command rechecks each proposed change before applying it and stops
on errors. Changes across repositories are not atomic. If it stops, use
`pair status` to see where each checkout landed.

## Reading the summary

The table and short notes come from Git status, commit history and GitHub
metadata. Git reports wholly untracked directories as a single path.

- **(pinned)** marks a detached submodule at the exact commit recorded by
  its parent, with no staged or conflicting pin change. Its pinned history
  is not work to commit. Local edits still appear under **Changes** and
  **Behind main** still shows how far upstream has advanced.
- **Changes** shows file edits, staged pins and commits ahead of `main`.
  For a merged PR, it counts only commits since the reviewed tip. An
  unstaged submodule checkout difference alone does not count as work in
  the parent.
- **Behind main** counts commits on GitHub's `main` missing from this
  checkout. `no` means the checkout includes the current `main`; `unknown`
  means the comparison was unavailable, and `pair whereami` says why.
  For forks, both commit counts use the upstream project's `main`. The
  comparison uses the local checkout even if another machine has pushed
  more commits to the topic.
- **PR** shows the matching review, including merged PRs. `none` means
  no matching PR was found, `-` marks main or a detached checkout, and
  `not checked` or `unknown` means there is no reliable GitHub verdict.

## Details (`pair status`)

- **Branch history** counts commits ahead of and behind `main`, including
  the full history of pinned checkouts. **Branch changes** summarizes paths
  changed since the common ancestor and shows up to three recent commits,
  using the most recent `main` this clone has. A squash can leave commits
  ahead even though their contents are already on main.
- **GitHub** uses `gh` to check live `main`, the branch of the same name
  on `origin`, and up to five recent PRs with that head name per repository.
  For a fork, `pair` also checks its parent for PRs from that fork and
  includes the upstream repository name in the PR column. A merged
  PR's original tip separates reviewed work from subsequent commits.
  A missing remote branch can also mean it was deleted after merging.
  If the live status is unavailable, `pair status` explains why and
  still includes local history.
- **Pin** means the commit the parent recorded; `(main: …)` shows the
  pin on `main` when it differs. A checkout ahead of the
  pin is normal during development. `identical files, different history`
  means that distinct commits record the same tree, as can happen after a
  squash merge. Matching files alone never permit a switch. A staged pin
  changes what the next parent commit would record. If the pin matches but
  Git shows a modified submodule, look one level deeper for file edits or
  another changed pin.
- **Merge in progress** compares staged files to the actual incoming
  commit, which can be older than today's `main`. For a pin conflict,
  `base`, `ours` and `incoming` are the three index entries. Ancestry is
  checked inside the child. Staging a submodule would record its current
  checkout, not automatically the newer side of the conflict.
