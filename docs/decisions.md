# Decisions

The founding choices: why the project is built this way, and what was turned down. One goes here
only when it sets limits on everything after it and someone could ask, years on, why it wasn't
made the other way. The reason for anything smaller is a sentence in the doc that owns it, or in
its commit.

The project was built in a private repository before v1.0.0, and this one starts at that version. A
number such as #112 in a comment in the code or a workflow names an issue there, not here, and an
earlier version (v0.12.6, say) was released there.

## The stack

### Go, one binary

**Why**: one static exe with no runtime, fast start, good concurrency, a strong standard library
(HTTP, TLS, JSON, hashing, `os.Root`, `slog`), easy cross-compiling to Windows.
**Not**: Python (bundled runtime, slow start, big download); Rust (slower to write for one
person, no gain we need); Electron (hundreds of MB).

### A local server plus a WebView2 window

**Why**: the UI is ordinary HTML/CSS/JS, easy to build and test in any browser; WebView2 is part
of Windows 10 and 11, so the exe stays small.
**Cost**: a local server must defend itself; see the per-launch token below and
[security.md](security.md).
**Not**: a native toolkit (slow to build a dense, polished UI); Wails (another framework to
track); bundling a browser.

### No frontend framework and no build step

**Why**: browsers have modules, custom properties and streams; the UI is one app of a few
screens; no toolchain to rot; files are embedded as written.
**Cost**: we write a small core (element helper, stores, virtual list) ourselves.
**Not**: React, Vue, Svelte, Lit with a bundler.

### SQLite through `modernc.org/sqlite`

**Why**: transactions, indexes and migrations for the queue, the library cache and history; one
file; pure Go keeps cgo out.
**Cost**: about 5 MB more exe; a little slower than C SQLite, inside the budgets.
**Not**: cgo `mattn/go-sqlite3` (breaks cross-compiling); bbolt or JSON files (queries and
indexes by hand).

### Standard library first; our own speed limiter

**Why**: every module is code we didn't write and must keep updating, so one goes in only for
what the standard library can't do: SQLite and Win32 calls (`golang.org/x/sys`; `syscall` is
frozen). `internal/archtest` holds the list and fails on any other import. The speed limit is a
small token bucket in `transfer`: a budget shared fairly across connections, limits that change
mid-download, and the timed window.
**Not**: `golang.org/x/time/rate` (a module for about 50 lines, covering half of it).

### Our own WebView2 binding and loader

**Why**: the window needs WebView2 events and settings (navigation, new windows, downloads,
permissions, keys, autofill) that `github.com/jchv/go-webview2` only partly exposes. Ours calls
COM methods by slot over `golang.org/x/sys` and the entry point in the runtime's
`EmbeddedBrowserWebView.dll` that every loader calls, kept stable for old loaders.
**Cost**: about 1,000 lines of COM and Win32. The entry point is undocumented: if it changed, the
window would fail and the app open the browser instead. Windows CI opens the real window.
**Not**: `go-webview2` (partial, and a second module loading `WebView2Loader.dll` from memory:
unsafe code and a sourceless binary); shipping Microsoft's loader DLL, extracted into the data
folder at start (a sourceless binary in a GPL exe, written where other users may write).

### Safetensors headers are read by our own JSON scanner

**Why**: classifying a file has 5 ms (performance.md), and an SDXL header (375 KB of JSON) takes
`encoding/json` longer; `encoding/json/v2` is behind `GOEXPERIMENT=jsonv2` in Go 1.27. The JSON
is narrow, so a one-pass scanner of about 250 lines fits the budget and allocates only what it
keeps, bounding a hostile header to its bytes.
**Cost**: a JSON reader of our own to keep right; it is fuzzed with the header readers.
**Not**: `encoding/json` (too slow); `json.Decoder.Token` (slower still); a JSON module (a
dependency for one parser).

### HTTP/1.1 for file bytes

**Why**: parallel ranged connections help only as separate TCP streams; over HTTP/2 Go
multiplexes them into one connection, so 16 "connections" share one TCP window.
**Not**: HTTP/2 everywhere (fine for API calls, which keep it).

### Jobs aren't resumed after a restart

**Why**: a job is a function in memory, and the services that start jobs start them again (a
scan, scheduled update checks); one left running by a crash is marked interrupted. Downloads must
carry on, so they are the queue's, in their own table.
**Not**: a persistent job queue (saved arguments and a registry per job kind, for cheap work).

## Scope

### GPL-3.0-or-later, a CLA, and a reserved name

