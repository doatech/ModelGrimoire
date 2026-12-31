# Performance

How fast Model Grimoire must be, how we know, and the rules that keep it there. A change that
moves a number below its budget is a bug.

## Budgets

Measured on the reference PC: Windows 11, a 6-core CPU with SHA extensions (AMD Ryzen 3000 or
later, Intel 11th generation or later; Go's SHA256 uses them), NVMe SSD, 16 GB of memory,
1 Gbit/s connection. It is a class of PC rather than one we have: until one is measured on, the
runners' numbers below are the ones of record.
"Large library" means 20,000 models across 3 roots; we also check that 50,000 still works.

| Area | Budget | Linux runner | Windows runner |
|---|---|---|---|
| Start, process to server listening | ≤ 150 ms | 55 ms | 508 ms |
| Start, process to the library painted (large library, warm) | ≤ 1 s | 1.70 s | 2.85 s |
| Library query: any filter and sort, first 200 rows (large library) | ≤ 50 ms on the server | 36 ms (`is:duplicate`); 43 ms over the generated library | 39 ms; 57 ms (`prec:q4_k_m`) |
| Scrolling the Library's list | 60 frames per second; ≤ 80 row elements in the page | 60 a second in five runs of six, 57 in one; 34 rows | 60 a second; 33 rows |
| Typing in Filter or in Search | results within 100 ms of the last key | 33–138 ms; 67–173 ms | 82–143 ms; 132–161 ms |
| Rescan, large library, nothing changed (warm) | ≤ 2 s | 0.22–0.34 s | 0.44 s |
| Rescan, large library, nothing changed (cold, after a reboot) | ≤ 15 s | not measured: a runner can't reboot | not measured |
| Reading a header to classify a new file | ≤ 5 ms per file | 2.3 ms | 2.6 ms |
| Finding ComfyUI and Forge installs (no walk; several drives) | ≤ 200 ms | 14 ms | 27 ms |
| Reading the output folders, 20,000 pictures, first time (a background disk job) | ≤ 1 ms a picture | 0.08 ms | 0.96 ms |
| Reading the output folders again, nothing changed | ≤ 2 s | 0.25 s | 0.24 s |
| One download, 16 connections, from Hugging Face's CDN | fills 1 Gbit/s (≥ 110 MB/s) | 193 MB/s (204 MB/s two at once) | 49 MB/s (143 MB/s two at once) |
| CPU for transfer at 100 MB/s, not counting hashing | ≤ 15 % of one core | 7.7 % | 12.2 % |
| SHA256 of a file (hashing keeps up with the transfer) | ≥ 500 MB/s | 1,413 MB/s | 1,193 MB/s |
| API reads that don't touch the network, 99th percentile | ≤ 50 ms | 40 ms | 52 ms |
| A one-row write behind a burst (the uses of 50,000 models, each changed) | ≤ 50 ms, the API's | 7–18 ms | 0.37–3.1 s: the runner's disk |
| From an event on the server to the page | ≤ 100 ms | within CI's 1 s check; logged by `TestActivity`, not read from a runner yet | within CI's 1 s check; logged, not read yet |
| Memory of our process, idle with a large library | ≤ 70 MB | 53 MB (69 MB at 50,000) | 54 MB |
| Memory, two downloads and a scan running | ≤ 200 MB | 60 MB for two downloads alone | 63 MB for two downloads alone |
| Database size | ≤ 10 KB per model on average | 1.1 KB | 1.1 KB |
| `ModelGrimoire.exe` | ≤ 25 MB; the zip ≤ 10 MB | 18.0 MB; 8.0 MB | 18.0 MB; 8.0 MB |

The two right-hand columns are **CI runners, not the reference PC**: the Budgets workflow's run of
2026-11-09, with the release build, on GitHub's `ubuntu-latest` (AMD EPYC 7763, 2 vCPUs, 7 GB) and
`windows-latest` (the same CPU, 1 core with 2 threads, 8 GB). No budget is changed for a miss:
those bound by the CPU of a runner with a third or a sixth of the reference PC's cores are left to
the reference PC; on Windows, a write waiting behind a burst is the runner's disk (below), and a
single download's 49 MB/s is the network, not our CPU. A second run the same day moved the runners'
numbers both ways, which is why they are no measure of the reference PC. The two downloads ran
through the transfer alone, not the app with a scan. The cold rescan can't be measured on a runner;
the event-to-page budget is held by CI's UI test to its gross 1 s; Activity's test (`TestActivity`)
logs a job and an entry reaching its list (8 to 14 ms in a cloud session, not a runner).

Scrolling and typing are the runs of 2026-11-13, the app's test alone, three times a run.
The Windows runner scrolls at 60 a second with no frame over 16.8 ms, and its Search takes
about 150 ms. The Linux runner tells less: on the same CPU it scrolls at 57–60 a second and the
Search takes 91–173 ms, 67–70 on a faster one it was given once; with two cores shared with the
app and the test, its runs differ by more than a change does. The page's own cost is measured
by its profile ("Measuring"): scrolling a screen a frame at 1440×900 costs 1.9 s of the main
thread.

WebView2 runs in its own processes and isn't counted; we keep its share down by keeping the DOM
small.

## Rules

### Disk

- **Read only what changed.** A scan compares size and modified time from the directory listing
  with the database and opens only new or changed files, and a model with a duplicate for its
  file id (an open, no read); so does the read of the output
  folders, which reads a picture's text chunks and EXIF by their lengths and never its pixels.
  What each picture names is kept, so matching it again after a scan reads no picture.
- **A read lists a folder once.** A flat `loras/` may hold 10,000 files, 10 ms a listing. Each
  of a model's page's reads (a model, its files, its pictures, one picture) lists the model's
  folder at most once and hands the listing on; a sample picture is served without one, and the
  Versions tab's number is counted, not read.
- **Read headers, not files.** Classification reads the first MiB, more only if the header needs
  it. Fingerprints read 5 × 64 KB. A full hash happens only when needed, one file at a time.
- **One disk job at a time.** Hashing, copying and walking compete for the same disk; doing them
  one after another is faster than together, and keeps the PC usable. Network jobs run in their
  own lane beside it (see [architecture.md](architecture.md#library-and-jobs)). Disk jobs run at
  Windows background priority.
- **Big sequential writes.** Transfers write 1 MiB at a time with `WriteAt`; files are allocated
  sparse up front so the file system never fills a gap with zeros.
- **Fsync on a schedule, not per write.** A transfer syncs every 5 seconds before writing its
  resume file. Settings and records sync once per save. The database syncs in its checkpoints,
  at most every 100 ms after writes, which no write waits for.
- **No hashing twice.** A SHA256 is stored with the size and modified time it was computed for,
  and reused until either changes. A Tidy up step that removes a duplicate, by a hard link or a
  delete, is the exception: it reads both files again as its proof (spec § 7), the copy a plan's
  deletes leave once for them all, so it costs what hashing both costs.

### Network

- **HTTP/1.1 for file bytes,** so each connection is its own TCP stream and parallelism is real.
- **Connections fit the disk and the file**: 16 on an SSD, 2 on a spinning disk, never more than
  there are chunks. Slow connections are dropped and their chunk split, so one slow edge server
  doesn't hold the file back.
- **Keep-alive** is on; idle connections are reused within a host.
- **Pace API calls** (`polite`), and batch them where the service allows (Civitai update checks
  in 100s).

### Database

- **Search's model names are the exception**: matching by initials can't be asked of an
  index, so the library keeps every model's name ready to match in memory, reads it whole once
  and then only the models a write changed, and keeps the best 50 as it matches rather than
  sorting every hit. A name is kept once, lower-cased, with its word starts in two bytes each:
  2 MB at 20,000 models (`TestSearchBudget` logs it), where a slice of runes, the starts as
  ints and the name again took 4 MB.
- **Ask the database, don't loop over it.** Filters, sorts and counts are SQL with indexes; no
  query per row (no N+1). The query language compiles to one statement. A list of names is one
  query (`IN (SELECT value FROM json_each(?))`), not one per name, and a `LIMIT` on it would
  be shared by every name: it has none, as it finds at most the library.
- **Check the plan.** No index leads with a column nearly every row shares. Almost every model
  is present, and with `models_state_kind_base` the planner took the state index for any
  `state = 'present'`, after `ANALYZE` too, turning a read of the library into a lookup per
  row. Kind and base lead `models_kind_base`, and the present models'
  sizes by kind and base are one covering partial index (`models_present_kind_base`), which
  storage usage reads without a row; by folder it goes through `models_present_dir`,
  which holds only the present models (each row is read for its virtual `dir`).
  A lookup that must
  go by an index has a test of its `EXPLAIN QUERY PLAN` (`TestModelsNamedUsesItsIndexes`,
  `TestTheTreeUsesItsIndex`, `TestThePlansUseTheIndexes`,
  `TestTheSpaceByKindIsSummedFromAnIndex`, and `TestTheListsUseTheirIndexes` for the queue,
  history and a model's downloads, which deleting a model sets to none).
- **Write in batches.** A scan writes its changes in transactions of up to 500 rows, fewer while
  the headers they keep (kohya's tags, a picture) hold 32 MB, each changed row read again inside
  the transaction (one indexed read) and merged again only when it changed since the scan's
  read. A move or a delete, a model at a time, writes the same batches, and also once the
  oldest row has waited a second.
- **Write what changed, not what was worked out.** What is worked out again after every change
  (each model's uses, which pictures used which models) is compared in Go with the rows read
  from the read pool, and only the rows that differ are written, 500 to a transaction, each
  against the row as it is: with one writer, a whole table rewritten in one write holds up
  every note, mark and download behind it. Where the comparison itself costs, a hash of what
  was last written skips it when nothing changed (the pictures' uses, Space's list), as long as
  nothing else changes those rows: the pictures' uses also count the table's rows, since a
  model deleted takes its uses with it, and one added back can take its id.
- **Readers never wait for the writer** (WAL); writers queue on one connection, and none waits
  for a checkpoint: the WAL is copied into the database from a connection of its own, at most
  every 100 ms after writes. On CI's disk a checkpoint in a commit, 4 MB copied and two
  syncs, held a one-row write behind it for 0.4–0.7 s.
- **A burst is as fast as the disk lets it be, not paced to it.** Writing the uses of
  50,000 models, every one changed, appends 270 MB to the WAL in 100 batches (about 540 pages
  each). On the Windows runner's disk a commit of a few KB then waited 0.37–3.1 s, each time
  ending within 20 ms of a checkpoint's end; the checkpoints took 0.3–1.3 s, then 7 and 20 s as
  the WAL grew, and a read of every model took 1.1–18 s. On the runner's other drive (`D:`)
  that read took 40 ms but writes still waited 0.46–0.83 s. On the Linux runner the same
  checkpoints took 0.4–1 s too, and writes waited 7–18 ms: the wait is Windows holding a write
  while its disk catches up, not a lock of SQLite's (with checkpoints that don't sync a write
  still waited 370 ms; a checkpoint of one batch's 520 pages took 0.8–1 s, about 600 page writes
  a second).
  `TestSetUsesBudget` still fails its gross check on that runner; it is the reference PC's to
  measure.
- **Small page caches.** 8 MiB for the writer and 4 MiB for each of the four readers (the
  checkpoints' connection reads only the schema; a checkpoint copies past the cache), 24 MiB at
  most; the operating system's file cache holds the rest of a warm database.
- **Narrow rows.** Lists and searches read `models` only; a header summary and a service's
  description are in `model_details`, read one model at a time, and pictures (an embedded
  thumbnail, samples) are files in `cache/`, never in the database. Lists of downloads leave
  out what each kept of its service's answer, read only as it finishes and then cleared.
- **A statement prepared once for a batch's repeated writes** (the models' uses, the pictures'
  uses and the Space list, written row by row); `PRAGMA optimize` on close.
- **Pages, not whole tables.** List endpoints return windows of at most 1,000 rows plus a total.
- **Work out what is costly to answer before it is asked.** A read answers from what was worked
  out; it never loops over the library or over a list the person can make long. A list that
  depends on comparing models with each other (Tidy up's Space list) is worked out after the models
  change, at most every few seconds, into a table a read windows by an index, writing only the
  rows that changed; the views'
  counts, a count of the library for each view, are counted after it changes, at most every
  2 seconds, and kept in memory.
- **A list most of the library may be on is counted through a partial index.** Tidy up's
  Unidentified list may hold most models: they are counted and windowed through
  `models_unidentified` (the models no service is known for, by name), and only the few looked
  up or kept off it are read row by row. A list of few rows is read through its own partial
  index (Updates' `models_update`). Updates' `checkable`, how many models a check could ask
  about, is counted in `models_repo`'s index alone (every model from a service is in it) less
  the missing ones through `models_missing`, never by a walk over the models.

### Memory and CPU

- **Stream, don't slurp.** Bodies, files and JSON are read through limited readers and decoders.
- **Reuse buffers** in hot loops (`sync.Pool` for transfer buffers).
- **Bounded concurrency.** Worker counts come from settings or the disk; nothing starts a
  goroutine per file or per row.
- **No tuning without a measurement.** `GOGC` and `GOMEMLIMIT` stay at their defaults unless a
  profile shows a reason.

### Events and the UI

- **Throttle at the source.** A download publishes progress at most twice a second; a scan, a few
  times a second. The page batches what arrives into one render per animation frame.
- **Render only what's visible.** The Library's list and every long list are virtualised: only
  the rows in view, a few more and the focused one are in the page, and a row scrolled away is dropped
  ([frontend.md](frontend.md), "Rendering").
- **Change the DOM, don't rebuild it.** Updates touch the rows and parts that changed.
- **A small picture is kept at the size it is shown.** A row's and a tile's first picture comes
  as the file beside the model, which may be megabytes drawn 28 wide. The page decodes it once,
  keeps a copy that just covers the largest tile on this screen (240 × 320 times the device
  pixel ratio) and lets the file go, so those kept (the page's and 150 more) cost what is seen
  ([frontend.md](frontend.md), "Rendering"). The picture large and a model's page read the file
  itself.
- **Style is the page's cost, not script.** Scrolling a screen a frame, our script takes 1.3 ms a
  frame and the browser's style and layout the rest; the two rules that keep those small are in
  [frontend.md](frontend.md), "Performance".
- **Keep the main thread free.** No synchronous work over a few milliseconds in an event handler;
  big lists are sorted and filtered on the server.
- **Small, cacheable assets.** No framework; fonts are two variable WOFF2 files; nothing loads
  from the internet. Each file has an ETag of its bytes, so a load is answered 304 for
  each file the page has, rather than sent all of them again.

## Measuring

- **Benchmarks** (`go test -bench`) for the hot paths, added with the code they measure: header
  parsing (`BenchmarkClassifySDXL`), chunk claiming and splitting (`BenchmarkClaimAndSplit`),
  hashing (`BenchmarkSHA256`), a transfer from the local CDN (`BenchmarkTransfer`, our CPU per
  MB), finding installs (`BenchmarkInstalls`) and the local CDN itself (`BenchmarkServe`).
  Queries are measured by the budget tests below, over the synthetic library.
- **A synthetic library** (`internal/testlibrary`) makes 20,000 or 50,000 models with real
  headers in sparse files, as described in [architecture.md](architecture.md#testing). The
  budget tests run on it where `MG_BUDGETS` and `MG_LARGE` are set, as the Budgets workflow
  does when run by hand (`.github/workflows/budgets.yml`, on a Linux and a Windows runner,
  with the release build's exe and zip and the benchmarks; the first scans take minutes, too
  long for every push; its `run`, `packages` and `count` inputs measure a few again). Each test
  logs its numbers and fails only on a gross miss (ten times the budget), as a shared runner is
  no measure of the reference PC:
  - `internal/library` (`TestTheGeneratedLibraryBudget`): the first scan (per model, against
    the header budget), a rescan with nothing changed, every query example's rows checked
    against what the generator made, every key and sort's first 200 rows, grouped too, Search, the
    tree, the database's size per model; `TestFiftyThousandModelsBudget` checks 50,000 still
    works. `TestSetUsesBudget` sets the uses of about 7,000 models over 50,000, the first time
    and again with nothing changed, while a one-row write waits behind it: each write within
    the API's 50 ms (`MG_BUDGETS` alone: 2,858 over 20,000, with the disk's writes held to
    60 MB/s and 1,000 a second). `TestViewsBudget` (`MG_BUDGETS` alone) reads ten saved views
    over 20,000 models, within the API's 50 ms at the 99th percentile.
  - `web` (`TestTheAppBudget`): the real program, built with the release build's flags, over a
    data folder holding the scanned library: its size, start to listening, start to the library
    painted, scrolling the Library's list (frames and rows in the page, and the browser's own time
    styling and laying out, a frame; once as the rows are read and again with them read, where
    every frame draws a screen of rows), typing in Filter and in
    Search (from the keys to the screen, in headless Chrome), the API's 99th percentile over
    the reads the page makes, `GET /api/views` with ten saved views, and memory idle
    (resident; the working set on Windows).
  - `internal/transfer` (`TestCDNBudget`, where `MG_CDN_URL` names a Hugging Face resolve
    link, as the Budgets workflow sets): the file over 16 connections, alone and then two at
    once, hash checked: the speed, our CPU and the memory the runtime held.
  - `internal/tend` (`TestSpaceBudget`): Tidy up's counts, Space's and Unidentified's first windows
    and storage usage, each within the API's 50 ms (the Space list is read from what was
    worked out after the models changed; the time that takes is logged). `TestPlanBudget`
    makes a plan of 2,000 deletes over 20,000 models and applies it, which makes it again: each
    within a second. It does the same of 2,000 leftovers in one folder of 18,000 names, and runs
    it: a plan reads a folder once for all its leftovers there and a run once more for itself
    (and again after it waited for another job, or when the folder's modified time or size
    shows a change that wasn't the run's own: a look at the folder as a step asks about it,
    one just before the step takes its file and one after),
    so each is within a second and a step takes about a millisecond, not a listing of the
    folder. `TestKeepBudget` (`MG_BUDGETS` alone) keeps 10,000 of 50,000 models off
    Space in one request, one write and one event, within the API's 50 ms.
    `TestUnusedBudget` lists 50,000 models as Unused, as a library whose output folders are
    read may: after a mark, the work-out writes only the 2 rows that changed; while it runs, and
    while the first lists them all, no other write waits for it more than a batch and Tidy up's
    counts answer within the API's 50 ms, as do they and Unused's window at 40,000 after it.
  - `internal/export` (`TestRestoreBudget`): a file of 50,000 models restored into an empty
    library, every one missing and ticked to download: Apply, which makes the preview again,
    within twice the preview's time.
  - `internal/app` (`TestIdleMemoryBudget`): the app run in the test's process over 20,000
    and 50,000 generated models, scanned as it starts, measured idle once its jobs end: the live
    heap and the resident memory.
  - `internal/testlibrary` (`TestMakeBudget`): making both sizes, on Linux and Windows.
  - `internal/workflow` (`TestOutputFoldersBudget`): 20,000 pictures read the first time and
    again with nothing changed. `TestOutputUsesBudget` writes 100,000 picture uses of 5,000
    models over 50,000: the first time, again, again after a start, and with one picture in a
    hundred changed, while a one-row write waits behind it; each write within the API's 50 ms.
    `TestMatchingNamesBudget` (`MG_BUDGETS` alone) matches 5,000 names, in every form a
    picture names a model, against the 10,833 models they find: within a second.
- **A local CDN** (`internal/testserver`) serves large sparse files at full speed, with slow or
  failing connections on demand. It measures our own cost (CPU per MB, connections kept busy) in
  CI; it can't measure the network. The throughput budget is checked against a large file on
  Hugging Face's CDN (`TestCDNBudget`), by the Budgets workflow.
- **The page's profile** is `node scripts/profile.cjs <address>`, on the app run by
  hand over a large library (`MG_KEEP` names a folder the app's budget test leaves its library
  and data folder in): the Library painted as the page loads again, its list scrolled and
  wheeled, the pointer crossing it, the arrows in it, typing in Filter and in Search (with the
  time from the last key to its answer drawn), Delete's dialog, a model's page opened and left,
  its Details as a sheet, the rail's places, and two downloads and a scan as events put into the
  page's stream (with the time from an event to its words on the screen). Each says the frames
  kept and the main thread's time by the browser's counters (style, layout, script); `--trace`
  says which pass styled how many elements and what ran it. A change to a list, a row or `base.css` is measured with it
  before and after, each commit from its own worktree.
- **Profiles** come from the tests, as the app builds no profiler: `go test -cpuprofile`
  or `-memprofile` on a budget test profiles the code it measures, and `TestIdleMemoryBudget`
  holds the whole app idle for a heap profile, left running until the profile is written after
  the tests (the test says how).
- **When a change touched the scan, the queries, Tidy up or the transfer**, the budgets table is
  checked on the reference PC (until there is one, on the Budgets workflow's runners) and the
  results noted in the release notes. A pull request's CI measures nothing.
