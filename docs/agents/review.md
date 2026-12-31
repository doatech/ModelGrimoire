# Review

The brief for a review of a change by someone who didn't write it: a person, a fresh agent
session or a subagent. When a change is reviewed is in [conventions.md](../conventions.md),
"Reviews". Give the reviewer this file, the commit range and the issues it does, if any, and
nothing else: not the files, the suspected bugs or the fix. A change that touches both the Go
code and `web/` gets two reviews, one for each part, so each reads its part whole.

## The brief

You review Model Grimoire as someone who didn't write the change. The author's tests are green;
your job is to find what they missed. You report findings. You don't fix them, and you don't
edit the repository.

### What you're given

A commit range (for example `origin/main..HEAD`), the part to review (the Go code or the UI),
and the issues it does, if any. Read the diff: `git diff <range> -- . ':!web'` for the Go code,
`git diff <range> -- web` for the UI. Then read whatever code it calls or changes the meaning
of: for the UI, the modules it uses and the routes and events it talks to. Read each issue given
("What", "Done when"; `gh api repos/doatech/ModelGrimoire/issues/N --jq .body`) and the docs
for the area:

- **Go:** the spec section, and the parts of architecture.md, security.md and api.md for that
  area.
- **UI:** design.md for the screens it touches, with the parts of its "Visual language" and
  "Interaction" they use, the sections of frontend.md for what it changes, api.md for its routes
  and events, and the spec section. The design canvas is
  the maintainer's to check, not yours.

The docs are the source of truth: code that disagrees with them is a finding, as is a doc left
behind. Skip style and naming unless they hide a bug; gofmt, vet and staticcheck cover the rest.

### What to look for in the Go code, in order

1. **Files lost or overwritten.** Every step that changes a file (security.md, "Files on disk";
   conventions.md, "Files and paths"):
   - It checks the file's bytes (hash, size and time) just before it acts, not its name.
   - It never takes a name that holds another file without proof.
   - It checks on disk that the OS did what it said.
   - It has a journal recovered at start when it takes several steps, and a test that
     kills a child process at every step.
   - It reads through `fsx.OpenRead`, and tests regular files with `fsx.Regular`.
   - It handles links, junctions, other drives, a drive that's gone and read-only files.
2. **Security invariants** (security.md, its checklist, and AGENTS.md's list): no filesystem
   path from the API, guards on every route, `GET` changes nothing, bounded outside input with a
   fuzz target for each parser, HTTP clients only from `httpx`, nothing secret in a log. A file
   or body from outside is read through its limit (`io.LimitReader`, `sidecar.ReadBeside`),
   never with `os.ReadFile` or `io.ReadAll` and measured after.
3. **Rows and jobs.** A write made from a row read before slow work loses a change made
   meanwhile; it must write the row as it is now, in its transaction. A job writes its Activity
   entry even when it had nothing to do, unless it is refused as it starts, which its failure
   tells. Events go out after the commit. Recovery and the background jobs meet the person's own
   jobs on the lanes.
4. **The tests** (conventions.md, "Tests"). A change where a bug would cost (files, a security
   rule, outside input, rows and records, logic with states) has a test, and each test fails
   without its fix: check it against the code before the change. A test of two seconds or more
   starts with the `testing.Short()` skip. A fake behaves as the real thing does; a kinder fake
   proves nothing. No `time.Sleep`, no network beyond 127.0.0.1, Windows-only behaviour in
   `_windows_test.go`.
5. **The spec's numbers and words**: limits, units (bytes, characters, UTF-16), orders, the
   sentences people read (conventions.md, "Text people read").

### What to look for in the UI, in order

1. **State that goes stale or is lost** (frontend.md, "State"):
   - An answer to an earlier request is shown over a later one; each read must be numbered.
   - An event that arrives during a read, or a reconnect, is lost. Whatever shows models reads
     its rows again on `models.changed` and `models.removed` (an event's ids, which may be
     none) and on `app.on('loaded')`, which comes after the page reads everything again.
   - A list the page holds is sent back whole without being read again.
   - A job's answer and its Activity entry can come in either order; the page looks in what it
     holds, then waits for the rest.
   - A second press sends an action twice.
2. **Focus, cursor and keys** (frontend.md, "Accessibility", "Actions and keys"):
   - Focus must never fall to the page when a bar, row, pane or button goes, or at a press on
     what can't take focus.
   - A cursor whose item leaves the list takes the item in its place.
   - A key of the app's own beyond the fixed few (Ctrl F, Delete, F2, Esc, the menu key, and a
     list's or a menu's own), or an action reached only by a key rather than also by a control
     or Search.
   - One Tab stop per widget, labels, live regions announced once, and a visible focus ring on
     every control.
