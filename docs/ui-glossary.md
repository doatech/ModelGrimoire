# UI glossary

One term for each concept, used the same way on every screen, in every message from the server,
and in the docs when they quote the UI. conventions.md, "Text people read", says how the words
are put together; this file says which words. A new concept gets a row here before it gets a
label.

The voice follows the Writing guidance in Apple's Human Interface Guidelines and the Apple Style
Guide, with Windows' own names for Windows things (PC, folder, File Explorer, Recycle Bin, Ctrl)
and British spelling (conventions.md).

## Places and their parts

| Concept | Term | Not |
|---|---|---|
| The places on the rail | Library, Downloads, Tidy up, Activity, Search, Settings | Maintenance, Tend |
| The pane beside a list with the chosen item's details, or the plan | (no label; design.md calls it the right pane) | inspector |
| One model shown in the panel, with Overview, Pictures, Versions, Files and Metadata | the model (design.md: a model's page) | inspector, details |
| Going to where a model's page was opened from, or to what was shown before | Back, named for where it goes ("Back to LoRAs"); Forward | Return, Close, Previous |
| A saved filter, listed under Views in the sidebar | view; "Save as a view" | tab |
| Adding the sidebar item shown to the sidebar's first group | pin; "Pin to the sidebar", "Unpin from the sidebar" (a pin, never the star) | Add to Favourites (that is the collection) |
| A condition on the Library's list, shown as a pill in the tab row | filter; "Add a filter…", "Remove this filter" | |
| The search language and a filter written in it | query ("Query", the Filter popover's field) | |
| The Library tab row's field that narrows the list by the words typed | "Filter by name" | Search (that is Ctrl+F's), Find |
| How the list is grouped, ordered and what each row shows | Display options; "Show on each row" ("Show on each tile" in the Pictures view) | columns, view settings |
| Showing or hiding what is inside a group, a section or a folder in a tree | fold, unfold; "Unfold every folder", "Fold every folder" | expand, collapse |
| The pills under the bar that choose what a list shows | tabs (pill tabs in the docs) | view tabs |
| A named set of models | collection; Favourites is one; "Add to collection", "Add to Favourites", "Remove from Favourites" | Collect, Favourite (as an action) |
| The one box that finds models, folders, collections and actions, Ctrl+F | Search | command palette, commands |
| The field at the top of Settings' sidebar that finds a setting in any section | Find a setting; "No setting matches “…”." | Search (that is the rail's), Search settings, filter |
| What the app did and is doing | Activity; something running is a job | task |
| A job asked to stop, finishing the file in hand | "Stopping…" ("It stops once the file in hand is done.") | safe point |
| A download that waits on the person, in Activity | what for: "needs a folder", "can't download: …"; Choose a folder, Add my key | "is waiting" |
| The box that adds models from a link, a workflow or a folder | the add box, its tabs Link (Links when several), Workflow, Folder on this PC; "Add a model" opens it | Add models (as a title), dialog |
| The add box's tab that reads a workflow or a picture and lists the models it uses | Workflow | Required models, What this needs |
| A brief message at the foot of the window | message (three levels: a problem, something finished, none for a small action) | toast, notification (that is Windows') |
| A strip inside a page that says one thing and offers its answer | notice | banner |
| The setup shown on the first launch | first run | setup (as a noun) |
| The app's own update check, in Settings › About | Check for app updates | General, Appearance |
| Rules that run by themselves | automatic rules; Settings › Automatic, Tidy up's Automatic group; each named for what it does: Check models for new versions, Identify new files (on first run's Scan step, "Look up new models on Civitai and Hugging Face"), Link exact duplicates, Remove old leftovers | background rules; Clear (for sending leftovers to the Recycle Bin) |

## Models and files

