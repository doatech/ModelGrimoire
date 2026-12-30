# Frontend

How the UI is built. What it looks like and does is in [design.md](design.md); the API it
talks to is in [api.md](api.md).

## Principles

- **No build step and no framework.** Plain HTML, CSS and ES modules, served as written and
  embedded in the exe. A browser's own features (modules, custom properties, `fetch` streams,
  `<dialog>`, popovers, `@starting-style`) are enough, and the code stays readable without
  tooling.
- **Built from the boards.** Every screen is made of design.md's Components, named as it names
  them, with values only from its "Visual language". A screen with no board of its own is built
  from the same components and design.md's words; a screen that needs a component design.md
  doesn't have waits for it to be drawn.
- **Dark only.** One value for each token, one tokens file, no theme to switch and nothing in
  the CSS that knows of one.
- **The server is the source of truth.** The page shows windows of server state and applies
  events to them. It never decides anything the server would have to trust.
- **One action set.** Every action is one entry in one registry; menus, the selection bar, the
  views' buttons and Search's actions all come from it.
- **One way to render.** One element helper, one virtual list, one row style, events delegated
  to a component's root.
- **Text, never HTML.** Data reaches the page with `textContent` and attribute values only.
- **Nothing changes size.** No state changes a size, a weight or a position, and only
  `transform`, `opacity` and a control's colours move. Both are checked in `go test`.

## Layers

The UI is four layers, each importing only the ones below it, over `core/`:

| Layer | JavaScript | CSS | Holds |
|---|---|---|---|
| core | `js/core/` | | no elements and no screens: the API, events, stores, actions, the fixed keys, formats |
| tokens | | `css/tokens.css` | every value design.md's "Visual language" names |
| components | `js/ui/` | `css/base.css`, `css/components/` | design.md's components, and the CSS of the frame's parts (the rail, the sidebar, the panel with its bar, tab row and right pane), each knowing nothing of a place |
| frame | `js/frame/` | (its parts are components) | the rail, the sidebar, the panel, routing, Search, messages, paste and drop |
| places | `js/places/<place>/` | `css/places/<place>.css` | the Library, a model's page, Downloads, Activity, Tidy up (`tidy`), Settings (with Restore and first run), and the add box. First run is shown instead of the frame, and its context's `only` limits the actions offered to its own |

- **JavaScript**: `core/` imports only `core/`; `ui/` imports `core/` and `ui/`; `frame/` those and
  `frame/`; a place those and its own folder, never another place. A place reaches another
  through an action (`app.run('add.open', …)`) or a route (`app.go('#/model/12')`), so the
  registry and the routes, not an import, join them. `main.js` and `js/test/` may import
  anything. A static check in `go test` reads every `import … from` and fails on one that
  breaks this.
- **CSS**: the cascade layers are `@layer reset, tokens, base, components, places, motion,
  contrast;`, declared once at the top of `tokens.css`, the first stylesheet. Each file sits
  wholly in its folder's layer (`css/components/*.css` in `components`, `css/places/*.css` in
  `places`); `motion` holds only what moves and the reduced-motion rule (Motion, below),
  `[hidden] { display: none }`, which must win over every component that sets `display`, and
  Inter's features on every element and tabular figures where numbers line up, which a
  component's `font` shorthand would otherwise reset; `contrast` holds only what a Windows contrast theme needs
  (`css/contrast.css`, below). A later layer may use an earlier one's classes and tokens, never
  the other way. No `!important`: the layers decide precedence. The static check fails a file
  outside its layer.