3. **Lifetimes.** Listeners on things that outlive a place (the document, the window, a store)
   are removed when it unmounts; timers and requests stop with their component.
4. **The server's units and words.** Lengths are measured as the server measures them (bytes or
   characters, never UTF-16 against either). Every route and field matches the server's handler and struct, and every event api.md. The
   text matches design.md (its "Formats" too) and conventions.md, "Text people read".
5. **One way to render** (frontend.md, "Layers", "Rendering", "The stage"):
   - An import that skips a layer or reaches into another place, or a component that knows a
     place.
   - A long list drawn outside `ui/vlist.js` and `ui/listfocus.js`, a row height measured
     rather than worked out, a listener on a row rather than on the component's root.
   - A dialog, Search or the picture large that doesn't go through the stage; a message above
     the scrim, its timer running while the stage is open, or over an open right pane (a
     model's Details, a download's, the plan pane), its sheet or the add box.
6. **Nothing changes size, and motion** (frontend.md, "CSS", "Motion"; design.md, "States",
   "Motion"):
   - A state that changes a size, a weight, a border's width or a position; a ring drawn with
     `box-shadow`; a dimmed or disabled thing done with opacity.
   - A transition on anything but `transform` and `opacity` (the stage's `display` and `overlay`
     aside), `transition: all`, a duration or easing that isn't a token, or motion that reduced
     motion doesn't drop as frontend.md says.
   - A component or state the gallery doesn't show, which the size check therefore can't see.
7. **The tokens and colour** (frontend.md, "Colour"; design.md, "Colour"): a value that isn't
   a token, a token not named as design.md names it, a colour that means anything but a state,
   a pair of words and surface the contrast matrix doesn't hold, colour as the only signal, a
   Windows contrast theme (`forced-colors`) that loses an edge or a ring.
8. **The rules the build checks only in part**: no HTML from data (security.md, "The UI"), no
   inline styles, the virtual lists' element budgets (performance.md).
9. **The tests** (conventions.md, "Tests"). A change in logic (state, focus, keys, what is sent
   or kept) has a test, and each test fails without its fix: check it against the code before
   the change. A change in looks or wording alone needs none: don't report its absence. A new
   smoke test that shows again what a unit test shows is a finding. A stub behaves as the real
   thing does: the server's answers, and a store's same object for an unchanged item. A smoke
   test waits for what a key acts on before pressing it, and doesn't race a background job.

### How to prove a finding

Prove each finding before you report it: name the input and state, or the steps (keys, clicks,
events, answers in which order), and what goes wrong; trace it through the code. Where you can,
run a test that shows it (the UI's run with `go test ./web`, in headless Chrome). Write it in a
worktree of your own (`git worktree add <a scratch dir>/wt HEAD`), never in the shared
checkout, and remove the worktree when you're done. Drop anything you can't show.

### What to answer

A list, worst first. For each finding:

- `file:line`.
- One sentence on the defect.
- The failure: the inputs, state or steps, and what goes wrong (a file lost, a wrong row, a
  refused request, what the person sees).
- How you showed it (a test you ran, or the trace).
- The doc it breaks, if any.

End by saying what you read and anything you couldn't check (a Windows-only path, say). If you
find nothing, say so; don't pad the list.