| Concept | Term | Not |
|---|---|---|
| One model file, or one sharded set | model | |
| Renaming a model's file on disk | "Rename the file" | Rename (alone, which reads as the title) |
| A folder the app manages | library folder | root (that is the API's word) |
| The library folder downloads go to | main folder | |
| Where the app keeps its database, settings and log | data folder | |
| A model's kind: checkpoint, LoRA, VAE, … | kind | type |
| What a model was made for: SD 1.5, SDXL, Flux.1, … | base model ("Base" as a column) | |
| The `<model>.json` file the app writes beside a model | record | sidecar |
| An image shown for a model, from a service or your own | picture | image, sample, preview (except a service's own name for a file) |
| The picture a model is shown by, chosen by the person, first of its pictures and on its row and tile | "Show first", "Shown first" | cover, thumbnail, featured |
| What a picture was made from: the words asked for, those to avoid, and how | prompt, negative prompt, settings; "Copy prompt", "Copy all", "Hide the prompt", "Show the prompt" | generation data, parameters (except A1111's own name for them in a file) |
| A folder ComfyUI or another tool writes the pictures you make into | output folder | |
| A note the person writes on a model | note | |
| The words a LoRA was trained to answer to, put in a prompt | trigger words ("Trigger words"; "Copy all" copies them as one line) | activation words, keywords |
| A LoRA named in a Forge or A1111 prompt, `<lora:name:0.8>` | prompt tag; "Copy as a prompt tag" | LoRA syntax, extra network |
| The tags a LoRA's training pictures had, with how many had each, from its header | training tags ("Training tags", on Metadata) | tag frequency |
| Keep, Remove on a model | mark; a model's menu: "Mark ›" with "Keep", "Remove", "Clear the mark" | Mark to keep, Mark to remove (as menu items) |
| Adult on a model | the adult mark; a model's menu: "Mark as adult", "Unmark as adult" while it is on; its page's fact "Adult" | NSFW, Mature, Adult (ticked, as a menu item) |
| Two names for the same bytes on one drive | hard link | |
| A file with the same bytes as another | exact duplicate | |
| A download that hasn't finished | partial file (`.part`) | |
| The file that lets a download continue where it stopped | resume file | |
| Partial files, copies a move left behind, records of models that are gone | leftovers | |
| A workflow rewritten to name the library's own files | "Copy with your file paths", "Save to Workflows" | fixed workflow, fixed copy (the spec's word for the data), library paths |
| Windows' file manager | File Explorer; "Show in folder" selects the file in it | Explorer, Finder, Show in File Explorer |
| Where deleted files go | Recycle Bin | Trash |
| Deleting without the Recycle Bin | delete for good; "Delete for good" | delete permanently |
| A drive's hardware, as a setting reads it | drive type (SSD, hard disk) | drive kind |

## Services and identity

| Concept | Term | Not |
|---|---|---|
| Civitai, Hugging Face, ModelScope | service | site, provider |
| Civitai's credential | API key | token, key on its own in running text |
| Hugging Face's credential | access token ("token" once Hugging Face is named beside it) | key |
| Both together | API keys and access tokens | tokens |
| A model's page on a service | its page on Civitai (or Hugging Face); "Open its page on Civitai"; the model's bar's pill "Open on Civitai" | the model's page (the docs' word for the app's own view of a model) |
| Finding which service file a model is, by its SHA256 | identify; identified, unidentified | look up (except for a single hash), match |
| An unidentified model no look-up has asked about since its file last changed | not looked up yet (Tidy up › Unidentified's "Not looked up yet") | unchecked |
| A model tied to a service page by the person, though the bytes differ | linked manually | linked by hand |
| Asking the services whether a newer version exists | check for updates; "Check 19 models" (Updates); the rule "Check models for new versions" | look for updates |
| A newer version a check found | update; "1.3 is out", "Version 1.3 is out", "Download 1.3", "Skip" | |
| A Hugging Face repo that needs its terms accepted | gated repo | |
| Civitai's paid early access | early access | |
| Reading the library folders for models on disk | scan; scanning | read, reading (for folders) |
| The safetensors header, read without loading the model | header | |
| Reading a model's details and pictures from its service again | refresh | read again |
| Finding what a pasted link points at, in the add box | look up ("Looking up …", "Look it up", "Look them up"; the Workflow tab's "Look up", "Look up 2", which put links in the Link tab) | resolve; Download (for what only lists a link) |
| A model the library has, said in the add box | in your library ("In your library" and its folder after the folder's icon) | here, in library, already in your library |
| Taking a link off the add box's list | leave out ("Leave … out" on a row; "Leave out the 2 that failed", "Leave them out" for what Download leaves) | remove, dismiss, clear |
| Nodes a workflow has turned off | muted or bypassed nodes | nodes that are off |

## Downloads

| Concept | Term | Not |
|---|---|---|
| The groups of the queue, as states | Downloading, Checking, Needs you, Waiting, Paused, Up next, Done today | Queued, Failed, Finished (as heads); Active |
| Taking what finished today off the queue's list | Clear finished | Clear what's done today |
| The order downloads run in | queue; "Download next" | |
| Downloads finished, failed or cancelled before today | History | |
| The hours downloads are allowed to run | download hours ("Hours" in the sidebar); its choices Any time, Slower ("Speed then"), Only then | schedule; Limit, Limited (for slower hours) |
| How many files download together | downloads at once ("At once" in the sidebar) | simultaneous downloads, files at once |
| The parallel requests for one file | connections ("Connections for each file"; "16 per file" where it is a value) | "16 a file" |
| A piece of a file fetched on its own | part ("Parts") | chunk |
| What a download goes through, from found to in the library | steps | stages |
| A network Windows marks as metered | metered network | |
| A site whose requests the app paces | site ("Sites" in the sidebar) | host, service (for civitai.com as a place) |

## Tidy up

| Concept | Term | Not |
|---|---|---|
| The place | Tidy up | Maintenance, Tend |
| Space the app could free: duplicates, full-precision copies, older versions, … | Free up space | Reclaimable space, Space to free |
| A file whose half-size fp16 copy sits beside it | full-precision copy | fp32 copy (except in a file's own words) |
| What the library's bytes are spent on | Storage | Storage usage, Where the space goes |
| Models with a newer version, or gone from their service | Updates; "A newer version is out", "Can't be checked" | |
| Models a scan didn't find | Missing files; "Found again", "Can download again", "Source unknown" | Missing (as the list's name); "Not found", "Nothing found" (that is Unidentified's) |
| Models no service is known for | Unidentified; "Not looked up yet", "Nothing found", "Found by name" | |
| Partial files, moves' copies, orphaned records | Leftovers | |
| What the app can do about one item | fix (the select reads the fix a pick would give, "Link", quiet until the item is picked) | action, Choose |
| The fix that stops listing an item | Ignore | Keep |
| The exact steps the fixes will take, shown before anything changes | plan; "Apply the plan", "Stop after this step" | |
| Items ticked for a plan | picked; "Pick the safe ones" | selected (that is the Library's) |
| Items whose fix can't lose data | safe | |
| Pages a search by file name found, never taken as a match | pages found by name; "See the 3 pages" | |

Only words a person reads say Tidy up: ids, routes, events, packages and files keep `tend`.

## Platform words

PC, folder (never directory), drive, File Explorer, Recycle Bin, Ctrl, Shift, Alt, Esc, Enter,
Space, Delete, Tab, F2, the Windows taskbar, notifications. Keys are written as Windows' menus
write them: Ctrl+F, Shift+F10, Alt+← (design.md, "Formats").