- **Tokens only.** Components, the frame and places use only tokens for colours, shadows,
  radii, sizes, fonts and durations. A colour literal anywhere but `tokens.css` fails the build;
  the others are held by review (the UI reviewer's checklist).
- **Words in one place.** Labels follow docs/ui-glossary.md; a place's words are in its own
  modules, never built from another place's.
- **A place keeps to its own folder.** Each place's JavaScript is `js/places/<place>/` and its
  CSS `css/places/<place>.css`, already linked from `index.html`, so work on one place never
  edits a shared file: what a place needs of the frame (its sidebar, its panel's bar and tabs,
  an action in Search) it gives through the place's contract (Rendering, "The frame"), and a
  component it needs, or a change to one, is a change to `ui/` and `css/components/` of its own.

## Layout of `web/static`

`index.html` is the frame's skeleton (no inline script or style); `gallery.html` and
`test.html` are served with `-dev` only. `css/` holds `tokens.css` (the layer order, then every
token: the only file with raw values), `base.css`, `components/` (one file per component, named
by its class, and the frame's parts), `places/` (one file per place), `motion.css` and
`contrast.css`. `js/` holds `main.js` (boot) and a folder per layer (`core/`, `ui/`, `frame/`,
`places/<place>/`), plus `test/` (unit tests, a fake API, a runner, and `gallery/`). Each module
opens with a comment that says what it holds and the doc section it builds.

## Boot

1. `main.js` reads `#token=…` from the address, keeps it in `sessionStorage`, and removes it from
   the address with `history.replaceState`, keeping a route written beside it
   (`#/settings&token=…`). With no token anywhere, it shows "Open Model Grimoire from its window"
   and stops; so it does, the frame hidden, when the event stream is refused its token (the app
   was started again, with a new one), whenever that is.
2. It opens the event stream, then loads the app info, settings, the library folders, the
   layout's kinds, the queue and the jobs, then the UI state, and only then shows the frame,
   which is `hidden` until then: at the route the address names (a link, or a reload), else the
   one ui-state kept, else All models; first run instead while there is no library folder.
   `app.go` goes into first run only then: its address, or Back to it, over a library shows the
   Library in its place, while its own steps go on once its folders are added. Then
   it asks for the link the app was started with (`POST /api/app/launch-link`), and again at
   each load after (a reconnect), for links handed over while the stream was away. While the
   stream is away for more than 3 s, a problem message says "Model Grimoire isn’t responding.
   Check that it’s still running."; it goes when the stream is back.
3. Places register their actions and render on demand when the person goes there.

## Colour

The app is dark only (design.md, "Colour").

- **Tokens** carry one value each, as design.md's tables do: a colour `#RRGGBB`, a wash
  `rgb(… / …)` of its colour at its share. `:root` is `color-scheme: dark`, so the browser's own
  parts (a field's caret, a native control) are dark too. Nothing else in the CSS names a
  colour.
- **No flash at start.** The window paints its caption in `--base` and its words in `--text`,
  and WebView2's background in `--base` until the page paints, with WebView2's preferred colour
  scheme set to dark; a Go test checks those values against `tokens.css`. A plain browser
  (`-browser`, `-no-gui`) shows its own ground only until the page's first paint.

## State

- **Stores** (`core/store.js`) hold what the page shows: `get()`, `set(next)`, `subscribe(fn)`.
  One store per concern (the list shown's window of rows, the selection, downloads, jobs,
  settings). Values are treated as immutable; a change makes a new value.
- **Loading and events** follow the sequence rule in [api.md](api.md#events): connect, buffer,
  load, then apply events newer than the load (`core/insync.js`). A load that fails is tried
  again after 1, 2, 5, 10, then every 30 seconds, so one failed read never stops the updates.
  Each store has one function that applies its events. Model events carry ids only: the list
  shown refetches its rows or its window, never deciding membership or order itself
  ([api.md](api.md#events), "Models in a list"). The rows shown are read at once; Tidy up's
  counts, the sidebar's kinds and the folders' tree are read again at most once a second each
  (`throttle`, `core/schedule.js`), so over 20,000 models a burst of events doesn't take the CPU
  and the database's connections from the rows. The views' counts are never read again for a change: the
  server counts them and sends them in `views.counted`. An action's answer carries its sequence
  too: a store that keeps the newest sequence it applied per item ignores an answer read before
  an event it has already applied (a Stop answered after the job's end), or keeps what that
  event carried (a view's count from `views.counted`, over the older one in a rename's answer:
  `createViewCounts`).
- **A store the frame reads is made with the app** (`createApp`, `frame/app.js`), never by a
  place: the frame is built before the places, and subscribes to what is there then. The drive
  in view (`stores.driveRoot`) is one: the place shown writes it, the sidebar's foot hears it.
  Made by a place, it would come after the frame had subscribed, and the frame would follow it
  only when another store changed. So is a fact two places show: kept by each, the two copies
  would be refreshed their own ways and could show different things.
  - **The automatic rules**: Tidy up holds them itself (`places/tidy/tidy.js`, with its lists'
    counts), read when it is shown and again on `tend.rules` and a load, only while it is shown
    (its lines say only when a rule ran); Identify new files
    counts the files not looked up yet from the lists' counts. Their names, settings' keys and
    what each does are `RULES` in `places/tidy/words.js`. A switch saves through
    `app.saveSettings`, in the page's one line of settings saves; a refused or crossed save
    puts the switch back and says why under it. Settings › Automatic
    reads them itself when shown (`GET /api/tend/rules`, with what each would do now) and again,
    at most once a second, on `tend.rules`, `tend.changed` and model events while shown; its
    switches save through `app.saveSettings`, and it names them in its own words module (`RULES`).
  - **The accounts** (`stores.accounts`): first run's Accounts step, Settings › Accounts and a
    download's Add my key read and write the same ones, so a key saved in one is the one the
    others show.
  - **The downloads** (`stores.downloads`): the rail's dot, Downloads, a model's Versions and the
    queue-done message read the same ones.
  - **The drives' free space** (`stores.space`): the sidebar's foot, the dialogs that place files
    and Storage's drive bars read the same. It is read with each load, on `roots.changed` and
    each time Storage is read (`app.readSpace`), each read numbered: only the newest one's
    answer is kept, so a slow drive's answer can't put back the space from before a delete.
  - **The app's log** (`app.log`, `core/log.js`) is a keeper, not a store, as a line a second
    would copy 2,000: its newest 2,000 lines by `seq`, each once whether heard or read. It hears
    `log.line` from the start, is read when a part first shows it (Downloads' Log, which shows
    the queue's lines of it, or Settings › Advanced) and again when the page loads again.
- **The kinds' labels and shapes** are read in one place: with the page's load until it has
  them (`stores.kinds`), as they don't change while the app runs. The Library, a model's page,
  Tidy up, the Workflow tab, Settings' remembered folders and Search name kinds from there, and
  redraw when they come; the add box too, for the kinds' folders, which follow the layout
  setting.
- **Settings** are held with their revision, saved against it, and a `settings.changed` older
  than the held revision is ignored. Saves go one at a time, each against the revision the last
  one returned, in one line for the whole page (`app.saveSettings`: Settings, Downloads' Limits
  and Tidy up's Automatic alike; three lines of their own once crossed each other), and a folder
  dialog waits in the same line (`app.inSettingsTurn`), so a quick second change is never
  refused as stale by the first. A control reads its value when it changes, not when its save's
  turn comes. A save refused because another change crossed it shows the value loaded and says
  so under its row.
- **A save is written once.** `app.saveSettings(group, change, said)` answers null, or
  what to show under the control: a refusal (`{message, field}`, the server's reason) or a save
  another change crossed (`{crossed: true, message}`), after reading the settings again. The
  crossed sentence is made there (`crossedWords`, `frame/app.js`), so it reads the same wherever
  the control is; `said` is how the control names its change in it (`{mine, typed, value,
  words}`), and without it the sentence says "this". In Settings every control that saves calls
  `saveRow` (`places/settings/fields.js`): it clears the crossed lines, saves, and shows the
  answer under the row, the crossed one gone at the next change wherever it is made. Downloads'
  Limits and Tidy up's rules only show the answer under their own control (a field's `say`, or a
  line under it): a caller never tests for `stale` or writes the sentence.
  A number field sends one save for what was typed: Enter is heard as a key and as a change, and
  a second save, sent after a crossed first, would save what the line says wasn't.
- **What an answer opens is numbered** (the Workflow tab after a file is read, a dialog after
  its preview): when the answer comes, an earlier ask is dropped, and a dialog isn't opened over
  one that opened meanwhile. The Library's Move and Delete are read for once: asked for again
  before the dialog opens, a press is dropped (`asking`, `places/library/dialogs.js`), so one
  dialog opens. A dialog's own follow-up (Show the snippet) runs once at a time and
  not after the dialog closed. A dialog that shows models reads them again on model events while
  it is open, heard from its first read on, and once the page has read everything again
  (`loaded`).
- **A list the page holds is read again before it is sent back whole**, so a change made
  meanwhile isn't undone. A setting that is a list or a map is built in its save's turn, from
  the settings held then (`app.saveSettings(group, (held) => change)`): built when the control
  changes, a quick second change would be sent against the first one's new revision and undo it.
  An action is sent once: a second press waits for the first's answer, then is sent if it asks
  for something else: Space on a download the event stream already shows paused, before the
  pause's answer, resumes it once the answer comes; the same again is dropped.
- **A view is written only from a dialog** (Save as a view, Rename this view, Remove this
  view's question), and the views are read again after each answer, so no two writes to one
  view need to wait for each other.
- **A job's answer and its events come in either order**: a part that waits for a job to end
  asks `app.jobEnded(id)` (`createJobsKeeper`, `core/insync.js`), which answers the state it
  ended in once it is heard to have ended, from its events or a load (one that ended while the
  stream was away), at once if it was heard before the job's answer; never whether the jobs
  store holds it (it doesn't before `job.added` comes).
- **A control a redraw hides hands focus on** (Make main once its folder is main, Paste an API
  key… or Paste a token… once a key is saved, Remove once it is gone): the part that hides it
  moves focus to the next control in the same row (Refresh from the Civitai site, once it reads,
  to the Civitai site choice over it). A settings row that goes (Forget, Show again) hands focus
  to the button of the row in its place, else the one before; its box goes with its last row, and
  focus to the control in its place on the page (`keepFocus`); an install added in
  Settings › Library hands it to the library folder it became.
- **Lengths are measured in the server's unit** (bytes or characters, as the route's handler counts), never in
  UTF-16 against either: a UTF-16 check against a byte limit would stop every save.
- **No optimistic updates** except toggles that can't fail in practice (a favourite star, a
  collection ticked); the page waits for the server's answer or event, which is fast on
  localhost.
- **UI state that should survive a restart** is saved through `PUT /api/ui-state`, debounced:
  the route shown, Search's last five and its actions' uses, the sidebar items added to the Library's first group, the
  sidebar's folded groups, and the Library's Display options with each saved view's own. The shape is `UIState`'s (`internal/server/uistate.go`). What lasts
  only while the page is open (the add box's links, a list's scroll) is the place's own, in
  memory.

## Rendering

- `h('button', {class: 'btn', 'aria-label': 'Close'}, 'Close')` builds elements. Strings
  become text nodes. There is no way to pass HTML.
- A component is a function that returns `{el, update(data), destroy()}`. It listens on its root,
  once per event type, and finds what was acted on with `closest('[data-…]')`: rows, tiles and
  the buttons in them carry data attributes, never listeners of their own. A lone control
  outside a list may take an `on…` prop. A place removes what it added to things that outlive it
  (listeners on the document, the window or a store; timers) when it unmounts.
- Updates are batched: events mark what changed, and one `requestAnimationFrame` callback patches
  the DOM. Nothing reads layout in a loop: read, then write.
- **The frame** (`frame/frame.js`, `routes.js`, `sidebar.js`, `panel.js`). The route, the
  address after `#`, is the one way to go somewhere: a rail button, a sidebar item, a breadcrumb,
  a row and Search all set it (`app.go`), and the frame shows its place. `routes.js` lists every
  address, reads one as `{place, item, id, root, path, tab}` and writes it back;
  an address that names nothing reads as null and changes nothing. A folder's path is read only
  as parts inside its library folder (no `..`, no slash in a part). Each change is pushed to
  the history, so Back and Forward step through what was shown, and the route is kept in
  ui-state; a tab chosen in a tab row (a model's, Downloads', Tidy up's, Activity's) is gone to
  with `{replace: true}`, taking its entry's place, so Back leaves the page rather than step
  through its tabs. A rail button pressed where a page within its place shows (a model, in the
  Library) goes to the place's own route last shown, kept apart from the route last shown there,
  which the button goes to from another place. Each entry the app makes holds its place in the app's trail (`{at}`), the route of
  each entry since the page loaded: `popstate` hands the entry's state to `app.stepped`, which
  counts an entry with none (a link the browser followed itself) as the one after the one shown.
  `app.back(steps)` and `app.forward()` step only where the trail has a route, so neither leaves
  the app nor goes to an entry from before a reload, whose route is unknown, and `app.before(leave)`
  answers the nearest route behind that `leave(route)` says is somewhere else, with its steps. A place is `{sidebar(route), mount(panel, route)}`:
  `sidebar` answers `{title, menu, current, groups}`, drawn by the frame (an item with no route
  is a setting or a fact, `{id, label, value, line, run}`: a button that runs `run(el)`, as
  Downloads' Limits open their popovers, or words, as its Sites; a place emits
  `sidebar.changed` when what it lists changes), and `mount` draws the panel from `panel.js`'s
  parts and answers its view, `{update(route), unmount(), context(), home(), sheet(), keys}`:
  `update` for another route of the same place, `context` what actions and Search are run with,
  `home` where focus goes on arriving, `sheet` its right pane while it is a sheet, `keys` its
  answers to Esc, Delete, F2, Ctrl+A (`selectAll`) and the menu key. A model's page has the Library's sidebar and
  rail button. The add box isn't a route: it floats over the panel in the frame's `floats`. The rail's Downloads dot hears `stores.downloads`. The rail
  and the sidebar share one column; More and Add a model are one button each, which the frame
  moves between the rail and the sidebar's head as the sidebar becomes a sheet or stops being one, so what
  one opened gives focus back to it. The sidebar folds a group by its
  id, kept in ui-state; when its groups don't fit they scroll between its head and its foot.
  Drawn again, it keeps its items, group labels and a group's + by their key, so what opened a
  dialog or a menu is still there when that closes; focus on an item that went goes to the one
  in its place.
  The widths that change the frame (under 1100 the right pane is a sheet, `is-sheet-pane`; under
  900 the sidebar hides behind the rail, `is-narrow-side`) are classes on the frame from one
  `ResizeObserver`, never measured per element.
- **One virtual list** (`ui/vlist.js`) draws every long list: the Library's rows and its
  Pictures lines, Downloads' queue, History and Log, Tidy up's lists, Activity and Search's
  results (the add box's rows and Restore's are kept elements: below). The body is a spacer as tall as
  all rows; only the rows in view, up to 8 more on each side within 80 elements, and the
  focused row are in the page, each in a slot of its own (`.vlist-slot`, nothing to a screen
  reader) placed with `transform: translateY(…)`; scrolling draws the rows that come into view
  and drops those that leave, reusing their elements. The slot carries the place, never the row:
  an element with a style no other has is styled from nothing, and so is all in it when it sets
  what they inherit. A rule that stacks one row over the next names its slot. A row coming into
  view goes in before the next later row, so the page holds the rows in their order for Tab and
  screen readers; rows already there never move (a moved row loses its focus). A row keeps to
  the height the list gives it: text that wraps would run under the next row, so it ends in an
  ellipsis. A control after the last row goes after the body, not in it, so it is always
  in the page for Tab and is never dropped with focus. Where each row sits is known without
  measuring: a list's row height is a token read once when it mounts (`--row-h`,
  `--row-compact-h`, `--group-h`, `--log-row-h`), and a row taller than that says how much from
  its data (a group head is `--group-h`), but for a Log line opened to be read whole, which is
  measured (Downloads). A row measured is measured only while it is in the page: an element the
  list drops is kept aside for reuse, and an observer still on it reads 0, which would move every
  row under it; its last height stands until it is drawn again. The list keeps its own `_row`, `_item`, `_state`, `_top` and `_slot` on each element
  it places: a place keeps nothing of its own under those names. A row's element is kept by its
  position and drawn again only when its item is a new object, or a state it shows changed: when
  a row above goes, the rows below are drawn on other elements, so what a row shows comes from
  its item and the place's state, never from its element alone. A field that has focus in a row
  (the Library's rename) is its item's, found by the item's id, never the row's number: when rows
  above come or go it is drawn on another element, and the rows drawn put the same field back
  and give it focus again, its caret kept, wherever it went in (a field taken out loses focus,
  and its blur would close it). A row that arrives (heard from an event, not read with the list)
  takes `is-new` and fades in; the rows below move at once. The Pictures view's lines are rows
  of as many tiles as fit; a line growing or shrinking adds or takes away the tiles at its end
  and leaves the others where they are. `tileLayout` in `places/library/rows.js` works a
  line out from the scroller's width: how many tiles of 168 at least fit with 16 between, how
  wide each is to fill the line, the picture's height at 3:4 and so the line's, which the list is
  given; the tiles take the two sizes as `--tile-w` and `--tile-picture-h`, and nothing is
  measured. A row's and a tile's first picture (`places/library/pictures.js`) is fetched as a
  blob, four at a time, and kept small: a still PNG, JPEG or WebP larger than covers 240 × 320
  (a tile at its widest in the window's sizes, and its rise under the pointer) times
  `devicePixelRatio` is decoded with `createImageBitmap`, drawn once on an `OffscreenCanvas` at
  that size with its shape kept, and read back as WebP, whose object URL is the one kept; the
  file's blob is let go. One already that small, one that moves (a GIF, an AVIF, a PNG with
  `acTL` before its first `IDAT`, a WebP with Animation in its flags), a video, one the browser
  won't draw, one so long that its copy would pass 16,383 pixels a side (the most a WebP holds:
  it would be written cut) and one whose copy would hold more bytes keep the blob they came as. The making is
  part of the fetch, so a picture forgotten meanwhile makes no URL and is asked for again. One
  made for a lower `devicePixelRatio` than the page has when it is next drawn (zoomed in since,
  or its window on a denser screen) is asked for again, once, and shown until the sharper one
  takes its place; a ratio that falls asks for nothing. A URL an `<img>` in the page is drawn
  from (a row's, a tile's, a dialog's, one that flies) is never revoked, whatever the window's
  size or zoom puts in the page; of the others the 150 last fetched are kept, and as one more
  comes the first fetched of them is revoked. The model's page, its Pictures and the picture
  large fetch the file themselves.

  ```js
  const list = createList(root, {
    height: '--row-h',              // the token every row starts from
    extra: (item) => item.head ? -8 : 0,   // a row not of the token's height, from its data
    draw: (el, item, i, state) => …, // fill a row's element; state: what state(i, item) answers
  });
  list.set(items);                  // or, for a server list, a window of a listwindow.js
  ```
- **One focus per list** (`ui/listfocus.js`) holds every list's focused row and its roving Tab
  stop: one Tab stop per list, the focused row; the arrows, Home, End, Page Up and Down move it,
  with Shift extending the selection where rows can be selected; Tab goes on into the focused
  row's own buttons, which follow it in Tab order. A character typed (not Space) goes to the next
  row whose `name(i)` starts with what was typed within `TYPED` (1 s), the same letter again to the
  next starting with it (`typeAhead`, which the Pictures view's tiles use too); a list searches
  the rows it holds, so a server list's rows not read are passed over, and nothing is asked of
  the server. Space (`toggle`), Enter (`open`), Delete
  (`remove`) and F2 (`rename`) are handed to the place where it gives them, and so are a click
  (open), a Ctrl click or a click on the row's box (toggle) and a Shift click (`extend`, from the
  last row ticked, opened or moved to without Shift); keys in a row's own buttons are theirs,
  and a press on one makes its row the focused one. Where rows come and go (the Library), Shift
  starts from the item, not from the row it had: the place names items (`id(i)`, `where(id)`),
  the start is found again when Shift is used, and an item that left the list gives the start
  to the row that had focus: it is found before the focused row changes, as a press gives its
  row focus before its click comes. The Pictures view's tiles keep theirs the same way
  (`tileStart`).
  A focused row whose item leaves the list hands focus to the item in its place. A group head
  isn't a stop: the arrows pass over it.
- **One row style** (`ui/rows.js`, `components/rows.css`): the group head (`.group-head`) and the
  row (`.row`) design.md draws, every list's. A list adds its own class for its parts and height
  (`.library-row`, `.download-row`, `.tidy-row`, `.add-row`, `.workflow-row`, the Move and Delete
  dialogs' rows, Restore's): the hover fill, the selected wash, the picked wash, the inset focus
  ring, the parts' gaps and the numbers' fixed columns (size 56, date 64, right-aligned) are
  written once, on `.row`. A line of facts is `facts(parts)` (`setFacts` where it is drawn
  again in place): each part a string or `{words, icon}`, drawn as its own `.row-fact`, 12 apart,
  never joined by a dot; the first gives way first. A place's words for a line answer the parts,
  so its tests read them whole. What a Library row shows is Display options' "Show on each row":
  `PARTS` in `places/library/rows.js` lists each part once, its id (ui-state's `show`), its name
  in Display options and how it draws; what a row or a tile shows beyond its model is `rowKey`
  and `tileKey`, exported beside `drawRow` and `drawTile`, which `library.js` hands the list as
  the row's state, so a part turned on draws the rows again. A row's tags (an update, a file
  missing) are one entry each of `TAGS`; the parts that are columns (the kind, the base model, the
  precision) keep their width where a model has none, and a tile says two of them as words.
- **Server lists** (`core/listwindow.js`) hold a query's rows with no elements: windows of 200
  read as they are shown, cached; each request numbered, so an answer to an earlier query or
  read is dropped; a query that can't be read keeps the rows and says why; model events read the
  rows shown again at once when they name one, else at most every 500 ms. A grouped list keeps
  the answer's `groups` beside its rows, so each group head's place is known before its rows are
  read. Selection is a set of ids, or "all of the query except these" (sent as `{query,
  except}`) so that Select all works on 20,000 rows without loading them, or "these rows of the
  query except these" (sent as `{query, range, except}`), which Shift makes when a row between
  isn't read: Shift+End from the top of 15,000 rows reads none of them. One range is all a
  selection sends, so such a range takes in the picks next to it and takes the place of those
  apart from it; a pick far from it starts a selection of its own. Rows all read are picked by
  id, as they are. A range is rows, not models: when a read changes the total, or a window read
  again holds another model at or above the range's last row, the range is cleared, with a
  message, and focus stays, or goes to the list from the selection bar, which goes with the
  selection. What is open for rows the server works out when it is sent (Move's
  dialog, or one still waiting to open, and Add to collection's popover, for a range or a
  query: `over`, `places/library/library.js`) is closed by the same change, or for a query by
  any row that holds another model, before anything is sent; focus goes back to what opened it,
  or to the list when that went with the selection, and a message says so where the selection's
  own doesn't. Leaving the Library closes all of them, whatever they are open for, so a Move
  still being read for opens over no other place. A model that leaves the library (`models.removed`) leaves a
  selection of ids with it; the bar goes with the last of them.
- **The places** (`places/<place>/`) are built from the rules above and in State; each
  module's opening comment says how its part works and names the doc sections it builds. Two
  copies of a rule must move together: `folderRefusal` (`ui/choosefolder.js`) says the server's
  rules for a typed folder (`internal/safepath`) while it is typed, so a rule added there is
  added here; and Search's matching (`core/match.js`) is the server's, both run
  `js/test/match-cases.json`.
- **Measure only what is shown**: the Workflow tab cuts names to the characters their column
  holds, measured when it draws and when it narrows; under a dialog it measures nothing, so it
  keeps what it measured before.
- **Lists under sticky heads** scroll a row moved to into view below the heads, checked against
  the row as drawn (a box of a fractional height leaves a pixel).
- **A list drawn again keeps what didn't change**: rows kept by id, and drawn again only when
  what they show changed, so a control that opened a dialog is still there when it closes. A
  row's own controls (the add box's file and folder selects, the Workflow tab's Show the snippet)
  are made once and kept by the row's element. A list moves focus to its focused row only when
  focus fell to the page or the focused element now draws another row: a menu open over the rows
  is outside the list and keeps it. A dialog's buttons follow what it shows, as its rows do.
  `setChildren` (`core/dom.js`) puts kept rows in order touching only those that come or go.
- **`replaceChildren` and `append` write a `null` as the word "null"**, where `h` skips it: a child
  that may be missing goes in through a spread (`...(x ? [x] : [])`) or `.filter(Boolean)`.
- **What a press changed lives in state, not only in its element**: a virtual list draws a row
  on another element when a row above it goes, from the store alone: Activity keeps the Stops
  pressed by job id.
- **A part hears the stores it shows**, not its place's every store, so a redraw doesn't replace
  a control mid-press: each of Settings' parts names what it `hears`.
- Style changes go through classes (`is-selected`, `is-new`), attributes (`aria-selected`,
  `aria-expanded`, `aria-invalid`) or `element.style` properties (a list slot's `translateY`, a
  progress bar's `scaleX`). Never a `style` attribute string, never an injected `<style>`.

## The stage

Dialogs, Search and the picture large share one stage, `ui/stage.js` over one `<dialog
class="stage">` in `index.html`: design.md's level 2.

- **One at a time.** Search and every dialog are content the stage shows, opened with
  `showModal()`, so the page behind is inert, focus is held in it, and `::backdrop` is the scrim
  (`--scrim`). A dialog opened from a dialog (Link anyway… from Identify from a link, Open this
  page from See the pages, the link's confirm from About) takes the stage's place and the one
  under it waits; when it closes, the one under it comes back with focus where it was, or on the
  control nearest it when that can't take it now, never on the page. Esc and a click on the scrim
  (press and release both outside the top content, the target the `<dialog>` itself, no menu
  open) take one path, `dismissTop`: it sends the top content a cancelable `dismiss` event and
  closes it unless that is prevented, so content that holds Esc back holds the click back too. A
  click while a menu is open only closes the menu, as Esc does. A dialog or Search fades in with
  the scrim and is gone from the stage at once, the last (but the picture large) fading out where
  it was with the scrim (Motion; design.md, "Motion"), its top 96 below the panel's, centred; one too tall for
  that sits 64 clear. Focus goes back to where it was before the stage opened; when that
  control went while the stage was open (a sidebar or list drawn again without it), to the first
  control shown in the nearest of what held it that is still in the page.
- **The picture large** is content on the stage too, from a model's Pictures or Overview: as
  large as the window allows with 48 round it, never larger than its own pixels, centred, so a
  click beside it is on the scrim, which is `--scrim-deep` for it alone; ← and → step through
  the model's pictures; closed, focus goes back to the tile of the one last looked at.
- **Level 1 over it.** Menus, popovers, tooltips, selects' lists and the drag chip are popovers
  (`popover="manual"`), so they are in the top layer above whatever opened them. While the stage
  is open they are put inside it (the page outside is inert), else in the page's layers host.
  One menu at a time; it closes before its action runs.
- **Messages** (`frame/messages.js`) live in the page, in a host at the panel's bottom right, 16
  in: left of the right pane while it shows beside the list, and above the selection bar and the
  add box while they show, by classes on the frame that the place or the box sets (`has-pane`,
  `has-bar`, `has-add`; the add box's height is the one it says, `--add-h`). While the stage is open they stay under
  the scrim, inert; their timers pause and a new one waits until it closes. At most three; a
  problem stays until closed and a fourth waits; something finished leaves after
  `--message-life`, its time held while the pointer is over it. Focus in one that leaves goes
  to the message in its place, else to the place's `home()`, which is asked for only then; focus
  anywhere else stays where it is. A press on a message's action takes the message away, unless
  the action answers `false` or a promise of it, as a dialog's action can: one that asks first
  (Link anyway…) and is cancelled leaves the message and its offer. One polite live region reads
  them out; a problem is read assertively.
- **Not on the stage**: the add box, the selection bar, the right pane's sheet and the sidebar's
  sheet float over the panel without a scrim and don't hold focus away from the page. A dialog
  or Search opened while a sheet or a popover is out puts it away first, as Esc would
  (`beforeStage`), so focus given back comes back to the control that opened it. The add box stays, under the scrim,
  keeping what is in it.
- **A press outside a sheet** puts it away, in one place, the frame's: a capturing
  `pointerdown` on the document, for the sidebar's sheet and for the sheet the place shown has
  out, which its view names with `sheet()` → `{el, toggle, putAway}` (null when none is out:
  beside the list the pane is no sheet). A press in a layer (`.layers`, a `dialog`, a
  `[popover]`) or on the toggle leaves it. It is put away once the press has moved focus, so a
  control the press landed on keeps it; focus that was in the sheet and fell to the page goes
  back into it first, and `putAway` gives it back as Esc would. An item chosen in the sidebar's
  sheet puts it back too, and focus goes to the place's `home()` (never a text field), else to
  the rail button that slid it out.

## Motion

- Only `transform` and `opacity` move, and a control's `color`, `background-color` and
  `border-color` as it answers the pointer, a part's `background-color`, a tick's `clip-path`,
  and a flying picture's box, which is over everything and moves nothing else, with design.md's durations (`--duration-fast` 100,
  `--duration-base` 160, `--duration-slow` 200) and easings (`--ease-out`, `linear` for progress
  and the working circle). A `transition` names those properties, never `all`; a sheet's
  names its `display` too, `allow-discrete`, so it stays until it has gone. A popover
  whose class sets `display` sets `display: none` when closed too (`[popover]:not(:popover-open)`):
  the class's own display would keep it laid out after it closed, unseen and taking clicks. An
  entrance starts from `@starting-style` (opacity 0, and 4 px down for a message), so it needs no
  timer.
- **Hover and press** change the control's own words, fill and edge (design.md, "States"), no
  state layer, eased by the `motion` layer: a list of the controls by class (buttons, icon
  buttons, pills, chips, segments, selects, boxes, radios and switches, the rail's places, the
  sidebar's items and labels, rows, and each place's own clickable parts), never `*`, with
  `--duration-base` at rest, so leaving eases back in 160, and `--duration-fast` on `:hover` and
  `:active`, so coming and pressing take 100. An icon that takes a colour of its own eases with
  its control. A button, an icon button, a pill tab, a chip, a segment and a rail place give to
  `scale(.97)` on `:active` (not while disabled or busy): a transform, so its box, and the size
  check, stay. A tile's and a model page's picture rises to `scale(1.03)` inside its clipped frame
  under the pointer; a switch's knob slides. What the keys move (a menu's current item, Search's
  current result, the focus ring) isn't in the list and changes at once.
- **Menus and popovers** fade in, rise 4 px and grow from 97 % as they open (`:popover-open`, from
  `@starting-style`), out of the corner at what opened them (`transform-origin`, set as they are
  placed); **dialogs and Search** do the same from 8 px below, on the stage with its scrim
  (`::backdrop`); the selection's and the plan's bars and the add box rise 16 px. `translate` and
  `scale` move them, not `transform`, which places the bars. All are gone from the page at once,
  being removed, and the add box goes at once. They take focus, keys and clicks from their first frame: nothing waits for the
  entrance. What closes then fades where it was (`ui/motion.js`, `leave`): the element taken
  away is moved into a ghost, a manual popover over everything, `inert` and `aria-hidden`,
  taking no pointer, holding it at the place and size it had (with what scrolled inside it kept
  where it was, and the stage's `::backdrop` colour as its own background when it was the stage's
  last), which fades in `--duration-fast` and is removed. The picture large
  goes at once: its bar sits against the stage, which a ghost hasn't; its picture flies back to
  its tile. So what looks for it finds nothing, and
  nothing waits on the fade. What closes is made again when it next opens, so taking its
  `popover` attribute away is safe. A tooltip fades in in `--duration-fast`, from `@starting-style`. A menu's place
  is worked out from its size as laid out (`offsetWidth`, `offsetHeight`), as its rect is smaller
  while it grows, and a test of where it sits reads its layout box (`offsetTop`), not its rect.
- **A message** fades in and rises 4 px in `--duration-base`; it fades out in the same.
- **A row that arrives** (`is-new`) fades in in `--duration-base`; the rows below move at once.
- **A setting found** (`is-found`, Settings' Find a setting) is an `::after` wash on `--hover`
  under what the row holds, at opacity 0 but for its animation: shown from the start through
  `--duration-turn` (a delay with `both`), then faded in `--duration-base`. With less motion no
  animation runs, so there is none.
- **Progress** is a bar's `scaleX` from its left (`--duration-slow`, linear). While bytes flow
  (`is-flowing`, a downloading download with a speed, as the speed hold keeps it) an `::after`
  sheen of `--sheen` runs along the fill, inside it (`overflow: hidden` while it runs), one run in
  `--duration-moment`. A part of the parts map eases its fill in `--duration-slow`; while its
  download runs (`is-running`), the parts on their way breathe, every other one half a breath
  behind.
- **A finished download** seen to finish while the queue shows (its state was another the draw
  before) has `is-finishing` for 2 s: an `::after` wash of `--done-wash` on its row and a `--done`
  fill with `img/tick.svg` as a mask in `--on-main` over its picture's square, the tick drawn by
  `clip-path` from its left, all fading back in `--duration-moment`. Only witnessed: a queue shown
  after the download finished shows it as it is.
- **A place shown** (`frame.js`, a place other than the one shown) fades in: the panel's parts,
  not the panel, whose ground would show through; a sheet put away in them has its own opacity,
  so it stays unseen. This is
  `arrive` (`ui/motion.js`), a Web Animation on opacity in `--duration-base`. The sidebar of
  another place on the rail is there at once: nothing in it is dealt, and its fill doesn't glide.
- **Dealt** (`deal`): each of a few elements fades in and rises 8 px to its place, `--delay-step`
  after the one before, the last with the 16th, each already in its place, so a press counts.
  `createList` deals the tiles in view as it first has lines of them (`pieces` says what of a
  line is dealt), and what joins in the 400 ms after (blank ones read, the rest of a screen). A
  list of rows has no `pieces`: its rows **brighten** instead, together, from half their opacity
  in `--duration-base`, none moving. It is the row that does, never its slot, which carries its
  place. A model page's tabs, a
  Settings section, First run's steps and an empty state deal their parts as they are first
  drawn, never on a redraw.
- **What is chosen glides** (`createGlide(host, selector)`, called after each draw): when another
  is chosen, a `glide` copy of the fill goes there from the one before, at the end of the host and
  under its words (`z-index: -1`, the host isolated), so what reads the host's children by class
  isn't changed; the chosen one draws no fill of its own till it lands. Drawn anew on its way
  (the sidebar, as a count changes), the copy goes on. Called with `true`, as the sidebar does
  when its items are another place's, the chosen one is just there.
- **A picture leans** (`lean`, one `pointermove` on the document, at most once a frame) where it
  is marked `data-lean`: its turns and where its light is are custom properties on what holds
  it, not on it, so a redraw that compares the picture (`keepParts`) keeps it under the pointer.
- **Sparks** (`burst(el)`) are one manual popover a point in size, ten spots in it, over
  everything and following `el` while they last. **A figure counts up** (`countTo`) at its whole
  width from the start, so nothing beside it moves; **a bar grows** (`grow`) by `clip-path`.
- **A model page's light** is its first picture again (`model-light`), blurred in CSS,
  drawn once: `fill` puts the picture in it as in the tiles. It has no mask and clips nothing: its
  blur (12) is spent within the 32 above the picture and the 28 beside it, so a wider one needs
  more room there first, or the page's edge cuts it.
- **A model's picture flies** between the place left and the place shown: a row's square and a
  tile's picture in the Library, and the first picture on its Overview, are marked
  `data-flight="model:<id>"` (not while covered). Before a place goes, `takeOff` notes each one
  drawn and in view, with its `<img>`, which goes with the place; for 20 frames after the next
  mounts, `land` looks for one of the same name with its picture drawn and in view, and flies the
  `<img>` taken, moved into one manual popover over everything (`flight`), its box from the one
  rect to the other in `--duration-move`; what it lands on has `is-landing` (opacity 0) until
  then, and the copy fades in `--duration-fast`. Moved, not cloned: the place left may have let
  its URL go, and an `<img>` moved keeps what it drew. A model's page being shown, its picture's
  copy is held where it was from the start (`land`'s name), so it is never gone while the page is
  read. **A picture opened large** flies the same way (`seat`, `flyTo`), a clone, as its tile
  stays: from its tile once it is read, and back as the stage closes (`leaving`, told before what
  it shows is removed). A box moving over everything moves nothing
  else, so it is the one box that moves.
- **A picture drawn the first time** fades in (`fadePictures`, a capturing `load` on the
  document, in `--duration-slow`), once for each URL, so a row drawn again as a list scrolls shows
  its picture at once.
- **Toggles**: a box's tick is uncovered from its left (`clip-path`, `--duration-base`); a
  swap button's words now said fade in, the others hidden at once; a copy tag's Copied and an
  icon button's tick come in from `@starting-style`; carets turn; the favourite star pops
  (`pop` on `is-popping`): a row's or a tile's the next time it is drawn in Favourites within 2 s
  of its star's press (`starPressed`), once, so a row drawn again for its menu, a selection or
  its picture stays still; the model page's when it goes into Favourites while the page shows
  that model.
- **The working circle** with no end known turns, 800 ms a turn, linear; one with an end fills as
  far as it has got, as a bar does. It turns only while something runs: a sidebar item with
  nothing in it stands its circle still at a third (`sideState`). A busy button's (`aria-busy`)
  is its `::before`, drawn over its icon, which goes to opacity 0 and keeps its box; a busy
  button with no icon breathes, its opacity to 0.5 and back in `--duration-turn` each way. A row
  or tile still being read breathes the same way, from `--delay-progress` on, so a quick read
  doesn't flicker.
- **A sheet** (the right pane under 1100, the sidebar under 900) slides in from its edge (the
  panel's right, the rail) with `transform`, fading, in `--duration-base`, and back out to it
  the same way when it is put away. The narrow sidebar is placed over the panel while put away
  too, so it leaves from there, and passes behind the rail.
- **A scrollbar's thumb** is `scrollbar-color: var(--thumb) transparent`; `:hover` and
  `is-scrolling` set `--thumb` to `--edge-soft`, at once; `ui/scrolling.js` puts `is-scrolling`
  on whatever scrolls, heard on the document, until it has rested 600 ms.
- **Keys never animate**: focus moving in a list, and Search's current result, jump.
- **Reduced motion** is the `motion` layer's: under `prefers-reduced-motion: reduce`
  every transition keeps only `opacity`, or none (a sheet its `display` too, so it fades out
  before it goes), and no animation runs. So nothing slides (a message and a sheet fade in
  place, a sheet's edge given only with motion), rows fade, progress jumps to its value, what
  floats is there at once (its entrance is set only with motion), hover
  and press change at once (the press's give and a picture's rise are set only with motion), a
  switch's knob jumps, and the working circle stands still, its words carrying the state.
  `ui/motion.js` reads the same setting (`moving()`) and does nothing with less motion: Web
  Animations aren't the CSS's to stop. The layer's own moving rules
  are written with `:where()`, so that rule, as specific and after them, wins.

## Actions and keys

```js
actions.add({
  id: 'model.move',
  title: 'Move…',                  // its words in a menu, a button's tooltip and Search
  say: (ctx) => `Move ${n(ctx)}`,  // when its words follow what it acts on: "Move 3"
  when: some,                      // in the Library, with a selection, a menu's model or the focused row's
  menus: ['model', 'selection'],
  search: true,                    // one of Search's actions
  run: (ctx) => current.move(target(ctx)),
});
```

- `when` decides whether an action is offered: menus and the selection bar take those tagged
  for them that pass, and Search's Actions those marked `search` that pass in the context of the
  place shown. A context with `only` (first run's) offers only those actions, and Search lists no
  models or folders, which would open a place behind it.
- **Search** (`frame/search.js`) takes its items from sources: the actions, matched in the page
  with `core/match.js`, and the models, folders and collections, asked of the server (`GET
  /api/search`, one request for the three) as the text changes, each request numbered and an
  answer to earlier text dropped; until the next answer comes, the last one is matched against
  the text as it is now. A model's row shows its first picture, fetched as a blob four at a time
  while Search is open and freed when it closes, covered when it is adult with Cover adult
  pictures on, and its update tag as its Library row words it. The server ranks by the same rules, and both are tested on
  `js/test/match-cases.json`. The field keeps focus; the current result is
  `aria-activedescendant`, moved by the arrows. With nothing typed it lists ui-state's `recent`
  (a thing no longer there left out), then the five actions `used` counts most, but those that
  open a place (titled "Open …"), or, with none of those, the `STARTERS` offered; Enter or a
  click opens the current result and puts it first in `recent`, an action counted in `used` too (the hundred used most kept). A thing is kept in `recent` by its route
  (`#/model/12`, `#/library/folder/…`), an action as `action:<id>`; a recent model's name is
  read again when Search opens. What matched is marked with `marked` (`core/match.js`), the
  match's ranges taken back to the text as it is, not lower-cased (İ lower-cases to two units),
  in a span (`.search-hit`), not a `<mark>`, which a contrast theme draws in MarkText on a ground
  it takes away: a folder's in its path, an action's in the words shown.
- **The keys shown.** `KEYS` (`core/actions.js`) is the key that does an action, by the
  action's id, written as `aria-keyshortcuts` names it (`Control+F`, `Alt+ArrowLeft`); an id
  says its place (`download.cancel`), and only an action a key does where it is offered is
  there. A menu item names its action (`action: 'model.rename'`) and shows the key at its
  right, `aria-hidden`, with `aria-keyshortcuts` on the item; an icon button names it the same
  way (`iconButton(…, {action})`, or `setKey(el, id)` where it changes), and the tooltip shows
  the key of any control with `aria-keyshortcuts` while it can act. `keyWords` writes a key as
  Windows' menus do (`Ctrl+F`, `Alt+←`). No place spells a key.
- **Context menus** (`ui/menu.js`) are built from the same registry. A place adds a source
  (`app.addMenus(fn)`): given what was right-clicked (`fn(el, {pointer: true})`), or has focus
  for `menu.open` (Shift+F10, the menu key), it names the menu (`model`, `selection`, `folder`,
  `collection`, `view`, `download`). A part that opens its own on a right click prevents the
  event's default, and the frame opens none. A right click moves no focus and drops no
  selection: on a row outside the selection or the picks the menu is that row's alone,
  the row holding its hover fill (`is-menu`) until the menu's `onClose`, kept by the item's id,
  not its place, as rows move; the right button's `mousedown` takes no focus (`ui/listfocus.js`,
  on every list), so focus goes back where it was, with `preventScroll`: the focused row may be
  far from where the list was scrolled to, and closing the menu leaves the scroll. Focus that was on the page goes to
  the list's focused row instead. Focus given back, not moved (a rename closed, focus regained
  after it fell to the page), doesn't scroll either: `list.focus({ scroll: false })`. The menu
  lists the actions offered and tagged for it, in their groups of four or fewer (`menuElement`
  refuses a fifth: the less used go under More, a list beside its item), each with its `title`, or what
  its `say(ctx)` answers when it reads by what it acts on ("Delete 3"); one that can't run now is
  in `--faint` with why in its tooltip. The action runs with `ctx.target`, what the menu was on
  (a collection, or the model a page shows, for its More, which a model's actions take before the
  selection or the focused row). Keys in a menu are the menu's (the arrows, Home, End, Enter,
  Space, Esc; → opens the list beside an item, ← and Esc close it, back on its item); any
  other closes it, focus going back. So does a scroll of what it opened over (a capturing
  `scroll` on the document; its own list scrolling is its own), which would leave it under
  another row. A select's list and a picker are one group of any
  length. A picker it opens (Add to collection's) sits
  under the row the menu was on while some of it is in view (`list.rowEl` of its model's index),
  not the focused row's, which may be scrolled out of view; the list keeps the focused row
  drawn however far it is scrolled, so drawn isn't enough. A menu opened under a button (a
  model's More) passes it as `ctx.from`, and the picker sits under that when the row isn't in
  view; with neither, under the list's head, the scroll left as it is.
- **The fixed keys.** No key map and nothing to set (design.md, "Interaction"). One `keydown`
  listener on the document (`frame/keys.js`) answers the app's few keys: Ctrl+F opens Search,
  Delete runs the place's `delete` action on what is selected or the focused row, F2 its
  `rename` (neither from a menu, a popover or the add box; for the focused row, only from the
  place's panel or with focus on nothing, as from the rail or the sidebar what has focus is no
  row of the place's; Delete for a selection, which the place's `context()` counts in
  `selected`, from the rail and the sidebar too, where a click on them leaves focus), Ctrl+A its
  `selectAll` (the Library's alone; not from a menu, a popover or the add
  box, and a place without one leaves the key to the browser), Esc closes what is on top (a menu, a popover, a sheet, the add box), else clears the
  selection, else leaves a field for the control nearest it that takes no typing, and the menu key or Shift+F10 opens the focused row's menu. A list's own keys (the
  arrows, Home, End, the Page keys, letters typed, Space, Enter) are the list's (`ui/listfocus.js`), a menu's
  the menu's. Keys are matched by `event.key`, as Windows names them (`keyName`, `frame/keys.js`); a
  letter with Ctrl on a layout that isn't Latin by the key pressed (`event.code`), so Ctrl+F
  works there as it does in Windows. Alt+← and → (Alt with an arrow is never a list's, a tab
  row's or a tree's), the keyboard's BrowserBack and BrowserForward, and Backspace out of a field
  run `app.back` and `app.forward`; so do the mouse's back and forward buttons (`button` 3 and 4),
  whose `mousedown` and `mouseup` defaults are prevented so the browser's own step (WebView2's
  too) never runs, and none steps from inside `.layers`, a popover or a dialog. WebView2's
  browser keys are off (security.md), so these are the window's only history keys. In a text
  field its own keys win, but Esc, Ctrl+F and Alt with an arrow; Ctrl
  Alt with a character to type is AltGr on Windows, and types. Keys pressed on the stage don't reach the frame's listener: the stage
  answers Esc, and the picture large ← and →. A paste anywhere but in a field is the add box's
  (Rendering, "Paste and drop on the window").
- **A key held down presses once.** The Enter or Space that opens a dialog, a menu, a popover or
  a sheet is still down as focus goes to a button of it, and its repeats (`keydown`'s `repeat`)
  would answer it. The browser's own press of a button, a tick box or a radio for a repeat is
  held back for the whole page (`ui/stage.js`, a capturing `keydown` on the window), and a
  handler that acts on an Enter or Space `keydown` itself leaves a repeat alone (`ev.repeat`): a
  menu runs no item, a dialog's field takes no action, Search opens no result, the add box's
  link field takes no link, and a list's row or a tile is ticked or opened once. Space in a
  field, Enter in a text box and the arrows repeat.

## CSS

- **Tokens** are custom properties in `tokens.css`, named exactly as design.md's "Visual
  language" tables name them (`--base`, `--panel`, `--pill-on`, `--accent-wash`, `--type-body`,
  `--row-h`, `--radius-md`, `--shadow-pop`, `--duration-base`, `--ease-out`, …), one value each.
  A test fails the build if a token isn't in design.md or a colour's value differs from its
  table.
- **Type** is a token per step of the scale (`font: var(--type-body)`, with its family, size,
  line and weight); `--weight-medium` (510) and `--weight-strong` (590) where design.md names
  them, on the element, never a state's. Inter's `cv01` and `ss03` are named for Inter alone in
  `base.css` (`@font-feature-values`: the mono face has features of its own under the same tags)
  and set on every element in the `motion` layer, where a component's `font` can't reset them;
  tabular figures (`tabular-nums`) are set there too, on one list of the classes that show
  figures in a column or changing in place (a size, a count, a time), never on every element;
  letter spacing −1 % at 13 on the root, `normal` on the mono face.
- **Class names** are design.md's: the component and its part (`.row`, `.row-name`,
  `.message-actions`); states are `is-…`, an ARIA attribute, or the browser's pseudo-class; no
  styling by id.
- **Sizes** are in pixels from the tokens, multiples of 2 and nearly all of 4. Zoom is WebView2's
  (`Ctrl` `+`/`-`), which scales everything together.
- **A state changes colours and outlines only.** Every control carries a 1 px border at rest,
  transparent, so Invalid and a contrast theme can paint it without a size changing. Rings are
  outlines, never shadows: 2 px `--accent`, 2 px out, inset (−2 px) in rows, tiles and anything
  clipped; a field's at 0. Disabled is words in `--faint` and dimmed words in `--muted`, never
  opacity. What says one of two things (`swapButton`, a tag that copies) draws both in one grid
  cell, the one not said `visibility: hidden`, which also keeps it out of its name.
- **The pointer and selection** are two rules in `base.css` (design.md, "Visual language"), not a
  patch per component: `cursor: pointer` on what acts on a click (the elements, the roles and the
  row classes), the arrow again on `:disabled` and `aria-disabled`; `user-select: none` on the
  body, `text` on `input`, `textarea` and `.selectable`, and `none` again on what acts inside a
  `.selectable` (the elements and roles of buttons, tabs, options, rows, tree items and menu
  items, labels). `.selectable` goes on the container of what is read or copied (a model's
  description, trigger words and note, its facts, paths and hashes, the metadata, a log line, an
  Activity entry, a dialog's and a message's words, the plan's steps, a reason under a field),
  never on one element at a time inside it. `ui/selecting.js` holds back the click a drag that
  selected text ends with. A new clickable class of row joins the first rule.
- **A scroller is the class `scrolls`** (`base.css`), on the element that scrolls beside its
  own class: `overflow-y: auto`, `scrollbar-gutter: stable` to keep the room for its bar, and
  the thumb (Motion). Its own rule adds only what is its alone: `stable both-edges` on a centred
  page, `overflow-x` where it scrolls both ways. No other rule sets `overflow` to `auto`, and a
  test fails the build for one that does; the menu is the one that says it itself. A row of pill
  tabs that scrolls across shows no bar and isn't one. Not one rule for every element: `stable`
  also holds room in a box that only clips (`overflow: hidden`, the cut names). A body whose rows
  scroll inside it sets `auto` back, or the two would hold room twice. So
  `clientWidth` is the same with and without overflow, and the tiles worked out from it
  (`tileLayout`) don't change when the bar comes; `tileLayout` is given the width the rows have,
  the scroller's less its padding.
- **Contrast themes** (`forced-colors: active`) are one layer, `contrast`, in
  `css/contrast.css`, after every other: the transparent borders and the outlines show on
  their own; current, selected and chosen set Highlight under HighlightText with
  `forced-color-adjust: none`, since forced words sit on a Canvas backplate, and set the text,
  edge, accent and mark tokens to HighlightText so what is inside follows; what has a ground of
  its own inside one (a tag, a select, a picture) is forced again. The state shapes and the marks
  name Highlight or CanvasText (SVG keeps its colours), an empty track has a CanvasText outline,
  pictures a CanvasText edge (a focused picture, its ring instead, which a 1 px edge can't stand
  for), a tile's buttons and the selection's count, ringed by a shadow, a CanvasText outline, an
  icon given a colour of its own beside words or in a menu takes its control's words
  (`color: inherit`: SVG keeps a colour it is given), the working circle's arc is unforced to
  keep its open quarter, a busy button's working circle (a `::before` whose third is a gradient,
  which the theme drops) is unforced in its button's system colour, `aria-disabled` is
  GrayText as `:disabled` is (the theme knows only the second), and the scrim goes (design.md,
  "Contrast themes"). A chosen element whose ring is drawn outside it (the current place, the
  chosen segment) sets `--accent` to CanvasText: outside, the ring is on Canvas, which
  HighlightText may equal. A system colour an author sets is kept; any other is replaced.

## Accessibility

- Real `button`, `a`, `input`, `select` and `dialog` elements; an icon button has an
  `aria-label` and a tooltip that says it.
- A tooltip describes its control (`aria-describedby`) only with words the control doesn't
  say already: an icon button's name, or a name cut short but whole in its row, is said once.
- Visible focus everywhere the keys go: a 2 px `--accent` outline on `:focus-visible` (a field
  on any focus), 2 px out, inset in rows and tiles; the rename field's on its edge. The browser
  decides when focus is visible, so a press shows no ring and a key does, but for focus a script
  gives before any input, which Chrome counts as seen: until the first key that isn't a modifier
  alone, the root carries `is-keyless` (`markKeyless`, `ui/focus.js`, from boot; heard in the
  capture phase, as the stage keeps its keys), which takes the ring off (`base.css`, a field's
  kept), a row's or a tile's buttons off while the row itself has focus and isn't under the
  pointer, and the tooltip focus would open (`ui/tooltip.js`; the pointer's still open). So the
  row the Library opens on reads as focused only once the keys are used.
- Lists and trees use a roving `tabindex` (`ui/listfocus.js`): one Tab stop per widget, arrows
  inside it; a list's Space and Enter are its own.
- A model's pictures are buttons in one Tab stop each strip; the picture large's ← and → step
  through them, and Esc gives focus back to the tile last looked at, which shows a 2 px `--text`
  ring while it is.
- The stage holds focus and gives it back on close; `Esc` closes.
- Focus never falls to the page: when the focused control goes or hides (a removed folder's
  row, a Clear that hides itself, an ended job's Stop), the one in its place takes it
  (`ui/focus.js`). In a dialog, that is never its main button, which Space would apply.
- Arriving on a place, or on a section of Settings, never puts the caret in a text field, where
  typing would change a value: focus goes to the place's list or its first control, and to a
  section's title when its first control is a field; a setting chosen in Find a setting, which
  was asked for by name, takes focus in its field. Another route of the same place (a folder
  of the Library's opened from Search) that drew away the control with focus hands it to the
  place's `home()` too. A dialog that asks for a name starts in its
  field; one that deletes starts on Cancel.
- A check for focus gone counts focus inside a hidden element as gone: Chrome reports a control
  hidden with focus as active until a later task.
- A popover or sheet opened from a key keeps what had focus and gives it back, never an element
  that takes none (`.panel`). Tab past a popover's last control closes it and gives focus back to its pill,
  as a menu's Tab does: the popover is last in the document, so the browser would leave focus on
  the page with the popover still open. A press outside a menu or a popover closes it and keeps the
  focus the press moved; where it fell to the page (a press on what takes no focus), it goes back
  where it was (`backFromPage`, `ui/focus.js`).
- A focused row that follows its item to another row (items arrived above it) takes focus
  along: the row element kept focus while it drew another model.
- A row drawn again keeps the element that has focus in the page: a line of tiles puts its tiles
  back only when they changed, since a tile taken out loses focus, and focus regained brings the
  focused row into view.
- Messages and changes of state are announced through one `aria-live="polite"` region; a
  problem through an assertive one.
- Colour is never the only signal (every state has its shape and its words); words meet 4.5:1
  and marks and control edges 3:1 on every surface they sit on, checked in `go test` (Testing).

## The gallery

`gallery.html`, served only with `-dev` as `test.html` is (the server's guard answers 404 for it
and `js/test/` without `-dev`; it is embedded but never served to the app's window). It shows
each component in each of its states, so it can be put beside the boards.

- **A section per group of design.md's "Components"**, then the frame's parts and the States
  board's rows: each state a sample, with the board's labels; a model's page's own parts (its
  facts and collection tags; what copies, the trigger words' and training tags' tags and the
  Overview's pills, at rest and "Copied"; a covered picture; Details; the Metadata with its
  filter and training tags; the picture large's bar and prompt panel, and its buttons in both
  their words), drawn by the page's modules; and the Icons board, every icon
  by its name, the kinds' shapes and the state shapes. `gallery.html#states` shows one section
  alone, at 1440 wide.
- **Built from the real components** (the modules of `js/test/gallery/`), with fixed data and the
  fake API where a component needs one, so the gallery draws what the app draws, never a copy,
  with the app's stylesheets in the app's order, then its own (`TestTheGalleryHasTheAppsStylesheets`).
  What goes on the stage is drawn without being shown: a dialog by `dialogElement`, the picture
  large's bar and prompt panel by `largeBar` and `infoParts`, so the gallery isn't made inert. A sample drawn once the fake
  API answers holds the page's `data-ready` back with `readyAfter` until it is drawn and its
  picture decoded.
- **States**: class and attribute states (selected, picked, current, chosen, on, some, disabled,
  invalid, busy, being read, dimmed, a drop target) are set on their sample. A pseudo-class state
  (hover, pressed, focused) is marked `data-force="hover"`, `"active"` or `"focus-visible"` (or
  `"focus-within"`, on a field whose ring is its box's, as Find a setting's is), and
  whatever looks at the gallery forces it through the DevTools protocol
  (`CSS.forcePseudoState`): the size check, and a screenshot put beside its board. In a browser
  by hand those samples show at rest unless hovered.
- **Samples of one component in its states** are a group (`data-states-of="row"`), the same data
  in each, so the size check can compare them. A component whose words follow its state (a
  running job's step) is marked `data-box="own"`: its own box is compared, not what is in it. A
  state that puts a part of its own in another's place (a row's line by the identifying mark, a
  quiet sidebar state with no count) is `data-box="shared"`: the boxes it shares with the first,
  by their path less their `is-` classes, are compared for place and height, not width, and not
  what an icon draws. A state that adds a part the others haven't (a field's reason under it) is
  `data-apart`, shown beside them but not compared.
- Every component is in it, and the gallery has no console error.

## Testing

- **Unit tests** for `core/` and each component in `ui/`, the frame and the places' parts live in
  `js/test/*.test.js` and run in a browser page (`test.html`) with a tiny runner:
  `test('formats sizes', () => equal(size(1536), '1.5 KB'))`. The page has the tokens', the
  base's and the components' stylesheets; a test of what a place's own sheet draws (the room the
  Library's list keeps for its selection bar) loads that sheet for itself and takes it away after.
- **Time is the test's.** A test of code on timers (a debounce, a throttle, a message's life)
  calls `fakeClock()`, which stands in for `setTimeout`, `setInterval`, `Date.now` and
  `performance.now` until the test ends, and moves it with `await clock.advance(ms)`: no test
  waits on the real clock for the code's timers. `pause(ms)` waits on the browser's own clock,
  for its own work (a file read, a dialog opening); `settled()` is `pause(0)`.
- **A wait is for the thing, and then for its frame.** Work that ends on the real clock (a
  debounce a test lets run, a file read) is waited for with `until(cond, what)`, which asks
  every 5 ms up to 3 s and fails saying what it waited for; a wait that gives up quietly lets
  the test assert on what isn't there. The thing is what the next step leans on, not the call
  that starts it: a picture read ahead is ready once it is decoded, not once it is asked for. What a timer changes is on the screen only after the next frame: `frames()` follows
  before the page is read, as Tidy up's `planReady` does. A timer and a frame come in no order:
  on a busy machine a frame can be hundreds of milliseconds late.
- **Motion from script is still** in the tests, as with less motion (`setMotion(false)` in
  `all.js`): what closes is gone with no ghost, and no picture flies, so a test that looks for a
  menu or a dialog finds only the one open. `motion.test.js` has it move for its own tests
  (`setMotion(true)`), whatever the machine's own setting: Windows runners have less motion. The
  motion layer's CSS runs as it does for a person.
- Each test has 5 s, and one that outlasts them fails by name; the run goes on. A test that
  takes half a second or more is logged.
- **A test starts on a clean page**. The tests share one page, so what a test leaves is
  taken down when it ends, passed or failed: a mount's `done` is made with `atEnd(fn)`, which
  the runner calls if the test didn't, and the test stage (`testStage`) closes whatever is
  still on it through the stage's own close, so its stack is empty and the next dialog opens it
  again. A test that fails before its `done()` fails alone, not the tests after it. The frame
  takes its page's stage, keys and tooltips, so its tests make it in a page of its own, an
  iframe whose window loads its own modules (`frame.helpers.js`).
- `go test ./web` serves the UI, runs `test.html` in a headless Chrome or Edge, which posts that
  it has started, each test as it begins with the failures so far, then its result, and fails
  on any failed test. The browser has a minute to start. A run with no post for 30 s fails
  naming the test that blocks the page, and one past five minutes fails where it got to: either
  way with the failures so far. Without a browser on the machine, it skips; CI has one on Linux,
  and a release's run one on Windows. A test doesn't assume less motion is off: the Windows
  runner asks for it. A module whose behaviour turns on it takes it as an option, and its tests
  pass one; a test through a place checks only what is the same either way.
- **Static checks** in the same Go test, with no browser: banned APIs (`innerHTML`, `eval`, …),
  colour literals outside `tokens.css`, inline `<script>`, `style=` or `on…=` attributes in HTML,
  `!important`, an import that breaks the layers, a CSS file outside its layer, and `overflow:
  auto` outside `.scrolls`.
- **The tokens** (`web/tokens_test.go`, no browser): every token in `tokens.css` is named in
  design.md, set once, and each colour's value is its "Colour" table's (a wash as its colour at
  its share, "`#FFFFFF` at 2.5 %"), each size and time its table's, and each step of type its
  size, line, first weight and family.
- **Every pair meets its ratio** (`TestTokensMeetContrast`, no browser): the test reads
  `tokens.css`'s values and works out the WCAG ratio of each pair design.md's tables put together
  (a word's colour on each surface its Use names, a wash put over the ground under it first):
  words at 4.5:1, marks and control edges at 3:1, and `--on-main` on `--main`, `--main-hover` and
  `--main-press` at 4.5:1. The pairs are listed in the test. A pair under its ratio fails, named
  with both values; design.md names the lowest.
- **Nothing changes size** (`TestNothingChangesSize`, `web/gallery_test.go`): the gallery in
  headless Chrome over the DevTools protocol (`web/cdp_test.go`), at 1440 wide, each sample's
  `data-force` state forced; every sample in a group must match the first to 0.5 px, every
  element and text node the same size in the same place. It skips without a browser.
- **Contrast themes** (`TestContrastThemes`, `web/contrast_test.go`): the gallery under
  `forced-colors: active`, emulated over the DevTools protocol, held to the contrast themes'
  rules (CSS, above; design.md, "Contrast themes"). `TestRingsAreOutlines` fails a ring rule that
  sets `box-shadow`. Windows' own themes aren't looked at by hand, so the
  emulation is the check; Chrome's emulated palette is one light and one dark theme, not
  Windows' four.
- **Smoke tests** of whole screens (`web/smoke_test.go`, the harness, and a file for each place)
  run the real server and the services it uses over an empty data folder, wired as `app.Run`
  wires them, less what the screens it drives don't use (the output folders, sample pictures,
  the update check, and the services' pacing but in Downloads' tests); the folder dialog, the
  places searched for installs, the page's saved state and the links' servers
  (`internal/testserver`) are stand-ins. `app.Run` itself runs headless in `internal/app`'s
  tests. They drive a headless Chrome or Edge over the DevTools protocol (`web/cdp_test.go`,
  with a small WebSocket client of our own), so key presses are real and a keyboard-only walk is
  one. Any console error or uncaught exception fails them, but a failed load that says the
  machine ran short of sockets (`net::ERR_NO_BUFFER_SPACE`), and they log the time from an event
  to the screen.
- **A window's new size is waited for.** `Emulation.setDeviceMetricsOverride` and its clearing
  return before the page has seen the new size; a step whose effect depends on the width (the
  right pane as a sheet, the sidebar behind the rail) waits first for the frame's layout to say
  so (`is-sheet-pane`, `is-narrow-side`), or it lands on the old layout.
- **A step puts there what it looks at.** In a walk whose earlier steps leave things behind, a
  step that checks something on the screen brings it there itself, as a person would: Tidy up's
  plan shown by picking a row, not as an earlier step left it. Which action ran where, and so
  what it left, turns on the machine's speed. A step on one of Tidy up's rows clears the
  picks first: they are every list's, and a fix an earlier step set on another row stays picked
  until a plan is applied.
- **Beside the boards**: a screen an issue changes is put beside its board (conventions.md,
  "Tests") from the running app or a smoke test's page (`Page.captureScreenshot`), and a changed
  component beside the board that draws it from the gallery; the maintainer does this, not `go
  test`.
- **Which tier.** The unit tests' run, the static checks and the tokens' checks are in
  `go test -short`; everything that drives a browser over the DevTools protocol (the smoke
  tests, the gallery's size check, the contrast themes) is in the full run only.
- **A test of a numbered answer** has the later ask open nothing (refused, or failed), so only
  the numbering can drop the earlier answer: else the later ask's dialog stops the earlier one,
  and the test passes with the numbering taken out.

## Performance

The UI's part of the budgets in [performance.md](performance.md): no more than about 80 row
elements per list, one render per animation frame, nothing synchronous over a few milliseconds
in a handler, no layout reads in loops (read, then write; a part that must read to fit itself
fits once a frame, not once an event), filtering, sorting, grouping and counting on the server,
and from an event on the server to the screen within 100 ms. A list's rows are placed from their
heights, never measured but for a Log line opened to be read whole; motion runs on the compositor (`transform`, `opacity`), and only a
control's colours, easing under the pointer, repaint, that control alone.

Three rules, each of which costs more than the page's script when broken:

- **No style of its own on an element that is one of many.** The browser styles an element as
  it styled the last one like it, unless what is declared for it is its alone: an inline
  `transform`, `top` or custom property that differs row by row. Then it, and everything in it
  when it sets what they inherit, is worked out from nothing. What differs goes on a bare
  wrapper (the list's slot), or is one of a few values.
- **A custom property goes on the element that reads it, or as near as can be.** Set on a
  container, a new value has everything in the container styled again: the Pictures view's
  `--tile-w` is written only while tiles are shown, on the list, not the frame.
- **No transition on every element, and none on a custom property where it isn't needed.**
  While a custom property animates, its element and all in it are styled again each frame. A
  transition on `*` that `:hover` starts runs on every element the pointer crosses.

`node scripts/profile.cjs` measures these on the running app, scenario by scenario, and
`--trace` says which pass styled how many elements and what ran it ([performance.md](performance.md),
"Measuring"). Style far over script, with hundreds of elements a pass, is one of the three.
