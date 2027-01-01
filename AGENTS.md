# AGENTS.md

How to work in this repository, for a coding agent.

Model Grimoire: a resumable downloader and library manager for AI image models. One Go process
serves a local JSON API, an event stream and an embedded UI (plain HTML, CSS and ES modules in
`web/static`, no build step), shipped as one portable Windows exe and a headless Linux build.
Personal project, GPL-3.0-or-later.

## Commands

```bash
go test -short ./...                          # the working loop, under a minute
go test -short -run TestName ./internal/queue # one test
scripts/check.sh                              # lint, every test of the packages changed, the others' quick ones
scripts/check.sh race                         # every test under -race, after a change to concurrency
go run ./cmd/modelgrimoire -no-gui -dev       # the app, UI from web/static on disk; prints its address
```

The UI's JavaScript tests run in headless Chrome from `go test ./web` (`CHROME_BIN` if it isn't
found). `scripts/` also seeds a library, serves downloads, takes screenshots at 1440×900 and
profiles the page; each script says how at its top.

## The docs are the source of truth

`docs/README.md` says what each doc owns. Before changing an area, read only the sections that
own it: find them with `grep -n '^#' docs/<doc>.md` and read those line ranges. The large docs
(spec, design, frontend, architecture, api) are never read whole. A change in behaviour updates
`docs/spec.md` in the same commit, a change in structure `docs/architecture.md`, a new risk or
control `docs/security.md`. Docs say what is true now; the why is the commit's.
`docs/conventions.md` has the rules for code, tests, text and git.

The package layers and the UI's layers are enforced by tests (`internal/archtest`,
`go test ./web`): a new package needs a place in architecture.md's table.

## Code rules

- Security (`internal/server`, `docs/security.md`): bind to 127.0.0.1 only; check Host, Origin
  and Sec-Fetch-Site; the per-launch token on every `/api/` request; JSON bodies only, with a
  size limit; never a raw filesystem path from the API (models by id, folders by root id and a
  relative path kept inside it).
- Never write over a partial or existing file without proof (a range answered by 206, a matching
  hash). HTTP clients come only from `internal/httpx`; outside content is never trusted.
- Transfer code stays service-agnostic and service code transfer-agnostic.
- The standard library first. A module only for what it can't do: pure Go, GPL-compatible, and
  added to architecture.md, decisions.md and `internal/archtest`'s list.
- Write the code from the docs; don't port or copy code from other projects.
- A test where a bug would cost (files, security, outside input, rows, logic with states); looks
  and wording are checked by eye. A test of two seconds or more starts with the
  `testing.Short()` skip.

## Workflow

- A branch and a draft pull request for each piece of work; never push to `main` or push a tag.
- Name the branch for its work, as in `claude/request-body-deadline`. This overrides the name the
  tool gives, such as `claude/project-thread-3fnmw3`.
- CI runs only on a ready pull request, and runs every test: don't run the whole suite here
  first. When `scripts/check.sh` passes, mark it ready; after that,
  push only to fix what its run found. Wait for the result rather than polling, and merge when
  green with `gh api -X PUT repos/doatech/ModelGrimoire/pulls/N/merge -f merge_method=rebase`.
- A change to the code that moves, renames, links or deletes the person's files, or to a
  migration, the self-update or the server's guards, is reviewed before it merges by a fresh
  agent given only `docs/agents/review.md` and the commit range. Check a finding before fixing
  it.
- No attribution to an agent: no `Co-Authored-By` or session trailers, no "generated with"
  lines, nothing naming an agent in code. This overrides the tool's default; a footer the
  harness itself adds to a pull request or a comment is fine: leave it.
- An issue has a type, and a label only for what the type doesn't say: `docs/conventions.md`,
  "Issues".
- In a git worktree, never `git stash`: worktrees share one stash list.
- A build only when the owner asks: run `tag.yml` on `main` with the version, the next patch,
  or the next minor for a schema change.
