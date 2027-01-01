# Architecture

How the code is organised, and why. What the app does is in [spec.md](spec.md), how it looks
in [design.md](design.md). This file is the map; the details live in [api.md](api.md),
[frontend.md](frontend.md), [security.md](security.md), [performance.md](performance.md) and
[conventions.md](conventions.md). Choices and their reasons are logged in
[decisions.md](decisions.md).

## Goals

In order; when two pull against each other, the higher one wins.

1. **Never lose or damage a file.** Nothing is overwritten without proof; every write of our
   own files is atomic; deletes go to the Recycle Bin.
2. **Safe on a shared PC and next to a browser.** No web page, other user or other program
   can drive the app or read its secrets through its local server.
3. **Fast with big libraries and big files.** Budgets are in [performance.md](performance.md).
4. **One portable exe.** No installer and no runtime beyond the WebView2 that ships with
   Windows 10 and 11.
5. **Small enough for one person to hold in their head.** Few packages with clear jobs, few
   dependencies, no framework.

Not goals: a server for other machines, remote access, plugins, a mobile app, a window on macOS
or Linux. The Linux build is the server and the UI without a window, in a browser on the same
machine or the person's own through an SSH tunnel; the server still listens on loopback only.

## Shape

```
ModelGrimoire.exe ─────────────────────────────────────────────────────────────┐
│  app: starts and stops everything                                            │
│                                                                              │
│  server ── 127.0.0.1:<port> ── JSON API, event stream, the embedded UI       │
│     │                                   ▲                                    │
│     ▼                                   │ HTTP, token on every API call      │
│  services: queue, library, tend, jobs   │                                    │
│     │                                 WebView2 window (separate processes,   │
│     ▼                                 run by Windows)                        │
│  engines: transfer, sources, classify                                        │
│     │                                                                        │
│     ▼                                                                        │
│  store (SQLite grimoire.db) · files on disk · the network                    │
└──────────────────────────────────────────────────────────────────────────────┘
```

One process, one binary. All work happens in goroutines inside it. The UI is static HTML, CSS
and ES modules embedded with `go:embed`; it talks to the server over JSON and one event
stream, the same way whether it runs in the app's window or a browser.

## Packages

Every package sits in a layer and imports only from lower layers, plus the same-layer edges
listed. `internal/archtest` fails the build when an import breaks this, or when a package is
missing from its table: adding a package means placing it.

