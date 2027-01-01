# Conventions

How we write code, tests, text and commits here. The goal is code that reads the same
everywhere, so anyone (or any agent) can pick up any file.

## Go

### Shape

- `gofmt`, `go vet` and `staticcheck` clean; CI enforces all three.
- Packages are nouns with one job (`transfer`, `library`). No `util`, `common`, `helpers`.
- Constructors take what they need: `queue.New(store, events, log, opts)`. No globals, no
  `init` with side effects, no service locators.
- Interfaces belong to the consumer and stay small (`transfer.URLSource` has one method).
  Accept interfaces, return concrete types.
- `context.Context` is the first parameter of anything that does I/O or may block; it is never
  stored in a struct.
- A long-running component has `Run(ctx) error` that returns only after its goroutines stop.
- Platform code goes in `_windows.go` files with a portable `_other.go` (build-tagged
  `!windows`) beside it, so every package builds and tests on Linux.
- The standard library first, always: `slices`, `maps`, `iter`, `log/slog`, `errors`, `sync`,
  `os.Root`, `net/http`, `testing/synctest`. A few dozen lines of our own beat a new module; the
  modules allowed are listed in [architecture.md](architecture.md) and checked by `archtest`.

### Errors

- Wrap with context: `fmt.Errorf("reading header of %s: %w", name, err)`. Messages are lower
  case without a trailing period (Go style); the sentence for people lives in `apperr`.
- At a boundary the person sees (an API answer, a download's failure), return an `apperr.Error`
  with a stable code and a sentence that says what happened and what to do:
  `apperr.New(CodeTokenNeeded, "Civitai requires an API key for this model. Add one in Settings › Accounts.")`.
- A message written into an Activity entry or a plan's result goes through `apperr.Said` (one
  line, at most 300 characters): a service's refusal may hold a name from outside, of any length.
- Check errors with `errors.Is` and `errors.As`, never by string.
- Don't log and return the same error; whoever handles it logs it.
- `panic` only for programmer errors (an impossible state), never for bad input.

### Logging

- Take a `*slog.Logger` in the constructor; add `component` once: `log.With("component", "queue")`.
- Messages are short and lower case; facts go in attributes: `log.Info("download done", "id", id, "bytes", n)`.
- URLs through `logging.URL(u)` (no query, no user info). Never log tokens, `Authorization`,
  cookies or whole response bodies.
- Info for things a person would want in a bug report; Debug for the rest (off by default).

### Concurrency

- Start goroutines with `wg.Go` on a `sync.WaitGroup` the owner waits on, and give them the
  owner's context.
- Guard shared state with a mutex in the type that owns it; keep critical sections short and free
  of I/O.
- A turn a test must show is waited for is a one-slot channel, not a `sync.Mutex`:
  `synctest.Wait` sees a goroutine waiting on a channel as blocked, never one waiting on a mutex.
- Channels have a capacity chosen on purpose and written next to them.
- `go test -race` must pass (a build runs it).

### Files and paths

- Paths that come from the API, a service or a file go through `safepath` before they touch the
  disk.
- Our own files are written with `fsx.WriteFileAtomic`; renames that must not replace use
  `fsx.RenameNoReplace`.
- Paths inside the app are OS paths (`filepath`); paths in the API, the database and records are
  forward-slash relative paths (`path`), converted at the edge.
- Files are opened for reading with `fsx.OpenRead`: Windows' `os.Open` stops other renames and
  deletes while it is open. A plain file is told by `fsx.Regular`: OneDrive and compressed files
  are reparse points that Go calls irregular.
- A file checked before it is used is used through the handle that was checked, not opened
  again by name.
