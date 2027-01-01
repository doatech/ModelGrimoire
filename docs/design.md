# Design

How Model Grimoire looks and behaves. The maintainer's design canvas ("Model Grimoire — Quiet
dark", which is private) draws it: 34 boards in seven rows, one row for each part of the app, and
two notes, "How it moves and answers" and "The rules behind the details". Each place below names
the boards that draw it. Contributing doesn't need the canvas: build from this doc and the app's
own components, and the maintainer puts a changed screen beside its boards. What has no board is
built from the same components, and its section says what it holds. The boards still show the first
greys, a line over and under each group head, a ring round each pill tab, panes ruled off by a
line, the first Tidy up and Settings icons, the rail beside the sidebar, the base model's and the
precision's pills in rows, a smaller Overview and no summaries; where they differ from this doc,
this doc is right.

The direction: a quiet, dark desktop tool for people with hundreds of models. One content panel
on a near-black window, one sidebar with the places and, under them, what the place shown holds; grouped rows that
say what each model is in a few words; colour kept for state, so the eye goes to what is working,
done, new or needs the person. The greys are neutral, and what belongs together is told by its fill
and its place before a line is drawn; the way about is dimmer than the work. Inter for words, the shipped mono face for what a machine wrote.
It is used with the pointer first and works fully from the keys Windows users already know.

## Principles

1. **One meaning per signal.** Colour is only ever a state: amber working, green done, orange
   needs you, teal new, blue selected, red deletes. Each state has its own shape as well, so it
   reads without colour. Kinds of model are shapes with no colour; base models are plain tags.
2. **Say a thing once.** An update shows as one tag on the row and one notice on the model's
   page. Nothing sits on screen for good asking for attention: no banners across a place, no
   badges that count what needs doing on the rail.
3. **Show it before it happens.** Moving, deleting, tidying and adding all list exactly what will
   change first, and run only on a clear yes. Switching a rule on says what it would do now.
4. **The rare and the irreversible look different.** Deleting for good has a red edge and a box
   to tick. In dialogs the action comes first and Cancel last, as Windows does, and focus starts
   on Cancel when files are deleted. Deleted files go to the Recycle Bin wherever there is one.
   A cancelled download's partial file goes for good with neither the edge nor the box: the
   Cancel… dialog says so under that choice.
5. **Few choices at a time.** One light button a screen, for the thing most likely wanted. Menus
   in groups of four or fewer. Less used actions sit under More.
6. **Readable and reachable.** All text is at least 4.5 to 1 against its surface (the lowest
   measured is 4.68), control edges at least
   3 to 1 (a field that only narrows a list says what it is by its words), every target at least 24 px, and every
   control has a visible keyboard focus ring.
7. **Answer at once, in words.** Every press answers within 100 ms. Work that takes longer shows
   progress where it was asked for and says the step it is on and what comes next. What happened
   is a plain sentence ("Moved 2 models to loras / SDXL / styles."); the jargon (HTTP status,
   retries, hashes) is in the log.
8. **Motion answers the person.** No state changes the size, the weight or the place of anything
   round it. What moves says what happened: what acts eases to its hover and gives a little when
   pressed, what is chosen glides there, a gallery is dealt as it is first shown, a picture flies to
   where it goes on being seen. Little of it is for its own sake, and that only where a picture
   is, or where something good was finished: a tile leans to the pointer, a model's page takes
   its picture's light, a favourite and a finished download throw a few sparks. All is short and
   usable from its first frame.

## The frame

Every place shares one frame (every board but FirstRun and FirstRunScan):

| Part | Size | Holds |
|---|---|---|
| Title bar | Windows' own | the app's icon, "Model Grimoire" and Windows' three buttons, in Windows' dark colours |
| Rail | the top of a 240 column on `--base`; 48 wide under 900 | Search and Add a model, then the places: Library, Downloads, Tidy up, Activity, Settings |
| Sidebar | the rest of the column | the place's own groups; the drive's free space at its foot |
| Panel | the rest, inset 8 from the window and the sidebar | one content panel on `--panel`, `--radius-panel`, a 1 px `--line` edge |
| Bar | 48 tall, the panel's top | where you are, the view's own buttons, and what it shows in a few words at the right |
| Tab row | 44 tall | pill tabs that choose what the list shows, then the view's controls at the right |
| Rows | 36 group heads, each a round band set in 8, 44 rows | the list, in groups |
| Right pane | 264 to 340 wide, where a board shows one | a card: the details of what is chosen, or the plan |