| Layer | Package | Job |
|---|---|---|
| 0 base | `apperr` | errors with a stable code, a sentence for people and the cause for the log |
| | `safepath` | validates relative paths and file names; joins them to a root without escaping it; says whether a folder is inside another, ignoring case |
| | `fsx` | atomic writes, renames that never replace, private files and folders and whether other users can change a folder; opening a model to read without locking it, and which files are local; holding files for a move (in use elsewhere, renamed, replaced and deleted through the handle, read-only or not), sparse files, free space, a drive's kind (SSD or HDD), a file's id and volume, and the Recycle Bin, which services need, not only the window |
| | `version` | the version, set at build time |
| | `web` | the UI files (`web/static`), embedded with `go:embed` |
| 1 infrastructure | `home` | where the data folder is |
| | `instance` | one app per data folder; hands a second launch's arguments to the first |
| | `logging` | `log/slog` to a rotating file and a ring buffer, with secrets redacted |
| | `secrets` | service tokens, encrypted for the Windows user (DPAPI) |
| | `settings` | `settings.json`: defaults, validation, atomic saves, change notices |
| | `store` | SQLite: connections, migrations, transactions |
| | `events` | in-process publish/subscribe, with sequence numbers, behind the event stream |
| | `httpx` | the HTTP clients: timeouts, redirect and address policy, body limits |
| 2 pure logic | `classify` | header readers (safetensors, GGUF, pickle) and the rules that name a kind and base |
| | `layout` | kinds, folder aliases, ComfyUI and Forge profiles, folder ranking; what a model file is (its extensions, a `.bin`'s least size), asked by `library`'s scan, `comfy`'s folder count and `source`'s pick |
| | `query` | the library query language: parse, then compile to one SQL condition and order with parameters; the library's vocabulary (kinds, base labels) and the time are passed in, so it stays pure. Plain words are folded by a table of its own (`Fold`: lower case, accents dropped, other runs of characters one space), kept in `models.search` and matched with `LIKE`, as the standard library has no Unicode normalisation; `MatchText` ranks Search's names as the page ranks actions, and both run `web/static/js/test/match-cases.json` |
| 3 engines | `hashing` | fingerprints, AutoV1, SHA256 of files (one path, shared with `queue`'s check of a file already there); full hashes run as disk jobs, at background priority |
| | `sidecar` | our record and other tools' files beside a model: write our record and the shared files (when a download finishes); read our record and A1111's, LoRA Manager's, Stability Matrix's and `.civitai.info` files into one shape, which `library` merges |
| | `polite` | per-service pacing and back-off for API calls: a client per service that paces its API's requests and passes its CDN's through |
| | `source` | the service interface, link parsing, the registry |
| | `source/civitai`, `source/huggingface`, `source/modelscope`, `source/direct` | one service each |
| | `transfer` | one file: chunks, connections, resume, hashing as it lands |
| | `previews` | sample pictures: fetch from allowed hosts, check the type, cache, serve; used when a download finishes and by the library |
| | `testserver` | for tests only: a local file server that misbehaves on demand (drops, stalls, wrong ranges, expiring links), and gives services' recorded API answers |
| | `testlibrary` | for tests only: a large synthetic library (sparse model files with real headers in both layouts, records and other tools' files, duplicates, hidden folders, a link between roots), seeded, with what it made |
| 4 services | `jobs` | background work in lanes, people's requests first, stoppable; the Activity list |
| | `library` | library folders, scanning, the model table, moves, renames, deletes, collections, views; ranking the folders a file may go to (by the layout's reasons and the library's), for a download and a move, and the folders remembered per kind and base |
| | `queue` | the download queue: states, workers, retries, waiting for the network; placing a resolved link's files (headers read and classified, folders ranked by `library`'s ranking, with where the last download of a kind and base went) and keeping it for 30 minutes; the variant picked last time |
| | `tend` | the lists of what could use a look (leftovers, space, updates, missing, unidentified), plans made from them, and the job that applies one |
| | `workflow` | workflows and the pictures that carry them: a PNG's text chunks, a WebP's or JPEG's EXIF (found by lengths, pixels skipped), a `.json`, A1111's `parameters`; what each names, by the loader table; what a workflow needs and what a picture used; reading the output folders (a background disk job at start, queued behind the start's scan; after each scan; when the folders change) for use counts and a model's own pictures; matching each to the library by the spec's five steps (through `library.ModelsNamed`, which looks up by index: file name, stem, former name, hash) with whether ComfyUI reads each folder (`comfy`); fixed copies |
| | `export` | exports of a library's notes, marks and collections, and restores from one: reading an export (a fuzzed, strict reader), matching it to the models here (by SHA256, else name and size), previews with a confirm, and the job that applies one (the library writes the rows, against each as it is; the queue takes the downloads) |
| | `comfy` | finding installs; reading `extra_model_paths.yaml` (a fuzzed subset parser): the folders it names, offered, and which library folders ComfyUI reads; the snippet that makes it read one |
| 5 edges | `server` | HTTP API, guards, event stream, the UI files |
| | `desktop` | Windows: the WebView2 window (our own binding), dialogs (a folder picker, and a save dialog for fixed workflows and exports), File Explorer, notifications |
| | `mcp` | the Model Context Protocol on a stream, both eras (per-request `_meta`, and `initialize`): the assistant's five tools, each a call to the running app's API through an interface `app` fills |
| | `selfupdate` | finding, checking and installing a new release: the daily check, the download and its checks (signature, hash, zip entries, version), the staged exe, and the swap at start that starts it and rolls it back |
| 6 wiring | `app` | builds everything from the data folder, runs it, stops it in order; the download and probe commands, which join a service and transfer without the database; the mcp command, which reaches the running app as a second launch does |
| 7 command | `cmd/modelgrimoire` | flags, signals, `app.Run`, or `app.Download`, `app.Probe` and `app.MCP` for the commands; imports only `app` and `version` |
| | `cmd/release` | the Release workflow's tool, not shipped: `THIRD-PARTY-NOTICES.txt` for the modules linked into the exe, with the licence check; the exe's icon and version info as a `.syso`; the zip, sums and signature, checked as the app checks an update; the smoke test; the signing key |

Same-layer edges allowed: `server` → `selfupdate`; `classify` → `layout`; `testlibrary` →
`sidecar`; `source/*` → `source`, `polite`; `source` → `polite`; `queue` → `library`; `tend` →
`library`, `queue`; `workflow` → `library`, `queue`, `comfy`; `export` → `library`, `queue`.
Every service may use `jobs`.

Rules beyond layers. `archtest` checks the imports and calls; table ownership and package state
are checked in review:

- **`transfer` and `source` never meet.** `transfer` asks for a fresh URL through its own
  small interface; `queue` hands it one backed by a source. Transfer code knows nothing about
  Civitai; service code knows nothing about chunks.
- **One owner per table.** Each table is written by one package; others go through the owner's
  methods (Tidy up writes a model's update columns through `library`). Only `store` imports the
  SQLite driver.
  - `library`: `roots`, `hidden_folders`, `destinations`, `models`, `model_details`,
    `collections`, `collection_models`, `views`, `moves`, `links`, `identified` and
    `former_names` (the paths a model had, written in the move, rename or relink that leaves
    them).
  - `queue`: `downloads` and `variant_choices`.
  - `jobs`: `jobs` and `activity`.
  - `workflow`: `outputs` and `output_uses` (the pictures read in the output folders and the
    models each used; a model's use count and last use are written through `library.SetUses`).
  - `tend`: `tend_leftovers`, `tend_space`, `tend_lookups`, `tend_reread`, `tend_rules` and `tend_kept`.
    `library`'s list reads `tend_lookups` and `tend_kept`, though `tend` sits above it, for
    whether a model is unchecked (`modelColumns`): a change to either table changes that query.
    `queue`'s detail of a finished download reads `models` (the id at its file's place), one
    indexed lookup that writes nothing.
  - `app`: `app_state` (the window's place, and the page's layout, which `server` keeps there
    through the small `StateStore` that `app` hands it), but for its `writtenBy` row, which
    `store` writes as it opens the database.
- **One place builds HTTP clients.** Only `httpx` creates an `http.Client` or `http.Transport`;
  nothing uses `http.DefaultClient`, `http.Get` or `http.Post`.
- **Layer 2 is pure.** `classify`, `layout` and `query` take readers and values, not paths,
  sockets or clocks, so they are easy to test and fuzz.
- **`os/exec` only in `desktop` and `selfupdate`; `unsafe` only in `_windows.go` files of
  `desktop`, `fsx`, `instance`, `secrets` and `hashing`.** `cmd/release` may start `go` too.
- **No package-level mutable state and no `init` with side effects.** Dependencies are passed
  to constructors.

## Start and stop

Start, in order:

1. `cmd/modelgrimoire` reads the flags (`-version` prints and exits; `download`, `probe` and
   `mcp` run their command and exit) and calls `app.Run`, which does the rest.
2. Find the data folder (`home`). A database or `settings.json` from a newer build stops the
   start here, before anything is written or a window opens: `store.Newer` reads the database's
   header (its `user_version`), then the WAL's last commit of that page, where a newer build
   stopped before its first checkpoint left it, and, opened immutable, the version that last
   opened it (`app_state.writtenBy`, named only when the header is the newer one);
   `settings.Newer` reads the file's `version` and `app`, through `fsx.OpenRead` as both reads
   are, so the running instance can still replace it. A `settings.json` that can't be opened
   stops the start the same way (spec.md § 11); a database that can't be read isn't newer: the
   start goes on and fails where the log keeps why. A start that fails at any step up to
   serving (step 8) is said in the same box, once (`sayFailed`: a damaged library by SQLite's
   result code, `store.Damaged`; a full drive by the system's error, `fsx.NoRoom`, SQLite's,
   `store.Full`, or under 1 MiB free; else the fault itself, with where the log is once step 4
   has opened it). Not headless, not when the app was told to stop meanwhile, and not in an
   exe an update's swap started ([Self-update](#self-update)): the old build waits for that one
   to end and puts itself back. Whether a swap started it is read as the start begins, since a
   start that finishes a swap stopped half way sets the same mark for itself. A newer build already running there is handed the launch (step 3's hand-off, tried once, reading only
   `instance.json`); otherwise Windows' message box says why (`desktop.RefuseStart`, a task
   dialog in comctl32 6's activation context); headless, the reason is printed. An exe a new
   one handed back to ([Self-update](#self-update)) is checked after step 4's swap instead: the
   database is the one the new build migrated until the swap has put its copy back, and the
   exe that then starts in its place is checked here as any other. Then create the folder.
3. Take the instance lock. If another instance holds it, send it this launch's arguments
   (a `modelgrimoire://` link) and exit. The other instance may still be starting, so a missing
   or stale `instance.json` is retried for up to 20 seconds; if it stops meanwhile, the lock is
   free and this launch starts in its place.
4. Start logging, and point the crash output (`debug.SetCrashOutput`) at `logs/crash.txt`. An
   update staged by the last run is swapped in now, before anything opens the database
   ([Self-update](#self-update)): when the new exe reports in, this process ends. Then a
   database from before the baseline ([Migrations](#storage)) stops the start, read only, in
   Windows' box as step 2's (`store.Older` names the version that last opened it): here, not in
   step 2, so an update stopped half way from an older build has handed back first, and that
   build opens it; before step 5, so neither the settings nor the library is touched.
5. Load settings (defaults if the file isn't JSON or can't be repaired, keeping it as
   `settings.json.broken`; a file from a newer build, or one that can't be opened, stops the
   start, like the database) and secrets.
6. Open the store and migrate it. A newer database than this build knows stops the start with a
   clear message; it is never downgraded. Moves and hard links the last run was stopped in the
   middle of are undone or finished (`library.Recover`, below) before anything reads the library,
   and the unsaved views the old UI kept as tabs go (the saved ones stay, out of their tabs).
7. Build the services (no goroutines yet). Listen on loopback and open the window (its page
   loads once the server serves; without a window, no WebView2 or another system, the browser
   opens instead), then publish `instance.json` with the port and token, so a later launch hands
   over to this one.
8. Start the services: jobs, the queue (unfinished downloads carry on), Tidy up's Space work-out,
   the views' counts and the update check; and serve. Then queue the scan and the read of the
   output folders, open the browser or print the URL, keep a link this launch was given for
   the page, which asks for it once it has loaded (`POST /api/app/launch-link`; an event
   published now would come before the page listens), and, when an update started this exe, say so in Activity.

Stop, when the window closes, on Ctrl+C, when Windows ends the session (the window holds the
session's end until the services have stopped, at most the deadline below), on Linux when it is
told to end (SIGTERM) or its terminal hangs up (SIGHUP, unless it was started with that
ignored, as `nohup` does: `signal.Notify` would take an ignored one back), when the server
fails, or to restart into an update:

1. Withdraw `instance.json`, so a launch from now on waits for the lock instead of handing over,
   and refuse a link handed over meanwhile. Remember the window's place and close it, so the app
   leaves the screen at once. End the event streams and cancel the services' context.
2. Downloads write a last resume checkpoint; jobs stop at a safe point (a move puts back the
   model in hand: its copies go, the model stays where it was).
3. Wait up to 5 seconds for the jobs and the queue, then shut the server down within what is
   left of them. Every service is then waited for: a job still running is left to the hard
   deadline below, as the store closes only after it, so its last write isn't lost.
4. Close the store (checkpointing the WAL), flush the log, release the lock.
5. To restart into an update, start the exe again, now that the lock is free.

A second hard deadline (10 seconds from the start of the stop, covering steps 1 to 4) ends the
process whatever is left.

## Concurrency

- **Structured.** Every goroutine has an owner that started it with a context and waits for it
  (`sync.WaitGroup.Go`). A component's `Run(ctx)` returns only after its goroutines have. There
  is no fire-and-forget.
- **Handlers stay quick.** HTTP handlers read state, validate, enqueue work and return. They may
  wait on the network to resolve a link the person pasted (with the request's context and a
  timeout), never on large file work.
- **State has one owner.** Shared data lives in the type that owns it, behind its mutex, or in
  one goroutine. Counters use `sync/atomic`. No locks are held across I/O.
- **Cancellation says why.** Pause, cancel and shutdown cancel with a cause
  (`context.WithCancelCause`), so a stopped download knows whether to keep its place.
- **Everything is bounded.** Channels have capacities, pools have sizes, readers have limits. A
  slow event subscriber is dropped and resynchronises, rather than slowing the publisher.
- **Events after the commit, one per batch.** A service publishes once its transaction has
  committed, and a batch (a scan's 500 rows, a move of 40 models) is one event listing the ids,
  never one event per row: per-row events would overflow a page's buffer on the first scan.
- **Panics.** HTTP handlers, download workers and jobs recover at their top: the item fails with
  an internal error, the stack goes to the log, and the app keeps running. Anywhere else a panic
  is a bug and ends the process, leaving `logs/crash.txt`.

## Downloads

`queue` owns the queue: a state machine stored in `downloads`, a pool of workers (the
files-at-once setting), retries, waiting for the network, the speed limit, and which source
backs each item.

- **One scheduler goroutine** starts what may start and wakes for a change, a retry's time, a
  network check or the edge of the time window; each download fetches in a worker of its own.
  Outside the download hours, or while `desktop.Metered` (Windows'
  `GetNetworkConnectivityHint`, asked each time the scheduler looks, at least every minute) says
  the network is metered and the setting says to wait, it starts nothing and stops what runs,
  and says why in `downloads.held`.
- **A `Resolver`** (the services, through `source`) says what a link answers now and gives
  transfer its links, so the queue knows nothing about any one service.
- **A wait for the network** is dated, in memory, from the last byte a worker saw grow in its
  progress (or the first failure, when none came): a check that finds the host answering puts
  the download back in line but keeps the date, which only bytes, the end of the download or a
  stop by the queue clear; the time it then spends in line moves the date on when it starts, so
  it counts no wait.
- **Space**: each worker reserves what its file still needs on its drive (`fsx.Drive`, else its
  library folder) once its size is known, its partial file counted only when `transfer.Carried`
  says it carries on, so the free-space check of one starting beside it counts it.
- **`transfer` moves the bytes of one file**: `transfer.Run` takes the file (path, identity,
  size, ETag, SHA256, connections), a `Source` that answers a fresh link with its headers, and
  the shared `Options` (the transfer client, the speed limit, a progress callback), and returns
  when the file is in place, has failed with a code the queue tells apart, or was stopped. The
  steps and server answers are in [spec.md § 4](spec.md#4-downloading). A size over
  `transfer.MaxSize` (1 TiB) is refused by the worker as its probe answers, and by `Run`,
  before a partial file or a chunk table is made for it; sizes are compared with free space by
  subtracting, never by adding them up.

Inside one transfer:

- **Chunk table** guarded by a mutex: spans `[start, end)` that tile the file, each free,
  claimed or done. A free connection claims the first free chunk, or splits the largest claimed
  one at the middle of what remains.
- **Connections**: one goroutine each, reading into a pooled 1 MiB buffer and writing it with
  `WriteAt` at its offset. The monitor sees each read's bytes as they arrive, not each buffer:
  the slow floor over its window is less than one. The floor's grace starts at the first byte,
  so a slow handshake is the idle rule's, not the floor's. `os.File` allows concurrent `WriteAt`
  to different offsets, so there is no writer goroutine to queue behind.
- **Hasher**: one goroutine that reads the done prefix back (`ReadAt`, 4 MiB at a time) as it
  grows. Those pages are almost always still in memory.
- **Checkpoint** every 5 seconds: `Sync` the file, then write the resume file atomically. The
  resume file never claims bytes that aren't on the disk: a `Sync` that fails ends the transfer
  with the disk's failure, and it writes no checkpoint after it.
- **Speed limit**: one token bucket in `transfer`, shared by all connections of all downloads.
  A connection takes bytes before each read; a new limit applies at once, without a restart.
- **HTTP/1.1 only** for file bytes (see [decisions.md](decisions.md)): HTTP/2 would carry every
  connection over one TCP stream and lose the point of having many. Redirects are resolved by
  hand, per the spec.

The finished file is renamed into place with `fsx.RenameNoReplace`; if the name was taken
meanwhile, the spec's naming rules pick another.

## Library and jobs

- **Scanning** is a disk job (`library.Scan`). It reads what it compares of every model (path,
  size, time, file id, fingerprint) once, before the walk, so a model added meanwhile is never
  marked missing by it. It walks each root with `os.ReadDir`; on Windows the listing carries
  size and modified time, so an unchanged file costs no extra system call. Roots on one physical
  drive are walked one after another, different drives at once (a goroutine per drive, each at
  background priority through `jobs.Task.LowerPriority`, taking turns at `GiveWay`). It compares
  in memory, a file to its row by the path as the table compares it (`fold`: `rel_path`'s
  `NOCASE`, the letters A to Z alone), with one file for each such path (`oneEach`), opens only
  new or changed files, and those whose row holds an older reading of the
  header (`models.header_read` under `library.HeaderReading`, which goes up when a build makes
  something else of the same header) (key, header read and classified, fingerprint,
  AutoV1, an embedded thumbnail kept in `cache/thumbnails/` under the fingerprint), and an
  unchanged file for its file key alone, which the listing doesn't say, where that key is read
  against another model's (`rekeyed`: one of the same size and fingerprint, or a row with the same
  key), as a copied library's files all have new ones. It writes in
  transactions of up to 500 rows, each followed by one `models.changed` or `models.removed`;
  `library.changed` follows a scan that changed anything. Each changed row is read again inside
  that transaction and, if it changed since the scan read it, merged again, so a write made
  meanwhile (a note, an identity) isn't lost. Missing models are marked only once
  the walk is whole, so a stopped scan marks none. The hashing another tool's file asks for is a
  background disk job the scan queues as it ends; which job holds which model is kept in memory
  for the run (`Library.hashing`), with the files beside a held model as a scan read them since, and a scan queues again the unchanged models that still lack
  the hash, from the row and the walk alone, asking the runner once for each job whether it still
  waits or runs. The tree (`GET /api/tree`) is one grouped
  query over `models`, never a walk.
- **Views' counts** are counted off the read path: `library.CountViews`, started by `app`
  beside the jobs, counts each view's query at start and again after a write announces models,
  a collection or a library folder changed (a quarter of a second after the first, at most every
  2 seconds), and every 5 minutes for a query of a time ago. It keeps them in memory by query and
  says `views.counted` when one changed; `GET /api/views` reads them, counting only a query not
  counted yet (a new view, a query changed).
- **Moves** (`library.Move`) are disk jobs for the person, a model at a time. Each model's plan
  (its files, from and to, the model's own first, then those beside it) is written to the
  `moves` table before a file is touched, with its phase: `copying` while files that cross
  volumes are copied to `<name>.moving` (synced, then checked by size and fingerprint), then
  `placing` while each is renamed into place, never replacing, and the originals of the copies
  are deleted through their handles, ignoring a read-only attribute (Windows' `DeleteFile`
  refuses one), each only while its name still leads to the file held (`Held.Named`: outside
  Windows a file goes by its name); while they only go when let go (Windows), one that can't takes back the others
  and the move is undone. The model's row is then written as a scan would write it for the file where it
  is now (`moved`, keeping its id), in batches of 500 with one `models.changed` each, and its
  journal row goes in the same transaction. A batch also goes once its oldest row has waited a
  second (a copy across drives asks as it goes), so a model moved shows where it is, and takes
  a note, while the next one is copied. At start, `Recover` removes the `.moving` copies of
  a move still copying (the model stays where it was) and finishes one that was placing, so a
  move killed at any point leaves the model whole in one place. It removes a copy only while
  its original is there (`undoCopies`): with the original not found, a move still copying whose
  copy is the model's one file, whole by its row's size and fingerprint (`copiedWhole`), is
  finished as one that was placing, with the copies beside it whose originals are there and the
  same (`provenCopies`: `copying` says of no copy that it was checked); any other copy keeps
  its `.moving` name, and one kept is said in Activity. Every file of a model is
  held first (`fsx.Hold`): on Windows a handle with delete access that refuses an app that
  won't let the file go, and that such an app refuses, so a model ComfyUI has open is left
  untouched rather than half moved; renames go through that handle. Elsewhere the hold is the
  file kept open, which stops no app but tells the file from one made at its name. What a move moved is kept
  in memory for Undo (the last 20 moves); a model's row removed takes it out of them, as the
  `tend_kept_model_gone` trigger takes its keeps, since SQLite reuses the highest id. A move
  still running notes the rows removed from its start and leaves them out when it keeps its
  Undo. A background scan that gave way to a move, rename or delete stops, as what it read is
  older, and is queued again.
- **A move's preview** (`library.MovePreview`) makes each model's plan as the move would,
  touching nothing: no folder made, no file held. It says, for the first 500, where each goes
  and with which files, or why it stays, and whether one drive renames or two copy. A folder
  the person picked in the dialog for it is kept by the server under a random token for 30
  minutes, which the move then names, so the path never goes to the page and back.
- **Renames** are moves to the model's own folder under another name, through the same journal,
  and rewrite our record's `filename`. **Deletes** are previewed first: the files a model has
  (as a move would take them) and a `confirm` value summing their paths, sizes and times; the
  delete job reads them again as it starts and refuses a plan that changed. At a model's turn,
  under its lock, the delete looks again at the places of a present model's record (beside it,
  in the records folder) and its `.civitai.info`, with no listing: our record made since goes
  with it, held and checked by the size and time it had then, or keeps it where it would go for
  good; a `.civitai.info` made since keeps it. Files are told apart by their key
  (`fsx.PathKey`), so case is folded only where the system folds it. Every file of a model, its
  own and those beside it, is held (`fsx.Hold`) and looked at before any goes, and held until it
  has gone; its own files go first, then the files beside it, through
  `fsx.TrashHeld`, which answers where each went so the delete can tell the held file went and
  not one put at its name (security.md, "Files on disk"): on Windows the shell's `IFileOperation`, which File Explorer can undo, with a progress
  sink that stops any item the shell would delete for good instead of recycling; on Linux
  the freedesktop trash of the file's drive (the drive its folder is really on, links followed). The rows go in batches with one `models.removed`,
  and once the oldest has waited a second, so a delete the app dies in leaves few rows of
  models already in the Recycle Bin.
- **Hard links** (spec § 7, from a Tidy up plan's job): `library.Link` makes a duplicate another
  name of the kept file, `library.Separate` gives a hard link its own copy again. Each holds the
  model's file, checks its bytes (the duplicate hashed again; the separate copy hashed), writes
  the swap to the `links` journal, makes the new file beside it (`os.Link` to
  `<name>.linking`, or a synced copy to `<name>.separating`), looks at the model's file once
  more (the same file by its file key, read through `fsx.OpenRead` while it is held, of its size and time: the journal's write and the copy took a while, and
  on Linux no handle holds the name), and renames the new file over the model's name through `fsx.Held.Replace` (on Windows `FileRenameInfoEx` with POSIX semantics, which the
  held handle doesn't stop, ignoring a read-only attribute), then writes the row as the file is
  (its file key, time, and a link's SHA256; a link gives the kept model's row the same key, but for one finished at start, where the scan then does) and drops the journal row in one transaction. At
  start, `Recover` removes a temporary file whose model's name is there and writes the row as
  the disk says, so a link killed at any point leaves the name holding the model's bytes; a swap
  in a library folder that isn't there at that start (its drive isn't connected) keeps its
  journal row for the start that finds it, and one whose model has moved or left the library
  since is dropped: nothing is put at the name it left, and its temporary file goes (a
  separate's copy; a link's other name unless a model still listed where the kept file was
  may have its last bytes in it). With the model's own file gone, a link's takes its name, of
  the kept model's bytes wherever that model is now. A temporary file that stays as its row
  goes is said in Activity (`models.left`), since nothing else names it again. Which
  models share their bytes is their file key: Space lists them, a delete's preview says another
  name keeps the bytes (`keptBy`), and storage usage counts them once.
- **The person's note and adult mark** (`ChangeModel`, `MarkAdult`, a restore's `SetPersonal`,
  `Relink`'s merge) are committed and then written into the model's record under that model's lock
  (`personalLocks`), held from before the commit to after the record's write, so two changes write
  the record in the order they committed. A lock is a model's alone: a selection locks its models,
  in the order of their ids, and holds up no other's. A move holds a model's lock from its plan to
  its journal row, so a change either finds the journal row and leaves the model alone, or has
  written the record before the move lists its files. A delete holds it from its last look at a
  model's files until they have gone, then marks the model gone in `personalLocks` until the batch
  that removes its row (a delete job's up to a second later; SQLite gives a removed top id to the
  next new model): a change then answers that there is no such model, and a selection's or a
  restore's leaves it out; Identify, a read again and Restore, under the lock too, write no file
  for it and answer that it isn't in the library any more. The mark, not the lock, lasts to the
  row: a batch's locks held at once could wait on a selection taking them in another order. One
  that gets the lock only after the row went, its mark cleared, asks for the row after the mark,
  by its id, its place and its file (size, time, file key): none, one at another place, or one
  whose file isn't the one it read (a new model that took the id, or a rename since), and it
  writes nothing either.
  `Relink` holds the locks of both models from before its merge, which leaves both as they are
  when a delete has sent either away, through the row it writes from the files, as that row reads
  the note from the record, and through naming the file in the record, which writes back the
  record it read. Identify, a read again and Restore hold it from their last look for a move
  through their write of the record and the `.civitai.info`, which keeps the note and mark it
  reads there; their row then reads the note and mark from the files as a scan does, unless the
  person changed them since they started, which is newer: told by a count of each model's changes
  kept in `personalLocks` (`ChangeModel`, `MarkAdult` and `SetPersonal` count one inside their
  write), so a note changed and changed back counts too. A scan's write of a model it read
  again, its counts read with its rows, keeps the row's note and mark the same way.
- **Leftovers** (spec § 7) are noted by the scan as it walks, as it lists every folder anyway:
  partial files, `.moving` copies and files named after a model that isn't in their folder (by
  every model file there, read or not). Once its models are written, the scan drops what a model
  the library lists (present or missing) is named after and copies a move under way makes, walks
  the records folder for our records whose model no library folder has, and hands the rest to
  `tend` through `library.Options.Scanned`, saying which library folders it read whole.
- **Following moves made outside the app**: each model keeps its file id (`fsx.FileKey`: on
  Windows the volume serial plus file index, from `GetFileInformationByHandle`; elsewhere the
  device and inode, so the tests run on Linux too). A file that disappears and reappears
  elsewhere with the same id is the same model; the fingerprint is the fallback.
- **Links the person made are followed.** Library roots and folders may be junctions or
  symbolic links to other drives (common in ComfyUI setups). The walk follows them and remembers
  each folder's file id so it never enters one twice. Paths from the API are kept inside their
  root by `safepath` (see [security.md](security.md)).
- **Jobs**: scans, hashing, identify, update checks, moves, applying a Tidy up plan, export and
  restore run as jobs, each with progress and a Stop, in lanes: one **disk** job at a time
  (walking, hashing, copying, applying a plan), one **network** job at a time (update checks,
  identify lookups, with the hashing a lookup needs done inside them, so a file is read only when
  its lookup comes), and up to four **light** jobs (a count, a re-check) beside them. In each
  lane the person's jobs go ahead of background ones, and a background job gives way between
  items when one is waiting, so an all-night Identify never holds up a move. A disk job runs its
  goroutine's thread at Windows background priority (`THREAD_MODE_BACKGROUND_BEGIN`, which
  lowers its disk and memory priority too) so the PC stays responsive.
- **How a job runs.** A job is a function given a context and a task handle. Its turn, or its
  place in line, is taken when it is added, so jobs start in the order they were added. Between
  items it calls `GiveWay`: a background job hands its turn to the person's job waiting first in
  its lane (showing as queued, its progress kept) and carries on when the turn comes back. The
  background identify job, which may go on for hours, calls `Yield` instead: it hands its turn to
  any job waiting, the daily update check too, and goes on behind them. `GaveWay` counts the
  turns a job handed on and got back, for one that keeps what it read from item to item. Stop
  and shutdown cancel the context with a cause (`ErrStopped`, `ErrAppStopping`); `GiveWay`
  returns it, so the job ends at its next safe point. Each job's goroutine is the only writer of
  its row, and writes each change before announcing it; progress stays in memory, is announced
  at most four times a second, and is added to what the table says when jobs are read. Jobs
  aren't resumed after a restart: ones the last run left unfinished are marked
  `interrupted`. Ended jobs are kept like Activity entries.
- **Finding installs** (`comfy`) is quick enough to answer a request directly: it reads two
  apps' settings files, lists the top level of a few folders and the fixed drives (from
  `x/sys/windows`: known folders, drive types), and looks two folders deep into each `models`
  folder it finds. Which layout a `models` folder follows is `layout`'s to say, from the
  folder names alone.
- **Activity** (`jobs`): any service adds an entry (a download finished, an update found, a rule
  applied); the last 30 days, at most 1,000 entries, are kept.

## Tidy up (`tend`)

- **Lists.** Each of Tidy up's lists (spec § 7) counts and pages its items on the server, as the
  library's models are. Leftovers live in `tend_leftovers`, rewritten after each whole scan for
  the folders it read (ids kept while the file is there, so a plan made before a scan still names
  them), less the partial files the queue says an unfinished download fetches into
  (`queue.Unfinished`), asked again at each read. The other lists come from `models`, which
  Tidy up reads but changes only through the library's methods (`library.HashModel`,
  `DeleteChecked`, and `DeleteDuplicate`, which reads both copies first). Working Space out reads much of it (models of one size and fingerprint, of
  one Civitai model or repository with version numbers, fp32 files and the fp16 or bf16 ones
  that could pair with them, those marked remove, large unidentified ones), too much for a read:
  `Tend.Run`, started by `app` beside the jobs, works it out at start, every hour (Unused
  files follow the clock) and again after `models.changed`, `models.removed` or `roots.changed`
  (a quarter of a second after the first, at most every 5 seconds) into `tend_space`, a row for each of a model's reasons, ordered by
  indexes on what it frees and its name, folded, and says `tend.changed` when it changed;
  applying a plan works it out at once. A work-out compares the list with the table and writes
  only the rows that changed, at most 2,000 a write, and keeps the counts by reason in memory,
  which `GET /api/tend` answers; a read doesn't wait for it, and answers the counts as last
  kept till it ends. A read is a window of that table by an index, its rows
  found in the index before they are read; a plan checks each reason it relies on against the
  models as they are. In the same pass it works out which missing models a present one may be
  (three index probes a model, too many for a read when a folder renamed outside the app leaves
  thousands missing), kept in memory: Missing's count and reasons read them, and which file may
  be each one's is worked out for the window shown. After each scan a background disk job hashes the models a hash would
  prove duplicates or not, a file at a time, unless one waits or runs: the job reads which they
  are as it goes, until none is left it hasn't tried, so it hashes what a scan that ended
  meanwhile found too. An item kept off its list for good is a row of
  `tend_kept`: a model's id, or a leftover's path, left out as each list is read; a model kept
  off Space leaves its counts at once and its rows at the next work-out, which the keep asks
  for, and a read passes over them till then.
- **Updates** are checked by a network job (`Tend.CheckUpdates`, for a selection): the models
  the library says a service knows (`library.Updatable`, with the Civitai model their
  description names), Civitai asked about 100 models a request (`civitai.Versions`, through
  `polite`), each Hugging Face file probed on its branch; what it found goes back through
  `library.SetChecked`, each written against the model's row as it is (its identity unchanged),
  into `update_state`, `update_to` and `checked_ms`. The Updates list reads those columns (by
  the partial index on `update_state`); skipping writes `update_skip`, and Update resolves the
  newer version's link and queues its files through the queue, placed as downloads are.
- **Missing** models are read with their candidates (`library.Candidates`: one query, the
  fingerprint, SHA256 and name indexes joined to the missing rows, files added after the scan
  that last saw each). `library.Relink` merges the two rows inside one write, against the rows
  as they are then (a page linked manually stays only while neither has an identity), deletes
  the file's own, and writes the kept one as a move would (header, files beside it, record); `library.Forget` deletes a missing row.
  An offloaded model (`library.Offload`: its own files sent as a delete sends them, the row then
  missing with `offloaded_ms` set) is a missing row Missing leaves out; Bring back is Download
  again. The trigger `models_back` clears `offloaded_ms` whenever the row is present again, by
  whichever write (a scan finding it back, a relink, a download landing on its path). Download again resolves the
  link its identity names (`source.IdentityLink`) and queues that file to the model's folder
  under its name (`queue.Pick.Name`); `library.AddDownloaded` takes the row at that path back.
  A missing model linked manually has no identity, so Download again finds nothing to fetch;
  its page's file is queued by a fix of its own, under that file's name.
  It and a restore's downloads are one method, `Queue.AddAgain`, which answers why a file wasn't
  queued as part of a sentence (`apperr.Part`); an update's files are queued through its two
  halves, `LookUp` and `TryAdd`.
- **Automatic rules** are seen to by `Tend.Run`: every hour and after each pass it makes, it
  starts the daily update check when `tend_rules` says the last was a day ago, and after a
  whole scan (`Tend.Scanned` pokes it) the leftovers rule, and the links rule once the
  duplicates' hash job is done. A rule's background disk job reads its list's safe items as
  they are then (the links rule works the Space list out first: the pass that starts it may
  have read the models before the hashes were written), makes the plan and applies it through
  the same code as Apply; none starts while a plan of the person's is being applied (Tidy up
  counts them), and their jobs share the disk lane with Apply's.
- **Identify** looks files up through the services' own calls (`civitai.ByHash` by a SHA256 or
  an AutoV1, `huggingface.Find` by name, each service's `Search` for pages), as a network job for
  the person (`Tend.Identify`, for a selection; `Tend.IdentifyAll`, for every file not looked
  up yet, one at a time, which then has `library.FetchFirstSamples` fetch the first sample of
  each model it identified) or in the background (`Tend.Run` starts it after
  models change, while the setting is on: one file every 10 seconds, giving way, until none is
  left that wasn't looked up). `Tend.IdentifyFrom` looks one model up at a link the person
  gives instead: the link's service resolves it as it does for Add, and the file there of the
  model's SHA256, hashed only once the link has answered with a file that could be it, is the match. It reads the models through `library.Unknowns` and hashes them
  through `library.HashModel`; a match goes to `library.Identify`, which first keeps what the
  model was in `identified` (its record's bytes, what it wrote, its details), in a transaction
  that refuses a model a move has in its journal (`moves`), as `ChangeModel` does (the journal is
  read again just before the files, and in the transaction that writes the row, as Restore reads
  it in the one that uses up what was kept), then writes our
  record and a `.civitai.info`, then the row, read as a scan would with the service's word over
  the files', against the row as it is; `library.Restore` undoes the three. What a look-up
  found of a file no one knows (the pages offered) is a row of `tend_lookups`, for its size and
  time, which the Unidentified list joins to `models`. `Tend.LinkByHand` keeps a page for a
  model no file there is: the same job, which takes a match where there is one and else
  hands the page's file to `library.LinkByHand`. That writes what `Identify` writes, but the
  page's file goes into the row's `linked` and `linked_file` and its `identity`
  stays NULL, which a check on the column holds: every statement that reads `identity` as what
  a model is (Space's rules, Relink's candidates, placement, Download again) passes a hand link
  over without being told to, and the few that read it name `linked` (`library.Updatable` for
  a Civitai page, Missing's own fix, the export, the model's shapes). Our record says
  `linked_by`, so a scan reads the same from the files alone, by the rule an export's reader
  and `LinkByHand` share (`source.Linkable`, `source.LinkedFile`). `merge` drops the link once
  an identity comes, but one: a hash another tool's file names (a claim) leaves the link in the
  values and marks them, and the scan, the hash job or `LinkByHand` that wrote them then calls
  `Restore`, whose own re-read takes the claim (`unlinkClaimed`), so the page's word never
  stays under another identity. `Restore` unlinks from the same `identified` row, which an
  identify over a hand link keeps as it was before the link; while that identify's row isn't
  written yet, the kept `was` names the page it is still linked to (`over`), and `Restore` and
  a second try take it so. A page's file is queued by `Queue.AddBeside`, which never gives it
  the name of the model it isn't.
- **Reading again from Civitai.** A model's row keeps `site`, the host of
  its details' page: `merge` takes it with the details, from our record's page (or, over it,
  the answer an identify or a download hands in: `besideFacts.site`, `Downloaded.Page`), else
  keeps the row's (other tools' files name no site), so a download, an identify, a hand link
  and a database made again from the records all set it the one way, records on or off; a
  restore puts back the site kept in `identified.was`. A look-up with
  no match keeps the site it asked in `tend_lookups.site`. `Tend.Again` counts, by the
  `models_site` index, what another site gave (a row with no site isn't counted); `Tend.ReadAgain` is one network job of the
  person's that looks those files up again with `lookUp`, then for each model resolves its
  identity's link (`source.IdentityLink`) on the site in settings and hands the file of that
  identity to `library.ReadAgain`: our record and the row as `Identify` writes them, but over
  the model it is (one file, unchanged, checked again in the row's transaction), keeping
  `identified` (Restore's first state) and writing over only the `.civitai.info` whose SHA256
  `identified.info_sha256` holds, checked again just before the write, the new one's kept in
  `info_pending` until the file is written (so Restore takes either); the model is checked in
  a transaction first, as `Identify` does, and again just before its files, so a Restore
  meanwhile isn't undone and a model being moved isn't written where it is leaving; a
  record of ours that holds a service's word is kept in step with records off too; a hand link
  goes through `LinkByHand` again. The samples its row no longer names are dropped from the picture cache
  (`previews.Forget`). A site that refuses a model for good (`source.CodeGone`, or
  `source.CodeSiteOnly`, a version offered only to use on its site; not a 403 or a block, which
  are `CodeDenied`) is kept in `tend_reread` with the identity it was asked for, so
  the offer goes once taken, until the model is another file. The job walks each list by id, each as it is
  when its turn comes, so stopped or after a restart it carries on from what is left when
  pressed again.
- **A model's lead picture**, the one the person chose to show it by, is kept in its row's
  `lead` (schema 24) by `library.PictureID`, which names a picture by where it comes from. The
  library lists a model's pictures in their own order and the server adds the person's own;
  `library.LeadFirst` then puts the lead first wherever they are listed, and a picture asked for
  by its place in that list is found at its own (`library.InOrder`), so serving one needs the
  whole list only for a model with a lead. One of the person's own is named by its output's id,
  not its modified time, and `workflow.Outputs.Pictures` lists it after the newest 24 where it is
  older than those, so it stays the lead however many pictures follow it.
- **Storage usage** is summed by the database over the present models through the
  indexes (by folder through `models_present_dir`, by kind and base through the covering
  `models_present_kind_base`), less the few that hold no bytes of their own, read one by one:
  a hard link's names but its first.
- **Plans** are made from `{kind, id, fix, reason}` picks, the reason that of the row picked: each list makes a fix's step from its item as
  it is now (its files, sizes and times, and the checks it relies on), or says why it can't be
  one. The confirm value sums every step's files and checks and the items refused; the
  server keeps the picks of the last 20 plans for 30 minutes by it.
- **Applying** makes the plan again from its picks and refuses one whose value changed. The job,
  a disk job for the person, runs the steps in order; each checks again just before it runs (the
  file unchanged, nothing using it now, not open elsewhere) and is skipped when that fails, as a
  plan may wait its turn behind a scan or a move. Whether a file is still a leftover is the
  library's to say (`library.StillLeftover`), over a folder it reads once for a plan and once
  more for the plan's run (`library.Listed`, kept in the plan's places), never the plan's
  reading for the run. A reading is used only while the folder's own modified time and size are
  what a look had just before it was read (a look through a link or a junction, whose own
  time never moves), and the folder is read again when they differ; a step looks once more
  just before it takes its file out, whatever kind the file is, and only a reading that held
  until then is kept through the step's own change (`Listed.Taking`), so that this change
  isn't taken for another's, nor another's for this. That tells a name that came between two steps where the file system moves a
  folder's time for each change: one that keeps the time by a coarser tick can miss a name that
  came within a tick of the look, and a name that came while a step took its file isn't told
  from the step's own. So against a folder read earlier it also looks on disk for the names the
  model would usually have. What a run's steps share of the disk (those folders, and the hash
  of a copy several duplicates leave) holds only for steps that follow each other: when the
  run gave way between two steps (a rule's job, to one of the person's, which may have changed
  any folder), as its task says (`jobs.Task.GaveWay`, the turns it handed on), the run drops
  it all and its next step reads again (`Plan.waited`). Files go to the Recycle Bin through
  `library.TrashFiles`, as a delete sends them, each as its plan had it; what Tidy up changes of a model goes through the
  library's methods. Activity always gets the job's entry, `tend.applied`.

## Storage

- **The disk is the truth.** The database caches what a walk found and holds what has no
  file (the library folders, the queue, collections, views, history). Records beside the models
  hold what must survive a lost database: source, hash, notes, marks. Library folders are in the
  database, not in settings, because models, folders and downloads refer to them by id.
- **SQLite** in `grimoire.db` through `modernc.org/sqlite` (pure Go). Three pools: one connection
  for writes (`BEGIN IMMEDIATE`, so writers queue instead of failing), four for reads, and one
  that only checkpoints (below). WAL, `synchronous=NORMAL`, `foreign_keys=ON`,
  `busy_timeout=5000`. `PRAGMA optimize` on close.
- **Checkpoints off the writer.** A read-only connection of the store's own copies the WAL into
  the database (`PRAGMA wal_checkpoint(PASSIVE)`, which takes no lock a writer needs) after
  writes, at most every 100 ms, in a goroutine `Close` stops before its own checkpoint. The
  writer's `wal_autocheckpoint` is 0: SQLite's own checkpoint ran inside the commit that took
  the WAL past 1,000 pages, holding every other write behind its copy and two syncs.
- **Short transactions.** Never across network calls or large file work. Batch inserts go in one
  transaction.
- **Tables** are `STRICT`, with `INTEGER PRIMARY KEY` ids, times as Unix milliseconds (UTC),
  booleans as `0/1` with a check, enums as text with a check, JSON as text with `json_valid`.
  Identities are canonical JSON (sorted keys, no spaces), so equality is a string comparison.
- **Migrations** are numbered SQL files in `internal/store/migrations`, embedded and applied in
  order, each in a transaction that also sets `PRAGMA user_version`. The first is the
  **baseline**, `0023_baseline.sql`: the whole schema v0.12.0 to v0.12.6 left, numbered for the
  schema it builds, so a new database starts there and one those builds made is already there;
  the others follow it one number at a time. A database from before the baseline (schema 1 to
  22, v0.9.0 to v0.11.5) is refused before anything is written, naming the release that moves it
  up (`store.BaselineRelease`, v0.12.6). An existing database is copied with `VACUUM INTO` first
  (the last two copies are kept). Migrations only move forward, since every released database
  from the baseline on must open in every later build: `store`'s test holds each released
  migration's SHA256, and fails when one changes or goes, or when a file numbered up to the last
  of them isn't in its list. Moving a database forward is tested
  from a populated baseline: every row kept, `integrity_check` and `foreign_key_check` clean. A
  self-update that rolls back also puts back the copy taken before the new build migrated, as
  the older build refuses a newer database.
  A migration asks the runner for more by a line `-- migrate: …`; one it doesn't know fails the
  migration:
  - `foreign_keys off` is for a rebuild of a table others refer to, the way SQLite changes a
    check or a column (create the new table, copy, drop the old one, rename): with foreign keys
    on, dropping the old table cascades its children away and commits without an error, and
    SQLite ignores the pragma inside a transaction. The runner turns them off on the writer's
    connection before `BEGIN`, runs `PRAGMA foreign_key_check` before the commit and fails on
    any row it finds, and turns them back on. Dropping a table drops its indexes and triggers,
    so a rebuild creates them again itself.
  - `vacuum` runs `VACUUM` once the migrations that start applies are in, for one that frees
    much space (as one clearing a column of the download history would), so a later one's
    space is given back too; it runs at that start alone, after the copy, and a failure leaves the space
    unused, not the schema behind.
- **Our own files** (settings, records, resume files, exports) are written atomically: a
  temporary file in the same folder, `Sync`, then rename over the old one.
- **The data folder**:

  | Path | What |
  |---|---|
  | `settings.json` | preferences: no secrets, no library folders (models, hidden folders, destinations and downloads refer to a library folder by id, so the database keeps them, where foreign keys keep them in step) |
  | `secrets.dat` | service tokens, encrypted for the Windows user |
  | `grimoire.db` (+ `-wal`, `-shm`, `.bak-*`) | the database and its pre-migration copies |
  | `instance.lock`, `instance.json` | the lock, and the running app's port and token (private) |
  | `logs/` | `grimoire.log` (1 MiB × 3), `crash.txt` |
  | `cache/previews/` | sample pictures by hash of their URL |
  | `cache/thumbnails/` | pictures embedded in model headers, by the model's fingerprint |
  | `webview2/` | the window's browser profile |
  | `update/` | the staged update's note, the swap's journal and report, and the database copy the last swap took |

  Off Windows the app makes each of these the person's alone (files 0600, folders 0700, the
  database through an empty file `store` puts there first); what is there already keeps its
  access ([security.md](security.md), "Files on disk").

## Network

`httpx` builds three clients for the internet, all with the user agent `ModelGrimoire/<version>`,
TLS 1.2 or newer verified against the Windows certificate store, and the proxy from
`HTTPS_PROXY`, and a fourth for this PC:

| Client | For | Shape |
|---|---|---|
| API | service APIs, link resolving | HTTP/2 allowed; 30 s per request; JSON bodies capped |
| Transfer | file bytes | HTTP/1.1; no overall timeout and no read deadline; 30 s to the first header; no compression; no automatic redirects |
| Media | sample pictures | 60 s per request; redirects only to allowed hosts (the rule `previews` passes in), at most 5; the caller caps at 24 MiB and checks the type |
| Loopback | a second launch handing its link to the running app, and `cmd/release`'s checks of a running exe | 127.0.0.1 only, no proxy; 2 s to connect, 5 s per request; no redirects |

A body that stops sending is `transfer`'s to end, not the client's: a ranged connection idle for
30 s is dropped by the monitor, which judges slow ones too, and a whole-file read has a timer of
its own that every read with bytes starts again; either is retried like an answer that ended
early.

The clients for the internet refuse loopback, private, link-local and other special addresses
after DNS resolution (and through a proxy), unless the person typed a link to such a host
themselves, which then reaches only such addresses; the two kinds of request never share a
connection (`httpx` keeps a pool for each). Redirects are followed by hand or checked hop by
hop. The rules are in [security.md](security.md#the-network). `httpx.Unreachable` is the one test of whether a failed
request means the network is down (no DNS answer, a connection that couldn't be made), which
`transfer`, `source` and `previews` all ask; an address refused this way isn't.

## Errors and logs

- **`apperr.Error`** carries a stable code (`range_ignored`, `token_needed`), a sentence for
  people ("The server ignored the range request; trying a fresh link."), and the cause. The API
  returns the code and sentence; the log gets the cause. Raw Go errors never reach the UI.
- **Logging** is `log/slog` in text form to `logs/grimoire.log`, rotated at 1 MiB with 3 kept,
  and to a ring of the last 2,000 lines for the Log panel. Each line names its component.
  Secrets are redacted by value (every token the app knows), by key (`token`,
  `authorization`, `cookie`, `signature`, …, alone or after other words: `hf_token`,
  `x-api-key`) and by shape in text: a Hugging Face token, what follows `Bearer`, and such a
  name with its value, as `name=value` or in JSON. A name that only ends like one
  (`file_key`, `tokenizer`) is left. URLs are logged without query or user info.
  Debug lines only with `-debug`.

## Settings and secrets

- **Settings** are a typed struct with defaults and a validation; on load, values out of shape
  are repaired (and the repair saved), and an older file is upgraded. Each rule is written once,
  in one list the validation and the repair both walk (its field, what is wrong, how to mend
  it), so a value the app accepts is never one it mends at the next start; the log names the
  fields mended. The service hands out
  copies; `Update(func(*Settings) error)` validates and saves atomically, and the revision
  rises with every change. Changes are saved one at a time under a lock of their own; the
  settings in memory are swapped only once the file holds them, so a slow disk never holds up
  `Get`. A saved change is handed to the one function `OnChange` sets, through
  which `app` publishes `settings.changed`, wakes the queue and reads the output folders again
  when they changed. It runs with no lock held, so it may save a setting itself, and is handed
  the settings as they are just before it runs (a fresh snapshot), not as its change left them.
  Two changes may be told in either order, so an older revision may be told after a newer one:
  the revision puts the order right, as `app` (which reads the folders again only for a newer
  one) and the page (which keeps the newest) read it. The page saves the whole settings against the revision it read (`Replace`),
  so it can't undo a change it hasn't seen. Components take a function that reads the settings
  (`settings.Get`) and call it when they need a value, so they always see the latest.
- **Library folders** (roots) have stable ids (`r` plus 8 hex) and live in the database, so the
  API names folders as `{root: id, path}`, reordering breaks nothing, and a lost settings file
  orphans nothing. `library` adds one only from a folder the person chose: `server` asks a
  `FolderChooser` (the window's native dialog from `desktop`; none without the window), one
  dialog at a time, and hands the answer on; or, for an install the person ticked, `server`
  finds it again through `comfy` by the id the page sends. The settings that hold folders
  (records, workflows, output) are set the same way, through `settings.SetFolder`. Root paths are compared without
  case on every system. Removing a root lets the foreign keys do the rest: its models,
  hidden folders and destinations are deleted with it, and downloads aimed there keep their row
  with no folder. Showing a model in File Explorer goes the same way round: the page sends its id
  (and, from the Files tab, a file's name, which `library` finds only in that model's listing,
  never as a path), `library` answers where the file is, a record in the records folder too, and `server` hands that to `desktop.Reveal` through its
  options (`Reveal`, none without the window).
- **Secrets** (service tokens) live in `secrets.dat`, encrypted with DPAPI for the current
  Windows user; on Linux the file is plain, readable only by the person (mode 0600,
  `fsx.WritePrivateAtomic`). Environment variables (`HF_TOKEN`, `CIVITAI_TOKEN`) win and are
  never saved;
  Hugging Face's own sign-in (`hf auth login`'s token file) comes last, read when needed.
  The API says whether a token is set and where it came from, never its value.

## HTTP API and UI

- The API is private between the embedded UI and the server of the same build; there is no
  versioning, and a change updates both in one commit. Its conventions, errors and events are in
  [api.md](api.md); each route and shape is in the code it points at.
- The UI is plain ES modules and CSS with no build step: a small core (API client, event
  stream, element helper, action registry, stores), the components, the frame (rail, sidebar,
  panel, Search, messages) and one folder per place. Its long lists are virtualised. See
  [frontend.md](frontend.md).
- `-dev` serves the UI from `web/static` on disk, so a reload shows a change without a rebuild,
  and serves `test.html` and `gallery.html`, which a release build answers 404 for.
- `server.Listen` gives the one listener the app serves on. It is over two TCP listeners,
  `127.0.0.1` and `::1` on the same port (the first alone on a computer with no IPv6
  loopback), each fed to `Accept` by a goroutine of its own that ends with `Close`. A
  connection takes one of 128 slots after it is accepted and gives it back as it closes, so
  128 are served at once between the two, and each goroutine holds at most one more that
  waits for a slot. Its address is `127.0.0.1`'s. The times a request has are set where it is
  guarded, for each request, not on the `http.Server`: a time for a whole request there would end the event stream
  ([security.md](security.md#the-local-server), 9).
- The `mcp` command is the API's one other client. An assistant app starts it; `mcp.Serve`
  reads one JSON-RPC message a line from its standard input and answers on its standard output,
  each request in a goroutine of its own (a cancel stops it, unanswered). Each tool is a call
  to the running app, through `app`'s `appAPI`, which reads `instance.json` for each call, so
  the command outlives the app's restarts and says "isn't running" while there is none. It
  keeps nothing, and opens neither the database nor a port.

## The window

`desktop` hosts the page in WebView2 through a binding of our own over `golang.org/x/sys/windows`.
It ships no DLL:

- **Finding the runtime.** Edge Update's key for the WebView2 runtime gives its version (`pv`,
  Microsoft's documented check), for all users or for the person alone; the runtime's
  `EmbeddedBrowserWebView.dll` is under `Microsoft\EdgeWebView\Application\<version>` in Program
  Files (x86) or the person's local app data. The newest is loaded by its full path, and its
  `CreateWebViewEnvironmentWithOptionsInternal`, the entry point Microsoft's `WebView2Loader.dll`
  calls, creates the environment. No runtime, or one older than 110, means no window: the app
  logs why and opens the default browser.
- **COM by slot.** Interfaces are called through their method tables, by slot, in the order of
  Microsoft's `WebView2.idl`. Our handlers (the Completed and EventHandler objects WebView2 calls
  back) share one table of four callbacks and stay pinned (`runtime.Pinner`) until the window
  closes.
- **One thread.** The window runs on a locked thread of its own, with COM in a single-threaded
  apartment; every Win32 and WebView2 call happens there. Other goroutines queue work for it and
  wake it with a window message, which also reaches it inside a dialog's modal loop.
- **Starting.** `OpenWindow` makes and shows the Win32 window (in `--base`, at its
  remembered place) and asks for the environment, then returns; the page loads as the server
  starts serving. The rules in [security.md](security.md#the-window) are set before the first
  navigation.
- **Colours.** The app is dark only. Windows' own title bar is kept and painted dark
  (`DWMWA_USE_IMMERSIVE_DARK_MODE`), its caption in `--base` and its words in `--text`
  (`DWMWA_CAPTION_COLOR`, `DWMWA_TEXT_COLOR`; Windows 10 ignores both), and WebView2's background
  in `--base` until the page paints, with its preferred colour scheme dark. The colours are
  `tokens.css`'s, which a test checks.
- **Icon.** The window's class loads the exe's own icon, group icon 1 of the `.syso` a release
  links ([Build and release](#build-and-release)), at Windows' big size (the taskbar, Alt-Tab)
  and its small one (the title bar); the notification-area icon is the small one. An exe that
  links none (a plain `go build`) gets Windows' stock application icon, and the window opens the
  same. A test loads the icon from an exe it links the `.syso` into.
- **Place.** The window keeps its place as it moves (its restored size and place, and whether it
  is maximised); `app` saves it in `app_state` when the window closes and hands it back at the
  next start, where it is restored only onto a screen that still exists, moved and shrunk to fit.
- **Hand-off.** A second launch lets the running app take the foreground
  (`AllowSetForegroundWindow`), then hands over its link; the app brings its window to the front.
- **Copied text.** The window keeps the clipboard's sequence number
  (`GetClipboardSequenceNumber`) as it goes to the back; when it comes to the front
  (`WM_ACTIVATE`) with another number, it reads the clipboard's text (`CF_UNICODETEXT`, at most
  4,096 characters) and hands it to `app`, which keeps only a service's link and publishes
  `clipboard.link`.
- **Stopping.** Closing the window stops the app. When Windows ends the session, the window holds
  `WM_ENDSESSION` until the services have stopped, as Windows may end the process once it returns.

The release build is a GUI program (`-H windowsgui`): it opens no console, so failures go to
`logs/`, and `-no-gui` and `-version` print to the terminal that started them. The terminal is
borrowed only when something is printed: attached, its Ctrl+C and closing would stop a window
started from it too. Other Win32 calls (File Explorer, the Recycle Bin, notifications, disk kind,
file ids, DPAPI) go through
`golang.org/x/sys/windows`. On other systems there is no window: the app prints its address,
and `-browser` opens the default browser.

## Dependencies

The standard library first. A module only for what it can't do; pure Go (no cgo, so
Windows builds cross-compile), under a GPL-compatible license, and each with a reason.
`internal/archtest` fails on an import from any module not in this table. The code is Go 1.27, for `os.Root`, `http.CrossOriginProtection`, `sync.WaitGroup.Go` and `testing/synctest`; the `toolchain` line in `go.mod` pins the patch release for CI and releases, and moves with each Go security release.

| Module | License | Why |
|---|---|---|
| `modernc.org/sqlite` | BSD-3-Clause | SQLite without cgo |
| `golang.org/x/sys` | BSD-3-Clause | Win32 and Linux system calls |

- **What ships.** `modernc.org/sqlite` brings its own modules into the exe: `modernc.org/libc`,
  `mathutil` and `memory` (BSD-3-Clause), `remyoudompheng/bigfft` (BSD-3-Clause), and
  `dustin/go-humanize`, `mattn/go-isatty` and `ncruces/go-strftime` (MIT), and in the Linux
  build `google/uuid` (BSD-3-Clause). `go version -m ModelGrimoire.exe` lists what is linked. Modules that appear in `go.mod`'s
  graph but are never linked (test and build tools of our dependencies) don't ship.
- **Notices.** `web/static/THIRD-PARTY-NOTICES.txt` holds each linked module's licence texts,
  the Go standard library's and the fonts' (Inter and JetBrains Mono, under the SIL Open Font
  License, one `web/static/fonts/OFL.txt` naming both), made by
  `go run ./cmd/release notices -o web/static/THIRD-PARTY-NOTICES.txt <exe> <linux build>` from
  the build info of the Windows exe and the Linux build together (what either links: both serve
  the one file) and the module cache.
- **The licence check.** CI and the Release workflow fail when the notices aren't what the exe
  links, or a module has no licence text or one that isn't MIT, BSD, Apache-2.0 or ISC. A text
  with a restriction the GPL can't take (a field of use, advertising, a later change of
  licence, as the JSON licence, BSD-4-Clause and BUSL have), in its licence or any file carried
  beside it, or much longer than the licence it names, fails too: a new module is still read by
  a person.

Everything else (HTTP, JSON, hashing, the header readers, the small YAML subset for
`extra_model_paths.yaml`, the WebView2 binding) is the standard library or our own code. Adding
a module needs an entry here and in [decisions.md](decisions.md). Tools used only in CI
(staticcheck, govulncheck) are installed there at a pinned version and are not in `go.mod`.

## Testing

How tests are written, and the two tiers, are [conventions.md](conventions.md)'s ("Tests").

- `internal/testserver`: a local HTTP server that misbehaves on demand
  (rotating signatures, ignored ranges, dropped and slow connections, login pages, wrong
  checksums, 429s, redirects across origins). Its Service origin also gives services' API
  answers, recorded from the real services and kept in each one's `testdata/` with its path,
  status, headers and body. Recordings are scrubbed of tokens and signed links (loading one
  that isn't fails), and name the test server's own files where a link or size belongs, so the
  services are tested with no request beyond 127.0.0.1.
- `internal/testlibrary`: a library of 20,000 or 50,000 models in a
  test's temporary folder, in seconds: sparse files of realistic sizes (tens of TB as sizes go)
  whose headers are real safetensors, GGUF and zipped pickles, laid out as ComfyUI and Forge lay
  them out, of base models from SD 1.5 to 2026's Qwen-Image, Krea 2 and MOSS-Image (each
  denoiser named as its own files name it), with sharded sets, our records and other tools'
  files beside some, duplicates on another drive, folders the walk skips or the person hides,
  and a link between roots. It says what it made, so a test holds the scan and every query
  example to it; a seed makes it again.
- Fuzzed parsers of outside input: link parsing, safetensors and GGUF headers, `safepath`, the
  query language, records, exports, an assistant's messages to the `mcp` command.
- CI, on a pull request that is ready: `go test` on Linux over everything (`ci.yml`); on
  Windows the packages that name Windows (a `_windows` file or `runtime.GOOS`; not `web` or
  `cmd/release`) and the exe's build (`ci-windows.yml`), only when the pull request changes Go
  code, what the packages read, the modules or the notices, as it is the slower run. Each
  starts from a build cache made on `main` (`warm.yml`, weekly and when `go.mod` or `go.sum`
  change there). Before a release is tagged, the whole suite runs once under `-race` on Linux
  and once on Windows (`dry-run.yml`), and not again after. A smoke test that fails logs the
  server's jobs and the end of its log, so a wait on its work that timed out says why.
- A pull request's CI kills and resumes a 256 MiB download and runs the fuzz seeds; the Long
  tests workflow (`long.yml`), run by hand, kills and resumes a 10 GB one and fuzzes every
  target past its seeds, on Linux, keeping the inputs that fail as its artifact.
- The UI's JavaScript tests run in a real headless browser from `go test` (see
  [frontend.md](frontend.md)).
- Benchmarks for hot paths (see [performance.md](performance.md)); they inform, they don't gate.

## Build and release

- Release builds: `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui -X
  …/version.Version=v1.2.3"` for `windows/amd64`. The version comes
  from the tag; `-trimpath` keeps local paths out of the binary. The Linux build is the same
  for `linux/amd64`, without `-H windowsgui`.
- The exe carries an icon (the mark, drawn by `cmd/release` at 16 to 256 px) and version info
  from a `.syso` that `go run ./cmd/release syso -version v1.2.3` writes as
  `cmd/modelgrimoire/rsrc_windows_amd64.syso` (ignored by Git): a COFF object of one `.rsrc`
  section that `go build` links. A test links one into a Windows exe and reads it back.
- **The Tag a release workflow** (`.github/workflows/tag.yml`) makes a release: run on `main`
  with a version, it checks the version and its notes, makes a dry run of `main`'s head, tags
  that commit once it passed, and starts the Release workflow on the tag with `publish` (a tag
  pushed with the workflow's token starts nothing). Given a tag already on `main`, it only
  starts that release again. A tag can't be made again, so what fails is found before it.
- **The dry run** (`dry-run.yml`) is all the testing a release gets: the whole suite under
  `-race` on Linux and, beside it, on Windows (a pull request runs only the packages that name
  Windows); then, on Windows, steps 1 to 3 below, signed with a key made for the run, and step
  5's check with the new exe staged beside the previous release instead of found on GitHub. It
  is read-only, names no environment and publishes nothing; the files are the run's artifact.
  The Release workflow run by hand without `publish` is a dry run alone.
- **The Release workflow** (`release.yml`) runs on a `v*` tag on `main` and waits for the
  owner's approval, the `release` environment's rule. It runs no test again, but for a tag
  pushed by hand, which has a dry run first. A draft left by a withdrawn release of the same
  version is deleted before the release is made again. On Windows, in order:
  1. `release build`, the same as in the dry run: the `.syso`, the build, the
     notices check, and a smoke test (`release smoke`: start on a free port, load the page, read
     the version, over a data folder the previous release made first; only "no release yet"
     skips that, any other failure to fetch it stops the release).
  2. `ModelGrimoire-portable.zip` (the exe, `VERSION`, `LICENSE`, `NOTICE`,
     `THIRD-PARTY-NOTICES.txt`, the same bytes for the same files) and `SHA256SUMS`; then the
     Linux build, the notices checked against both builds, and
     `ModelGrimoire-linux-amd64.tar.gz` (a `ModelGrimoire` folder holding `modelgrimoire`,
     runnable, and the same files), its line added to `SHA256SUMS`. Its smoke test runs where
     the tool runs on Linux (`TestSmokeStartsTheExe` in CI's Linux job starts a Linux build).
  3. The signature `SHA256SUMS.sig` (Ed25519) with the `release` environment's
     `RELEASE_SIGNING_KEY`, then the checks the app makes before it installs an update, with
     `ReleaseKey`.
  4. The release, with notes from `.github/release-notes.md`: what changed, and links to
     [install.md](install.md) and to the commits since the release before.
  5. Once it is out, `release update` checks it as a person meets it. It first asks GitHub,
     without a token as the app does, until `releases/tags/<version>` shows the release
     published and `releases/latest` names it, saying each new answer (an app reads a 404 as
     "no release yet", so a private repository or a draft would read as "nothing newer").
     Then the previous release, copied to a folder of its own over a new data folder, finds it
     on GitHub, installs it and restarts into it (Install and restart, through the API), keeping
     a collection made before; it is stopped only once it has reported in, as one stopped sooner
     is rolled back; then a broken build (`internal/app/testdata/broken`, which
     changes the database and exits) staged beside it is rolled back at the next start, the
     database copy put back. When that check fails, is stopped or runs out of time, the release
     goes back to a draft, which `releases/latest` doesn't offer. A prerelease isn't
     offered, so it isn't checked. While the repository is private the release is made without
     this check, with a warning: no app can see it, so the check could only fail and withdraw it.
- The signing key is made once with `go run ./cmd/release keygen FILE`: the private half
  becomes the `release` environment's `RELEASE_SIGNING_KEY` secret (and the file is deleted),
  the public half `ReleaseKey` in `internal/selfupdate/key.go`. The environment's deployment
  rule lets only `v*` tags use it (Settings › Environments › release › Deployment branches and
  tags), so a branch's copy of the workflow can't reach the key. Until the key is set, a tag's
  run stops at the check, and builds don't update themselves. Self-update trusts a release only
  with a valid signature from the key built into the exe.
- Versions follow SemVer, from v1.0.0.

### The site

`site/` is the public site for modelgrimoire.app, apart from the app: one short page of plain HTML
and CSS that points to the repository, with no build step, served as the folder is. Its one script,
`aether.js`, draws the mist and the globe of glyphs behind the page in WebGL 2. It holds still for
reduced motion and where no graphics card draws it, and the page is whole without it.
Cloudflare Workers hosts it, set up by `wrangler.jsonc`: a deploy from `main` serves the folder,
and `worker.js` redirects modelgrimoire.com and the www names to modelgrimoire.app.
`.assetsignore` keeps those files out of what is served.
It has the app's look: its font and the colours of `tokens.css`. Its download links name the
newest release's files, so a release needs no change to it. `_headers` gives the host its
Content-Security-Policy and how long a browser keeps the font and the pictures: everything comes
from the site itself, and nothing counts visitors. A file changed under `fonts/` gets a new name, as
browsers keep it for a year. `robots.txt`, `sitemap.xml` and the structured data in `index.html` are
for search engines: a new page goes in the sitemap. The
screenshots are of a library made for them, and are taken again when the app's look changes. The
model pictures in them are their creators', not covered by this repository's licence;
`credits.html` names each one.

### Self-update

`selfupdate` checks GitHub's API for the latest release (`releases/latest`, through `httpx`'s API
client) a minute after start and then daily, while Settings › About's Check for app updates is on,
and when the person asks; a development build or one without `ReleaseKey` doesn't. Install is a
network job:

1. Download `SHA256SUMS`, `SHA256SUMS.sig` and `ModelGrimoire-portable.zip` (64 KiB, 1 KiB, 100
   MiB at most; redirects followed by hand, HTTPS only) into memory: the zip is in no file, so
   the bytes unpacked in step 3 are the bytes checked in step 2.
2. Check, in order: the signature over the sums with the key built in; the zip's SHA256 in the
   sums; every zip entry a release's file at its top (`ModelGrimoire.exe`, `VERSION`, `LICENSE`,
   `NOTICE`, `THIRD-PARTY-NOTICES.txt`); the zip's `VERSION` the tag released, and newer. A
   refusal stops there, its code and sentence in the job and in Activity.
3. Write the exe, from the zip reader the checks read, beside the running one as `<exe>.new`
   (a folder the app can't write to is said so), and `update/staged.json`: from, to, the new
   exe's path and SHA256.

The swap runs at the next start, in the old exe, before the database opens:

1. Drop the staged update if it was staged by another version, or the new exe's hash changed.
2. Copy the database with `VACUUM INTO` (`store.CopyTo`) to `update/grimoire.db.before-<to>`.
3. Remove a report an update before left (`update/started`); write the journal
   `update/applying.json`, which says this exe takes a hand-back (`hand_back`, below); then
   rename the running exe `<exe>.old` and the new one into its place.
4. Let the data folder's lock go and start the new exe with this launch's arguments and
   `MODELGRIMOIRE_UPDATE_REPORT` naming `update/started`, its output this process's own files.
5. The new exe says in Activity that it was updated once it serves, then writes `started <to>`
   there (one stopped between the two is put back with the database, the entry with it); the
   old process sees it and ends. It removes `<exe>.old` at its first start of its own.
6. When the new exe ends first, or hasn't reported in two minutes, or the old one is stopped
   meanwhile, the old one stops it. One that reported in the moment before stays, its journal
   gone: one whose two minutes ran out is left running, or started again (`Relaunch`) when its
   report came as it was stopped. Otherwise the old one writes the copy over the database (its
   WAL and SHM removed) first, then keeps a copy of the new exe as `<exe>.broken` and renames
   itself over it (an exe is in its place at every moment), removes the journal last, takes the
   lock again and carries on starting, saying in Activity why. Both copies are streamed. Until
   it is back in its place, a start is the new exe's, which finds the journal and hands back
   again (below): a rollback stopped or failed part way is finished, never left with the
   database the new build migrated.

`applying.json` is the swap's journal: a start that finds it, other than the new exe's
own, finishes or undoes the swap before anything else. A new exe that had reported in (a report
naming the journal's version) stays; a rename not done is undone and the swap made again; with
both made, the journal is checked (below), and then a staged note left goes (it isn't an update
not installed); the exe running is the new one, unproven, started from `<exe>` itself, whose
file Windows won't let anything rename over while it runs. The journal says that a database
copy was taken and for which version, never where it is: the copy is read at
`update/grimoire.db.before-<to>`, the name built again from the data folder and that version,
and must be a plain file there, not a link (told through the handle it is read from). The
journal's `backup` is read as text and never handed to the
system: its folder counts for nothing, as the data folder may be reached by another path than
when the swap was made (a portable folder renamed, a drive under another letter), and its last
part must be the copy's name. A journal whose version isn't one, or whose `backup` has any
other name, isn't a swap's: it is removed with a line in the log, and that start changes
nothing else: the database, both exes and a staged note stay as they are, and `<exe>.old` goes
at a later start with no journal. A staged note that names the running version, its exe
(`<exe>.new`) gone, is the note of the swap that put this build in place: a start removes it
without a word, where any other note with no exe is an update dropped, said in Activity.
Otherwise the new exe hands back:

1. The new exe writes the copy's path as built here into the journal's `backup`, where the
   journal holds another (the journal's own atomic write): the old exe of a release up to
   v0.13.5 opens the copy at the path the journal holds, as written. Then it puts the copy
   back itself, as step 6 does (the database's WAL and SHM removed first, the copy written
   beside the database and renamed over it, so the database is whole at every moment): the lock
   is its own and nothing has opened the database, and the old exe of a release up to v0.13.5
   looks at the library before it puts the copy back, and stops on one the new build migrated.
   The copy stays in `update/`, the journal and both exes as they are. If either write fails,
   the start fails and nothing is handed back. It stops as closing it does, its lock let go,
   then starts `<exe>.old` with this launch's arguments and `MODELGRIMOIRE_UPDATE_HAND_BACK`
   (`HandBack`), and ends.
2. The old exe takes the data folder's lock (a launch's wait, `handOff`), and runs from
   `<exe>.old` with `<exe>` as its path (`HandedBack`). A database a new build migrated
   stops any other start of this exe ([Start](#start-and-stop), step 2): this one looks only
   after the swap. It finishes the swap as the journal says: the rollback of step 6, which
   writes the same copy over the database once more, its rename tried again for up to five
   seconds while Windows lets go of the new exe's file. It writes what it did to
   `update/result.json`, and ends.
3. Once it has stopped, the exe in its place, the old build, starts again (`Relaunch`), says in
   Activity what `result.json` holds, once, and carries on as it was.

A hand-back stopped or failed part way leaves the journal, so the next start finishes it: the new
exe still in place puts the copy back from the start and hands back again, whether it was
stopped before the WAL went, with the copy half written beside the database (the database
itself as it was), or once the copy was in. A journal without `hand_back` was written by v0.9.0 or
v0.9.1, which can't take one: the new exe stays, and the database as it is, its copy left in
`update/`, with a line in the log; a build from the baseline on refuses that database (schema 14
at most) as it opens it, naming v0.12.6, so the old exe left as `<exe>.old` does the person no
good until then. It reports in once it serves, as if the swap had started it,
which says in Activity that it was updated and removes the journal; until then each start keeps
it the same way. A journal whose copy isn't a plain file at its name (gone, a link, a folder)
leaves no way back either, and an old exe handed back to would fail at every start: the new exe
looks before it hands back, and stays the same way, with the database as it is, saying in the
log and in Activity that the old version wasn't restored. `<exe>.old` goes only at a start with
no journal: once the new exe has started.
A build that doesn't update itself (`ByHand`, every system but Windows) removes nothing beside
its program at start: a `<program>.old` there is the person's.

Install and restart stops the app as closing it does, then starts the exe again (`Relaunch`),
which swaps it in. Only `selfupdate` and `desktop` start processes.

## Adding things

- **A service**: a package under `source/` that implements `source.Service`, registered in
  `app`; its link forms in `source.ParseRef`; tests against `testserver` with recorded
  answers, the service pointed at the test server's origin (a service that knows its own host
  is a `source.Owner`, so the registry gives it that origin's links); its hosts in
  [security.md](security.md). Its name is written in two tables and nowhere else: a line of
  `polite`'s `services` (id, name, limit; the pacer, the "slow down" message and `Hosts()` are
  built from it, in its order) and a line of `SERVICES` in the page's `core/format.js` (id,
  name, site; every place that names a service asks `serviceName`). One that takes a token
  also gets a line in `app`'s `envNames`, keyed by its `source` constant: the secrets store's
  `Names()` are that table's, and the accounts the API lists and accepts are `Names()`.
  `query` names the services itself, as it imports nothing.
- **A kind of model**: a constant in `layout` and one row of its `kinds` table (the constant, its
  label, its folder in each profile), at its place in the order: the folders of a profile, the
  order and the labels are all read from that table, and a test fails on a constant without a
  row. Its row in the table of [spec.md § 6 "Layouts"](spec.md#6-the-library) and its text in
  `TestKindsFoldersAndLabelsArePinned`. A profile is a column.
- **A setting**: a field, its default, its validation, a line in [spec.md § 11](spec.md#11-settings).
- **A table or column**: a new migration, the owning package's methods, a test that runs every
  migration from empty.
  A column of `models` that the scan reads or a read of a file writes is one line in
  `library`'s `knownCols` or `valueCols` (the column beside its field; the SQL and the
  arguments are built from the table), its field, and its text in `TestModelColumnsSQL` and
  `TestModelColumnsRoundTrip`. What a list answers is still `modelColumns` and `targets()`,
  which must agree in order, and `detail.go`'s columns after them.
- **A Tidy up list**: a type that implements `tend`'s `list` (its kind, its reasons, whether its
  items are models), added to the one slice in `tend.New`; `Tend.List` checks a reason against
  it. A list of models is kept off by id, so a new migration adds its kind to the
  `tend_kept_model_gone` trigger (a test in `tend` fails until one does) and it joins
  `OF_MODELS` in `web/static/js/places/tidy/words.js`; every list gets its label, reasons and
  fixes in that file (`LISTS`, `REASONS`, `FIXES`, `PLANNED` for one that is picked and planned),
  and its part of spec § 7.
- **An API route**: one line in the route table in `server`, the handler, a test; a new event
  or convention goes in [api.md](api.md).
- **A UI action**: an action in the registry (id, title, when, menus, search, run); the menus,
  the selection bar and Search pick it up.