- A file or body from outside is read through its limit, never whole and measured after.
- A step that changes a file checks the file's bytes (hash, size and time) just before it acts,
  not its name; after it, checks on disk that the OS did what it said (the Recycle Bin can report
  success for a file it skipped). A step that can only name the file (the Recycle Bin's) holds
  it across the check and the call, checks just before that the name still leads to the file
  held (`Held.Named`), and after, that the held file is the one that went (`fsx.TrashHeld`).
- Work of several steps keeps a journal and is recovered at start; a drive gone at
  start is said in Activity, not passed over.
- Undone in steps, work undoes first what the next start can't tell is undone. A file a step
  trusts names what it proves (`started v0.9.1`), and one an earlier run left goes before the
  journal that would read it.
- A path put in a URI (SQLite's `file:`) goes through `url.URL`, never a string joined: a `#`
  in a folder's name cuts a joined one short.
- A check made before the log exists (the refused start) treats a file it can't read as not its
  case, so the start fails where the log keeps why.
- Links, junctions, other drives, a drive that's gone and read-only files reach every step that
  touches files.
- A folder a walk can't list is unknown, not empty: what was read there before stays, and
  nothing that counts its absence (Unused files) is worked out from it.

### Rows and jobs

- A write is made against the row as it is, inside the write's transaction, never from a row
  read before slow work.
- A file we write, we can read back from anything the library can hold, not only from what the
  UI lets a person type (a title of 400 characters, a tab in a name).
- A rule for what is kept of outside content reaches the rows written before it: it is held
  where the row is read (`metaOf`), or the rows are read again (`HeaderReading`). A scan reads
  again only what changed.
- A preview that reads once for many steps keeps what it read as each step it plans would
  change it, or it says less than the run does.
- A model's hash holds only for the size and time it was made for. The library asks
  `(*known).hash()` (`hashOf` for a file a scan just found) and, in a statement, `hashSQL` or
  `nHashHeldSQL`, never the two columns themselves; a workflow's lookup by hash asks it too
  (`library/named.go`), and Tidy up's `(*weighed).proven()` reads `library.HashSQLOf`. Three places
  outside the library read the stored hash as it is, without the rule: an export's list
  (`export/export.go`), a restore's match of that list to the models here (`export/restore.go`)
  and the `hash:` filter (`query/query.go`). A Civitai model's id in a statement is
  `library.CivitaiModelSQL`, the text of its index.
- A job writes its Activity entry, even when it had nothing to do, failed part way or was
  stopped, unless it is refused as it starts: its failure says why, and an entry would tell it
  twice. The output read is the exception: it runs after every scan, so it writes its entry
  only when it changed something (a picture new, changed or gone, the folders it can't read
  changed, or what it read before dropped; not a model matched differently, which its use count
  shows), and with no folder set says nothing unless it dropped what it read before.
- An item a job skips is skipped whole.
- A job's state is the runner's: a job stopped before it ran never runs its function, so a flag
  its function clears stays set. Ask the runner (`Jobs.Get`) whether it is still queued or
  running.

### Comments

- Comments say *why*, briefly. The code says *what*.
- Every package has a doc comment that says its job and its rules (what it may and may not do).
- Exported identifiers have doc comments when the name alone doesn't say enough.
- Link to the spec section a piece of code implements: `// Spec § 4, "Chunks and connections".`

## Tests

### What gets a test

- **A test is owed where a bug would cost**: a file lost or overwritten, a security rule
  broken ([security.md](security.md)), outside input parsed, a row or a record written wrong,
  logic with states and branches (the queue, retries, a journal's recovery), and any bug that
  has come back once.
- **Not owed: how a thing looks or reads.** Spacing, alignment, colour, motion and wording are
  checked by eye on the running app, at 1440 × 900, beside the artboard where one
  draws it. The standing checks hold the visual rules for every component at once (the tokens'
  contrast, nothing changes size, the contrast themes); a fix to one screen's look adds no test.
- **One layer for each behaviour.** It is shown at the lowest layer that can show it: a Go unit
  test, a JavaScript unit test. A smoke test is one walk through a screen with the keyboard, not
  a second proof of what the unit tests show.
- A fix to logic starts with a failing test, and **a test must fail without its change**: run
  it against the code before the change.
- A review finding gets a test when the first rule asks for one, not because it was found.

### Two tiers

- `go test -short ./...` is the working loop: under a minute, most of it the JavaScript unit
  tests. It skips what drives a browser over the DevTools protocol, builds the exe, kills a
  child process or downloads over loopback for seconds.
- `go test ./...` is everything, about three minutes: CI's run. Before a pull request is marked
  ready, `scripts/check.sh` runs every test of the packages it changes and the quick ones of the
  others (`scripts/check.sh full` runs them all).
- A test that takes two seconds or more belongs to the full tier: it starts with
  `if testing.Short() { t.Skip("builds the exe") }`, saying what makes it slow.
- **What passed isn't run again.** The same tests on the same commit, on the same system, prove
  nothing new, and each round is another chance for a slow runner to fail one: a workflow or a
  step that repeats one needs a reason of its own.
- The measurements (`MG_BUDGETS`, `MG_LARGE`) and the long tests (the 10 GB kill, the fuzz pass
  past the seeds) run in their own workflows, by hand ([performance.md](performance.md)).

### How

- **A fake behaves as the real thing does**: the server's answers, a store's same object for an
  unchanged item. A test against a kinder fake proves nothing.
- Work that changes files in several steps has a test that kills a child process at each step,
  and checks that one whole copy of the model is left. Its states include what an earlier run
  left (a report, a copy) and a stop during the undoing.
- Tests don't race background work: hold jobs back with the person's own jobs on the lane, and
  wait for what a key acts on before pressing it.
- What a client fetched is told by the ranges it asked for, and the connections it holds by its
  own requests from send to the body's close, not by what a test server wrote or is still
  writing.
- Table tests with named cases; `t.Run(name, …)`.
- Files under `t.TempDir()`; servers with `httptest`; time with `testing/synctest`, never
  `time.Sleep`: a loop on timers (`Tend.Run`, a transfer's monitor, the limiter) runs in a
  bubble, its store and hub made inside it. The bubble's clock stands still while work runs,
  so two steps that must be apart in time sleep a moment between them. The exceptions: a test
  over loopback TLS, which can't run in a bubble, and one that watches processes of its own,
  poll what they wait for every 20 ms up to a deadline (`waitDone`, `waitUntil`); to show a
  thing isn't done, such a test waits a few turns of the loop that would do it (`3 * every`),
  not a number of milliseconds.
- Tests are deterministic and independent; no network beyond loopback (`127.0.0.1`; the
  server's own tests also `::1` and `127.0.0.2`). One of them asks to listen on `192.0.2.1`,
  an address no computer has, to be refused: nothing is sent, and it skips where the system
  allows it.
- A test that times real work bounds only what it tests. A limit is tested by its lower bound;
  an upper bound only says the runner wasn't busy, so it fails on a gross miss alone. A timing
  that needs no socket is held exactly, both ways, in a bubble. A wait on a browser that may
  still be starting has a minute, and a smoke test's wait on the server's disk work has
  `diskWait`'s 30 s.
- A bounded read's test fails with the whole-file read it replaced: it measures what is
  allocated beside a large sparse file.
- Fuzz every parser of outside input (`FuzzXxx`, with seed cases from real files kept tiny in
  `testdata/`). Every `go test` runs the seeds. An input the fuzz pass fails on is kept as its
  run's artifact: put it in the package's `testdata/fuzz` and `go test` fails on it there.
- The test that kills a process mid-download runs at 256 MiB in the full tier; `MG_KILL_SIZE`
  sets another size, and the Long tests workflow runs it at 10 GB.
- Windows-only behaviour is tested in `_windows_test.go`. On a pull request that changes Go
  code CI runs the packages that name Windows on Windows (but `web` and `cmd/release`); a
  release's dry run runs the whole suite there.
- A path a test expects is built as the system writes it (`filepath`), and two folders are
  compared with `os.SameFile`: on Windows a temporary folder may be named short (`RUNNER~1`).
- Tests read like the spec: `TestResumeRefusesChangedETag`, not `TestResume3`.

## JavaScript and CSS

- ES modules with named exports; no globals, no default exports, no classes unless a type truly
  needs one.
- `const` by default; `let` when it changes; never `var`.
- Data into the DOM only with `textContent`, attribute values or `dom.h`. The banned list is in
  [security.md](security.md#the-ui) and enforced by a test.
- No inline styles or scripts; styles via classes and tokens.
- Async code uses `async`/`await` with `try`/`catch` at the edge that shows the error.
- Keep modules small; a component per file.
- CSS: tokens only, one file per component, cascade layers, no `!important`, no ids in selectors.

## Text people read

The voice is that of the Writing guidance in Apple's Human Interface Guidelines and the Apple
Style Guide, with Windows' names for Windows things (PC, folder, File Explorer, Recycle Bin, Ctrl).
[ui-glossary.md](ui-glossary.md) gives the one term for each concept.

- **Say what happened, then what to do.** "Waiting for the network · retrying in 20 s". "Civitai
  says this is early access until 3 November." Not "Error 403".
- **Sentence case** everywhere: titles, buttons, menus.
- **Plain words.** "Folder", not "directory"; "Download again", not "Re-acquire". If a reader has
  to stop and decode a phrase, rewrite it. A pronoun points at a noun the reader can see.
- **Errors** say what happened, why if it is known, and what to do next: no blame, no service
  "turning down" or "asking", no jokes.
- **Places, headings, tabs and columns are nouns; buttons and menu items are verbs.** An ellipsis
  only where the action asks for more before it acts.
- **British English** in the UI and docs ("colour", "favourites"); code identifiers follow Go and
  JavaScript usage (`color`).
- Numbers with units and a thin structure: "228 MB", "41.3 MB/s", "6:08 left".
- Buttons name the action ("Move 3 models", "Free 7.5 GB"), never "OK".

## Git

- **A branch and a pull request for each piece of work**, in small commits that each build and
  pass the tests. Nothing is pushed to `main` directly.
- **A branch is named for its work**: `claude/` and a few plain words, as in
  `claude/request-body-deadline`. Never a thread's or a session's id, also when a tool suggests
  one; new work gets a new branch.
- **A pull request is a draft while it is worked on**, and CI doesn't run on drafts. When the work
  passes here (`scripts/check.sh`), mark it ready: that is its CI run. Push to a ready pull request
  only to fix what its run found. Never merge a red pull request; merged when green: the owner's
  rebase-merged, keeping the small commits; anyone else's squash-merged.
- **The race detector** runs before each release is tagged, not on a pull request: it
  makes the suite several times slower. Run `scripts/check.sh race` here after a change to
  concurrency.
- **Commit messages**: the title is a [Conventional Commit](https://www.conventionalcommits.org/en/v1.0.0/),
  `type(scope): subject`, at most 72 characters: `fix(library): keep the cursor on its
  model when rows move`. The type is `feat`, `fix`, `perf`, `refactor`, `docs`, `test`,
  `build`, `ci` or `chore`; the scope, where it helps, is the place or the package; the subject
  is in the imperative, lower case, with no full stop. A change that breaks what a person or a
  file relies on has `!` before the colon and a `BREAKING CHANGE:` line in the body. The body
  says why, when it isn't obvious. `Fixes #N` when it closes an issue.
- **Builds** are `vX.Y.Z` tags on `main`, made by the Tag a release workflow
  (`.github/workflows/tag.yml`) run on `main` with the version. It runs every test and a dry
  run first, so none is made by hand before it, and tags only what passed; then the owner
  approves, and only the build and its checks are left. When it fails before the tag, run its
  failed jobs again, or merge a fix and run it anew. Given a tag already on `main`, it runs that
  release again.
- **Release notes** are `.github/release-notes.md`, and lean: a few bullets under "What changed in
  vX.Y.Z", written before a build as a person using the app would meet each change, then the
  links. How to install or use the app is [install.md](install.md)'s. The tag isn't made until
  they name its version. A bullet is one line, as GitHub shows a release's line breaks as they
  are.

## Issues

Issues are optional: for something to remember, or to hand to another session. No template and
no queue. Written lean, as they're read on a phone:

- The point first: what is wrong or wanted, as the person meets it.
- Where to start and how to tell it's done, when that isn't obvious.
- Bullets, not paragraphs; names in backticks; no line numbers.
- Its type: `Bug` for what doesn't work as it should, `Feature` for something new or different
  for the person using the app, `Task` for the rest (`-f type=Bug` with `gh api`).
- Labels only for what the type doesn't say, such as `question`; most issues have none.

## Reviews

- A change to the code that moves, renames, links or deletes the person's files, or to a
  migration, the self-update or the server's guards, is reviewed before it merges: a bug there
  costs the person their files. Moving or deleting the repository's own files needs no review.
  Other changes are reviewed when the owner asks.
- The review is by someone who didn't write it, briefed by
  [agents/review.md](agents/review.md): one review over the Go changes and one over the `web/`
  changes, each given the commit range and nothing else: not the files, the suspected bugs or
  the fix.
- A finding is checked before it is fixed, and fixed with a test where "What gets a test" asks
  for one.
- A finding a rule would have prevented adds the rule to the doc that owns it (this file,
  [frontend.md](frontend.md), [security.md](security.md)): the rule in a line or two, without
  the story of how it was found.

## Docs

- The docs are part of the code. A change in behaviour updates [spec.md](spec.md) in the same
  commit; a change in structure updates [architecture.md](architecture.md); a new risk or control
  updates [security.md](security.md).
- The docs say what is true now, not how it came to be: no "was", "no longer" or "since #N", and
  no log of decisions. A rule's reason, where someone would otherwise undo it, is a clause beside
  the rule; the rest of the why is the commit's.
- [decisions.md](decisions.md) holds only the founding choices: ones that set limits on
  everything after them (the language, the window, the storage, the licence, the security
  model). A new one is rare; a choice the code or another doc can carry goes there instead.
- spec.md says what the app on `main` does. A design decided ahead of its build changes the
  spec with the build.
- A doc rewritten ahead of the code it will describe leaves the old text where the old code can
  still point, until the code follows.
- Write the docs the way the UI talks: short sentences, plain words, numbers with units.