**The rail** is the places, at the top of the column: 12 down and 12 in. First Search, a button
that looks like the field it opens: 32 tall, `--radius-md`, on `--box` inside a 1 px `--line`, its
icon and name in `--muted`, its key at the right ("Ctrl+F"), and beside it, 6 apart, Add a model
(+, 28 and round, on `--hover` with `--ring-pill`, a pill's `--pill-hover` under the pointer and
`--pill-on` pressed), which opens the add box from every place. Then, 12 under, the places as 28
rows, 8 in, `--radius-sm`: a 16 icon in `--muted` and the name in `--text-3`, `--hover` under the
pointer. The place shown is `--text` at `--weight-medium`, its icon `--accent-text`, with no
ground of its own, which the item under it has; at its right is its More (…, the place's menu)
where it has one. Downloads carries a 6 dot at its right: `--working` while anything
downloads, `--needs-you` while a download waits for the person (which wins), with how many before
it in `--muted`; its name for a screen reader, and its tooltip, say what ("Downloads: 2 need
you", "Downloads: 2 downloading", "Downloads: 1 waiting"). Activity carries the
same dot in `--working` while work on the models runs (the Library's Working: a scan, identifying,
an update check, a move…), its tooltip saying what ("Activity: Identifying 12 of 35"). No other
place has a mark, and a row whose name says all has no tooltip. The app's own icon is the title
bar's, not the rail's. A rail place pressed shows what was last shown
there (a model's page too); pressed where a page within it shows (a model, in the Library), it
shows the place's own list that page was opened over.

Under 900 the rail is 48 wide and its icons stand alone, each in a 32 square, `--radius-md`, 4
apart, the current one on `--ghost-hover`, named by a tooltip to its right, the dot at its top
right ringed 2 in `--base`, Settings at its foot.

**The sidebar** follows the place, 20 under the rail and 12 in; its parts 20
apart. As a sheet (under 900) it has a head of its own, a 28 row, 8 in: the place's name at
`--type-place` in `--text-2`, then More and Add a model, which are the rail's else. First, a place's own field where it has one (Settings' Find a
setting), which stays as the groups scroll. Then the place's items as 28 rows, 8
in, `--radius-sm`: a 16 icon in `--faint` (its name beside it says the same), the name in `--muted`, a count or value at the right in
`--type-label`; the current item is `--text` on `--hover`, its icon `--accent-text`, as an item's
is under the pointer. Where the item is a state (Running,
Needs you, Missing files) a state's shape takes the icon's place, in the state's colour while the
item has a count; with none it takes the item's colour like an icon, and a working circle stands
still at its third: only something running turns. A group is a 28 label at
`--type-label` in `--muted` with a small caret that folds it (its state kept with the page). At
its foot, 8 in: the drive's letter ("D:", the library folder's name where no letter is known)
and its free space ("412 GB free") at `--type-label` in `--muted`, over
a 3 meter (`--track-soft`, the used part `--faint`), for the drive of what the place shows: the
folder in view in the Library, the first download's in Downloads, else the main library folder's.
Over it, as the sidebar's parts are apart, in every place while work on the models runs (as the Library's bar says it,
Library, "Working", once it has run 400 ms): a button, 8 in and `--radius-sm`, of a line at
`--type-label` (the working circle, filling as it goes or turning with no end known; its words in
`--text-2`, "Identifying 12 of 35"; its count in `--muted` where the words don't say it, "1 of
3") over a bar as wide as the sidebar, empty while no end is known; `--hover` under the pointer, it shows Activity › Running.
When the groups don't fit, they scroll between the rail and the foot.

| Place | Sidebar |
|---|---|
| Library | All models, Favourites, Recently added; **Views** (saved filters); **Kinds** (six, each its shape); **Collections**; **Folders** (a tree per library folder) |
| Downloads | Queue with its count, History, Log; **Limits** (Speed, At once, Connections, Hours, each with its value); **Sites** (each paced site and its requests in use, "2 of 2") |
| Tidy up | Free up space with what it could free, Updates, Missing files, Unidentified, Leftovers with their counts; Storage; **Automatic** (the four rules as switches) |
| Activity | Everything, Running, Needs you, with counts |
| Settings | Find a setting (a field); Library, Downloads, Files beside models, Pictures, Accounts, Automatic, Advanced, About |

Search has no sidebar of its own: it opens over the place shown (Search).

**The panel** is where the work is: one surface on `--panel`, `--radius-panel` (12), a 1 px
`--line` edge, 8 from the window's right and bottom and from the sidebar, 8 down from the title
bar. Everything in it scrolls under its bar and tab row, which stay.

**The bar**, 48 tall over its 1 px `--line-soft`, 16 in on the left and 12 on the right, items 8 apart. On the left, where
you are, as a breadcrumb: the place's or the view's 16 icon in `--muted` (a state's shape, in the
same colour, where its sidebar item is a state, as Tidy up's Missing files), then the place
("Library", `--muted`, a link back), a 12 chevron, and the view's name at `--weight-medium` in
`--text-2` ("LoRAs"); then the view's own 28 icon buttons (the Library's pin; More). On the right, what it
shows in a few words in `--muted`, one fact or several 12 apart as a row's facts are, never
joined by a dot ("38.4 GB", "Checked today at 09:10"), then the view's switches (List and Pictures in the Library). A place with nothing
to say there says nothing.

**Pill tabs**, under the bar, 8 in and 8 down, 2 apart: 28 tall pills, 10 in,
`--type-label` at `--weight-medium` in `--pill-text` with no fill (`--ghost-hover` under the pointer), a count after
the words at 400 in `--muted`. The chosen tab is `--text` on `--pill-on` with `--ring-pill-on`,
its count `--count-on`. Tabs choose what the list shows (the Library's base models, Downloads'
All, Needs you, Done today, Tidy up's reasons, a model's Overview to Metadata). At the
row's right end, after a space, the view's controls as pill buttons in `--text-3` (Filter,
Display, Pause all, Pick the safe ones) and at most one main button. More tabs than fit scroll
sideways under a 24 fade on the side that has more, the chosen one kept in view, and a pill
after them says how many are out of view ("3 more", its 10 chevron in `--muted`): it opens a
list of those tabs, each with its count at the right, and choosing one chooses it. A tab row with no tabs draws no band: its
controls sit at the bar's right, before what the bar says, and go back to the row when tabs
come back, focus staying on the one it was on.

**Rows**, grouped. A group head is a 36 tall band on `--group-head`, `--radius-md`, 8 in from
the panel with 1 clear over and under it, its words 16 in, 8 apart: a 14 state shape
where the group is a state (Downloads, Activity), its title at `--weight-medium` in `--text-2`,
its count in `--muted`, and at its right a line on what the group has in common in `--muted`
("Safe: the original always stays"). A row is 44 tall, its fill (under
the pointer, selected) set in and round as a head's band is, chosen rows that touch one block; its
words 16 in, its parts 12 apart: a 24 box where
rows are picked (Tidy up), a 28 picture square (`--radius-sm`; where rows are selected it holds
their box, Library, "Selecting"), the name at `--weight-medium` in
`--text`, what it is in a few words in `--muted` (filling the room, cut at its end: facts, each
words of its own 12 apart and never joined by a dot, a folder's after its 14 folder icon), then tags,
numbers in fixed columns (size 56, date 64, both right-aligned) and at most two small buttons. A
group with nothing in it isn't shown. A row that arrives fades in; the rows below move at once.

**The right pane** is a card at the panel's right, under the tab row: on `--box` inside a 1 px
`--line-soft`, `--radius-box`, 8 in from the panel's right and foot and its top level with the
first group head's, 20 in (12 for a model's details, whose card is only as tall as they are): a
model's Details, a download's progress, Tidy up's plan. With no tab row, the list and the pane start
8 under the bar. A sheet pane is on `--panel` with its own edge instead. It is part of the panel, not a layer,
and scrolls on its own, down only: nothing in it is wider than it, a long word or file name
breaking anywhere. The list takes the room first: a pane keeps its least width until the list is
wider than 480, then grows a thousandth as fast. Under 1100 it becomes a sheet (Narrow windows).

**What floats.** Popovers (Display options, Filter, a select's list), menus and tooltips are
level 1 on `--raised` with `--shadow-pop`; dialogs and Search are level 2, over `--scrim`, with
`--shadow-dialog`. The add box, the selection bar and messages float over the panel without a
scrim (Components).

**Notices.** What needs saying inside a page, never across a place: a 10-radius strip on
`--notice`, 12 in, a 8 state dot, the lead at `--weight-medium` and the rest 8 after it in
`--muted` on one line, no dot between them ("Your settings couldn't be read, so the defaults are
in use." then "The file was kept as settings.json.broken."), then its buttons
(a ghost, then a pill). One at most on a page; it goes when it is answered. The model's update
(Overview), a data folder others can change ("Other users of this PC can change the folder the
app keeps its data in.", Keep this folder; Settings › Advanced, and first run's Folders step) and
settings that couldn't be read (heading each Settings section) are notices. The last two are also said once
at start as a problem message (Components, "Messages"), whose Show goes to the notice.

**Empty.** In the middle of the panel, at most 360 wide: a small drawing of what would be there
(three 40 × 52 tiles, the last dashed in `--edge-soft`, holding in `--muted` what answers the
empty: a + only where adding is the answer, as in No models yet and Nothing downloading; a tick
where there is nothing to do, as in Nothing to free up; the update arrow where a check would
find something, as in Not checked yet; nothing where none of these is, as in what can't be
read), a title at `--type-heading`
("Nothing in Product shots yet"), what to do at `--type-reading` in `--muted` ("Drag models here
from the library, or select some and choose Add to collection."), then one main button and a
ghost (Open the library, Remove this collection), 16 below. The bar's line says nothing. A
list with no match says so in one line in `--muted` where its rows would be, with Clear the
filter. A view, a collection or a library folder an address names that isn't there (removed,
or never was) is empty the same way, "This collection isn’t in the library any more" (a library
folder's: "It was removed from Settings › Library."), with Open the library, and shows no rows,
never the whole library's. Can't be read is said in words, with Try again, never
in red (Empty).

**Being read.** A list that is still being filled says what it reads and how far, in the bar
("Scanning 128 of 198", the working circle filling beside a 120 bar, Stop), and
shows what it has as it comes (Scanning, Library). A list or a page whose read passes 400 ms says
so where its rows would be, the working circle turning before its words ("Reading the list…",
"Reading its details…", "Reading what happened…"), and its blank rows breathe.

## Places

### Library

Boards: Main, Display, Filter, Select, Pictures, Search, Menu, Move, Delete, DeleteForGood,
Empty, Scanning.

- **Sidebar**: All models, Favourites and Recently added first (no label), each with how many
  models it holds at the right, as every item below has. **Views**: saved
  filters ("Updates available", "Not used in 90 days", "Unidentified"), each with the filter icon
  and its count at the right; a view is made with Save as a view (Filter) and named in a 520
  dialog. **Kinds**: Checkpoints,
  LoRAs, VAEs, ControlNets, Embeddings, Upscalers, each with its shape (Icons) and its count; a kind with no
  models isn't listed. **Collections**, each with the collection's bookmark and its count, Favourites being the one
  above; + in its label makes one by name. **Folders**: a tree for each library folder (12 in a
  level, its count at the right), folded at first, but open down to the folder shown; choosing one shows its models.
  In its label, where a folder has folders inside, a 24 icon button unfolds every folder (two
  chevrons apart, "Unfold every folder"), and once every one is open folds them all (two
  chevrons together, "Fold every folder"); the tree stays as it is left while the app runs. A row's menu
  (Menus) acts on the folder or collection. The current item is the view shown. Choosing it
  again changes nothing, nor does the breadcrumb's Library on All models or the rail's Library:
  the list keeps its rows, its scroll and its selection.
- **Bar**: the breadcrumb (Library › LoRAs), the pin (Pin to the sidebar: the item shown, a
  view, a kind, a collection or a folder, joins the sidebar's first group; once it has, the pin
  is filled in `--text` and reads Unpin from the sidebar; the star is only ever Favourites),
  More (the view's menu: Rename this view…, Remove this view…, Select all); at the right what
  the models shown weigh ("38.4 GB", nothing for none: the tab row's chosen tab counts them)
  and two 28 icon switches, List and Pictures, the one shown in `--text`, the other `--muted`.
- **Tab row**: the base models in what the view holds, each with its count (All 162, SDXL 96,
  Flux 38, Pony 21, SD 1.5 7), a base with none left out; then each filter applied as a pill of
  its own, its key in `--muted` and its value in `--text` ("Last used over 90 days ago"), the
  value as the app names it elsewhere where it knows it (a kind as the sidebar does, a base model
  as its tab, a collection, a library folder or a folder as they are named: "Base model SDXL"
  for `base:sdxl`), else as typed, with a 16 × (Remove this filter); at the right, Filter by
  name, Filter and Display. Filter by name is a 28 field shaped as a pill, 200 wide, on `--field`
  inside a `--line` edge: the 14 search icon, then "Filter by name" in `--muted` or the words typed
  in `--text-2`. What is typed is the query's words (spec § 6, "Searching"; what would read as a
  filter is taken as a name), written into the view's filters 150 ms after typing stops (at once
  on Enter), so the rows, the base models' tabs, the bar's size and Save as a view follow; it
  keeps per view as the filters do, and shows the words the view's filters hold, which aren't
  pills of their own. Esc clears it, then leaves it; it never opens Search (Ctrl+F does). What
  doesn't fit gives way before Filter, never under it: Filter by name first, down to 128 (its
  placeholder whole), then the base models, then the filters, each scrolling sideways with no
  bar, as pill tabs do.
- **Rows** (Main): grouped by Display options' Group by (by date added: "This week", the month,
  "Earlier"). A row: the model's first picture as the 28 square (`--track-soft` with the kind's
  shape in `--muted` for a model with none; an adult one covered, `--pill-on` with no picture);
  the name; then, as Display options choose, and none joined to another by a dot: after the
  name, its version and its folder in `--muted`, each words of its own 12 apart, the folder after
  its 14 folder icon ("v1.2", "loras / SDXL"), the folder also on a row whose name another row
read has (two copies of "sdxl_vae"), so the two can be told apart; at the right its tags: an update, a 22
  tag with a 6 `--new` dot ("1.3 is out"), and a missing file, the tag in `--needs-you`'s shape and
  words ("File missing"), both whatever Display options choose, as each says something to do; then the parts shown as columns, words with no ring, each a fixed
  width in `--muted` read from the left, empty where the model has none, so they line up down
  the list: Kind (104, "LoRA"; not in a list of one kind or grouped by it, nor where the list is under 880 wide), Base model (96, "SDXL", in
  `--text-3`), Precision (48, "fp16"; a mixed file's first type and a plus, "int8+", the whole in
  its tooltip), LoRA dim (56, "dim 32"), Source (88, "Civitai"), Times used (96, "used 3 times"); then the size (56) and when it was added (64: "Today",
  "Yesterday", the weekday within the week, then "28 Nov"). A favourite has a
  small filled star after its name. The pointer resting 400 ms on a row's square shows its
  picture larger beside it, 8 to its right: 160 wide at 3:4, `--radius-md`, `--shadow-pop` over a
  1 px `--line` edge, fading in as a popover does; it takes no pointer and goes as the pointer
  leaves the square, at a press, a key or a scroll. A model with no picture, or a covered one,
  has none. Under the pointer or with focus the row is `--hover` and
  three 28 buttons take the tags' place at its right: Add to Favourites (In Favourites, filled,
  on one that is), Add to collection, More (the row's menu). A click opens the model (A model).
- **Display options** (Display): a 320 popover under its pill, 8 from the panel's right, 6 in,
  `--radius-lg`. Three 32 rows, each a label in `--muted` and a small select pill at the right:
  Group by (Date added, Kind, Base model, Folder, None), Order by (Newest first, Oldest first,
  Name, Largest first, Last used), Row height (Comfortable, 44; Compact, 36). Under a line, "Show
  on each row" and the parts as 24 toggle chips, on in `--text` on `--pill-on`, off in `--muted`
  on no fill: Version, Kind, Base model, Precision, Size, Date added (on to start), LoRA dim, Folder,
  Source, Times used (Author and Trigger words are drawn on the board, but the list's rows don't
  carry them, so they aren't offered). In the Pictures view it holds Order by alone, and under
  "Show on each tile" the parts a tile draws: Base model, Precision, Size. The pill reads in
  `--text` on `--pill-on` while it is open. The choices are kept with the page: one set for the
  whole Library, so the list keeps its shape from one sidebar item to the next, and a saved view
  its own once they are changed there.
- **Filter** (Filter): a 300 popover under its pill, 6 in. A 32 field, "Add a filter…", which
  narrows the list under it; then the kinds of filter as 32 items, words alone (no icon at hand
  meant only its filter): Kind, Base model, Folder, Collection, Added (each › to its values in a
  list beside it), Last used (its value in `--muted` at the right once set, "over 90 days ago"),
  Has an update, Not identified. Under a line, "Query" and the query in a mono field, its
  placeholder "kind:lora unused:90d" (spec § 6, "Searching"): choosing writes it, typing in it changes the choices, and a query that can't be
  read takes the invalid edge and says why under it, the list staying as it was. At its foot,
  Save as a view (a ghost pill) and Clear (a ghost at the right).
- **Selecting** (Select): Space on the row with focus, a click with Ctrl or Shift, or a click on
  the picture square selects. The box is the square's: under the pointer it takes the picture's
  place, its edge brightening as an off box's does, and once anything is selected every row's
  square shows it in place of the picture, ticked on the selected rows, which wash in
  `--accent-wash`; nothing moves as selecting starts or ends. The
  selection bar rises: 44 tall, 6 in, `--radius-lg`, on `--raised`, 20 above the panel's foot and
  centred. "3 selected" at `--weight-medium` and what they weigh ("678 MB") in `--muted`, with a
  × (Clear the selection); a 20 `--line`; Move, Add to collection, More (Check for updates,
  Identify, Mark ›, as the selection takes them); a 20 `--line`; Delete in `--danger`'s
  words. While it shows, the list's end has room for it (its 44 and 20 under and over it), so the
  last rows scroll clear of it and a row the keys bring into view stops above it; the room goes
  with the bar once it is out of view, so no row moves.
  Esc clears the selection. A group head's own box isn't drawn: Select all (the view's
  More) and Shift with a click take many.
- **Pictures view** (Pictures): the same models as tiles, as many to a line as fit at 168 wide,
  16 in, 16 apart and 24 between lines, filling the line. A tile is the first picture at 3:4 on
  `--radius-box`, its update tag over the top left corner on `--raised` ("1.3 is out"), then the
  name at `--weight-medium` and 4 under it the base model and the precision as words with no ring, 8 apart,
  and the size at the right, all at `--type-label` in `--muted`, as Display options choose (one too long for the tile is
  cut at its end; the precision, where it doesn't fit whole beside the base model, is left out). The list isn't grouped there, so Order by is the whole order and no head is
  drawn. An
  adult picture is covered until a click; a model without one shows, in the middle of
  `--box` inside a 1 px `--line-soft`, so it steps back from the pictures beside it, its kind's shape at 32 and 8 under it the kind's name at `--type-label`
  ("LoRA"), both in `--muted`, the shape's stroke still 1.5.
  Tiles take the rows' states. Under the pointer the picture takes a 2
  `--edge-soft` ring 2 out and rises a little in its frame (Motion), and the row's three buttons
  show over its bottom right corner, 6 in, on `--raised` with `--ring-tag`, as its 24 box does
  over the top right: both there too with focus in the tile or its menu open, the box while
  anything is selected. A click on the box selects; a selected tile's ring is `--accent`, inside,
  over its wash.
- **Row menu** (Menu): from a right click, the row's More, the menu key or Shift+F10. 248 wide,
  4 in, `--radius-lg`, items 32 with their 16 icon in `--muted`, in groups under 1 px lines:
  Open, Open its page on Civitai (or Hugging Face; the arrow out of a box, for a model a service
  is known for) | Add to Favourites, Add to collection (›), Move…, Rename the file | Check for
  updates, Identify, Identify from a link… (which asks for the page's link in a 560 dialog), Show
  in folder | Mark as adult (Unmark as adult on one that is), Mark (›: Keep, Remove, Clear the
  mark) | Offload… (the tray; for a model its service can give again), Bring back (the download
  arrow; for one offloaded), Delete… (in `--danger`). A selection's menu has both Offload… and
  Bring back; the selection bar's More has Check for updates, Identify | Mark as adult, Mark. Each
  item has its own icon, never another's: the trash is Delete, the pencil Rename the file, the
  folder Move and Show in folder, the flag Mark, the crossed eye Mark as adult; an item that opens
  a dialog ends in "…". On a selected row it is the selection's and counts it ("Move 3…", "Delete
  3…"); Open its page, Show in folder, Rename the file and Identify from a link… act on one and
  leave a selection's menu. Identify and Identify from a link… are left out for a model a service
  knows; Mark as adult reads Unmark as adult on one that is adult, and on a selection whose every
  model is (as far as the rows read say), and choosing it then makes them not adult. A right click on another row is that row's
  alone: the selection stays, and the row holds its hover while the menu is open.
- **Rename the file** (F2, or the menu): the name becomes a 28 field in mono `--type-mono` on
  `--field`, drawn where the words are, the stem selected and the extension after it in
  `--muted`, with a tooltip under it, "Renames the file on disk". Enter renames, Esc puts it
  back; a name that can't be used takes the invalid edge and says why under the field, in the
  tooltip's place, till the name is changed. It closes when focus leaves it.
- **Move** (Move): a 640 dialog, "Move 3 models", or for one model its name ("Move
  vae-ft-mse-840000-ema-pruned"). Under "To", the folders as 36 radio rows, 8 in,
  `--radius-md`, the chosen one on `--hover`: the ranked folders for these models first, three at
  most, each with its reason in `--muted` ("Holds 12 SDXL style LoRAs already", "Where the layout
  puts SDXL LoRAs"), then Another folder… (Windows' folder dialog). Under "What happens", a row
  for each model: its 28 picture, its name, and on the line under it in `--muted` from and to and
  what goes with it, each whole, words of their own 12 apart ("loras / SDXL → loras / SDXL /
  styles", "With its preview and record"; where both don't fit, the second goes under the
  first), its size at the right;
  one that will stay has its name in `--muted` and says why ("Stays where it is: a file called
  neon_noir.safetensors is there already"). The foot says only what the rows don't: "Each file is
  copied to the other drive, then removed." or "Some files are copied to another drive.", nothing
  on the same drive, and "None of them can move there." where none of several can; then Move 2
  models (Move for one; the main button), then Cancel. It runs as a job; the message that says what moved has
  Undo.
- **Add to collection**: a 320 popover from the bar, the menu or its row button: the
  collections, ticked as they are chosen (Favourites ticked where the model is a favourite: no
  read says which other collections a model is in), then a field "New collection" that makes
  one by the name typed (Enter) and puts the models in it. A choice answers in the control,
  with no message.
- **Delete** (Delete): a 640 alert dialog, "Delete 3 models?", or for one model its name
  ("Delete vae-ft-mse-840000-ema-pruned?"), under it "Their files go to the Recycle Bin on D:, so
  you can get them back." in `--muted`. A row for each model: its picture, its name, and in
  `--muted` every file that goes ("paper_cutout_v12.safetensors, its preview and record"; a file
  named as the model is isn't named again: "With its preview"), its folder on a line of its own
  after the folder's icon ("loras / SDXL"), and its size at the right. The foot, for several:
  "678 MB in 7 files"; for one, nothing, its row having its size. Then Delete 3 models (Delete
  for one; red words on `--pill`), then Cancel, which has focus. A model the delete will leave
  says why in place of its files ("Stays: its folder can't be read now, perhaps on a drive that
  isn't connected."), and the title and the button count only those that go. Delete on the keys
  opens it.
- **Offload** (Offload): a 640 dialog, "Offload 3 models", or for one model its name ("Offload
  vae-ft-mse-840000-ema-pruned"), under it "Their files go to the Recycle Bin. Their note, marks,
  collections, pictures and the files beside them stay, and Bring back downloads them again from
  their source." in `--muted`. A row for each model that goes: its name, its folder in `--muted`
  under it, its size at the right; then each that stays, its line saying why ("Stays: it came from
  a direct link, which may not have it later."). The foot: "Frees 6.2 GB"; then Offload (the main
  button), then Cancel. Where none of them can go there is no dialog: a problem message says why.
  Once offloaded, a row has the Offloaded tag (plain, no state's colour) in File missing's place;
  Bring back runs as a job: its Activity entry says how many are in the queue and why any isn't;
  the model page's Bring back is busy until that job ends. The dialog starts on Cancel, as
  Delete's does; a row that stays is dimmed. Where none can go, the message gives the first's
  reason and says the others can't either.
- **Delete for good** (DeleteForGood): when the files are on a drive with no Recycle Bin, the same
  dialog with a 3 `--danger` strip along its top and a 1 px `--danger-edge` round it: "Delete 3
  models for good?", "Drive E: has no Recycle Bin, so these files can't be brought back." in
  `--text-3`, the rows with their folders as File Explorer writes them, cut in the middle where
  long, then a 44 row on `--field` with a box, "I understand these 7 files are deleted for good".
  Delete for good stays disabled until the box is ticked; Cancel has focus. A selection on both
  kinds of drive asks once, listing which files go for good.
- **Drag**: rows (the selection, when the row dragged is in it) onto a collection in the sidebar
  join it; onto a folder they open Move with that folder chosen. A 24 chip at the pointer says
  what is carried ("3 models"); the target washes in `--accent-wash` and the chip says what will
  happen ("Move 3 models to loras / SDXL / styles"), or why it can't.
- **Working**: while work on the models runs (a scan, identifying, an update check, a move, a
  delete, an offload, reading again from Civitai), once it has run 400 ms, the bar says what it is in place
  of the size, a scan, identifying and an update check with how far in their words ("Scanning
  128 of 198", "Identifying 12 of 35", "Fetching 4 pictures", "Checking 3 of 20 for updates"),
  any other job its title; then the working circle, filling as it goes, beside a 120 bar, or
  turning alone where no end is known; for a job whose words don't count, its count after the
  bar in `--muted` ("Moving 3 models", the bar, "1 of 3"); then Stop (busy while it stops). A scan
  comes first, then what the person started, then the oldest. While models are identified, a
  row's line gives way to where its model stands: the file in hand "Identifying…" after the
  working circle, turning; one a running Identify will look up "Waiting" after the dashed ring
  (every model not looked up yet, for Identify all and identifying new files; those the Library
  asked for, by id). A tile says the same in its line.
- **Scanning** (Scanning): while a scan runs, the bar says how far ("Scanning 128 of 198", a 120
  bar, Stop). A group "Scanning now", after the working circle and with no count, holds the file
  in hand, as the scan's progress names it: a blank 28 square, the path from its library folder
  in mono `--text-3`, and two blank 8 bars on `--track-soft` where the base and size will be.
  Under it the list's own rows and heads, each model as it is scanned. (The board draws three
  files in hand with each one's step, a line under the group's head and "Read so far" with what
  is known of each; the scan says only the file in hand, and the list shows the rest.)
- **Empty** (Empty): a collection, a view or a folder with nothing in it is the frame's Empty,
  with no tab row; a collection's offers Open the library and Remove this collection, the
  others Open the library. The library with no models says "No models yet" with Add a model and
  Add a library folder. Filters that match nothing say so where the rows would be, with Clear
  the filter; rows that couldn't be read say so with Try again. The breadcrumb is "Library ›"
  and the view's name everywhere (the Empty board writes "Collections ›").
- **Narrow windows**: the Library has no right pane; under 720 wide the rows drop their tags
  and their columns, under 520 their numbers and their line.

### Search

Board: Search.

The rail's Search, or Ctrl+F from anywhere: a 640 dialog 96 from the panel's top, centred, at
`--radius-dialog`, over the scrim. Its head is 52 tall over a 1 px `--line`, 16 in: the 16 search icon and the field
at `--type-reading`, "Search models, folders and actions". Its foot, 36 tall, 16 in, under a 1 px
`--line`, says the keys at `--type-label` in `--muted`, as facts 12 apart: "↑↓ to move", "Enter to
open", "Esc to close". As it is typed, the results in groups
under 28 labels in `--muted`, each with its count after it ("Models 5"): **Models** (40 rows: a
24 picture, the name at `--weight-medium`, then in `--muted` its kind and its folder, each words
of its own ("LoRA", and "loras / SDXL" after the folder's icon), the update tag where there is one
and the base model as a plain tag ("SDXL")), **Folders and collections** (36 rows: the icon, the
folder's path or the collection's name, then "4 models", or "Collection" and "9 models"),
**Actions** (36 rows: the icon and what it does, "Add a model from a link", "Check all for
updates", "Scan for new files", "Open Tidy up"; a model's Move, Delete and Check
for updates only while models are selected, named for them, "Delete the 3 selected models…").
What matched in a result's name (a model's name, a folder's path, a collection's name, an
action's words) is in `--text` and the rest of the name in `--text-3`, by the rules it matched
by: case ignored, an accent as typed, each word typed where it is found. Never a weight: no word
changes width. Under a contrast theme the match is underlined instead.
The first row is current (`--ghost-hover`); the arrows move it, Enter opens it, a click too. A
model opens in the panel (A model), a folder or collection shows it in the Library, an action
runs. Nothing matching is one line where the rows would be: "Nothing matches “zzz”. Try fewer
letters." A search the app couldn't answer says why there instead ("Model Grimoire isn’t
responding. Check that it’s still running."), with Try again. With nothing typed
it lists the last five things opened (Recent), then the five actions run from Search most often;
an action that opens a place ("Open Tidy up", which the rail and the sidebar already offer) waits
until something is typed. While none run from Search can be listed (a new install), Actions
lists a few to start with, those that can run now: Add a model from a link, Scan for new files,
Check all for updates, Identify unidentified models. With nothing to list, one line in `--muted`
where the rows would be: "Type to find models, folders and actions." Esc or a click beside it
closes it, and focus goes back where it was.

### The add box

Boards: Add, AddMany, Workflow.

Opened by Add a model (the sidebar's +), by pasting a link anywhere but in a field, by dropping
links, a `.txt` of them, a picture or a workflow on the window, by a `modelgrimoire://` link, and
by the message a copied link brings ("You copied a Civitai link.", with Add it).
It floats at the panel's bottom right, 16 in, 680 wide, at most the panel less 32; beside a
right pane (a download's, the plan, a model's Details) at the list's bottom right instead, 16
from the pane and at most the list less 32, so the pane's foot stays in reach: `--add`
outside, `--radius-add` (21), `--shadow-dialog`, 6 under its well. Once it holds several links
or a workflow's models it is 760 wide, whichever tab shows, until it is put away, so its tabs
and Close never move as the tab changes or a row is left out. Its head is 48 tall, 12 in: four
pill tabs, **Link** (Links, with a count, when there are several), **Search**, **Workflow**,
**Folder on this PC**, then Close. Under it the well on `--add-well` at `--radius-add-well` (15). Before
anything is in it, each tab's well is one 44 line 6 in, its words where the Link tab's field
starts and at its size, `--type-reading`, so the box is one height on all three. The box grows
with its rows up to the panel's height less 32; past that the rows scroll and the foot stays at
the well's foot, and the frame's messages sit beside the box rather than above it. The page under
it stays usable; Esc or Close puts it away, keeping what was in it until the page closes.

- **Link** (Add): the field takes a link at `--type-reading` (bare, as Search's is: the box is
  what has focus), its placeholder saying what it takes ("Paste links from Civitai, Hugging Face
  or ModelScope, or a file link"), with no line under it; once it is looked up
  the well shows what it is, without the field (a paste anywhere adds another). Its title line:
  the kind's shape and the model's name in a tag on `--ghost-hover` (the link's icon and the link
  while it isn't read), then where it is from, its host only, "from civitai.com", in `--muted`
  (the whole link in its tooltip), and at its end a 28 × (Leave it out). Under it, in line with
  the tag, three lines: "Checkpoint for SDXL, by SG_161222" in `--text-3`, the description, and
  where it stands as facts: "Another version is in your library" where one is, its size and what
  the drive has free ("6.46 GB", "412 GB free on D:"). No tile: the tag has the kind's shape, and
  a link's pictures aren't fetched until it is in the library. At its foot,
  two small select pills: the file ("fp16", a menu of the version's files; with one file, its
  variant in `--text-3` words with no chevron) and the folder ("checkpoints / SDXL", the ranked
  folders with their reasons, then Another…), and at the right Download with its arrow, the main
  button. Download queues it and the box closes; the queue's own row says the rest. Any other
  state is said in the third line by its shape, as a row says it below but without the link the
  tag shows, with the row's own answers or button in the foot in place of the selects; one
  handed over has no third line and says Look it up.
- **Several links** (AddMany): the well lists a row for each link, 52 tall (44 while it is looked
  up or waits; more where its question wraps), 1 px `--line-soft` between them, 8 in: a 14 slot
  for the state's shape, its 28 tile (the kind's shape; none for a link that couldn't be read),
  its name over a line in `--muted` (the whole link in the name's tooltip), the file and folder
  selects, and a 28 × (Leave … out; its tooltip "Leave out"). States: ready, the calm default,
  with no shape ("Checkpoint for SDXL"; a link to a file adds its host, "127.0.0.1:8795", words of
  its own); needs you (`--needs-you`'s mark: the question in its line, "Its file says Flux LoRA,
  its page says SDXL. Where should it go?", and its answers as pills, loras / Flux, loras / SDXL,
  Another…, which opens Choose a folder; a file only a guess names asks the same with its first
  two ranked folders); already in the library (the dashed ring, its name in `--muted`, "In your
  library" and "loras / SDXL" after the folder's icon, Show it); already in the queue (the dashed
  ring, "In the queue", "Downloading now" or "Paused in the queue", Show it); listed already (the
  same file as a row above: the dashed ring, "Listed above"); looking up (`--working`'s filling
  circle and one line in `--muted`, "Looking up huggingface.co/black-forest-labs/FLUX.1-dev" and
  "Reading its file list"); waiting its turn (the link and "Waiting"); can't be added (the mark,
  the reason, and Try again where it may pass, Open Accounts where a key or a token in Settings ›
  Accounts lets it through, or Open its page where only the page helps); a site's wait ("Civitai
  asked us to wait" and "Trying again in 0:42"). A row's size is a column of its own before the
  folder ("6.46 GB", right-aligned), and a row with one file says its variant in words where the
  file select would be. A repository with several models asks "Choose the models to download"
  with the needs-you mark, its kind left out of the Link tab's first line ("By
  black-forest-labs"), and a pill, Choose models, opens a popover, "Models to download", of its
  model files to tick, each with its size, and their config files and readme as one more
  ("Config files and readme (4)", their names in its tooltip); once one is ticked the pill says
  "2 of 6" and the folder select follows, the first ticked file's. Under the
  rows, a field at `--type-reading`, "Paste another link, or drop a text file of links". The foot
  says only what Download and the rows can't: how many rows need you, with `--needs-you`'s mark
  ("2 need you"), then the space Download takes and what the drive has free, facts of their own
  ("6.8 GB", "412 GB free on D:"); and Download 2, the main button, counting what it takes, the
  same words while it takes them. It never counts 0: with nothing ready it says Download, held
  back, its tooltip saying why ("Answer the rows that need you first", "Nothing is ready to
  download yet"). Download takes what it can and leaves the rest listed; once only rows nothing
  more can come of are left (can't be added, in your library, in the queue, listed above), the
  main button is Leave out the 2 that failed (Leave them out, where some didn't fail), which takes
  them out and puts the box away: each row said why, so no message says it again. A list stays a
  list down to its last row, so what Download leaves keeps its place and its foot. Three
  links are looked up at a time; only the first 1,000 lines are read, and a line under the field
  says so past them. Links from a `modelgrimoire://` link wait, each row only the link with the
  waiting shape, the foot "7 links to look up", until Look them up (the main button while any
  waits). The file select lists each variant once ("fp16 pruned", the version is the title's;
  Civitai's "full" left out) with its size at the right, a tag for the one used last for the base
  model ("Last used") and one with `--needs-you`'s mark for a pickle beside a safetensors file
  ("Pickle"); the folder select each
  ranked folder with its first reason at the right, in a list 480 wide, then Another…. A folder
  is named by its path, "loras / SDXL", its library folder first when there are several
  ("ComfyUI › loras / SDXL").
- **Workflow** (Workflow; the file's icon on its tab): a picture or a `.json` read for the models
  its workflow uses. The well's head: a file tag ("ComfyUI_00042_.png"), a tag of what was read
  ("ComfyUI workflow", "ComfyUI prompt", "A1111 parameters"), and Choose another file at the
  right. A row for each model, 44 tall: a state dot (`--done`, in your library; a `--needs-you`
  ring, missing), the name as the workflow has it in mono (250, cut in the middle), its kind in
  `--muted`, where it is (its folder after the folder's icon, "checkpoints / SDXL"; the host its
  link leads to after the link's icon, "civitai.com"; or "No link"), the dot saying whether it is
  here, and an action: Show (opens the model), Look up (puts the link in the Link tab's rows,
  whose Download queues it). After Find online, a model found is a row with a link whose where
  adds "Found by its hash" or "Found by its name"; one with pages has See the page or See 3
  pages, a 640 list dialog ("3 pages have a model named like neon.safetensors", its line saying
  a page's files are checked in the Link tab), each page its title over its address, with Open
  this page (ghost) and Look up (pill); the rest say "Not found online" or "Couldn't be looked
  up" (the service's sentence in its tooltip) in `--muted`. One in a folder ComfyUI doesn't read says so with Show the snippet.
  Files of nodes that are muted or bypassed follow under their own head, "In muted or bypassed
  nodes", marked Not needed. The foot says only what needs you, with `--needs-you`'s mark ("1 has
  no link"; "No models in the file" for one that names none), then Find 3 online (a pill with the
  search icon, while any missing model of a node that is on hasn't been asked about, counting
  them up to 20; busy while it asks), then Copy with your file paths (a
  pill with its icon; Save to Workflows too, when Settings › Library has a Workflows folder) and
  Look up 2, the main button while anything missing has a link. A file that isn't a workflow, or
  is too large, is said in the well's words ("No workflow in this file", with Choose another
  file). Before a file, the well says what it does in one line, "Drop a picture or a workflow
  .json to see the models it needs.", with Choose a file… (main) at its end; a row's Look up puts
  its link in the Links tab and says "In the Links tab" in its place. Copy with your file paths
  answers in its own words ("Copied"), with no message.
- **Search**: one line, the service (a segmented Civitai | Hugging Face), the field ("Search
  Civitai by name", Enter searches) and Search (a pill, busy while it asks); under it one line in
  `--muted`, "Type a name, then Enter. The most downloaded models come first; Look up shows a
  model's files before anything downloads." before a search, then what was found ("The 20 most
  downloaded on Civitai. More words narrow it."; "Nothing on Civitai matches “moonlit”."; or the
  service's sentence after `--needs-you`'s mark). Each model found is a row: its name (cut at the
  end, an Adult tag after it where the service marks it), over its facts in `--muted` (by its
  maker, its kind, its base, its downloads), then Open its page (ghost, after the person
  confirms the address) and Look up (pill), which puts its page in the Link tab and shows it
  there. Changing the service searches the same words there. Results make the box wide.
- **Folder on this PC**: one line on what it does, "Adds a folder where it is. Nothing is copied
  or moved.", with Choose a folder… (main) at its end, which opens Windows' folder dialog; the
  well then shows the folder after the folder icon ("D:\Stuff\models", in mono), what a first look
  finds under it as facts ("About 40 models", "61 GB"; "No models found at a first look") and its
  layout in a tag ("Forge", "ComfyUI"), and
  Choose another folder… (pill) and Add as a library folder, the main button. A folder that is
  inside a library folder, or holds one, says why with `--needs-you`'s shape and the button waits.
  Nothing is copied: the folder joins the library where it is, the box goes, and the Library
  shows the folder, its scan following.

While files are dragged over the window the panel takes `--accent-wash` with a 2 `--accent`
outline inside, and a 24 chip on `--raised` with `--shadow-tip` at the pointer says what the
drop opens ("Open the links", "Read the workflow") or why it can't ("Not a picture, a workflow or
links", in `--muted`). A `.json` can't be told from a workflow until it lands, so its chip says
"Read the workflow"; an export dropped opens Restore (Settings), told by its first bytes. A file
that can't be opened is a problem message. Messages sit above the add box while it shows.

### A model

Boards: Model, ModelPictures, ModelFiles, ModelMetadata.

A row or a tile opens its model in the panel; Back goes back to the list, which keeps its scroll
and selection. The bar: Back, a 28 icon button with a 16 arrow, its arrow 16 in where a
breadcrumb's icon is, named for where it goes ("Back to LoRAs", "Back to Downloads", "Back to
Moonlit Forest"): to where the page was opened from, a list, a place or another model, as it was
left, and Forward comes back; opened by a link, to the Library item last shown ("Back to All
models"). A tab chosen takes the place of the one before in the history, so the window's Back, the
mouse's and Alt+← leave the page as Back does, never step through its tabs. Then the model's name, alone (Back says where it came from),
the star (Add to Favourites; on a favourite, filled in `--working`, Remove from Favourites) and
More (the model's menu, as a row's in the Library: Move…, Rename the file | Identify and Identify
from a link… for a file no service or hand link describes, Unlink or Restore the previous details
where they apply | Mark as adult (Unmark as adult while it is set), Mark › (Keep, Remove, Clear the
mark) | Offload… or Bring back where it applies, Delete…); at the right, Open on Civitai (or
Hugging Face), a pill with the arrow out of a box, its tooltip "Open its page on Civitai", and Show
in folder. F2 renames its file in Files; where it can't be renamed (its file missing, a set of
files), a problem message says why ("Neon City can't be renamed. Its file is missing."). The tab row: **Overview**, **Pictures 22**, **Versions 3**, **Files 3**,
**Metadata**; at the right, Add to collection (a pill with its +).

- **Overview** (Model): a reading column at most 880 wide, centred in what the Details leave,
  32 down and 40 in. Its first picture (the one chosen to show it by, where one is) large at the
  top left, three eighths of the column at 3:4 on `--radius-box`, its own colours a soft light on
  the page close round it (the picture again under it, blurred 12 and dimmed; none for a covered
  one or a video), spent within 32, so nothing cuts it and no words are lit; and 28 to its right what the
  model is and what it is used with, read down: the name at `--type-title`, its description at
  `--type-reading` in `--text-2` (its first paragraph, where that is short; the rest is About); 20
  under them its facts in one box (`--box`, `--line-soft`, `--radius-box`), as many to a line as
  fit at 104, each its label in `--muted` at `--type-label` over its value at `--weight-medium`:
  Kind with its shape ("LoRA"), Base SDXL, Precision fp16 (where it is known), Version 1.2,
  Strength 0.8, By (a Hugging Face repository's owner), and Marked Adult (the crossed eye, while
  it is adult, by the person's mark or its service's flag); a click on the kind shows all of its
  kind ("Show all LoRAs"), on Adult takes the mark off (its tooltip "Unmark as adult"); then
  **Trigger words** (below); then, where the model is in any, each collection it is in as a 24 tag
  with its icon ("Night scenes" with the bookmark, "Favourites" with the star in `--working`),
  which shows it; in none, nothing (Add to collection and the star are the way in). With no
  picture, these head the column alone. Under them one
  notice at most, its lead alone, the buttons saying the rest: offloaded ("Offloaded", the one
  notice with words after its lead, "Its file went to the Recycle Bin. Bring back downloads it
  again from Civitai.", and a quiet dot; Bring back), its file missing ("Its file is
  missing", Open Tidy up), an update ("Version 1.3 is out", Skip, Download 1.3, whose tooltip says
  "Your 1.2 file stays until you remove it"; once queued "Version 1.3 is in the queue", Show in
  Downloads), a page gone ("Civitai no longer lists this version."), or, for an unidentified
  model, "Not looked up yet" with From a link… and Identify, the pill, as a look-up comes first,
  or, once a look-up found nothing, "Not found on Civitai or Hugging Face" with Identify and From
  a link…, the pill, as another look-up finds nothing until the service has the file (while an
  Identify pressed on the page runs, "Looking it up on Civitai and Hugging Face…" with
  `--working`'s dot, Identify busy where it was pressed, here and on Versions, until its job
  ends). One linked manually has no notice: Details' From says so. The rest of the pictures 8 under
  the first (24 under a notice), eight to a line at 3:4, 8 apart, `--radius-md`, so three are as
  wide as the first and line up under it; the eighth, when there are more, darkened under
  `--scrim-strong` with "+3" at `--type-reading`, opens Pictures. Then sections, each a head at
  `--type-heading` over `--type-reading` text, 24 apart: **Trigger words**, each a 24 tag that
  copies it on a click or Enter, 12 under the head and 8 apart, its words selectable (a tag's
  ring, `--type-label` in `--text-3`, `--ghost-hover` under `--text` under the pointer), which
  says "Copied" in its place for a moment, keeping its width; at the head's right, small pills
  that say "Copied" for a moment, keeping theirs: Copy all (the words as one line, comma-separated), and before
  it, for a LoRA while Settings › Library's Folder layout is Forge or A1111, Copy as a prompt tag
  (`<lora:moonlit_forest_v12:0.8>`, as both name a LoRA in a prompt: its file's name less its
  extension, and the service's suggested strength, else 1; its tooltip shows it); **About**,
  the service's description as text with its paragraphs and its `https://` addresses as links
  (each asks first, in a 520 dialog with the whole address in mono, its host in `--text` at
  `--weight-medium` and the rest in `--muted`; an address whose host isn't written as the
  browser reads it, in other letters, upper case or escaped, has nothing marked and the host it
  goes to as the dialog's line, "It goes to xn--ivitai-hrf.com.");
  **Your note**, which a click edits in place, saved a moment after typing stops, and what was
  typed last as its page is left, behind a save still on its way (with no note,
  Add a note… alone, a ghost button with no head).
- **Details** (the right pane on Overview, 300; under 1100 a sheet from Details, a pill the bar
  gains): what the file is and where it lives, from the pane's top, 6 × 8 rows of a label (68,
  `--muted`) and its value (`--text-3`): Size, Added ("2 Nov 2026"), Used ("In 14 pictures", or
  "–"), From ("Civitai", "Civitai" with a "Linked manually" tag, or "Direct link"), Folder
  ("loras / SDXL"), File (its whole name, wrapped before its extension where it is long). What the model is (its kind, base, precision) is the Overview's facts. Then
  "Versions", a 28 head in `--muted`: a 28 row each, a 8 ring (`--new` for one newer than any
  here, filled `--text-3` for one in the library, `--faint` for an older one), its version, and
  at the right "This model" as a tag on the one shown and "New" on the newer one ("In the queue"
  once queued); one in the library opens it, the newer one opens Versions.
- **Pictures** (ModelPictures): each group under a group head with its count, as the other
  tabs' lists: "From Civitai 8" (or "Beside its file"), the service's pictures, eight to a line at
  3:4, 8 apart, 12 down and 16 in. A covered one is `--pill-on` with "Show" in `--text-3`
  (`--muted` on `--pill-on` is under 4.5:1), named "Covered picture 2 of 11, click to show". Then
  "Yours 14": the pictures the person made with it, the newest 24, newest first. A
  click opens a picture large: a layer over `--scrim-deep`, so the page doesn't show through,
  the picture centred and as large as the window allows with 48 round it, never larger than its
  own pixels, at `--radius-md`. Along the layer's top, 48 tall: where it is ("2 of 11", at
  `--type-label` in `--text-3`) 20 in on the left, and on the right Show first (a pill, which
  becomes Shown first, chosen, on the picture the model is shown by, and is pressed again to
  give the pictures their own order; not on a covered one), Hide the prompt (a pill, where the
  picture came with one) and a 28 close, 10 in; at its left and right edges, 10 in
  and level with the middle, the previous and next steps (28 round, on `--raised`), clear of the
  picture whatever its size. What the picture came with (a sample's prompt and settings, from
  its service) is a 320 panel 24 beside it on `--raised`, `--radius-lg`, its words selectable:
  Prompt, Negative prompt and Settings, each a label in `--muted` at `--weight-medium` over its
  words in `--text-2` (the settings a 112 label in `--muted` and its value in `--text-3`: Steps,
  Sampler, Schedule type, CFG scale, Seed, Size, Model, as A1111 names them and in its order,
  then the rest it holds as they come), scrolling over its foot's Copy prompt and Copy all
  (small pills, under a `--line`, which say "Copied" for a moment, keeping their width; Copy
  all copies them as A1111 writes them in a picture, which Forge and A1111 read back from a
  paste). Hide the prompt puts the panel away and becomes Show the prompt, the choice kept
  while the app is open; a picture that came with nothing, or is covered, has no panel and no
  switch. ← and → step through them, Esc, the close or a click beside it closes it, and focus
  goes back to its tile, which shows a 2 `--text` ring while it is the one last looked at.
  Pictures not fetched yet are `--track-soft` tiles that fill as they come; "Downloading pictures is off" with Open Settings
  (Settings › Pictures, where the switch is) at the head's right when the setting is. With none,
  "No pictures yet", then "They come from its page, a picture beside it, or your own pictures
  that used it." in `--muted`.
- **Versions**: the versions of the model a service lists, as 44 rows in two groups, "In your
  library" (each named by its version, "Version 1.2", with the model's name before it only where
  that differs from this model's; its folder after the folder's icon and how many of the person's
  pictures used it, "loras / SDXL", "In 14 pictures" (nothing where none did); "This model" as a
  tag on the one shown, Open on the others) and "On Civitai" (the newer version its last check
  for updates found, "Version 1.3" with the `--new` dot and Download 1.3; "In the queue" with
  Show in Downloads once queued). Where its source says nothing of the model it is a version of,
  "No other versions are known.". For a model no service is known for, its tab has no count and
  says "Identify this model to see its other versions." with Identify.
- **Files** (ModelFiles): grouped rows. **The model** (with a count only for a set of files):
  the file icon, its name in mono, "loras / SDXL on D:" in `--muted`, a tag with `--done`'s tick
  that says how it was checked ("Matches Civitai", for a file its service knows by its bytes;
  "File missing" in `--needs-you`'s shape for one that isn't there, the plain Offloaded tag for
  one offloaded), its size, Rename, Move.
  **Beside it**: each file beside it, its name in mono and what it is in a noun ("Record",
  "Preview picture", "Trigger words", "Civitai info", "A1111 details", "LoRA Manager details",
  "Stability Matrix details", "Record, in the records folder"), who it is for in its tooltip
  ("For ComfyUI and Forge"), its size. **Other versions in your library**: their rows, named as
  on Versions, with where they are and how many of the person's pictures used them. Each file has
  its Show in folder, a 24 icon button at its row's end. **Hashes**: SHA256 and AutoV2 whole in
  mono, a 96 label column, each with a 28 copy button that answers with a tick in place.
- **Metadata** (ModelMetadata): the header read, under its summary as facts 12 apart, each a
  label in `--muted` and its value, as the Overview's (Format safetensors, Tensors 1,104,
  Parameters 57 M, Precision fp16; one not known left out), and why the kind was read so under
  them ("Read as a LoRA for SDXL: its tensors are LoRA weights for the SDXL UNet and both text
  encoders."), and under that, for a file that can run code when it is loaded, a line that says
  so: "A pickle file: it can run code when it is loaded.", or for a file of another format named
  as one "It is named as a pickle file: a tool that goes by its name may load it as one, and a
  pickle file can run code when it is loaded."; with Copy all at the right, which copies the facts one a line ("Tensors: 1,104")
  before the keys. Under them, 12 down, a 320 field, "Filter the keys", which narrows the keys as
  it is typed to those whose key or value holds it, ignoring case, and the training tags to those
  that do: each group's count follows, a group left with none goes, and the folded keys that hold
  it show under "Other keys" with their count; Esc empties it, then leaves it; with none, "No key
  or value has “moon”." where the rows would be, with Clear the filter. Then, for a LoRA whose
  header has kohya's tag counts, **Training tags** first, its count and "How many of its training
  pictures had each" at the head's right: the 16 tags most used across its datasets, most used
  first, 12 down and 16 in, 8 apart, each a 24 tag as a trigger word's on the Overview, with its
  count after it in `--muted`, which copies the tag on a click or Enter: this is how people find
  the words a LoRA answers to (counts too long to be kept whole give the scan's 16). Then
  the keys in groups (Training, Model spec, each with its count), 32 rows of a key in mono
  `--muted` (in a column of 290) and its value in mono `--text-3`, selectable; the rest folded
  under "Show the other 31 keys". With none read: "Its header couldn't be read: the file may be
  damaged or cut short.", and under it, for a file named as a pickle, the line that says so.
- **Identify from a link…** (the menu, the notice): a 520 dialog over the file's name, one field,
  "Link to its page", under it "Civitai, Hugging Face or ModelScope. Used only if a file there is
  this file.", then Identify and
  Cancel. A link that can't be used says why under the field; one taken closes it and its
  job's message says what was found. Where the page's file isn't this file, that message stays and has Link anyway…, which asks
  in a 520 dialog ("Link the model to this page anyway?", "The page's details and pictures will show
  for the model. The file on the page is a different file: nothing will be downloaded or replaced
  without asking.", Link anyway, then Cancel, which has focus).

### Downloads

Boards: Downloads, ChooseFolder, Log.

- **Sidebar**: Queue (its count), History, Log. **Limits**: Speed ("No limit"), At once (2),
  Hours ("Any time", "5 MB/s 09:00–18:00", "Only 09:00–18:00"), each a row whose value is in
  `--text-3`; Connections for each file, set once, is Settings › Downloads' alone. A click opens
  a 280 popover with that setting's control as Settings › Downloads has it: a field (Speed in
  MB/s, empty for no limit, "All downloads together, in MB/s." under it; At once 1 to 8), its
  hint under it and, for a value that can't be used, its reason, or Download hours' segmented
  choice (Any time, Slower, Only then: the first says what the row says) over From and To, and
  "Speed then, MB/s" for Slower. Each saves as it is left or on Enter. **Sites**: each paced site with requests in use ("civitai.com 2 of 2"); one that asked
  to slow down says until when under it ("Waiting until 14:32"); a site with none in use isn't
  listed, and the group goes with none.
- **Bar**: "Queue", More (its one item, Clear finished; Downloads' sidebar has no More of its
  own). History and the Log name themselves alone, as
  the Log board draws it: the sidebar takes the page back.
- **Summary**, while anything is left: how far the whole queue is, Done today's among it ("67%",
  "9.1 of 13.6 GB, 3 left"; with no size known how many are left, and no bar), at the right the
  total speed ("14.8 MB/s", drawn at most once a second, right-aligned in a width of its own) and
  when it should be done ("Done at about 14:34"), or why the whole queue waits ("Waiting for
  09:00", "Paused on a metered network", "Paused"), over a 6 bar.
- **Tab row**, while the queue has anything: All 8, Needs you 1, Done today 2, every tab always
  there and its count shown only while it isn't 0; at the right Pause all (Resume all when
  nothing runs and something is paused). A tab with none says so in one line ("Nothing needs
  you.") with Show all; an empty queue has no tab row and is Empty ("Nothing downloading",
  "Paste a link anywhere to download a model.", Add a model, Show History), and, 40 under it in
  its column, "Finished recently" at `--type-label` in `--muted` over the last 5 downloads that
  finished, newest first, each a 44 row (its kind's shape, its name, when it finished at the
  right in `--muted`: "Today", "Yesterday", "Tue 8 Dec") that opens its model, the rows one Tab
  stop; with none finished in History, Empty alone.
- **Rows**, grouped by state, each head with its shape: **Downloading** (the filling circle, in
  `--working`, standing still: its rows say how far each is): the picture (a download's is its
  kind's shape), the name, "9.2 MB/s" and "About 4 minutes left", a 96 bar, its percentage (32), and
  a 28 Pause; **Checking** (the nearly full circle, `--done`): "Checking the file", its size;
  **Needs you** (`--needs-you`'s mark): what it needs in a sentence and the one button that
  answers it, a small chosen pill, so however many need the person the screen's one main button
  stays Add a model ("Civitai only gives this file to signed-in accounts.", Add my Civitai key;
  "Its file and its page disagree about what it is.", Choose a folder…; "Civitai asks you to
  accept the terms on its page.", Open its page; a failure that won't try again by itself says why in a sentence, with Try again; Add
  my key goes to Settings › Accounts); **Waiting** (the dashed ring): a download the network or a
  site holds, saying until when ("No connection" and "Trying again in 10 s", "Civitai is busy" and
  "Trying again in 2 min"), its size and a 28 Pause; **Paused** (two bars, `--muted`): one paused
  partway is drawn as a running one, no words, its 96 bar and percentage in `--muted`, and a 28
  Resume; one paused before it started says "Not started", its size and a 28 Resume; **Up next**
  (the dashed ring): "Starts in about 1 minute" (the forecast: what runs for its time left, then
  the queue in order on the lane that frees first, at its site's speed), no words where there
  is no end to go by (its head says it), "Starts at 09:00" outside the download hours, its size; **Done today** (`--done`'s
  tick): where it went after the folder's icon and when it was checked ("loras / SDXL", "Checked
  at 13:52"; "Done at" where no hash was given), its size, a
  click opening the model, found by its file's place. A finished download moves to Done today
  with no message of its own. A click on any other row shows it in the pane; the row shown is
  `--hover` (under 1100, while the sheet is out). Dragging a row up or down changes the order (a 2 `--accent` line where it lands);
  the row's menu has Download next.
- **Row menu**: Pause (or Resume, Try again, Choose a folder…), Download next, Open its page… |
  Cancel… (in `--danger`). A finished one's: Open, Show in folder | Remove from the list (the
  file stays). Space does the first; Delete cancels, after asking.
- **The download** (the right pane, 280 to 320, 20 in): its 36 picture, the name at
  `--type-heading` on up to two lines before it is cut (a title at its end; a file's name, as a
  direct link's is, broken anywhere but in its extension and cut in the middle so its end shows,
  whole in its tooltip),
  "Checkpoint for SDXL, from Civitai" in `--muted`; its percentage at `--type-title` with "4.6
  of 6.5 GB" at the right in `--muted`, a 4 bar, and under it the same pair: "9.2 MB/s" at the
  left and "About 4 minutes left" at the right, each on one line (or its row's line in another
  state). Before its first byte (queued, paused before it started, needing a folder) it has no
  figures, no bar and no Parts: its state's line, then Steps. Parts and Steps are labels with a
  caret that folds them while the page is open. **Parts**: the file's parts as 9-tall cells, 3
  apart, 19 to a line (done `--text-3`, on the way `--part-on`, to come `--track`), named in
  words for a screen reader and in its tooltip ("41 of 57 parts done, 6 downloading, 8 MB
  each"); with no map, one line says why ("Downloaded whole.", "civitai.com sends this file
  whole, so it comes over one connection."). **Steps**: the road (Components), a line under a
  step only where it says what the pane doesn't above it: Found on Civitai (its file's name),
  Folder chosen (checkpoints / SDXL), Downloading (Over 16 connections), Check the file (Against
  the hash Civitai lists, or By its size (no hash given)), Add to your library. A step in hand
  that waits takes its state's shape, as its row's head does: Choose a folder (no line) and a
  download that failed the needs-you mark, Paused the two bars, a download waiting the dashed
  ring; only one running has the working circle. At the pane's foot: Pause (a pill), Open its
  page (a 28 icon), and at the right Cancel in `--danger`'s words. A finished download's steps
  are all done and say how it was checked and where it went ("In loras / SDXL"); its foot is
  Open (a pill), Show in folder (a 28 icon) and Remove from the list (a ghost).
- **Cancel…**: a 520 alert dialog, "Cancel Juggernaut XL v10?", what is done of it ("2.1 of 6.6 GB
  downloaded"), and two radio rows: Delete the partial file ("For good, not to the Recycle
  Bin" under it) or Keep the partial file (its `.part` name in mono under it). Cancel the
  download (red words),
  then Keep downloading, which has focus. One with nothing downloaded says "Nothing of it has been
  downloaded yet." and has no radio rows.
- **Choose a folder** (ChooseFolder): for a download that needs one, a 560 dialog, "Where should
  Neon Signage v6 go?", under it why it waits, its size and site in `--muted` ("Its file and its
  page disagree about what it is, so it is waiting. 306 MB from civitai.com."), or, where the
  file's header and its page disagree on its kind, how, once: "Its file says LoRA; its Civitai
  page says Checkpoint. 217 MB from civitai.com." Then three selects side by side, each 32 tall
  under a `--type-label` name: Library folder, Kind, Subfolder (each list A to Z, `other` and
  `none` last, but that Kind starts on the header's reading and lists the page's next; the
  subfolder's ends with New folder…, which turns it into a mono field with a ← back to the list,
  a typed folder checked as it is typed by the server's rules, Use this folder held back while
  it can't be one); the path they make in mono with the folder icon
  ("D:\ComfyUI\models\loras\Flux"); a box, ticked at first as the board draws it, "Remember
  this folder for Flux LoRAs". The foot: the drive's free space, Use this folder (main), Cancel.
  Without a disagreement it says "It has no folder to go to yet, so it is waiting."
- **History**: the downloads that finished, failed for good or were cancelled before today, as far
  back as Activity keeps (30 days), grouped by day under heads ("Yesterday", "Tue 8 Dec"), each a
  row as Done today draws it, or with what stopped it in `--muted` words alone ("Cancelled",
  "Failed: the file at the link changed"; no shape, since it won't start again by itself). The
  bar says "12 downloads in the last 30 days".
  A click or Enter opens a finished one's model; its menu has Open and Show in folder, or Download
  again (for one that failed or was cancelled, which opens the add box with its link), and Remove
  from the list for one still in the queue (one taken off the list stays in History). With none,
  one line: "Nothing downloaded in the last 30 days", where focus waits with its ring round the
  words alone; while it is read, "Reading what was downloaded…" after 400 ms; one that can't be read is Empty with Try again.
- **Log** (Log): the bar "Log", at the right "214 lines today"; the tab row Everything and
  Problems only (its count), with Copy and Show the log file at the right. The lines in
  `--type-mono` on 26 rows, 16 in and 16 apart, in columns: the time (64, `--muted`), the site
  (128, `--muted`; "this PC" for the app's own), a 6 dot in `--needs-you` for a problem (a
  warning or an error), the name it is about (240, `--text-3`, cut in the middle; empty for the
  app's own lines, and no column at all while no line shown has a name), what happened in
  `--text-3` (a problem's in `--text`), then its attributes in `--muted` as key=value, 12 apart,
  sizes as sizes ("dropped a connection  chunk=40 MB why=connection too slow"), which give way
  first where the line is too long. A click or Enter on a line shows it whole, wrapped, its name
  and each attribute breaking anywhere, the time and the site beside its first line and the lines
  under it moved down, and a second folds it: a long line is read where it is, in its own face
  and selectable, not in a tooltip. A click that ends a selection, or picks a word, leaves the
  line as it is. It is the app's whole log, as the board's start line shows, its newest 2,000
  lines. Newest at the top; selectable; the bar says "2,000 lines since yesterday" when it reaches before today. Copy puts
  the lines shown on the clipboard, the same columns two spaces apart, and says "Copied" for a
  moment. "Nothing logged yet" while
  empty, "No problems logged" for Problems only.

### Activity

Board: Activity.

What the app did and is doing, newest first, in one place.

- **Sidebar**: Everything; Running (`--working`'s shape, turning, how many rows it lists: the jobs
  running or waiting to, and the download queue while it downloads);
  Needs you (`--needs-you`'s, how many downloads wait on the person). A count of none isn't shown,
  and its shape is then quiet: in the item's colour, Running's circle standing still at its third.
- **Bar**: the view's name ("Everything", "Running", "Needs you") after the item's own shape (the
  tray; Running's circle at its third, standing still; the needs-you mark), and no words. **Tab
  row**, under Everything only: All, Downloads, Library, Tidy up: what each row is about (Library
  holds moves, deletes, renames, scans, exports and restores; Tidy up its plans, rules, update
  checks and identifying). An update of the app itself is under All only. Under Running and Needs
  you, too little to sort, the list sits right under the bar; with nothing at all, so does Empty.
- **Running** (its head with `--working`'s circle at a third, standing still, and no count: the
  sidebar has it; under Running itself, no head, as the crumb names it): each job as a 44
  row: what it does at `--weight-medium` ("Identifying 9 models"), the step it is on in `--muted`
  ("glass_morph.safetensors", "Fetching 6 pictures"; "Waiting to start" for one waiting its turn),
  how far in words ("3 of 9", `--muted`, right-aligned in a 112 column, so the counts line up
  from row to row), a 96 bar (its place kept, empty, while no end is known), and Stop (a small
  pill). A job stopping says "Stopping…", its Stop disabled and keeping focus, its tooltip "It
  stops once the file in hand is done."; stopped, it leaves with no message: nothing came of it.
  While something downloads, the queue is one more row of the same shape, so Running is all the
  app is doing: "Downloading 2 files", how far the queue has got ("1.4 of 6.9 GB", what is in it
  today, done today included, as Downloads' bar counts it), its bar, and Show (Downloads › Queue)
  where a job has Stop, both 56 wide at least so the bars line up. The queue itself stays
  Downloads'.
- **Today**, **Yesterday**, then a date ("9 Dec"), heads with no count: an entry a 44 row, a 8 state mark
  (`--needs-you` ring, waiting on the person; `--done`, done; `--new`, something new; `--faint`
  ring, nothing changed; the needs-you shape at 12 in `--muted`, a problem), its sentence in `--text-2`, one small button where it helps, and the
  time (48, `--muted`) at the right. The sentence says what came of it ("Moved 2 models to loras /
  SDXL / styles. Neon Noir stayed: a file with its name is there already.", "Applied a plan:
  linked 2 exact duplicates and deleted 1, which freed 7.1 GB."). The buttons: Undo on a move
  that can be undone (pressed once, it goes; what the move back did is an entry of its own); Show
  on a download finished (Downloads' Done today, or History), on an update check that found newer
  versions (Tidy up › Updates), on a look-up that found nothing (Unidentified) or a page that may
  be kept by hand (the model), and on an app update found or ready (Settings › About). Each Show
  names where it goes in its tooltip ("Show in Tidy up › Updates", "Show the model"); Choose a
  folder and Add my key say where they lead ("In Settings › Accounts").
- **What waits on the person**: a download waiting for a folder, or failed and not trying again
  by itself, is a row of its own in its last failure's place, with the `--needs-you` ring; its
  words say what for, not that it waits: "Detail Tweaker XL needs a folder.", with Choose a folder
  (Downloads › Needs you, where it is chosen); "Juggernaut XL v10 can't download: Civitai only
  gives this file to signed-in accounts.", with Add my key (Settings › Accounts) where a key is
  what it needs, else Show (Downloads › Needs you). Once it is answered it leaves Needs you and
  its failure is an entry like any other.
- **A problem**: a job that failed and left no entry of its own (one refused as it started, one
  the app was closed in: "Scanning the library was interrupted: the app closed while it ran.") is
  a row with the problem's mark and Details: a dialog titled with the job, its line why ("The app
  closed while it ran.", or its error), then When ("13 Dec 2026, 19:00", "13 Dec 2026, 19:00 to
  19:04", "Didn't start") and, where the reason doesn't say it already, its Code in mono. A
  click on its row opens it too. A failed job the person asked
  for is also a problem message, whose Show in Activity leads here.
- Enter on a row does what its Show or Add my key does; Undo only by its button. The sentences
  are selectable; one cut short, or a job's name, is shown whole in its tooltip, and only then. With nothing yet, Empty, with no tab row: "Nothing has happened yet", "What the app
  does shows here.", Add a model. A filter
  with nothing in it says so in one line ("Nothing is running.", "Nothing needs you.", "Nothing
  from Downloads in the last 30 days.") with Show everything or Show all. While the list is read
  past 400 ms, "Reading what happened…"; can't be read, Empty with Try again.
- No right pane, so a narrow window changes only the frame: under 900 the sidebar hides behind
  the rail and the list keeps the width.

### Tidy up

Boards: Tidy, TidyApplying, TidyUpdates, TidyUnidentified, TidyStorage.

Pick, look at the plan, then apply it. Nothing changes a file before Apply the plan.

- **Sidebar**: the lists, each with what it holds: Free up space ("13.9 GB"), Updates (4),
  Missing files (1, its icon `--needs-you`'s shape), Unidentified (12, waiting's dashed ring),
  Leftovers (5); then Storage; then **Automatic**: the rules, a row each: its name in
  `--text-2` (`--text` while on) with its switch at the right, and, only while it is on, a line
  under it in `--muted` on when it last ran. Check models for new versions ("Last checked today
  at 09:10", or "First checks a minute after the app starts"), Identify new files ("12 files left
  to look up", or "Every file is looked up"), Link exact duplicates and Remove old leftovers
  ("Last ran today at 09:10", or "Runs after the next scan"). Off, a rule says nothing under it:
  what it would find shows in the lists. What a rule does and when is its row's tooltip
  ("Sends leftovers older than 30 days to the Recycle Bin after each scan."), as Settings ›
  Automatic says it under its switch. The whole row is the switch's label: it takes `--hover` under the
  pointer, as a sidebar item does, and a click anywhere on it switches the rule. A rule switched
  on asks nothing. A switch that couldn't be saved goes back and says why under it, in
  `--danger`, as a field's reason does. The lists follow the library, so there is no Check
  again.
- **Free up space** (Tidy): the bar "Free up space" (its mark the sidebar's), More (Ignore the
  picked items now), and when the last scan was ("Last scan today at 20:47"), which nothing else
  says. Its summary: what the list, or the reason shown, could free ("13.9 GB", "could be freed,
  in 7 items"); none on Hard links, as separating frees nothing. The tab row: All 7
  and each reason with its count (Duplicates, Full-precision copies, Old versions, Marked to
  remove, Large unidentified, Unused, Hard links), then Pick the safe ones at the right. While
  only one reason holds anything there are no tabs, as its tab would be All again (on a
  reason's tab they stay, to go back), so there is no tab row: Pick the safe ones sits in the
  bar, before when the last scan was. Groups by reason, each with what is true of all of them
  where that says something: "Exact duplicates"
  ("The original stays"), "Full-precision copies" ("A half-size fp16 copy sits beside each"),
  "Old versions" ("A newer version is in your library"), "Large unidentified files" ("Not
  counted in the total"), "Hard links" ("Separating takes the space again"), "Marked to
  remove" (no line); a model with two reasons is under each, one pick, of the row it was picked on; a fix chosen for it by hand is kept for the rows that offer it, and a row that doesn't takes its own suggested fix. A row: its box, its picture, the
  model's name, why it is listed in the server's words, which don't repeat its head ("Copy of
  neon_noir.safetensors in loras / Flux", or "Copy of neon_noir.safetensors beside it" where both
  are in one folder, "fp16 copy beside it", "v2 is in Forge › loras / SDXL";
  none for one marked to remove), a place written as a row writes its own, and where it is, after
  the folder's icon ("loras / Flux", "Forge › Lora"), its size (56), and its fix, a 96
  select pill: until the row is picked, the fix a pick would give it in `--text-3` ("Link"), so
  the column says what picking does; once picked, the fix it takes, its words in its operation's
  colour (Link in `--accent-text`, Delete in `--danger`, Ignore in `--text-3`);
  its list is a select's (Ignore before Delete). Picking a row (its box, a click, Space, Enter)
  gives it its suggested fix; a fix chosen picks the row; Shift with a click or the arrows picks
  the rows between, read or not; Esc drops the picks; the menu key opens the focused row's fix.
  Picked rows wash in `--accent-wash-soft`. Pick the safe ones picks exact duplicates on one
  drive, full-precision files with a half-size copy beside them, and leftovers older than a day,
  each with its suggested fix; the rows answer, and only "Nothing here is safe to fix without
  asking." is said.
- **The plan** (the right pane, 300 to 340, 20 in): "Plan" at `--type-heading` with a 28 copy
  button (Copy the plan as text); once something is picked, "Nothing changes until you apply it."
  in `--muted`; "Steps 4", a group head's title and count; then the steps as a road, each a 8 dot
  in its operation's colour, its operation at `--weight-medium` in that colour with what it frees
  at the right ("Link 6.6 GB"), the file, and what the step does in a sentence, with only the
  checks of its own ("Becomes another name for the copy kept in Main › loras.", "Goes to the
  Recycle Bin with the file beside it. Its fp16 copy, moonlit_fp16.safetensors, stays."); a check
  every step of its kind relies on (the file unchanged, open in no other app, identical before a
  link) isn't said on each, and Copy the plan as text says them all. The first 100 steps, then
  "And 12 more steps. Copy the plan as text to see them all.". The picks that can't be a step
  follow under "Not in the plan 2", each with why; the steps scroll under the head. At its foot,
  which stays in view: what it frees at `--weight-medium` ("Frees 11.4 GB") over what it costs, a
  fact a line after its 14 icon in `--muted` (trash "2 to the Recycle Bin", link "2 hard links"),
  and Apply the plan, the main button. With nothing picked it says only "Pick items to see what
  would change." Messages sit left of the plan while it shows. Under 1100 the plan is a sheet,
  opened from the plan bar, which shows as soon as anything is picked: "3 picked" and "Frees 316
  KB" 12 apart, or why the plan can't be applied, then Show the plan and Apply the plan.
- **Applying** (TidyApplying): the plan's line goes; each step done shows `--done`'s tick and
  "Done.", the one in hand `--working`'s circle and "Checking…"; the foot becomes a 4 bar, "Step 2
  of 4" over "6.6 GB freed", and Stop after this step. The list's boxes and selects are locked
  until it ends. What it did comes as one message and an Activity entry. A plan that changed since
  it was shown isn't applied: the plan is made again and its line says what changed ("Updated:
  moon.safetensors is no longer on the list."). Focus on Apply as it hides goes to the rows.
- **Updates** (TidyUpdates): the bar's line "Checked today at 09:10" (nothing while it was never
  checked). The tab row: All and the kinds that have one, with counts (a kind's tab left with
  none shows All, as the row then does); Check 19 models (a pill
  naming how many models it asks about, "Check now" while that isn't known; not offered where no
  model can be checked) and Download all 4 (main) at the right. With no newer version there are
  no tabs and no tab row, and Check 19 models sits in the bar, before when it was checked. "A
  newer version is out" ("The version you have stays until you remove it"): a row each, its
  picture, its name, the version
  here as a plain tag ("1.2"), an arrow, the new one as a tag with the `--new` dot ("1.3"), how
  much it is used and where ("Used in 14 of your pictures", "loras / SDXL"), the size of the
  version here, Skip (a ghost) and Download (it says Queued once sent). "Can't be checked": a
  sentence each ("Civitai no longer lists this version: Vintage Poster v2, so there is nothing to
  compare it with.", Show). The models not identified yet aren't said here: Unidentified counts
  them. Updates have no plan: a download changes no file here. With no newer version listed, the
  frame's Empty says why, above what can't be checked, in its own height: "All 91 models are up
  to date" (those checked that aren't gone; none such, no Empty), "Not checked yet" ("Asks
  Civitai and Hugging Face whether 19 models have newer versions.", counting as its button does)
  with Check 19 models as its main button (the tab row's then gone), or "No model can be
  checked" ("Only models from Civitai or Hugging Face can be checked for updates.").
- **Missing files**: the bar says when the last scan was. Groups, each named as its tab is and
  with no line: "Found again", "Can download again", "Source unknown". The models a scan didn't
  find, a row each: its picture, its name, what may
  fix it in the server's words, never that the file isn't there, which the list says ("Civitai can
  download it again", "Found as moon.safetensors in loras (hash matches)", "Linked manually to a
  page on Civitai with a different file"; nothing where the source is unknown), and its last
  place ("loras / SDXL"), and its fix select: Relink (where a candidate was found, naming it),
  Download again (where its source still has that file), Page's file (for one linked manually,
  never suggested, its step naming both files), Forget, Ignore. Picked rows and the plan as Free
  up space has them.
- **Unidentified** (TidyUnidentified): the bar says when the last scan was. The tab row: All,
  Not looked up yet, Nothing found, Found by name, with counts; Identify all 9 (main) at the
  right, which looks up every model not looked up yet as one job ("Identifying…" while it runs,
  busy). While one reason holds them all there are no tabs and no tab row, and Identify all sits
  in the bar, before when the last scan was. Groups: "Found by name" ("Nothing matched its
  contents, but its name did"), "Nothing found" ("Probably your own, or taken down"), "Not looked
  up yet" (no line). A row: a 28 tile on `--ghost-hover` with its kind's shape in
  `--text-3` (its kind named for a screen reader), the file's name in mono (cut in the middle,
  as Formats has it), a line in `--muted`
  ("3 pages have a model with this name" and "loras / SDXL", "Looked up, nothing found" and
  "checkpoints", or only "loras / Flux"), its size, and its actions, each at once:
  See the 3 pages (a 640 dialog listing them, each its title and address, with Open this page,
  which asks first, and Check this page), From a link… (Identify from a link: a dialog with one
  field, its reason under it), Identify (not looked up yet, busy while its own look-up runs); and
  Ignore as a ghost on those looked up. The file a running Identify has in hand says
  "Identifying…" after the working circle, turning, in its line's place.
- **Leftovers**: files a scan found that no model is, a row each: a file icon tile, the name in
  mono (cut in the middle), what it is in the server's words and its folder ("Named after “removed_lora”, which isn't
  in this folder", "loras / SDXL"), its size, and its fix: Delete, Ignore. The tab row (Pick the
  safe ones in the bar while one reason holds them all), picked rows and the plan as Free up
  space has them; Pick the safe ones picks those older than a day.
- **Storage** (TidyStorage): the bar's line "214 models". Under it, on every tab, a summary for
  each drive the library is on: the library's bytes there ("312 GB", "of models on D:", the library
  folder's name where no letter is known), at its right what its bar holds as facts in `--muted`,
  each after a 12 × 6 key in its part's shade ("312 GB library", "1.1 TB other", "412 GB free"),
  and the 8 bar, its parts 2 apart, the library's bytes in `--text-3`, the drive's other files in `--faint`, free on
  `--track`, a part that holds anything at least 4 wide; a screen reader hears it as a sentence
  ("D: holds 312 GB of the library and 1.1 TB of other files, with 412 GB free of 1.8 TB"). A
  drive that can't be read has none. The tab row: By kind, By base model, By folder, Largest files. Then a group, "Kinds 6", a row each: its name (160), how
  many (96), a 6 bar in `--text-3` of its share, the largest part's filling the column, the
  share (48) and its size (64), a click on a kind or a folder showing them in the Library; the
  shares are said in a sentence for a screen reader ("Checkpoints take 71 percent of the
  library, LoRAs 12, …"). By folder lists the 50 largest folders and "The other folders"
  together. Largest files, on its own tab only: "Largest files 20 of 214", the 20 largest, each
  its picture, name, a line (its kind, its folder, and "Used in 44 of your pictures" where
  pictures used it) and size, opening the model.
- **An empty list** says so in the frame's Empty, with when the last scan was and nothing more
  ("Nothing to free up", "The last scan was today at 14:09."; "No leftovers", "Nothing is
  missing", "Every model is identified"), no button (the rail and the sidebar lead on), and has
  no plan pane, its bar saying nothing; focus that was on what went goes to More. A reason's tab
  with nothing in it keeps the tabs. While a list is read it says "Reading the
  list…" after `--delay-progress`; lists that can't be read say so with Try again.

### Settings

Boards: Settings, SettingsDownloads.

The sidebar lists the sections, each with its icon (Library's layers, Downloads' arrow, Files
beside models' page, Pictures' tiles, Accounts' key, Automatic's bolt, Advanced's sliders,
About the app's mark); Settings opens on Library. The bar is the breadcrumb ("Settings ›
Library"). A section is a page, 40 in and 40 down, at most 680 wide, centred: its title at
`--type-title`, then its groups, 24 apart. When the settings file couldn't be read, its notice
heads whichever section is open ("Your settings couldn't be read, so the defaults are in use.
The file was kept as settings.json.broken."). A group is a 28 label at `--type-label`
in `--muted` over a box on `--box`, `--radius-box` (10), its rows 10 down and 16 in, 16 apart, a
1 px `--line-soft` between them. A row: its name at `--weight-medium` over a hint in `--muted`, and
its control at the right (a switch, a segmented choice, a 32 field with its unit after it, a
folder with Choose, a small pill). A row that adds (Add a folder) is a 44 button across the box's
foot with its + icon. Every change saves at once and answers in its control; a value that can't
be used takes the invalid edge and says why under its row; a save that crossed another change
shows the value as it is now and says so under the row in `--text-3`, gone at the next change.

**Find a setting** (not drawn) sits under the sidebar's head, above the sections, and stays as they
scroll: a 28 field, as a field is (on `--field` inside an `--edge`, `--radius-md`), its 16 search
icon in `--muted` 8 in, so the icon and the words stand over the items', and "Find a setting" in
`--muted`. As it is typed, what matches takes the sections' place: every box by its label and hint
and every row by its name and hint, in every section, ignoring case and accents, each word typed
found somewhere in them, as the library's words match; a row named by a path or by words that
aren't a name (an install, an output or hidden folder, a remembered folder, where the app stands on
updates) is found by its box. Under each section's name, a 28 label in `--muted`, its boxes and
rows by name, 8 in, in `--muted`, a long one on two lines. Only what shows is found: a box or a row
that shows once its section has read something (ComfyUI, Remembered folders, Hidden folders,
Refresh from civitai.red) is found while that section is open. The first match is current (`--text`
on `--hover`, as the current item is); the arrows move it, round the ends, and Enter chooses it, a
click too, while the field keeps focus. Nothing matching is one line in `--muted`: "No setting
matches “zzz”." Choosing one empties the field, so the sections come back, opens its section,
scrolls the row into view and gives its control focus (a field's caret too: that setting was asked
for; else its box's first control), and washes the row, or a box whole, in `--hover` for a moment,
then fades it (Motion): nothing moves. Esc clears the field, then leaves it; leaving Settings
empties it.

- **Library** (Settings): **Library folders**: a row each, the folder icon, its label at
  `--weight-medium` over its path in mono `--type-mono` `--muted` on one line (cut in the middle,
  its last two folders whole, the whole path in its tooltip), "198 models" and "301 GB" in
  `--muted`, each right-aligned in a column of its own so the folders' figures line up, then
  the Main tag on the main one or Make main (a small pill) on the others, and More (Rename…, Move
  up, Move down, Remove…, which asks first and says its files stay). Add a folder (Windows' folder
  dialog). **Filing new models**: Folder layout (ComfyUI, Forge or A1111), A folder for each base
  model (a switch: "New downloads go into SDXL, Flux, Pony and so on, inside their kind's
  folder."), Workflows folder ("Not set", Choose; Clear once one is set). **Remembered folders**: "SDXL LoRAs" and where
  ("ComfyUI › loras / SDXL"), Forget. **Hidden folders**: the folder ("ComfyUI › loras / old"),
  Show again. Either box shows only while it holds one; its last row gone, focus goes on to the
  control in its place. **ComfyUI** (not drawn): the installs found on
  this PC that aren't library folders, each its path over a tag naming it and what it holds
  (Add), the folders ComfyUI's extra paths name (Add), and the
  library folders ComfyUI doesn't read ("Not in ComfyUI's model paths", Show the snippet: a 640
  dialog, "Paste this at the end of extra_model_paths.yaml, then restart ComfyUI.", the lines to
  paste in a mono well, then "Paste it into one of these files:" ("this
  file:" for one) over the files, one a line in mono, and Copy).
- **Downloads** (SettingsDownloads): **Speed**: Downloads at once (a 96 field), Connections for
  each file ("At most 2 on a hard disk."), Speed limit ("No limit" while empty, MB/s), Restart
  connections slower than (KB/s: "0 never restarts one."), Download hours (Any time, Slower, Only
  then, as Downloads' sidebar says them; but for Any time a second line, "From [09:00] to
  [18:00]", and with Slower "at most [5] MB/s"). **Queue**: switches, each with what it does in plain words: Start right away ("A new
  download starts as soon as fewer than 2 are running."), New downloads go (To the end, To the
  front), Try again by itself ("After a dropped connection or a busy server."), Check each file
  once it has downloaded ("Against the hash its site lists. A file that doesn't match is set
  aside, never used."), Pause on a metered network, Tell me when a download finishes or fails ("A
  Windows notification, when the window isn't in front."), Offer a link I copy ("A Civitai,
  Hugging Face or ModelScope link copied while the window was at the back."). Then, not drawn: **Drives**: a row for
  each drive a library folder is on, its type (Automatic, SSD, Hard disk).

The other six are built from the same groups and rows:

- **Files beside models**: one box with no label: Record file (.json) (a switch: "What the app
  knows of the model, for you and other tools."), Where records go (Beside the model, In one
  folder, with Choose; a hint only for one folder), Civitai info and preview ("As other tools read
  them."; one switch for the `.civitai.info` and the preview, on only when both are), Trigger
  words as a text file, Files beside a model move with it ("When you move or rename it.").
- **Pictures**: Download pictures, Cover adult pictures (switches). **Your pictures** ("Pictures
  you make in these folders show on the models that made them."): a row for each output folder,
  its path in mono and Remove; Add an output folder at the box's foot; a refused one says why
  under it.
- **Accounts**: **API keys and access tokens** ("Stored encrypted, never shown again."): a row
  each for Civitai and Hugging Face, saying where the key stands (one saved here: `--done`'s tick
  and "Ends in 1a2b"; "From hf auth login. One pasted here wins.", "From HF_TOKEN: change it
  there", "Not set"), with Paste an API key… or Paste a token… (a 520 dialog: one field, where to
  get one as a link, Save, Cancel), Replace… and Remove (which asks first). In the same box, Civitai
  site (civitai.com, civitai.red, segmented); once it has changed and something was read from the
  other, a row "Refresh from civitai.red" with what it would do ("Tries again to identify 14 files
  another site didn't, and refreshes the details and pictures of 96 models.") and Refresh.
- **Automatic**: the rules, as Tidy up's sidebar has them, each a switch with what it does in a
  few words under its name, and beside the switch, in `--muted`, what it did or would do now:
  Check models for new versions ("Once a day.", "19 to check"), Identify new files ("Looks up
  files not identified yet.", "35 to look up"), Link exact duplicates ("Duplicates on one drive
  share one copy.", "3 to link"), Remove old leftovers ("To the Recycle Bin, after each scan.",
  "None to remove"; with "older than [30] days" before it while on). A rule on says when it last
  ran ("Ran today 10:42", "Checked yesterday"), and nothing before it first runs. A switch that
  wasn't saved goes back and says why under it.
- **Advanced**: one box with no label: Data folder, where it is in mono, with Show in folder (and
  the shared-folder notice, with Keep this folder, when other users can change it); Notes, marks
  and collections ("Saved to one file, without paths on this PC."), with Export… (the save dialog
  asks where; it runs as a job) and Restore… (the file dialog). **Assistants**: Connect an
  assistant ("An assistant app that takes MCP servers can search the library, check workflows
  and propose downloads, which wait in Add for you. Add this to its MCP servers:") with Copy at
  the right, over the entry in a mono well on `--field`: `mcpServers.modelgrimoire`, the exe
  as its command and `mcp -data <the data folder>` as its arguments. **Log**: Show the log file and
  Copy at the right, over the app's last lines in a mono well on `--field`, 26 rows.
- **About**: the version at `--type-heading`; "© 2026 the Model Grimoire authors" over
  "GPL-3.0-or-later. No warranty."; Source code and Third-party notices (a 640 dialog with the
  notices in a mono well that scrolls sideways rather than wrap; it only shows). **Updates**: Check
  for app updates (a switch: "Once a day."), then where the app stands in a sentence ("Up to date. Last checked at 10:42.", "0.9.3 is ready and starts
  the next time the app restarts.", or why this build doesn't update itself), the release's notes
  in a mono well, and Install and restart (main), Release notes on GitHub, Check now; once ready,
  Restart now.

**Restore** (not drawn), from Advanced or an export dropped on the window: a 720 dialog, "Restore
from model-grimoire-library-2026-12-11.json", what it would do in a sentence ("1,204 models in
the file: 1,180 in your library, 24 not.", both counting the file's models), then two groups of
44 rows. "Changes here": a row for each model it changes, its file's name over its folder, and at
the right a tag for each change ("Note", "Keep" or "Remove", "Adult", "+ Portraits"); a tag that
replaces the person's own note or mark has `--needs-you`'s shape and edge, its tooltip "Replaces
yours" (a preview names no picture).
"Not in your library": a box each, none ticked, its folder and size, or why it can't be fetched;
a box in the head ticks every one that can be. One the export says was linked manually reads
"Linked manually: the file on its page is different", is left out of the head's box, and
asks first when ticked (a 520 dialog naming both files, Download that file, then Cancel, which
has focus). The foot says what applying does and the main button names it ("Restore 312 models
and download 3"; "Nothing to restore"), then Cancel. A file it can't read is refused, naming the
field at fault.

### First run

Boards: FirstRun, FirstRunScan.

Shown in place of the frame while there are no library folders: a page on `--base`, no rail or
sidebar, 48 down, at most 640 wide, centred, over a soft `--accent-wash` light at its head. Its head: the app's mark and "Model Grimoire" at
`--type-place`; then the steps as pills, 6 apart: "1 Folders", "2 Accounts", "3 Scan", the
current one chosen, a step done with `--done`'s tick in place of its number, a later one plain.
Then the step's title at `--type-title` and its line at `--type-reading` in `--muted`, its
groups as Settings draws them, and its foot: what Next will do in `--muted`, a ghost, and the main
button, 32 tall at `--type-body`.

- **Folders** (FirstRun): "Where are your models?", "The first scan only reads. Nothing is moved
  or changed." **Found on this PC**: the installs found, a row each with its box (ticked to
  start), its path in mono `--text` on one line (cut in the middle, whole in its tooltip), and
  under it a tag naming what was found ("ComfyUI", "Forge (Stability Matrix)", or the
  `extra_model_paths.yaml` that names the folder; none for a folder added here) then "198 models"
  and "301 GB", 12 apart; the first ticked has the Main tag. A folder inside, or holding, one
  ticked before it stays ticked and says why in `--needs-you`'s words ("It is inside
  D:\ComfyUI\models, which is ticked already, so its models would be listed twice."); Next waits
  until it is unticked. Add another folder at the box's foot (Windows' folder dialog; the folder
  joins the rows ticked). With no install found, a line in the box says so. **Filing new
  models**: Folder layout (the layout found first is chosen to start), A folder for each base
  model. Under the groups, a ghost, "Restore from an export…", which opens the file dialog. The
  foot: "214 models to scan" and "312 GB", 12 apart, Skip for now, Next. With nothing ticked,
  "Nothing to scan yet" and Next disabled.
- **Accounts** (not drawn): "Add your API keys and access tokens", "Some models on Civitai and
  Hugging Face need one. Each is sent only to its own service." Settings › Accounts' box with no
  label or hint: the two keys, then Civitai site. The foot: "You can add these later in
  Settings.", Back, Next.
- **Scan** (FirstRunScan): "Scanning your models", "You can open the library now. The scan carries
  on there." **Library folders**: a row each, its state's shape first (working's circle while it
  is read, done's tick, waiting's dashed ring), its path in mono `--text` on one line over the
  file in hand in mono `--muted` ("checkpoints\SDXL\juggernautXL_v10.safetensors"), "128 of
  198" at the right (the files the scan has read of all it reads: one scan reads every folder),
  and a bar across the row's foot; a folder done is its tick, its path, and "16 models" and
  "11 GB" at the right; one waiting says "Waiting to start". Under it, a box with no label: Look
  up new models on Civitai and Hugging Face (a switch, Settings › Automatic's Identify new
  files: "Names, versions and pictures. You can change this in Settings › Automatic."). The
  foot: "144 models so far" while the scan reads, nothing once it ends, Back, Open the library.
  Once the scan ends the title becomes "Your library is ready" and its line "214 models in 2
  folders. Nothing was moved."

Focus starts on the first box, the first key to paste, and Open the library. Skip for now leaves
it for the next start and takes off the folders added here, none other. Its address, or Back to
it, over a library shows the Library. A link handed over, pasted or dropped meanwhile opens the
add box once the Library shows.

A start refused (a database or `settings.json` from a newer build) says why in Windows' own
message box, titled Model Grimoire, with Open the data folder and Close: "Model Grimoire can't
start: the library in its data folder was saved by a newer version, v0.10.0." over "This version,
v0.9.1, can't open the library without risking data loss, so nothing has been changed. Run
v0.10.0 or newer, or move or rename the data folder to start with an empty library." (for
settings: "the settings in its data folder were…", "…or move settings.json out of the data folder
to start with the default settings."). A library too old to bring up to date says "Model
Grimoire can't start: the library in its data folder was saved by an older version, v0.11.5,
which this version can't bring up to date." over "Nothing has been changed. Open it once in
v0.12.6, then in this version, v0.13.0, or move or rename the data folder to start with an empty
library."

A start that fails any other way says so in the same box. A library that can't be read: "Model
Grimoire can't start: the library in its data folder, grimoire.db, is damaged and can't be
read." over "Your model files aren't affected. Move or rename the data folder to start with an
empty library, and keep it in case the library can be repaired." A full drive: "Model Grimoire
can't start: the drive its data folder is on is full." over "Free some space on that drive, then
start Model Grimoire again." Anything else: "Model Grimoire can't start." over "It stopped with
this fault: …. The log in its data folder, logs\grimoire.log, has what led up to it." (the
log's sentence only when the start got as far as opening the log).

## Visual language

Tokens are named as the code names them. It is a desktop app, not a web page, in two rules that
hold everywhere. Whatever acts on a click shows the pointer (buttons, rows, tiles, pills, segments,
switches and boxes with their labels, links, menu items); a field keeps the caret, and what can't
act now the arrow. And selecting has two halves: what acts isn't selected by a drag over it
(buttons, rows, tiles, menus, labels, heads, the rail and the sidebar); what a person reads or
would copy is (a model's description, trigger words and note, its facts and paths, hashes, the
metadata, a log line, an Activity entry, a dialog's and a message's words, the plan's steps, a
reason under a field). Ctrl+C copies what is selected.

**Scrollbars** are thin, on the surface's own ground, and keep their room whether they show or
not, so nothing moves when a list overflows. The thumb, `--edge-soft`, shows while the pointer is
over the list or it scrolls.

### Colour

Dark only. Every text colour is at least 4.5:1 on every surface it sits on (the lowest is 4.68,
`--danger` on a pressed danger button in a dialog); control edges and marks are at least
3:1. A wash is measured over the ground under it.

| Token | Value | Use |
|---|---|---|
| `--base` | `#090909` | The window: the rail, the sidebar, first run |
| `--panel` | `#131313` | The content panel; the right pane; the messages' region |
| `--raised` | `#1E1E1E` | What floats: popovers, menus, dialogs, Search, messages, the selection bar |
| `--add` | `#171717` | The add box, outside |
| `--add-well` | `#1F1F1F` | The add box, inside |
| `--pill` | `#1B1B1B` | A pill button at rest |
| `--pill-hover` | `#242424` | A pill under the pointer |
| `--pill-on` | `#2C2C2C` | A chosen pill or segment; Cancel; tooltips |
| `--main` | `#E8E8E8` | The main button, one a screen |
| `--on-main` | `#090909` | Words and icons on the main button; a ticked box's tick |
| `--main-hover` | `#FAFAFA` | The main button under the pointer |
| `--main-press` | `#CDCDCD` | The main button pressed |
| `--text` | `#F7F7F7` | Names, values, the chosen tab's words |
| `--text-2` | `#E3E3E3` | Headings in a list, the sidebar's head, a view's name |
| `--text-3` | `#CFCFCF` | Values in Details, pill buttons' words, progress |
| `--pill-text` | `#A1A1A1` | A pill tab's words at rest |
| `--count-on` | `#B9B9B9` | The count on a chosen pill |
| `--muted` | `#959595` | Lines under names, labels, hints, counts, icons on their own |
| `--faint` | `#686868` | Disabled words; a sidebar item's icon at rest; decoration only, never words to read |
| `--accent` | `#6E8BFF` | Selected: a ticked box, a chosen radio; the focus ring |
| `--accent-text` | `#9FB1FF` | Link steps in a plan, in words; an icon under the pointer or where you are |
| `--switch-on` | `#5E6AD2` | A switch that is on |
| `--working` | `#E2B33C` | Working on it: downloading, reading, applying; the favourite star |
| `--done` | `#7BC96F` | Done and checked |
| `--needs-you` | `#F2994A` | Needs the person: a choice, a key, a problem |
| `--new` | `#2EB8CC` | Something new: an update, a version not seen |
| `--danger` | `#F0857A` | Deletes a file: Delete, Delete for good, a plan's delete steps; a value that can't be used |

Washes, lines and fills are white or black over the ground, as rgba:

| Token | Value | Use |
|---|---|---|
| `--accent-wash` | `#6E8BFF` at 12 % | A selected row or tile; a drop target |
| `--accent-wash-soft` | `#6E8BFF` at 8 % | A picked row in Tidy up |
| `--danger-wash` | `#F0857A` at 12 % | A danger button under the pointer |
| `--danger-press` | `#F0857A` at 20 % | A danger button pressed |
| `--danger-edge` | `#F0857A` at 50 % | Delete for good's edge |
| `--needs-you-edge` | `#F2994A` at 55 % | A problem message's edge |
| `--edge` | `#FFFFFF` at 40 % | An edge that makes a control: a box, a radio, an off switch |
| `--edge-soft` | `#FFFFFF` at 25 % | A dashed empty tile; a scrollbar's thumb |
| `--line` | `#FFFFFF` at 7 % | The panel's edge, a sheet pane's, a filtering field's, menu separators |
| `--line-soft` | `#FFFFFF` at 5 % | Under the bar; the right pane's edge; between rows in a settings box or the add box |
| `--hover` | `#FFFFFF` at 5 % | A row under the pointer; the current sidebar item |
| `--ghost-hover` | `#FFFFFF` at 6 % | A ghost or icon button under the pointer; the current place; a menu's current item |
| `--ghost-press` | `#FFFFFF` at 10 % | A ghost or icon button pressed |
| `--field` | `#FFFFFF` at 4 % | Fields, selects, the tick row of Delete for good |
| `--segments` | `#FFFFFF` at 5 % | A segmented choice's track |
| `--notice` | `#FFFFFF` at 3 % | A notice |
| `--group-head` | `#FFFFFF` at 3.5 % | A group head in a list |
| `--box` | `#FFFFFF` at 2.5 % | A settings group's box, the right pane, a tile with no picture |
| `--track` | `#FFFFFF` at 10 % | A progress bar's track; parts to come |
| `--track-soft` | `#FFFFFF` at 6 % | A blank picture square; a meter's track; a placeholder bar |
| `--part-on` | `#CFCFCF` at 45 % | Parts on their way |
| `--scrim` | `#090909` at 55 % | Behind dialogs and Search |
| `--scrim-strong` | `#090909` at 72 % | Over the last picture of a strip that has more |
| `--scrim-deep` | `#090909` at 96 % | Behind the picture large, so the page doesn't show through |
| `--done-wash` | `#7BC96F` at 12 % | A download's row as it finishes, fading (Motion) |
| `--sheen` | `#FFFFFF` at 45 % | The sheen along a bar while bytes flow (Motion) |
| `--shine` | `#FFFFFF` at 16 % | The light the pointer brings to a picture it is over (Motion) |

- **Colour is a state, never a kind.** Kinds of model, base models, sites and folders are never
  coloured. The favourite star borrows `--working`'s yellow as the one mark that isn't a state;
  it is a shape no state uses.
- **The pointer and where you are tint an icon.** An icon under the pointer takes `--accent-text`
  (an icon button's, a sidebar item's, a pill, ghost or chosen button's beside its words, a
  model's fact's), and so does the icon of where you are: the current place on the rail, the
  current sidebar item, a menu's or Search's current item. Its words don't change colour for it;
  a state's shape keeps its state's colour, the main and danger buttons theirs, and the
  favourite star its yellow.
- **Every state has a shape** (States board), so it reads without colour:

| State | Colour | Shape |
|---|---|---|
| Working on it | `--working` | a circle that fills, as far as it has got |
| Done and checked | `--done` | a filled circle with a tick |
| Needs you | `--needs-you` | a ring with an exclamation mark |
| Waiting its turn | `--muted` | a dashed ring |
| Paused | `--muted` | two bars |
| Something new | `--new` | a dot |
| Selected, or on | `--accent` | a ticked box; a filled radio; a switch to the right |
| Deletes a file | `--danger` | red words; a red dot in a plan |

- **Progress is neutral.** Bars fill in `--text-3` on `--track`; the state is the shape beside it.

### Type

Inter, the variable font, for words; the shipped mono face for file names, paths, hashes, the
query, metadata and the log. Three weights: 400, 510 (`--weight-medium`: names, headings in lists,
pills and buttons) and 590 (`--weight-strong`: titles and section heads). Inter's features `cv01`
and `ss03` on, letter spacing −1 % at 13. Tabular figures only where numbers stand in a column or
change in place: sizes, dates and times, counts (pills, the sidebar, group heads), percentages,
speeds, time left, the bar's figures and how far work has got; never on a name, where Inter's
tabular hyphen and full stop space it out. Both fonts ship inside the exe under the OFL.

| Token | Family | Size / line · weight | Used for |
|---|---|---|---|
| `--type-title` | Inter | 24 / 32 · 590 | A model's name, a settings page's title, first run's question, the download's percentage |
| `--type-heading` | Inter | 17 / 24 · 590 | Section heads on a page, dialog titles, the right pane's name, empty states |
| `--type-reading` | Inter | 15 / 24 · 400 | Reading text: descriptions, notes; Search's and the add box's fields |
| `--type-place` | Inter | 14 / 20 · 510 | The sidebar's head, first run's head |
| `--type-body` | Inter | 13 / 16 · 400, 510 | Rows, menus, buttons in dialogs, the bar |
| `--type-label` | Inter | 12 / 16 · 400, 510 | Pills, tags, group labels, counts, tooltips, hints in the sidebar |
| `--type-mono` | mono | 12 / 16 · 400 | File names, paths, hashes, metadata, the query; the log on 26 rows |

A weight never changes with state: the current item, hover and selection change the fill, so no
word changes width. Sentence case everywhere; no capitals for emphasis. Reading text is at most
72 characters a line.

### Space and size

Every size, gap and padding is a multiple of 2, and nearly all of 4. Nothing a pointer can press is
smaller than 24 × 24: a 14 box or radio sits in a 24 target with its label, and a 28 icon
button is the smallest button.

| Token | px | Use |
|---|---|---|
| `--rail-w` | 48 | The rail under 900 |
| `--side-w` | 240 | The rail and the sidebar's column |
| `--inset` | 8 | The panel from the window and the sidebar |
| `--bar-h` | 48 | The panel's bar; the add box's head |
| `--pill-h` | 28 | Pill tabs, pill buttons, icon buttons, sidebar rows |
| `--pill-small-h` | 24 | Small pills in rows and dialogs; segments; tooltips |
| `--tag-h` | 22 | Tags |
| `--field-h` | 32 | Fields and selects; menu items; the rail's Search, and its places under 900 |
| `--group-h` | 38 | A group head in a list: its 36 with 1 clear over and under it |
| `--row-h` | 44 | A row; the selection bar; Search's head is 52 |
| `--row-compact-h` | 36 | A row at Display's Compact height |
| `--log-row-h` | 26 | A line of a log |
| `--gutter-side` | 8 | The gutter in the sidebar and in menus |
| `--gutter-row` | 16 | The gutter in the panel's rows |
| `--gutter-pane` | 20 | The gutter in the right pane and in dialogs |
| `--gutter-page` | 40 | The gutter on a page |

### Shape and depth

| Token | px | Use |
|---|---|---|
| `--radius-xs` | 4 | Boxes, part cells (2) |
| `--radius-sm` | 6 | Icon buttons, sidebar rows, menu items, segments, 28 pictures, tooltips |
| `--radius-md` | 8 | Rail places, fields, selects, a segmented track, pictures, dialog rows |
| `--radius-box` | 10 | Settings boxes, notices |
| `--radius-lg` | 12 | Menus, popovers, messages, the selection bar |
| `--radius-panel` | 12 | The panel |
| `--radius-dialog` | 14 | Dialogs and Search |
| `--radius-add-well` | 15 | The add box's well |
| `--radius-add` | 21 | The add box |
| `--radius-full` | full | Pills, tags, switches, dots, bars |

Depth only for what floats; the panel, its rows and the right pane are flat. Rings drawn as
shadows here are edges, never focus.

| Token | Value | Use |
|---|---|---|
| `--ring-pill` | `0 0 0 0.5px` white at 12 % | A pill button at rest, Add a model |
| `--ring-pill-on` | `0 0 0 0.5px` white at 14 % | A chosen pill |
| `--ring-tag` | `0 0 0 0.5px` white at 11 % | A tag; a toggle chip that is off |
| `--shadow-pop` | `0 0 0 0.5px` white at 16 %, `0 16px 48px` black at 60 % | Level 1: menus, popovers, messages, the selection bar |
| `--shadow-tip` | `0 0 0 0.5px` white at 16 %, `0 4px 12px` black at 50 % | Tooltips |
| `--shadow-dialog` | `0 0 0 0.5px` white at 16 %, `0 24px 64px` black at 70 % | Level 2: dialogs, Search; the add box with a 1 px `--base` ring outside its edge |

### Motion

From the canvas's note "How it moves and answers". Size and layout never move. What moves is
`transform` and `opacity`, and, under the pointer, a control's words, fill and edge, which ease
rather than jump; a part's fill eases too, and a tick is drawn by uncovering it. Motion makes the
app feel alive without waiting on it: what it moves has already arrived or gone, so a press,
a key and focus never wait for it. What moves across the page (what closes, a
picture flying, sparks, the fill of what is chosen) is a copy drawn out of the page's flow,
which takes no pointer and moves nothing else.

| Token | Value | Use |
|---|---|---|
| `--duration-fast` | 100 ms | The most any press takes to answer; easing to hover and press |
| `--duration-base` | 160 ms | Fades: messages, a row arriving, a list's rows; easing back from hover |
| `--duration-slow` | 200 ms | Progress |
| `--duration-move` | 240 ms | A picture flying to where it shows next; what is chosen gliding there; what is dealt |
| `--duration-turn` | 800 ms | One turn of the working circle when no end is known; a figure counting up, sparks |
| `--duration-moment` | 1.6 s | A finished download's moment; one run of a bar's sheen |
| `--duration-drift` | 24 s | First run's light drifting, one way |
| `--message-life` | 6 s | How long a finished job's message stays |
| `--delay-progress` | 400 ms | How long work runs before it shows its progress |
| `--delay-step` | 20 ms | From one dealt to the next: a gallery's tiles, a page's parts |
| `--ease-out` | `cubic-bezier(.2, 0, 0, 1)` | Fading in, rising |
| `linear` | `linear` | Progress, the working circle |

| When | What moves | Duration | Easing |
|---|---|---|---|
| The pointer comes to what acts, or presses it | its words, fill and edge ease to the new state | 100 ms | out |
| The pointer leaves | they ease back | 160 ms | out |
| A button, an icon button, a pill, a segment or a rail place is pressed | it gives to 97 %, drawn only: its box and all round it stay | 100 ms | out |
| The pointer comes to a tile's or a model page's picture | the picture rises to 103 % inside its frame, which clips it | 160 ms | out |
| The pointer moves over a tile's picture or a model page's first | it leans to the pointer, 5° at an edge, and a `--shine` light follows it; leaving, it comes back. A covered one doesn't | 160 ms | out |
| Another tab, segment or item of the same sidebar is chosen | its fill glides there from the one before, under the words | 240 ms | out |
| Pictures are first shown, others take their place, or List is changed to Pictures | the tiles in view fade in and rise 8 px, each 20 ms after the one before, the last with the 16th | 240 ms each | out |
| A list's rows are first shown, another list takes their place, or Pictures is changed to List | opacity from 50 %, all the rows at once; none moves or waits | 160 ms | out |
| A model page's tab, a Settings section, a step of First run or an empty state is shown | its parts, the same way | 240 ms each | out |
| A summary is first shown | its figure counts up from 0, its bar uncovered from its left | 800 ms | out |
| A picture is opened large, or closed | it flies from its tile, and back to the tile of the one last looked at; the scrim fades in | 240 ms, then 100 ms | out |
| A model is put in Favourites, or a download finishes while the queue shows | ten sparks thrown out from the star in `--working`, from the row's square in `--done` | 800 ms | out |
| What runs shows as the Downloads dot | a ring grows from it to three times its size and fades | 1.6 s | out, loops |
| First run shows | its light drifts, 6 % each way | 24 s each way | in-out, loops |
| A selection, a plan or the add box comes | opacity, 16 px up and from 97 % | 240 ms | out |
| A box is ticked | its tick draws itself from its left | 160 ms | out |
| The favourite star is put in Favourites (a row's, a tile's, the model page's) | it pops to 130 % and back | 200 ms | out |
| A button says its other words (Copy all, then Copied) | the words now said fade in, the others gone at once; a copy tag's Copied fades in, a copy icon's tick grows from 50 % | 160 ms | out |
| A group, a folder or a pane's section opens or folds | its caret turns | 160 ms | out |
| A switch is turned | its knob slides to its side | 100 ms | out |
| What the keys move: a menu's current item, Search's current result | it changes | at once | – |
| A menu or a popover opens | opacity, 4 px up, and from 97 % out of the corner at what opened it; it takes focus, keys and clicks at once | 100 ms, 160 ms its size | out |
| A dialog or Search opens | opacity, its scrim's with it, 8 px up and from 97 %; it takes focus, keys and clicks at once | 100 ms, 200 ms its size | out |
| A menu, a popover, a dialog or Search closes | gone from the page at once, focus moving on; a copy where it was fades, the scrim with it, taking no pointer | 100 ms | out |
| The add box closes | nothing: it is gone | at once | – |
| A tooltip shows | opacity | 100 ms | out |
| Another place is shown (the rail, a row opening its model, Back) | its panel's parts fade in, not the panel; its sidebar is there at once, nothing in it moving | 160 ms | out |
| A model opens from its row or tile in view, or the Library comes back to one in view | a copy of its picture flies from one to the other, its box going from one's place and size to the other's, the picture it lands on unseen until it is there; then that shows and the copy fades | 240 ms, then 100 ms | out |
| A picture is drawn the first time (a row's, a tile's, a model page's, the picture large) | opacity; drawn again, it is there at once | 200 ms | out |
| Focus, by the keys | the ring appears | at once | – |
| Work passes 400 ms | progress shows where it was asked for, with its step and what comes next | at once | – |
| A message arrives | opacity, and 4 px up | 160 ms | out |
| A message leaves | opacity | 160 ms | out |
| A row arrives | opacity; the rows below move at once | 160 ms | out |
| A setting is found (Settings' Find a setting) | its row's `--hover` wash, there at once, then its opacity | 800 ms, then 160 ms | out |
| Progress | a bar's scaleX | 200 ms | linear |
| Bytes flow into a download | a sheen runs along what is done of its bar, again and again, and the fill brightens to its head, both stopping when they stall | 1.6 s a run | linear, loops |
| A part of the parts map changes | its fill eases to the new one | 200 ms | out |
| A download runs | its parts on their way breathe, opacity to 50 % and back, every other one half a breath behind | 800 ms each way | out, loops |
| A download finishes while the queue shows | its row is washed in `--done-wash`, and its picture's square fills with `--done` as a tick draws itself in it; both hold, then fade back | the tick 160 ms after 100 ms; all 1.6 s | out |
| Working with no end known | the working circle turns, only while something runs | 800 ms a turn | linear, loops |
| Busy, a button with no icon | its opacity, to 50 % and back | 800 ms each way | out, loops |
| Being read past 400 ms | a blank row's picture and bars, a blank tile's picture: opacity, to 50 % and back | 800 ms each way | out, loops |
| A sheet opens or closes (Narrow windows) | translateX from its edge | 160 ms | out |

A finished download moves to Done today with no message of its own; one message when the whole
queue is done ("12 downloads finished.", or for a queue of one "Aurora XL Base is downloaded."),
with Show. With reduced motion on, nothing slides: a
message and a sheet fade in place, rows fade, and progress jumps to its value; a menu, a popover,
a dialog and Search are there at once; hover and press
change at once, nothing gives or rises and a switch's knob jumps; the working circle stands still
and nothing breathes, the words carrying the state; a setting found isn't washed, its control's
focus showing where it is. What closes is gone at once, no copy left fading; a place shown is
there at once, nothing is dealt, counts up or glides, and no picture flies, leans or fades in; no
spark is thrown and First run's light stands still; a tick is there whole, a caret and the star jump;
no sheen runs, no part breathes and a finished download has no moment, its row going to Done
today as it is. A button's other words still fade in, as fades are kept.

### Icons

Our own line drawings, inline SVG in `currentColor`, on a 16 grid, stroke 1.5 with round caps
and joins, no fill but the filled star, a pinned pin, More's dots, a group's caret, pause and
resume, a picked box's tick and the state shapes. 16 on the rail, in the sidebar, menus and the bar; 14 in pills,
buttons with words and state shapes; 12 for a box's tick and pause and resume, each on a 12 grid;
10 for chevrons, on a 10 grid; 8 for a group's caret, on an 8 grid, so the stroke stays 1.5. On
its own an icon is `--muted`; beside words it takes their colour; under the pointer or where you
are, `--accent-text` (Colour). One drawing serves every place
that shows the same thing: the four tiles are the Library, the Pictures view and the Pictures
settings; the folder is a folder on disk, Move and Show in folder, and the bookmark a collection;
the three lines narrowing are a saved view and Filter. Each action has one drawing, used in every menu and never for
anything else: the trash is Delete, the pencil Rename, the crossed eye Hide this folder and Mark
as adult, the pin a view pinned to the sidebar, the flag a model's marks; the broom is Tidy up, the gear Settings, the bolt its
automatic rules, the sliders Display and the advanced settings, and the key Accounts. The
gallery lists every icon by its name.

Kinds of model are six shapes, the same everywhere a kind shows and never coloured: Checkpoint, a
cube; LoRA, two overlapping squares; VAE, a bow tie; ControlNet, three joined nodes; Embedding, a
T; Upscaler, two arrows pointing out. A kind beyond the six (a text encoder, a UNet) takes the
nearest one's place in the sidebar's list with its own name and a plain square.

### States

From the States board. A state changes colour or edge only, never a size, a weight or a
position. States stack: a selected row with focus shows both.

| State | When | How it shows |
|---|---|---|
| Hover | the pointer is over something that acts | rows `--hover`; ghost and icon buttons `--ghost-hover` under `--text`; pills `--pill-hover` under `--text`; the main button `--main-hover`; a danger button `--danger-wash`; a box, radio or switch that is off, its edge `--text-3`; a tile's picture a 2 `--edge-soft` ring 2 out, with its box and buttons; an icon `--accent-text`; eased in (Motion) |
| Pressed | while the pointer, Space or Enter is down | ghost `--ghost-press`; a pill `--pill-on`; the main button `--main-press`; danger `--danger-press`; a button, a pill, a segment or a rail place gives to 97 %, drawn only, so no box changes |
| Focused | reached by the keys (`:focus-visible`); a field on any focus | a 2 `--accent` outline, 2 out; inset (−2) in rows, tiles and anything clipped; a field's at 0 |
| Current | where you are: the place, the sidebar's item, a menu's item | the rail's `--ghost-hover`, the sidebar's `--hover`, under `--text`, the icon `--accent-text` |
| Chosen | a pill tab, a segment, a radio | `--pill-on` with `--ring-pill-on` under `--text`; a radio's 4 `--accent` ring round a `--base` centre |
| On | a ticked box, a switch | a box `--accent` with an `--on-main` tick; a switch's track `--switch-on`, its knob `--text` to the right; off, the track `--track` and the knob `--muted` to the left |
| Some | a box for a group of which some are ticked | `--accent` with an `--on-main` dash |
| Selected | part of the selection | `--accent-wash` under the row or tile, its box ticked |
| Disabled | can't act now (rare: better to act and say why) | words `--faint`; a main, danger or chosen button takes a pill's fill with a `--line` ring, so it doesn't look ready; the reason in its tooltip; never opacity |
| Invalid | a value that can't be used, on leaving the field or on Save | a 1 inset `--danger` edge; the reason under it in `--danger`, what to use ("Use 1 or more, or leave it empty for no limit.") |
| Busy | something the person started is running | same width, same words; the working circle, turning in `--working` (`--on-main` on the main button), in the icon's place, drawn over it; a button with no icon breathes instead; busy and not to be pressed again, its words `--text-3`, never `--faint`; `aria-busy` |
| Being read | a row whose details aren't read yet | its name in `--text-3`, a blank picture, placeholder bars on `--track-soft`, which breathe once the read has taken 400 ms |
| Dimmed | already here, will stay, can't be added | the name in `--muted` and a line that says why; never opacity |
| Drop target | under the pointer while dragging | `--accent-wash` with a 2 `--accent` outline inside, the chip saying what will happen |

### Contrast themes

Under a Windows contrast theme (`forced-colors: active`) Windows replaces every colour and drops
shadows. Controls are told apart by fill, so every control carries a 1 px border at rest,
transparent, which the theme paints; rings are outlines, which the theme keeps.

| What | Normally | In a contrast theme |
|---|---|---|
| Controls told apart by fill | `--pill`, `--field`, `--ghost-hover`; a transparent border | ButtonFace, the border in ButtonText |
| Words | `--text` to `--muted` | CanvasText; disabled GrayText; links LinkText |
| Icons | `--muted`, or `--accent-text` under the pointer and where you are | their control's words |
| Current, chosen, selected, on (the rail's and the sidebar's current place, Search's current result too) | `--pill-on`, `--hover`, `--accent-wash`, `--accent` | Highlight under HighlightText |
| Focus, invalid, drop target | outlines in `--accent`; invalid's edge in `--danger` | the outlines stay, in Highlight or CanvasText |
| Menus, popovers, dialogs, messages, the add box | `--raised`, a ring, a shadow, the scrim | Canvas with a CanvasText edge; no shadow, no scrim |
| State shapes, progress, parts, shares, Storage's drive bars, the Downloads dot | the state colours, `--text-3` on `--track`, greys | CanvasText or Highlight (HighlightText where you are, in the sidebar and on the rail); their shapes and words carry the meaning; an empty track has a CanvasText outline (a drive's bar: the library's part Highlight, the other files CanvasText, free an outlined track, their keys alike) |
| A busy button's working circle | a `--working` ring, its third filled, turning | its button's words (ButtonText, HighlightText when on, GrayText when it can't be pressed), its third still filled and turning |
| A bar's sheen while bytes flow | `--sheen` running along its fill, which brightens to its head | none: the fill alone |
| What only lights: a model page's light, the pointer's on a picture, the Downloads dot's ring, First run's | as drawn | none |
| Pictures | as they are | as they are, inside a 1 px CanvasText edge |
| What matched in Search | `--text` among `--text-3` | underlined, in the words' colour |

A ring drawn with `box-shadow` disappears there, so focus and a drop target use `outline`.
Current, chosen and selected take Highlight under HighlightText on that element alone
(`forced-color-adjust: none`). No meaning rides on a colour alone. A test checks the app under
forced colours emulated in Chrome (frontend.md, "Testing").

### Formats

How the screens write what they show (`core/format.js`, conventions.md "Text people read").
British English, sentence case, a space between a number and its unit.

| What | Rule | Examples |
|---|---|---|
| Sizes | 1024-based KB, MB, GB, TB, as Windows shows them; three figures at most, from 1000 of a unit the next | 412 KB · 218 MB · 6.5 GB · 1.24 TB |
| Part of a whole | "of", one unit | 9.1 of 13.6 GB · 128 of 198 · 2 of 2 |
| Speed | a size per second, one decimal, drawn at most once a second | 14.8 MB/s · 0.5 KB/s |
| Time left | in words, "about", never a clock | about 4 minutes left · less than a minute left · about 1 h 10 min left |
| When it should be done | a time of day | done at about 14:34 |
| Counts | grouped with commas, the noun agreeing | 1 model · 1,104 tensors |
| When added | Today, Yesterday, the weekday within the week, then day and month; the year when it isn't this one | Today · Tue · 28 Nov · 3 Oct 2025 |
| Date and time | day, month, year, 24-hour clock | 2 Nov 2026 · 14:28 · the log: 14:29:58 |
| How long ago | in a sentence | not used in 7 months · Looked up yesterday |
| No value | an en dash, never N/A | – |
| Hashes | whole on the Files tab, in mono; the first 8 where one is shown short | 9f3a1c07 |
| Folders in the library | from the library folder, spaced slashes; the library folder first where there are several | loras / SDXL · ComfyUI › loras / SDXL |
| Paths on the PC | as File Explorer writes them, in mono | D:\ComfyUI\models\loras\Flux |
| Versions | as the service writes them; in a row's line with a v where it has none | v1.2 · V5.0 · 1.3 is out |
| Names | cut at the end with an ellipsis, whole in their tooltip; a file name cut in the middle | Paper Cutout Style for Interi… |
| Links | host and path, without the query | civitai.com/models/139562 |
| Keys | as Windows' menus write them: joined by +, an arrow as an arrow; a menu item's at its right, a tooltip's after its name | Ctrl+F · Shift+F10 · Alt+← · Delete · F2 · Esc |

### Components

The boards draw each of these; a screen uses only these.

- **Buttons** are pills, 28 tall (24 small), 10 in, `--radius-full`, `--type-label` at
  `--weight-medium`, an icon 6 before the words. **Main**: `--on-main` words on `--main`, one a
  screen. **Pill**: `--text-3` on `--pill` with `--ring-pill`. **Ghost**: `--pill-text` on no
  fill. **Danger**: `--danger`'s words on `--pill` inside a `--danger-edge` ring, the one red
  button, only where files are deleted. **Chosen**: `--text` on `--pill-on` (Cancel, Try again, Download 1.3 in a notice).
  First run's main button is 32 tall at `--type-body`, 14 in. In a dialog's foot the action comes
  first and Cancel last, 8 apart. One that answers in its own words for a moment, or says what it
  would do now (Copy all, then "Copied" with a tick; Hide the prompt, then Show the prompt), keeps
  its size: as wide as the longer of the two, so nothing beside it moves.
- **Icon buttons** are 28 square, `--radius-sm`, the 16 icon in `--muted`, `--accent-text` under
  the pointer; each has a name and its tooltip says it.
- **Pill tabs** and **toggle chips**: The frame, "Pill tabs"; Display options.
- **Tags** are 22 tall, 8 in, `--radius-full`, `--type-label` in `--text-3` (a base model's in
  `--pill-text`), `--ring-tag`; a state's tag starts with its 6 shape ("1.3 is out").
- **Fields** are 32, 10 in, `--radius-md`, on `--field`, words in `--text-2`, a placeholder in
  `--muted`, a machine's value in mono; a hint under in `--muted`, a reason under in `--danger`.
  Search's and the add box's fields are bare, at `--type-reading`.
- **Selects** look as a field with a 12 chevron at the right (in a form), or as a small ghost pill
  with its chevron (in a row, a popover, the add box); their list is a menu, where a choice may
  say more at its right (a size) after a tag ("Last used").
- **Segmented** choices: a `--segments` track, 2 in, `--radius-md`; segments 24 tall, 10 in,
  `--radius-sm`, `--type-label` at `--weight-medium`, `--muted`; the chosen `--text` on
  `--pill-on`.
- **Switches** are 30 × 18 in a 24 target, a 14 knob 2 in; on, `--switch-on` with the knob to the
  right in `--text`; off, `--track` with an `--edge` ring and the knob in `--muted`.
- **Boxes** are 14, `--radius-xs`, an `--edge` ring, in a 24 target with their label; ticked,
  `--accent` with an `--on-main` tick. **Radios** are 14 round: an `--edge` ring; chosen, a 4
  `--accent` ring round a `--base` centre.
- **Menus** are 248 wide (a picker 320), 4 in, `--radius-lg`, on `--raised` with
  `--shadow-pop`: items 32 tall, 8 in, `--radius-sm`, their 16 icon in `--muted` and words in
  `--text-3` (in a menu where any item has an icon, one without keeps its place, so the words
  start in one line), a › for a list beside it; an item a key does says the key at its right in
  `--muted` at `--type-label`, where the key does it in that place (Open Enter, Rename the file F2,
  Delete… Delete, Select all Ctrl+A; in Downloads a download's first act Space, Cancel… and Remove
  from the list Delete, Open and Download again Enter); the current item `--ghost-hover` under `--text`, its icon
  `--accent-text`; groups of
  four or fewer under 1 px `--line`s, the less used under More. A context menu opens at the
  pointer (at the row for Shift+F10), a select's list under it, both kept inside the window;
  either closes when what it opened over scrolls.
- **Popovers** (Display options, Filter, Add to collection, a Limits row): a menu's surface with
  controls in it, under the pill that opened it, its right edge 8 from the panel's.
- **Tooltips** are 24 tall, 8 in, `--radius-sm`, on `--pill-on` with `--shadow-tip`,
  `--type-label` in `--text-2`, 6 below their control (above where there is no room; the rail's
  6 to its right, centred on it, clear of the button below), after the
  pointer rests 500 ms or at once on focus the keys bring; going on to another control while one shows, or
  within 300 ms of it going, shows the next at once, so a row of icon buttons is read along. A
  name cut short is shown whole, wrapping at 280. An icon button whose action has a key of its own
  says it after its name, 8 after it, in `--muted`, while it can act: the rail's Search Ctrl+F; a
  model's Back Alt+← while Back is one step back (past an address of its own with another tab,
  followed by hand, Alt+← steps through that first), its More Shift+F10. Esc, which closes whatever is on top, is no button's own.
- **Dialogs** are level 2, 96 from the panel's top, centred: 520 to confirm, 560 for a small form,
  640 for a list, 720 for Restore; `--radius-dialog`, on `--raised` with `--shadow-dialog`. The
  head 16 down, 20 in on the left and 12 on the right: the title at `--type-heading` and a 28
  close; a line under it in `--muted`. The body 12 in; its rows 8 in. The foot 12 down, 20 in:
  what will happen in `--muted`, then the action, then Cancel. A dialog that deletes starts with
  focus on Cancel; Enter there presses what has focus. One that asks for a name starts in its
  field, and Enter takes the action. Esc, the close or a click on the scrim beside it is Cancel.
- **The add box**: The add box.
- **The selection bar**: Library, "Selecting".
- **Messages** (Toasts): bottom right of the panel, 16 in, 404 wide, newest at the foot, 8 apart,
  at most three; on `--raised`, `--radius-lg`, `--shadow-pop`. A problem: 12 in, a 1 px
  `--needs-you-edge`, `--needs-you`'s shape, the sentence in `--text` ("Neon Noir couldn't be
  moved. Another app has the file open."), its buttons under it (Try again, chosen; Show the model,
  a ghost) and a 24 close; it stays until closed, and a fourth waits. Something finished: at least
  44 tall, 12 in, the sentence in `--text-2` and one small pill (Undo, Show); it leaves after 6 s,
  the time held while the pointer is over it. A small thing the person did gets no message: the
  control answers ("Add to Favourites" becomes "In Favourites"). They sit left of an open right
  pane and above the selection bar and the add box; beside the add box made bigger, at the
  panel's foot, where the panel has room, else over it clear of its foot. They wait while a dialog
  is open. One polite
  live region reads them; a problem is read assertively.
- **Notices**: The frame, "Notices".
- **A summary**: what the list under it comes to, between the bar and the tab row, 16 in and 20
  down: one figure at `--type-title` in `--text`, the words that say what it is of after it on its
  baseline in `--muted`, facts at the right 16 apart in `--text-3`, and, where the figure is a
  share, a bar under them that ends where the rows' words do. It holds no control, and a list
  with nothing to sum up has none (the queue, Free up space, Leftovers, Storage).
- **Progress**: a 4 bar, `--radius-full`, `--text-3` on `--track`, with its share in words
  beside it or in its name for a screen reader.
- **The road**: steps down a 1 px `--line` rail, each a 14 shape (`--done`'s tick, `--working`'s
  circle, a dashed ring to come, a step in hand that waits in its state's shape, or an 8 dot in
  its operation's colour in a plan), its title (at
  `--weight-medium` while in hand, `--muted` to come) over a line in `--muted`, a file's name
  in it breaking anywhere; 12 apart (a download's steps, a plan).
- **The parts map**: a download's parts as 9-tall cells, 3 apart, `--radius-xs` 2, done in
  `--text-3`, on the way `--part-on`, to come `--track`; an image named in words, which its
  tooltip shows ("41 of 57 parts done, 6 downloading, 8 MB each").
- **Pictures** are cropped to fill at 3:4 (28 squares in rows), `--radius-md`; one missing is
  `--track-soft` with the kind's shape; an adult one is covered until a click.

## Interaction

- **Keys.** No key system of the app's own: the keys are the ones Windows users expect without
  being told. Tab and Shift+Tab move between controls in reading order; a list, a menu, the tab
  row and a segmented choice are one Tab stop each, with the arrows inside (Home and End to their
  ends). Typing in a list (letters, digits, any character but a space) goes to the next row
  whose name starts with what was typed, as File Explorer does: what is typed within a second adds
  up ("4x-u" finds "4x-UltraSharp"), and the same letter again goes on to the next row starting
  with it; a row not read yet is passed over. Enter opens or does (a row opens its model, a menu item runs, a dialog's focused button
  presses). Space ticks, switches, presses, and selects the row with focus (pauses or resumes in
  Downloads). Esc closes what is on top (a menu, a popover, a dialog, Search, the add box, a sheet,
  the picture large), else clears the selection, else leaves a field. Alt+←, the mouse's back
  button, a keyboard's Back key and Backspace (out of a field) go back to what was shown before,
  Alt+→ and the mouse's forward button forward again: through what the app showed since it
  opened, never out of it, and not while a menu, a popover or a dialog is open. Delete deletes what is
  selected, or the row with focus, after asking (cancels a download in Downloads). F2 renames the
  file of the row with focus. Neither acts from the add box, a menu or a popover, and with focus
  on the rail or the sidebar no row has focus: Delete deletes only what is selected there, and F2
  does nothing. Ctrl+A selects every model of the Library's list, rows or
  pictures, as Select all does; it picks nothing in Tidy up, where everything picked would be
  deletes. Ctrl+F opens Search. The menu key or Shift+F10 opens the row's menu.
  In a text field, a field's own keys win, but Alt with an arrow. Every control has a visible focus ring
  once the keys are used (Accessibility); focus is
  never lost to the page when something closes or goes, but goes to what opened it, or to the one
  in its place.
- **Paste and drop.** Pasting a link anywhere but in a field opens the add box with it; dropping
  links or a `.txt` of them does the same, a picture or a `.json` with a workflow opens its
  Workflow tab, and an export opens Restore (The add box).
- **Drag**: models onto a collection or a folder (Library, "Drag"); a download up or down the
  queue (Downloads).
- **Menus** for folders and collections (not drawn), from a right click or the menu key on the
  sidebar's item: a folder's: Open, Show in folder | Move the selected models here (while some
  are selected) | Hide this folder (the crossed eye; not on a library folder; its message has
  Undo and says Settings › Library shows it again). A collection's: Open | Rename…, Remove… (asks
  first, and says its models stay); Favourites has none. A view's: Open | Rename…, Remove…. The
  Library's own More, at the sidebar's head: Scan for new files, Check all for updates, Identify
  unidentified models, named as Search finds them; it is the one place a scan is asked for.
- **Narrow windows.** The window is drawn for 1440 × 900 and works down to 860 × 640. Under 1100
  the right pane becomes a sheet over the list's right edge: the pane itself on `--panel` with a
  1 px `--line` edge and `--shadow-pop`, under the tab row to the panel's foot, closed until asked
  for: by a click on a download, by Details (a pill the bar gains on a model's page), by Show the
  plan (Tidy up, where a plan bar like the selection bar says "3 picked" and "Frees 13.9 GB",
  or where the plan can't be applied why, in the plan's words, with Show the plan and Apply the
  plan). Esc, its close or a click outside it puts it away;
  focus goes back where it was. Under 900 the sidebar hides behind the rail: the current place's
  rail button, pressed again, slides it out over the panel as a sheet with `--shadow-pop`, and
  choosing an item in it, its Add a model, focus leaving it, Esc or a click outside puts it back:
  focus goes to what the item shows, else to the rail button. The bar's line and the tab row's
  controls drop before the breadcrumb, which cuts last; rows drop their columns before their numbers,
  and their numbers before the name.
- **Accessibility.** Real buttons, links, inputs and dialogs, each named; an icon button's name
  is its tooltip. WCAG AA: words 4.5:1 and marks and control edges 3:1 on every surface they sit
  on (the canvas was measured; a test checks the tokens). Every target at least 24 px. A visible
  2 px `--accent` focus ring on every control, 2 out (inset in rows), from the first key: focus
  the app gives before any key is pressed (opening on the Library's first row) shows no ring and
  no tooltip, and that row its buttons only under the pointer, so it doesn't read as chosen; a
  field shows its
  ring on any focus. Focus held in dialogs and
  given back when they close. Colour never the only signal: every state has its shape and its
  words, a bar and the parts map their words. Nothing dimmed by opacity. Reduced motion and
  contrast themes as above. Messages and changes of state are read through one polite live
  region.