**Why**: the app stays free and its forks stay open; a CLA keeps a paid edition possible, and
says so; "Model Grimoire" and the logo are not licensed, so forks rename.
**How**: `CLA.md`, a page in our own words: the contributor keeps their copyright and grants
doatech a licence to use and sublicense the contribution under any licence, and one for their
patents in it; doatech promises that it always stays available under the GPL too. They sign it by
keeping its line, ticked, in the pull request's description (the template has it); the CLA
workflow fails any pull request but the owner's and Dependabot's without it. No outside app or
bot, and no signatures kept anywhere but the pull requests.
**Not**: MIT (allows closed forks of our work). A DCO (it certifies the right to contribute
under the project's licence only, so relicensing would need every contributor again). A CLA
service or bot (an outside app with write access, for what a line in the description does).

### A window on Windows only; a Linux build without one

**Why**: Windows is where most people are (ComfyUI portable, Forge, Stability Matrix). Many
also run ComfyUI on a Linux GPU server, where the app's server and UI already ran for
development: a Linux build reached in a browser, over the person's own SSH tunnel, serves them
without a second window to keep.
**Not**: a window on Linux or macOS (doubles the desktop work); a server listening beyond
loopback for it (the tunnel keeps the local guards as they are); the Linux build updating
itself (an update is the Windows zip).

### No telemetry

**Why**: what someone downloads is private. Diagnostics are copied by hand when someone wants
help.

### v1.0.0 is the first public release

**Why**: the app is built and in daily use, and people using it help more now than after every
check is ticked. What hasn't been proved yet is listed in [roadmap.md](roadmap.md), in the open.
**Not**: a public 0.x first (a second launch to explain, for the same app); staying private until
the list is done (an update through GitHub can be proved only from a public repository).
**Cost**: v1.0.0 goes out before those checks.

## The interface

### Dark only

**Why**: the app is a quiet tool beside image work, used for long stretches among pictures; one
theme is one value for every token, measured once for contrast (design.md, "Colour"), and one
set of screens to draw, build and check at 1440 × 900. The window's title bar is Windows' own in
its dark colours.
**Not**: a light theme beside it, following the system or chosen in Settings (every colour twice,
every contrast pair and screenshot twice, and a setting most people never change).
**Cost**: someone who wants a light app doesn't get one; Windows' contrast themes still replace
every colour (design.md, "Contrast themes").

### No key system of the app's own

**Why**: the people who use it work with the pointer and know Windows' keys without being told:
Tab, Enter, Space, Esc, the arrows in lists and menus, Delete, F2, Ctrl F, and pasting a link.
Those reach everything (design.md, "Interaction"); keys of the app's own would need teaching,
showing and keeping clear of each other.
**Not**: a command palette, single-letter keys and j/k in lists, key caps beside commands, a
sheet of shortcuts, keys the person can change (all of them needing a key map, a settings
section and a way to show the keys everywhere they act).
**Cost**: no shortcut for an action beyond those keys; Search (Ctrl F) finds the actions
instead.

## Security and files

### A per-launch token, delivered outside HTTP

**Why**: loopback is open to every user and program on the PC. A token on every API call, handed
to the page in the URL fragment by the app (never served by the server), limits the API to the
window or browser the app opened.
**Not**: Host and Origin checks alone (stop web pages, not other users); a cookie (anyone who
loads the page gets it); a login (needless for a personal app).

### Follow the person's links; keep API paths inside their root

**Why**: many people keep models on other drives through junctions or symbolic links inside
ComfyUI's `models` folder, which `os.Root` would refuse. Planted links need a program running as
the person, out of scope, and so are links other users plant in a library folder in a shared
place. API paths are checked lexically by `safepath` and can't climb out of their root.
**Not**: `os.Root` for library roots. It is used for trees we own entirely (the data folder's
caches).

### Tokens encrypted with DPAPI

**Why**: a portable folder gets copied and shared; tokens encrypted for the Windows user are
useless elsewhere, and no password is asked for.
**Not**: plain JSON (leaks with the folder); Windows Credential Manager (tied to the PC, not the
folder, and harder to clear with it).

### Releases signed with Ed25519

**Why**: a hash only proves a file wasn't damaged; a signature from a key kept elsewhere proves
who made it. The public key is in the exe, so self-update needn't trust the download host.
**Not**: hash only; Authenticode (costly, and about SmartScreen, not update trust). Without it,
SmartScreen warns on each release's first download until the person chooses More info › Run
anyway; an update the app fetches itself has no mark of the web, so never meets the warning.

### Deletes go to the Recycle Bin

**Why**: model files are big and slow to get again; a mistake should be undoable from Windows
itself.

### Nothing is written to the registry, so `modelgrimoire://` isn't registered

**Why**: deleting the exe and its data folder removes the app. The scheme would write
`HKCU\Software\Classes\modelgrimoire` with one exe's path, stale when it moves, for web-page
links no service offers; the person pastes a link anywhere in the window, which opens the add
box with it.
**Cost**: a web page can't hand a link over in one click.
**Kept**: a pasted `modelgrimoire://add?url=…` is read as the link it carries, and a launch with
one as its argument hands it to the running app, so a scheme registered by hand works.
**Not**: an opt-in setting that registers it.

### Library folders on ReFS or a Dev Drive aren't supported

**Why**: a file id is the volume serial and the 64-bit file index, unique on NTFS; ReFS (a Dev
Drive's) has 128-bit ids, and its 64-bit index can repeat. Libraries stay on NTFS
(spec § 6).
**Not**: the 128-bit id (`GetFileInformationByHandleEx` with `FileIdInfo`) in `file_key` (changes
every stored key, for file systems the app isn't meant for).
**Cost**: on a Dev Drive, two files sharing an index are taken for hard links of one, so Space
lists them as linked and says a delete frees nothing.
