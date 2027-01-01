# Model Grimoire: what it does

This is the source of truth for behaviour. Code follows it; a change in behaviour changes this
file in the same commit. Numbers here are starting values, not sacred: change them with a
reason.

## Contents

1. [Principles](#1-principles)
2. [Words](#2-words)
3. [Adding a model](#3-adding-a-model)
4. [Downloading](#4-downloading)
5. [Services](#5-services)
6. [The library](#6-the-library)
7. [Tidy up: keeping the library healthy](#7-tidy-up-keeping-the-library-healthy)
8. [Workflows and your own pictures](#8-workflows-and-your-own-pictures)
9. [Living beside ComfyUI](#9-living-beside-comfyui)
10. [Export and restore](#10-export-and-restore)
11. [Settings](#11-settings)
12. [The app around it](#12-the-app-around-it)

## 1. Principles

- **Never lose a byte or a file.** A partial or existing file is never written over without
  proof: a range the server answered with 206, or a matching hash. Moves never overwrite. A
  failed check renames, it doesn't delete.
- **The file says what it is.** A model's kind and base model come from its own header first;
  a service's label is a fallback, and a disagreement is shown, not hidden.
- **Ask only when unsure.** A confident placement just happens. An uncertain one waits for one
  click.
- **Other tools' files are theirs.** Shared files beside a model (`.civitai.info`, previews,
  trigger-word `.txt`) are written only when missing. Their own config files are read, never
  written.
- **Local and private.** The server listens on this computer's loopback addresses only. Tokens go only to their own
  service and never into logs, exports or the page.

## 2. Words

- **Model**: one model file on disk, or one sharded set (`name-00001-of-00004.safetensors`).
- **Library folder** (root): a folder the app manages. One is the **main folder**, where
  downloads go. Each root has a stable id; folders are named in the API by root id plus a
  relative path.
- **Kind**: checkpoint, diffusion model, LoRA, VAE, text encoder, CLIP vision, ControlNet,
  embedding, upscaler, IP-Adapter, style model, hypernetwork, motion module, LLM, detection,
  audio encoder, model patch, other.
- **Base model**: what a model was made for (SD 1.5, SDXL, Pony, Illustrious, Flux.1, Wan 2.x,
  …).
- **Identity**: what a download *is*, independent of any URL: a Civitai version and file id, a
  Hugging Face repo, revision and path, a ModelScope repo and path, or a direct URL.
- **Linked manually**: a model that has no identity, with a page the person keeps for it though
  its bytes aren't the page's file (§ 7, "Identify"): a third state beside identified and
  unidentified, shown as its own and never read as a match.
- **Record**: `<model file name>.json`, our sidecar beside a model (or in a mirror folder).
- **Collection**: a named set of models (Favourites is one that always exists). Files don't
  move.
- **Query**: a search in the library's query language (`kind:lora base:sdxl moon`).
- **View**: a named query, listed in the Library's sidebar under Views.
- **Plan**: the exact steps Tidy up's fixes will take, shown before anything changes.

## 3. Adding a model

### Inputs

Pasted or dropped text (or a dropped `.txt`) is searched for links; trailing punctuation is
stripped and duplicates removed. They open the add box: one link shows what it names in the Link
tab, several are a list there (Links), one row per link, each resolving on its own: the model
and its source, kind and base (and whether the header agrees), the file (the variant, the
quantisation, or the repo's one model with its config files and readme), the folder, the size,
and a state: **ready**, **needs a folder**, **pick its files** (a repo of several models,
nothing ticked), **already here** (the same file downloaded before, with where; left out unless
ticked), **already in the queue** (the same file is downloading, queued or paused; it can't be
taken, since the queue refuses a second), **listed already** (another line names the same file),
or **can't be added** (the link can't be read, or its service refused it or the file's header,
with the page that helps). The file and the folder can be changed on the row; a repo of several
models ticks its files there, and its config files and readme as one more. Download (Download 2,
counting them) takes the ready rows, each with every file it names; the foot says how many rows
need the person, how much space Download's files need and what the drive has free. Whether they start at once
is Settings › Downloads' Start right away. Each file's header is read before it is queued. The
list keeps what it was given while the page is open, the add box put away or not: Leave … out
takes a row out, and a row queued leaves it; once only rows that can't be downloaded are left
(can't be added, already here, already in the queue, listed already), Leave out … takes them all
out and puts the box away; given again, a link is looked up again, and one in
the queue says so. Only the first 1,000 links of what is given at once are read, and a line under
the field says so past them.

- **Civitai** (`civitai.com`, `civitai.red`, with or without `www.` or a scheme):
  `/models/<id>[/slug][?modelVersionId=][&fileId=]`, `/model-versions/<id>`,
  `/api/download/models/<version>[?fileId=|type=&format=&size=&fp=]`, and AIR URNs
  `urn:air:<eco>:<type>:civitai:<model>[@<version>]`. A non-numeric id is a bad link, never a
  guess.
- **Hugging Face** (`huggingface.co`, `hf.co`): optional `datasets/` or `spaces/`; `org/name`;
  `blob`, `resolve`, `tree`, `raw` with a revision (`refs/pr/N` counts as one) and a path; a
  bare `org/name` on a line of its own; `hf.co/org/name:QUANT` picks a GGUF quantisation (an
  unknown quant lists the ones there are). A tree link or repo root is a folder.
- **ModelScope** (`modelscope.cn`, `modelscope.ai`), models only: `/models/org/name` (with
  `/files` or `/summary`) is the repo; `/models/org/name/file/view/<revision>/<path>`,
  `/models/org/name/resolve/<revision>/<path>` and the API's
  `/api/v1/models/org/name/repo?Revision=&FilePath=` are files.
- **Anything else** over https is a direct link, probed at once so a dead link fails before it
  is queued. A link to a service's own host in a form it doesn't have (a Civitai picture page,
  a Hugging Face discussion) is refused, saying which service it is.
- **`modelgrimoire://add?url=<link>`**, pasted, or given as the exe's argument: the link is only
  shown, pre-filled, in the add box, the foot saying how many wait, until Look them up. Not
  looked up until the person asks, never queued without a click. One given at launch opens the
  add box once the page has loaded the library folders;
  one that comes during first run waits until the Library shows. The app doesn't
  register the scheme with Windows, so a browser opens one only where the person
  registered it themselves.
- **A copied link**: when the app's window comes to the front and something was copied while it
  was at the back, the clipboard's text is read once. If it is one Civitai, Hugging Face or
  ModelScope link that names something and nothing else (spaces at its ends and a full stop after
  it aside; at most 4 KB; not a bare `org/name`), a message offers it, Add it opening the add box
  with the link as if it were pasted. The same link is offered once in a row; one copied before
  the app opened, or while its window was in front, isn't. Nothing is looked up until Add it.
  Settings › Downloads' Offer a link I copy (on) turns it off; in a browser nothing is offered.

A link is read into what it names before any request is made. The same thing named two ways
counts once: a version on `civitai.com` and on `civitai.red`, a model page with its version and
that version's own link, a Hugging Face `blob` and `resolve` link to one file, a bare `org/name`
and its `tree/main`. In text, a link starts with `https://`, `http://`, `urn:air:`,
`modelgrimoire:` or a service's host; it ends at a space, a quote or an angle bracket, and loses
trailing `.,;:!?*` and closing brackets it didn't open.

### Search

The add box's Search tab asks Civitai or Hugging Face for models by words, only when the person
searches (Enter or Search) or a connected assistant does (Assistants, § 12), and lists at most 20, the most downloaded first: Civitai's models of
every type (adult ones too, marked so), Hugging Face's model repositories. Each says its name,
who made it, its kind and base where the service says them plainly (Civitai's type and its
newest version's base; a Hugging Face repository's LoRA tag and the repository its plain
`base_model` tag names), the base named as the library names it (`SDXL 1.0` and
`stable-diffusion-xl-base-1.0` are SDXL), and its downloads. Open its page opens it in the browser after the
person confirms; Look up puts its page in the Link tab, where it is resolved as a link the add box is
given (what is typed after it stays the person's), so nothing downloads before its files are seen. Changing the service asks the other with the
same words. Words are 1 to 200 characters; there is no second page: more words narrow it.

### Resolving

A link becomes a list of files with name, size, SHA256 when the service gives one, and the
service's own description (version, author, base model, trigger words, sample pictures with
their prompts, suggested strength and settings). Up to 3 links resolve at once. A resolved link
waits 30 minutes for the person, then expires.

What is ticked to start with:

- Civitai: the version's primary file; a page link offers every file. Variants (fp16/fp32,
  pruned/full, safetensors/pickle) are a choice, showing the size of each. The variant picked
  last time for the same base model is remembered, and ticked in place of the version's own file
  when the link names none. safetensors beats a pickle.
- GGUF repos: one quantisation (Q4_K_M, else Q4_K_S, Q5_K_M, Q4_0, else the middle size).
- A repo holding one model with its config files: everything, keeping the repo's folders.
- A repo of several models: nothing; its row says Choose the models to download, and the person
  ticks them under its Choose models pill. Its kind and folder are the first ticked file's, until
  the person chooses a folder.

Paid or early-access Civitai files say so. A refusal met reading a file's header (early access,
a purchase, a token needed or not taken, terms to accept) is that file's, and it can't be added:
the queue refuses it, whoever asks. It is the file's state when it was looked up; access gained
since is read by looking the link up again.
A model already in the library says where, and that the new one lands beside it (the first
reason of its folder: "v3.0 is in this folder").

### Placement

Each file's first megabyte (more if its header needs it, at most 16 MB) is read with a range
request, through a fresh link to it, to classify it (see [Classification](#classification)).
A link reads the headers of at most 8 of its model files, the ticked ones first, 4 at once;
the others are classified by what the service and the name say. A repo's config files and readme go where its model goes. They are no models: a scan wouldn't list them, so they get no record and aren't added to the library. The destination is the
main folder's folder for that kind (a folder already there for it, by name or alias, else the
layout's name), plus a base-model subfolder for LoRA, embedding, checkpoint, diffusion model
and ControlNet (setting), plus the folders a file keeps from its repo.

The folder list is ranked (highest first): the folder remembered for this kind and base; where
this model was before (by its identity, else a model of its file name, present or missing);
where another version of it lives (the same Civitai model or repository); folders holding the
same kind and base (more is better); the layout's folder for the kind (with its base
subfolder); a folder in the kind folder or its base subfolder whose name is a word of the file
name; an existing base subfolder; where the last download of this kind and base went; the kind
folder itself; other folders holding this kind. A folder offered for several reasons scores
them all, so two lesser reasons together can beat a greater one; a remembered folder
comes first whatever else is. At most 8 folders are offered for each reason that reads the
library. Each folder offered has its top two reasons, in words ("Contains 12 SDXL LoRAs", "v3.0
is in this folder", naming the newest numbered version there, else "Another version of this model
is here"): the add box's folder select and Move show each folder with its first. The same ranking offers the folders a model is moved to (§ 6), without the folder
it is in.

Choose a folder names a folder by three lists: the library folder, the kind (by its folder's
name) and the subfolder, each in alphabetical order whatever the case, with `other` and `none`
last; it starts on the main library folder and the kind the file was read as. The subfolder
list ends with "New folder…", where a name is typed (`Qwen3.8`, or `Qwen3.8/fp8` for one inside
another). The server checks a folder however it was named: a path inside its library folder,
its folders parted by `/`, with no `.` or `..`, no drive or absolute path, and each name one
Windows takes (none of `<>:"/\|?*` or a control character, no dot or space at its end, not a
reserved name such as `CON` or `NUL`, at most 255 characters). One it refuses is refused with
the reason, which the dialog shows under the field as the name is typed. A new folder is made
when the download starts, not when it is chosen, unless the download has a partial file to
move into it: then it is made for the move, and removed again if the move is refused (another
drive). A download cancelled after it started leaves the folder there, empty, since by then
nothing says the app made it and not the person. Only folders inside the library folder are
made, never the library folder itself: made again while its drive is unplugged or not
mounted, it would be on another drive, and empty to the next scan. A download that starts
without it fails as any disk failure does, trying again by itself ("The library folder isn't
there. Its drive may be unplugged or not mounted. Connect the drive, then retry."), and a
partial file's move into it is refused with the same words.

"Remember this folder for SDXL LoRAs", ticked when a folder is chosen (a new one too),
remembers that folder for the kind and the base, which is offered first from then on ("You
chose this folder for SDXL LoRAs"); a folder remembered for a kind alone serves
every base. Settings › Library lists the folders remembered, each with Forget. A folder
remembered in a library folder that is removed is forgotten with it.

A download waits for the person ("needs you") when the classification isn't confident, or the
header and the service disagree. The header is confident; so is the service's label when the
header says nothing against it (or wasn't read). A folder or a file name alone is a guess. Choose
a folder names both readings in its line ("Its file says LoRA; its Civitai page says
Checkpoint."), and its Kind starts on the kind the header gave, the page's next in its list.

If the destination name is taken by another open download or a different file, the version is
added before the extension (`model.v4.safetensors`, a version of `4` or `V4` written `v4`), then
`-2`, `-3`, … after it (`model.v4-2.safetensors`); a file with no version (a direct link, a
repo's branch) goes straight to `-2`. A name with a partial file beside it (`.part`,
`.part.json`) is taken too, unless its resume file says it is this download's own, which the
download then carries on from: another download's, kept when it was cancelled, is never
carried on, set aside or removed by a new one. A download looks again as it starts, and takes
the next free name then if a resume file beside its own name is another download's or can't
be read: one unseen when the name was given (its drive was away), or put there since. A
partial file with no resume file is no download's to carry on: the download keeps its name
and sets that file aside (`.part.stale`). A download moved to another folder with its
partial file takes a name there with no partial files beside it at all: its own never go over
them. Names are made safe
for Windows: `<>:"/\|?*` and control characters become `_`, trailing dots and spaces go,
reserved names (`CON`, `NUL`, `COM1`, …) get a `_`, and the full path stays under the limit. A
model's name is at most 229 characters (UTF-16 units, as Windows counts), so the longest file
written beside it (its resume file while it is written, `.<name>.part.json.tmp-` and ten digits)
still fits in Windows' 255: a longer name loses the end of its stem, and a version or `-2` is
put on after cutting, so it survives. A rename keeps to the same limit.

## 4. Downloading

### The queue

States: **queued**, **needs you**, **downloading**, **waiting for network**, **paused**,
**failed**, **done**. 2 files download at once (1 to 8). New downloads go to the bottom of the
queue or, by setting, the top; the queue can be reordered by dragging. The same identity can't
be queued twice while unfinished.

- **Pause** keeps the partial file. **Resume** carries on. **Retry** on a failed download
  resets its attempt count.
- **Cancel** stops an unfinished download and asks whether to keep the partial file (a file
  that comes whole keeps none: [One file](#one-file)). It is
  never one keypress away from a list. A partial file not kept is removed for good, not sent
  to the Recycle Bin, and only when its resume file says it is this download's: any other beside the name stays where it is. One kept is
  carried on from when the same link is added to that folder again, as [Resume](#resume) allows.
  The question is asked only of a download that shows bytes downloaded. A cancel that didn't
  ask removes the partial file only when none of the file is in it: one with bytes, kept at an
  earlier cancel and taken up by the link added again but not yet started, stays.
- **Remove from the list** on a finished download keeps the file and moves it to History.
- A download keeps what its service said (the description, Civitai's raw answer) only until
  the files beside it are written from it, or it is cancelled; its row stays, in the list or
  in history, without them.
- After a crash or restart, unfinished downloads carry on from their `.part` files.
- A download that finishes, or fails and won't try again by itself, adds an Activity entry
  ("Aurora XL Base downloaded to checkpoints / SDXL."). A finished download gets no message of its
  own: it moves to Done today, and one message says when the whole queue is done ("12 downloads
  finished.", or "Aurora XL Base is downloaded." for one), with Show, which opens Done today; one that fails for good is a problem message. With Tell me when
  a download finishes or fails on and the window not in front, Windows shows a notification
  too, its title the model and what came of it ("Aurora XL Base is downloaded"), its line
  where the file went and its size ("In checkpoints / SDXL, 6.6 GB") or why it failed;
  clicking it brings the window back. How a file was checked is the log's.
- Before a file starts, the drive needs its remaining bytes plus 64 MiB free (all of them when
  its partial file won't carry on, a file changed upstream), besides what the other downloads
  running to that drive still need: their partial files are sparse, so the drive's free space
  doesn't count them yet. One that doesn't fit fails at once, as no space, rather than partway
  through.
- The page forecasts the queue, as an estimate it decides nothing by (the bar's "done at about
  14:34", an Up next row's "Starts in about 1 minute"): on as many lanes as
  files download at once, what downloads runs for its time left, then what is queued, in its
  order, on the lane that frees first, for what is left of it at the speed its host gave a file
  over the last minute (the last speed seen from it while the app runs, else any host's). A
  file with no size or no speed to go by has no end, and nothing is planned behind it on its
  lane. Paused, failed, waiting and needing a folder take no lane, nor a file that only checks
  its hash now. While the queue waits for the
  download hours, the forecast starts when they do; on a metered network there is none. Beside
  it, what is left of every unfinished download to a drive, paused ones too, is weighed against
  the drive's free space, as above: what downloads first, then the queue's order.
- A running download's speed is counted from bytes written in steps of a megabyte or two, so
  a slow one reads 0 between steps: the page keeps its last speed and time left (and so the
  forecast) until no bytes have come for 10 s, and only then says it waits for the server.
- Failures retry by themselves after 30 s, 2 min and 10 min, unless they can't succeed: access
  denied, a token needed, checksum mismatch, a web page instead of a file, no space, a file
  larger than 1 TB, the server won't do ranges, or the file changed on the server. With Retry automatically switched off
  while one waits to retry, it won't by itself: it stays failed, and adds its Activity entry
  then.

### One file

1. **Probe** the service: size, SHA256, ETag, range support. Access problems surface here.
2. **Resolve** a fresh signed URL. Redirects are followed by hand (at most 10); the
   `Authorization` header is dropped when a hop changes origin. Never resolve with a `Range`
   header (some CDNs sign the range into the URL).
3. **Allocate** `<name>.part` at full size, its resume file written first. On Windows: mark it
   sparse, then set the end of file; never write zeros. If the file can't be made sparse, chunks are taken in file order
   so the file system never has to fill a large gap.
4. **Transfer** in chunks over parallel ranged connections (below).
5. **Hash** the completed prefix as it grows, so the hash is nearly done when the last byte
   lands.
6. **Check** size and hash, then rename `.part` into place and delete the resume file. Where
   a crash comes between the two, the download is done at the next start if the file in place
   is the one it fetches (by its hash, else its size), and the resume file goes then.

A file whose size or range support is unknown downloads over one connection with no resume,
and never replaces a partial file that has progress. Its partial file has a resume file too,
which says whose it is and never that any of it is written. Both are removed when the
download stops, at Pause and at Cancel whatever was chosen there; where a crash or a disk
failure leaves them, the download starts over under its name with that partial file set
aside (`.part.stale`). When it sends nothing for 30 s it is cut
off and asked for again from the start, as when it ends early. A fresh link the service can't
give for a moment (it is busy, times out or fails) is waited out with the same backoff, as a
chunk's is; one it refuses stops the download.

A file the server says is larger than 1 TB (1024 GB), many times any model file, isn't
downloaded. A size is the server's word, and what a download makes is in proportion to it,
so one no drive could hold is refused when the download starts, before anything is allocated
or planned for it, and for good: "The server says this file is larger than 1 TB, which is more
than Model Grimoire downloads. Check that the link leads to a model file."

An existing file at the destination with no resume file counts as done only when its hash
matches (or, with no hash known, its size). Otherwise the download takes the next free name
(the naming rule in [Placement](#placement)): nothing is replaced, so there is nothing to ask.

### Chunks and connections

- Chunk size: file size / 512, clamped to 8–64 MiB.
- Connections: 16 by default (1 to 64), at most 2 on a spinning disk and 6 when the disk kind is
  unknown, and never more than there are chunks. The disk kind is detected per drive on Windows
  (seek penalty: yes is a hard disk) and can be set by hand.
- A free connection takes the first unclaimed chunk; with none left it splits the chunk with the
  most bytes left at the midpoint of what remains, if at least 8 MiB remain.
- A connection slower than 64 KB/s (a setting) over a 15 s window, judged once it has read for
  8 s, is dropped and its chunk retried, as is one that sends nothing for 30 s. A drop that
  brought no byte is an attempt without progress: it backs off and counts as a failed request
  does. Under a speed limit the floor is at most half of each connection's share of the limit,
  counting the connections of every download that shares it.
- Each chunk request carries `Range` and `If-Range` with the ETag when one is known, and
  `Accept-Encoding: identity`.

### What the server's answer means

| Answer | Meaning |
|---|---|
| 206 with `Content-Range` starting where asked | Good. A total other than the known size, or a strong ETag other than the known strong one: the file changed (stop). |
| 200 to a whole-file request | Good. A length other than the known size, or a body that runs past it: the file changed (stop). A body that ends short of it is a dropped connection: retry. |
| 200 to a part of the file | The server ignored the range: write nothing, try a fresh URL. |
| `text/html` or `application/xhtml+xml` in a 2xx answer | A login or consent page: stop. Checked before anything else. (A web page with an error status, as a server that is down sends, goes by its status.) |
| 401, 403 | The signature expired: resolve again and retry. Refused again with the fresh link: no access (stop). |
| 404 from the CDN after a fresh URL | Gone: stop. |
| 408, 429, 5xx | Back off and retry. 429 honours `Retry-After`. |
| 416 | Stop. |
| A redirect | Resolve again and retry once; a second redirect stops. |

A chunk that fails is asked again after a backoff `min(30 s, 0.5 s × 2^n) × (0.7–1.3)`, n its
failures in a row (a failed request, or a drop that brought no byte). Its 20 attempts in a row
fail the download only if no byte arrived on any connection since the first of them failed
(read, written yet or not); when one did, the download is progressing: the chunk counts again
from 0 and its backoff goes on growing. So a server that answers every chunk with silence or an
error ends the download, in as long with many connections as with one, and one bad range ends
it only once the other chunks are done.

A fresh link is the download's, not a chunk's: each failed fetch of one is one attempt of the
download's own count, whichever connection asked and however many waited for it, and is no
attempt of the chunk. After a failure the service is asked again only after the backoff, n its
failed fetches in a row, however many connections want a link. 20 in a row with no byte
arriving meanwhile fail the download, so a link service that keeps failing is given up on in
about as long at 1 connection as at 64. A signed URL is resolved again shortly before it expires
(read from `X-Amz-Date` + `X-Amz-Expires`, `Expires`, `exp`, `se`) and after a 401/403; one
connection resolves and the rest reuse the answer. One that says it expired before it came (the
PC's clock ahead of the service's) is resolved again only after a 401/403. A renewal ahead of the expiry that fails is
tried again after the same backoff, counting the failures in a row, not at once.

### Resume

`<name>.part.json` holds the format version, the identity (by its SHA256, so a token in a link
never lands in a library folder), size, ETag, SHA256 and the chunks as `[start, end, done]`
spans that tile the file. It is written before the partial file is made, claiming none of
it, and removed only after the partial file has gone, so a partial file is never without the
file that says whose it is, but for the moment the two are moved to another folder, one
after the other (where either can't be written, neither is left); then every 5 seconds (and when the
download stops), atomically, and only after the file has been synced, so it never claims bytes
that aren't on the disk. A sync that fails ends the download as a disk failure, which tries
again by itself, and the resume file isn't written again in that try, not when it stops
either: a system reports a failed write only once, so a sync that passes after it proves
nothing. A download that can resume picks up at the last saved checkpoint.

Read back, the spans are cut again on the planned chunks' bounds (a chunk's done run and the
rest of it one chunk), so a paused download's map, and the one it resumes with, show the chunks
it had. A split whose halves both have bytes stays two; one the merged spans can't tell from a
single chunk (its second half not begun, or its first one finished) is one chunk again.

A resume requires the same identity and size. The saved and current downloads must also
share a strong ETag or a SHA256. A cached hash can still check the finished file but cannot
stand in for a missing hash in the current probe. Format 2 saves only a freshly probed hash.
Format 1 requires a matching strong ETag because its hash may be cached.
All shared validators must match, ignoring
case for SHA256. Without a shared validator or on any mismatch, the partial file is renamed
`.part.stale` and the download starts over. A hash mismatch at the end renames the data
to `.part.corrupt`.

### Network

A failed connection (refused, DNS, timeout before any byte) puts the download in **waiting for
network** at once: no attempts are spent and its slot is freed. The host is checked after 2, 5,
10 and 20 s, then every 30 s; any HTTP answer means it's back and the download carries on. A
link that leads to a private address, which only a link the person typed to their own network
may, is no outage: the download stops as denied. Whether a download's link is to the person's
own network is decided once, as it is added in Add, and kept with the download: one added as
public whose link leads to a private address later stops too, and so does one added as local
whose link leads only to public addresses later. A name can move back (a captive portal, a DNS
filter, a VPN), so either is tried again as any passing failure, each try refused before any
connection, and says both ways on: Retry if that changes, or cancel it and
add its link again in Add, where it is decided afresh (security.md, "The network"). A redirect
into the person's network, or out of it, is refused plainly, as adding the link again would
change nothing.

The wait is counted from the last byte of the file received, not from the last answer: a
service whose API answers while its CDN can't be reached is no progress, and the checks keep
spacing out from that byte. After 30 minutes with no byte the download fails normally, saying
nothing of the file came for 30 minutes. Time it spends back in line, behind other downloads
or while the queue waits, isn't counted. A pause, a cancel, or the queue stopping it (outside
the download hours, on a metered network) starts the count again.

**Metered networks.** With "Pause on a metered network" on (Settings › Downloads; off by default:
Windows marks many Wi-Fi networks and phone hotspots as metered unasked), nothing downloads
while Windows says the connection is metered: a fixed or variable data plan, roaming, or over its
data limit. Running downloads stop at a checkpoint and go back to the queue in their places, as they
do outside the download hours; Downloads says why the queue waits. It is asked again every minute
and when the setting changes; once the network isn't metered the queue carries on. On other systems
a network is never taken as metered.

### Speed

One speed limit is shared by every connection (none by default), in turns of a fiftieth of a
second's worth, 16 KiB at least and never more than a connection's share of one second: however
low the limit is for the connections sharing it, each reads about once a second, and none is
dropped as slow or idle for keeping to it. A second limit can apply in a
daily time window (which may cross midnight), or downloads can be allowed only in that window.

### Being polite to services

API requests (not CDN downloads) are paced per service: Civitai 2 at a time, 0.5 s apart;
Hugging Face and ModelScope 4 at a time, 0.25 s apart. A 429 or 503 pauses every request to that
service for `Retry-After`, or Hugging Face's `RateLimit` reset, or 5, 15, 45, then 120 s each
time it happens again in a row (requests turned away while a pause holds were sent with the one
that began it, and count with it); the UI shows the wait. The request that was turned away is
sent again after the pause, 3 times in all. A request waits out a pause before it takes one of
the service's places, so none is held through one. One that can't wait that long (a link being
looked up has 60 s; a download's probe or fresh link, 2 minutes) says the service asked to slow
down, which passes by itself: a download stopped by it tries again by itself.

## 5. Services

### Tokens

- Hugging Face: `$HF_TOKEN`, else the settings, else the `hf auth login` token file: the first
  of `$HF_TOKEN_PATH`, `$HF_HOME/token`, `$XDG_CACHE_HOME/huggingface/token` and
  `~/.cache/huggingface/token` that exists. It is skipped when the `stored_tokens` file beside
  it gives the token an `expires_at` that has passed. Both files are read, never written, each
  time a token is needed, so signing in or out with `hf` takes effect at once.
- Civitai: `$CIVITAI_TOKEN`, else the settings.
- A token is sent only to its own service's hosts, and never after a redirect leaves them.
- A saved token can be cleared from the UI.
- Range support is confirmed by the first 206 answer, not trusted from a `HEAD`.

### Hugging Face

- What a repo is: `GET /api/{models|datasets|spaces}/<repo>/revision/<rev>`, whose model card
  names the base model (`base_model`, when it names one) and whose tags say what kind it is
  only when they say so plainly (`lora`; a text-generation model is an LLM).
- Files of a folder: `GET /api/{models|datasets|spaces}/<repo>/tree/<rev>[/<path>]?recursive=true&expand=true`,
  following `Link: rel="next"` on the same origin only (at most 200 pages and 50,000 files).
  Size from LFS, SHA256 from the LFS oid. Files keep their folders below the one linked; git's
  own files (`.gitattributes`) are listed but never ticked.
- Download URL: `/<repo>/resolve/<rev>/<path>`, the revision escaped whole (`refs%2Fpr%2F3`).
  A download is pinned to the commit its revision was at when the link was resolved (the API's
  `sha`): it is queued with that commit's link, so it probes and fetches that commit's bytes
  however the branch moves, and its partial file never mixes two. Its identity, and the link
  its record keeps, name the revision linked, so a newer file on the branch is still an update.
  Probing it is one `HEAD` to Hugging Face, whose redirect carries the size (`X-Linked-Size`)
  and hash. The SHA256 of a download is only ever `X-Linked-Etag` (64 hex); a CDN ETag is not
  a hash, nor is a small file's git SHA1. Redirects are followed by hand while they stay on
  Hugging Face (a small file's `resolve-cache`); the first that leaves is the link, and the
  token never goes there.
- Errors (`X-Error-Code`): a gated repo asks for a token, or for the terms to be accepted with
  the same account (with the repo's page); a missing repo says it may be private; a missing
  file or revision is gone; 401 asks for, or rejects, the token. Hugging Face answers a
  wrong token as it answers none, so a 401 with a token is checked with `/api/whoami-v2`: a
  token it doesn't know is rejected, else the repo is private or missing.

### Civitai

- `civitai.com` or its mirror `civitai.red` is used for every request, by setting, whatever
  host the link named. The identity is the version and file id, so the two hosts are one.
  What they say of it may differ (a version, a picture shown on one and not the other), so a
  model's details are kept with the site they came from (the host of its page, in its record
  and its row), and the model's Details name it; a look-up with no match keeps the site it asked.
  The site is chosen on first run's second step and in Settings › Accounts.
- **Reading again.** Once the site is changed, Settings › Accounts offers to read again
  from the new one what the other said ("Refresh from civitai.red: tries again to identify 14 files
  another site didn’t, and refreshes the details and pictures of 96 models"), with one button; nothing is fetched until it is
  pressed, and the offer goes once it is taken or the site is changed back. A model with no
  site known (its details from another tool's file, or a database from before) isn't offered,
  nor is a file whose look-up kept no site (one by a build from before). It is one network
  job of the person's, paced as look-ups are and stoppable, its progress and what it did in
  Activity. The files a look-up found no match for on another site are looked up
  again (one kept off the Unidentified list stays kept), as Identify looks them up. Each present
  model of one file whose details another site gave, identified here, downloaded or linked by
  hand, has them read again from its version and file, as a match fills them in, unless its
  file changed since the library read it: our record where it is ours, with the person's note,
  marks and kind, the file's hash and the precision kept (with records off none is made, but
  one of ours already holding a service's word is kept in step, as a scan would read it back);
  a `.civitai.info` identify wrote and no one changed since is written again, one of another's
  (a download's included) stays, and one is written where none is and the settings write them;
  its row. A model linked manually stays
  linked, to the page as the new site has it, keeping what an update check of that page found
  and a version the person skipped (§ 7, "Updates"). Its sample pictures are those the new site names:
  the cached ones of the old answer are dropped, and when the job ends the first of each is
  fetched with Download pictures on. Reading again never changes which file a model is, and what
  it was before it was identified stays, for Restore; where identify wrote no record of ours
  (records off then) and reading again writes one, the record there before (none, if there was
  none) is kept with it, as identify keeps it; where the model was identified by v0.11.1 or
  before and that record names its identity and was written since, a read again of v0.11 left
  it, and what is kept is what of it isn't the service's word (§ 7, "Identify"). A Restore or Unlink while a model is read again isn't undone: it is
  checked for just before its files are written. A model the new site has no such version
  or file for, or offers only to use on its own site, keeps what it has and isn't offered for
  that site again while it is that file (identified anew as another, it is); one it didn't answer for (busy, refused with a 403 or blocked, an error),
  whose file changed here, or that is being moved keeps what it has and stays offered. The job's end says how many of
  each, and which are offered again. A change of site meanwhile stops it, and a job stopped, or
  the app closed, leaves the rest offered: pressed again, it reads what is left.
- Version: `GET /api/v1/model-versions/<id>`; a model link without a version takes the newest.
  The model (`GET /api/v1/models/<id>`) names the author. Its title is the model's name and the
  version's, the version's first word not said twice when the model's name ends with it
  ("RealVisXL V5.0" and "V5.0 Lightning": "RealVisXL V5.0 Lightning"). A version Civitai offers only to use
  on its own site is refused, with its page. The version's raw JSON is kept for `.civitai.info`
  until the download's files beside it are written (§ 6).
- Every file of the version is listed; the one the link names (its file, or a download link's
  `type`, `format`, `size` and `fp`) is ticked, else the primary one, and a safetensors one in
  its place when the primary is a pickle. A sample's settings (sampler, steps, CFG, clip skip)
  are the suggested ones; a sample at Civitai's level 4 or above is adult.
- Download: `/api/download/models/<version>?fileId=<file>`. Probing asks it for a fresh link
  (where a refusal of access shows), then the CDN for the size and ranges: `HEAD`, and when the
  CDN rejects `HEAD` on its signed URLs, a `GET` of one byte. Only a refusal from Civitai itself
  means no access; the CDN refusing a link it was just given may pass. A redirect to Civitai's
  login page asks for the key.
- File names that collide within a version get the precision, size or format before the
  extension (`model.fp16.safetensors`), the first of those that tells them apart; if that still
  collides, the file id.
- Errors: 401 asks for or rejects the key; 403 is early access (until when) or a purchase, with
  the page; 404 is no such model, version or file. Early access and a purchase are said when the
  link resolves too, as the person may have bought it already.

### ModelScope and direct links

- ModelScope: repo and file links, like Hugging Face. What a repo is: `GET
  /api/v1/models/<repo>` (its base model, when it names one, and its description). Its files:
  `GET /api/v1/models/<repo>/repo/files?Revision=<rev>&Recursive=True`, each with its size and
  SHA256. A file's bytes are at `/api/v1/models/<repo>/repo?Revision=&FilePath=`; ModelScope
  serves them there, or redirects, which is followed by hand. A download keeps the file's
  `/models/<repo>/resolve/<rev>/<path>` link, which names the file without a query. What is ticked follows Hugging
  Face's rules. It takes no token here: a private repo reads as missing ("there's no such repo,
  or it's private"), a missing file is gone, and 403 is refused access, with the page.
- Direct: identity is the URL (tokens in it are kept out of records and exports). Probe with
  `HEAD`, else a `GET` with `Range: bytes=0-0`; only a 206 proves ranges. 401 asks for a token,
  403 is denied, 404 is not found. A file whose name (from `Content-Disposition`, else the
  link's path) a scan wouldn't list is refused as it is looked up, "The link's file, notes.txt,
  isn't a model. Copy the link to the model's file instead.": a `.bin` by its size too, where the
  server says it. Plain HTTP, and an address on the person's own network (its
  host such an address, or a name with one), are reached only by a link the person puts in
  Add themselves, as it is then: typed in its field while nothing has been handed to it, or
  pasted or dropped in it (once the add box has been handed a workflow's links or a
  `modelgrimoire://` link, only what is pasted or dropped, until it closes; a paste or a drop
  that holds a `modelgrimoire://` link is handed, never typed; security.md, "The network").
  Its download reaches only the name's addresses on that network (a NAS's private
  one, never its global IPv6 one). A direct link looked up any other way (a workflow's link,
  a handed-over one, Download again, a restore) that is plain HTTP or leads there is refused,
  before any request: "Only a link you paste yourself can use http or lead to your own network.
  Paste it in the add box to add it." The add box says "Paste it here to add it."

## 6. The library

### Folders and scanning

A library folder is added from first run, Settings › Library, or the add box's Folder on this
PC, always through Windows' folder dialog. The add box first shows the folder chosen and what a
look at it and two folders deep finds (about how many models, their size, the layout its
folders follow), or why it can't be one (a library folder already, inside one, or holding one),
before Add as a library folder; nothing is copied, and its scan follows at once. A folder is the
folder it is on disk, however its path is written: one reached through a link, a junction,
another drive letter or a second mount is refused as the library folder it leads to, with the
same sentence. It is refused as inside a library folder, or as holding one, when a folder above
the inner of the two is the outer one on disk, going up by the inner folder's path as it is
written and with its links and junctions followed. Nothing is above a drive letter or a mount
to go up by: where the inner folder is reached by a drive letter or second mount of a folder
inside the outer one, the two aren't told as one inside the other, and the folder is added. A
library folder whose drive isn't connected can't be compared that way, and refuses nothing.

The library is every library folder, walked for model files: `.safetensors`, `.sft`, `.ckpt`,
`.pt`, `.pth`, `.gguf`, `.onnx`, and `.bin` of 1 MB or more. The walk follows the person's
links and junctions and never enters a folder twice, nor follows a link into a library folder
(that folder's models are its own, whichever is walked first); it skips hidden folders (a name starting
with a dot), `__pycache__`, `node_modules`, Windows' own `$RECYCLE.BIN` and `System Volume
Information` (in any case, at any depth: a library folder may be a drive's top folder, where the
Recycle Bin keeps what was deleted, or hold a folder a drive is mounted at), folders the person hid (Hide this folder in a folder's menu; its message's Undo,
or Settings › Library, shows one again), and folders more than 16
below their library folder. A sharded set (`name-00001-of-00003.safetensors`) is one model,
found by its first file and named by the set's stem (`name`), with every shard's size. Two paths
are one model's when they differ only in the case of the letters A to Z; every other character,
and a name that isn't UTF-8, is compared as it is. On a disk that keeps two files whose paths
differ only in that case (`Detail.safetensors` and `detail.safetensors`), one is the model: the
one the library lists by exactly that path, else the first by its path's bytes (capitals come
first), so the same file at every scan. The other is left out of the library whole, and the log
names it. A model is
called by its title, else its file's name without the extension; a title that is a file's name,
as a download from a direct link gets, loses its extension too. A library folder on an unplugged drive, a
folder that can't be read, a link that leads nowhere (to an unplugged drive), a folder's or a
model file's own, or a file its folder lists that the disk won't describe leaves its
models as they are. A file whose bytes are only in the cloud (OneDrive's online-only files)
isn't read, as reading it would download it: it is listed once it is on this PC. Model files
are read so that other apps can still rename, move or delete them meanwhile.

Scanning runs at start (once the page has shown what the database holds), when the window gets
focus (at most every 4 s), when a library folder is added, and on request; the person's request
(adding a folder is one) goes ahead of other background work, and a background scan gives way
between folders. It opens only new and changed files: it records new models, updates changed
ones (a size or time change drops a computed hash and re-reads the header), and marks the rest
**missing**. A model whose header was last read by a build that made something else of it (a
mixed file's precision) counts as changed once: the next scan that finds its file reads
it again, keeping its hash, and until then it shows what that build read, nothing guessed: a
file that can't be opened for it keeps its row as it was, for the scan after. Which file each name
is (its file id) is looked at again, though its size and time are the same, for a model of the same
size and fingerprint as another or with another's file id: in a library copied to another drive or
put back from a backup every file is a new one, and Tidy up tells hard links from copies by it.
A file that turns up elsewhere with a missing model's file id and the same bytes
(the same fingerprint, or size and time) is that model, moved; failing that, a new file with
the same name and fingerprint as exactly one missing model becomes that model again, with its
record. Either keeps what the model had: its note, marks, collections and identity. Hiding a
folder (Settings › Library lists them, with Show again) drops its models from the list on the
next scan.

Each model gets a **fingerprint** (SHA256 of the size, as 8 bytes little-endian, and the 64 KB
at 0, ¼, ½, ¾ and the end; a file of 320 KB or less whole) and Civitai's **AutoV1** (SHA256 of
the 64 KB at 1 MiB, first 8 hex; a shorter file hashes what it has there) for quick lookups, and
its file id (on Windows the volume's serial number and the file index; elsewhere the device and
inode), which a rename keeps and a copy doesn't. Library folders are on NTFS: on ReFS, which a
Dev Drive uses, the 64-bit file index can repeat, so two files could be taken for one; library
folders there aren't supported. Full hashes are computed only when needed, one
file at a time; AutoV2 is a SHA256's first 10 hex.

### Classification

Read from the header:

- **safetensors**: 8-byte little-endian length, then a JSON header (2 B to 64 MB).
- **GGUF**: magic `GGUF`, versions 1 to 3; key/values until the first `tokenizer.*`.
- **Pickle** (`.ckpt`, `.pt`, `.pth`, `.bin`): detected as a zip with a `.pkl` entry or a raw
  pickle stream; never unpickled; marked "can run code". A file with one of these names is marked
  whatever its first bytes read as (a safetensors or GGUF header too): tools choose how to load a
  file by its name. One whose header can't be read is marked too.

Rules, first match wins:

1. kohya metadata (`ss_network_module`): LoRA, base from `ss_base_model_version`.
2. Tensor names: `lora_down`/`lora_up`/`.lora_a`/`.lora_b` (either case)/`lora_unet_`/`lora_te_`/
   `.hada_w1_a`/`.lokr_w1` → LoRA; `control_model.`/`input_hint_block`/`controlnet_cond_embedding`
   → ControlNet; `image_proj.`/`ip_adapter.` → IP-Adapter; vision encoder layers
   (`vision_model.encoder.layers.`, `visual.transformer.resblocks.`), unless the file also holds a
   denoiser or a language model → CLIP vision; `model.linear1` or a `layer_structure` key →
   hypernetwork.
3. A denoiser (`model.diffusion_model.`, `diffusion_model.`, `double_blocks.`, `single_blocks.`,
   `joint_blocks.`, and the other denoisers' first blocks: `input_blocks.`, `time_embedding.`,
   `transformer_blocks.`, `single_transformer_blocks.`, `double_stream_blocks.`,
   `single_stream_blocks.`, `double_layers.`, `noise_refiner.`, `patch_embedding.`, and Krea 2's
   `txtfusion.` and MiniMax H3's `token_refiner.`, as their blocks are plain `blocks.`, and MAGI-2's
   `pre_adapter.` and `block.layers.`) with a VAE
   (`first_stage_model.`, `vae.`) or text encoder (`cond_stage_model.`, `conditioner.`,
   `text_encoders.`, or a text encoder's layers) alongside → checkpoint; alone → diffusion model.
4. VAE prefixes (`encoder.down`, `decoder.up`, `quant_conv`, `post_quant_conv`, also under
   `first_stage_model.` or `vae.`) → VAE.
5. `layers.N.self_attn`/`mlp` at the start of a name or after `model.` (not an encoder's or
   decoder's layers, as CLIP and Whisper have) → LLM; wav2vec2 or Whisper signatures → audio
   encoder; known patch signatures (Qwen-Image's block-wise ControlNet, USO's projector, Z-Image's
   ControlNet) → model patch; `text_model.encoder.layers`/`encoder.block.0.layer` → text encoder.
6. One or two tensors, each `emb_params`, `clip_l`, `clip_g` or under `string_to_param.` (a
   pickle: a `string_to_param` key) → embedding.
7. GGUF architecture: image and video models (flux, sd1, sd3, sdxl, aura, wan, ltxv, hyvid,
   hunyuan, hidream, lumina2, qwen_image, chroma, cosmos, moss_image, …) → diffusion model;
   t5/t5encoder/umt5/clip → text encoder; anything else → LLM.

A pickle's rules read the key-like strings its opcodes push, which are mostly its tensors' names.

Then, with less confidence: the service's label, the folder a found file sits in (the deepest
kind folder in its path, by the layouts' names and aliases), and finally the file name (words
such as `lora`, `vae`, `4x`, `t5xxl`). Only the header's reading is confident (a placement
also goes without asking on a service's label the header says nothing against: § 3,
"Placement"). A confident header wins; a disagreement with the service is recorded, with both readings, and shown. A label that
covers more than one kind isn't a disagreement: Civitai's Checkpoint is also a diffusion model
alone, and the header's reading wins. A header that reads as a language model is taken as a text
encoder when the service, the folder or the name says so, since many text encoders are language
models.

**Base model**, in order: the service, other tools' files beside the model, the header (tensor
names only one base model has, then kohya, GGUF architecture, `modelspec.architecture`), then a
base subfolder the file sits in. The tensor names come first because a conversion may name
another model's architecture: a GGUF of Krea 2 says `qwen_image`, and its `txtfusion.` tensors
say Krea 2 (a LoRA's `text_fusion.`). `mode_blocks.image.` says Flux.3 and `proj.ffn_up_gate.`
MOSS-Image, whose files often name no base, and `pre_adapter.video_embedder.` MAGI-2. A subfolder
under a kind folder counts only when its name *is* a base model (`loras/SDXL`, not
`loras/sdxl_characters`). Spellings fold to one label (`sd15`, `SD 1.5`, `sd1.5` are one), and
each label has a folder for base subfolders, shared by a family:

| Label | Folder | Also spelt |
|---|---|---|
| SD 1.5 | SD1.5 | SD 1.4, SD 1.5 LCM/Hyper, `sd_v1`, `stable-diffusion-v1` |
| SD 2.x | SD2 | SD 2.0, SD 2.1 (768, Unclip), `sd_v2` |
| SDXL | SDXL | SDXL 1.0/Turbo/Lightning/Hyper, `sdxl_base_v1-0`, `stable-diffusion-xl-v1-base` |
| Pony, Pony V7, Illustrious, NoobAI | the same | |
| SD 3; SD 3.5, SD 3.5 Medium, SD 3.5 Large | SD3; SD3.5 | `sd3`, `stable-diffusion-v3.5-large` |
| Flux.1, Flux.1 D, S, Kontext, Krea; Flux.2 | Flux; Flux2 | `flux1`, `flux-1-dev`, `flux` |
| Flux.3; Flux.3 Video | Flux3; Flux3-Video | Flux.3 Klein, `flux-3-image-klein`; Flux 3 Video |
| MiniMax H3; MiniMax H3 Image | MiniMax-H3; MiniMax-H3-Image | `minimax_h3`; `minimax_h3_image` |
| MAGI-2; MAGI-2.5 | the same | `magi2`, MAGI-2 Preview |
| Wan 2.x, 2.1, 2.2, 2.2 5B, 2.5 | Wan | Wan Video 14B t2v, Wan Video 2.2 TI2V-5B, `wan` |
| Hunyuan Video; Hunyuan DiT; Hunyuan Image | HunyuanVideo; HunyuanDiT; HunyuanImage | `hyvid`, `hunyuan`; Hunyuan 1; HunyuanImage 2.1, 3.0 |
| Krea 2 | Krea2 | Krea 2 Raw, Krea 2 Turbo, `krea2` |
| HiDream, LTXV, Qwen-Image, Chroma, Lumina, PixArt, AuraFlow, Kolors, CogVideoX, Mochi, SVD, Stable Cascade, Z-Image, MOSS-Image | the label without spaces | Qwen, `qwen_image`, Qwen-Image 2.1, `ltxv`, `aura`, `lumina2`, Z-Image Turbo, `moss_image` |

A spelling not in the table is kept as it is, tidied; "Other" and "Unknown" say nothing.

The header summary kept per model: tensor and parameter counts, precision, what a safetensors
file is mixed with (both below), GGUF quant (`general.file_type`, else the precision), context
length, LoRA network dim (`ss_network_dim`, else a `lora_down` tensor's
rank), kohya training tags (top 16 across the datasets), `modelspec` fields, embedded thumbnail
(`modelspec.thumbnail`, kept as a file).

A file's **precision** is the type holding the most of its tensor bytes: fp16, bf16,
fp8_e4m3fn, int8, Q4_K, …. A safetensors file is **mixed** when another type holds a tenth of
its tensor bytes or more: a few fp32 norms or int64 ids don't make an fp16 checkpoint mixed.
A mixed file's precision is the lowest of those types (the one holding the most bytes
and each one holding a tenth), which is what tells it from the plain file beside it, and the
summary keeps the others as what it is mixed with, largest first. Lowest is by this
order: int8, uint8, fp8_e4m3fn, fp8_e5m2, int16, fp16, bf16, int32, fp32, int64, fp64; a type
not among them comes after them all, by its name. A GGUF's quant names its mix, so a GGUF is
never mixed.

The precision a model is listed and searched by is its GGUF quant, else its precision and then
what it is mixed with: "int8 + bf16" for a file of 6 parts bf16, 3 int8 and under a tenth fp8,
"bf16" for the plain file beside it. A row (Display options' Precision) shows a mixed one as its
first type and a plus ("int8+"), and its tooltip and the model's Details the whole of it. A header that wasn't
read shows nothing, never a guess from the file's name.

When the bytes read end before the header does, the reader says how many it needs: a safetensors
header exactly, a GGUF or raw pickle twice what it has (more if a string needs it), a zipped
pickle its `.pkl` entry; never more than the file or 64 MiB.

### Layouts

The main folder's immediate subfolders are matched to kinds by name, either profile's, ignoring
case, spaces, `-` and `_` (`DiffusionModels` is `diffusion_models`), or by an alias: `unet` for
diffusion models; `lycoris`, `lyco`, `locon` for LoRA; `clip` for text encoders;
`textual_inversion` for embeddings; `realesrgan`, `swinir`, `bsrgan`, `scunet`, `ldsr` for
upscalers; `t2i_adapter` for ControlNet; `ipadapters15`, `ipadaptersxl` for IP-Adapter;
`hypernetwork` for hypernetworks; `vae_approx`, `approxvae` for VAE; `sams`, `adetailer`,
`afterdetailer` for detection. A kind goes to the profile's folder when it is there, else to one
of either profile's spelled another way, else to an alias; a diffusion model goes to Forge's
`Stable-diffusion` only when no folder of its own is there. Forge's `Stable-diffusion` reads as
checkpoints. Kinds with no folder get the profile's name, created when a file lands.

Stability Matrix's shared Models folder needs no profile of its own: `StableDiffusion`,
`DiffusionModels`, `Lora`, `VAE`, `TextEncoders`, `ClipVision`, `ControlNet`, `Embeddings`,
`ESRGAN`, `IpAdapter`, `StyleModels`, `Hypernetwork`, `Ultralytics`, `AudioEncoders` and
`ModelPatches` read as their kinds this way, so files land in its folders with either profile.
Its other folders (`Diffusers`, `GFPGAN`, `Codeformer`, `Karlo`, `GLIGEN`, `DeepDanbooru`,
`PromptExpansion`, `BackgroundRemoval`, `SVD`) hold no kind of ours by name; a model in one is
read by its header. Motion modules, LLMs and other files have no folder there and get the
profile's.

| Kind | ComfyUI | Forge / A1111 |
|---|---|---|
| checkpoint | checkpoints | Stable-diffusion |
| diffusion model | diffusion_models | Stable-diffusion |
| LoRA | loras | Lora |
| VAE | vae | VAE |
| text encoder | text_encoders | text_encoder |
| CLIP vision | clip_vision | clip_vision |
| ControlNet | controlnet | ControlNet |
| embedding | embeddings | embeddings |
| upscaler | upscale_models | ESRGAN |
| IP-Adapter | ipadapter | ipadapter |
| style model | style_models | style_models |
| hypernetwork | hypernetworks | hypernetworks |
| motion module | animatediff_models | animatediff |
| LLM | LLM | LLM |
| detection | ultralytics | detection |
| audio encoder | audio_encoders | audio_encoders |
| model patch | model_patches | model_patches |
| other | other | other |

### Files beside a model

Our **record**, `<model file name>.json`, beside the model or in a mirror folder (setting):

```json
{"schema": 1, "filename": "…", "downloaded_at": "2026-10-28T14:03:11+0100",
 "source": {"provider", "url", "page", "repo_id", "commit", "model_id", "version_id",
            "file_id", "model_name", "version_name", "published_at", "about",
            "linked_by", "linked_file"},
 "integrity": {"sha256", "size"},
 "note": "…", "nsfw_mark": true,
 "classification": {"category", "confidence", "reason", "service_called_it"},
 "previews": [{"url", "type", "nsfw", "meta"}],
 "usage": {"base_model", "trigger_words", "precision", "nsfw",
           "suggested_strength", "suggested_settings"}}
```

`source.about` is the service's description as plain text, its markup taken out.
`usage.precision` is one type, as other tools read it: a mixed file's lowest, not what
it is mixed with. It is written atomically, UTF-8, and rewritten when its content changes; `downloaded_at` is set
once. Notes and adult marks live in it, so they travel with the file: a rewrite keeps them. The person's
changes to them made at once are written into it in the order the library took them; one made
once a delete has sent the model's files away finds the model gone, and writes no record where
it was. A record with no `source.provider` was made for the person's note and mark alone, and says nothing
for the service: other tools' files say that. A
`.json` of that name that isn't a record of ours (no `schema`) is another tool's, and is left
as it is. A record holds enough to rebuild its download's identity once the database is gone:
a Civitai file's version and file ids (`file_id` is Civitai's only, 0 elsewhere; a record
written before it was kept has none, and its model reads as unidentified), a Hugging Face or
ModelScope file's repo, revision and path, read from its link, and a direct link without its
query. The record of a model linked manually (§ 7, "Identify") says so: `source.linked_by` is
`"hand"` and `linked_file` the name of the page's file, both left out of every other record; the
rest of its source is the page's, its `integrity.sha256` the model's own, and a scan reads it
as linked manually, never as an identity. A record is outside content like any file: one that
says `linked_by` but names no page a hand link can be to (a direct link, a version with no
file's id) says nothing for any service, and a `linked_file` that isn't plain text of at most
255 characters isn't kept, so the library holds no hand link its own export would be refused
for (§ 10). In a mirror folder, the main folder's tree is mirrored at the top, other library
folders under `@roots/<label>/`, files outside them under `@outside/<their folder's name>/`.

Shared files, written only when missing (each a setting): `<stem>.civitai.info` (Civitai's raw
version JSON, for Civitai downloads and identified files), `<stem>.preview.<ext>` (the first
sample picture, not a video, at most 8 MB, its real format's extension; none when a
`<stem>.preview.*` of any format is there), `<stem>.txt` (trigger words, comma separated; off by
default).

Our record, `.civitai.info` and `<stem>.txt` are written as a download finishes, so one that
finishes as the app stops still has them. The sample picture is fetched, and the model added to
the library, by a light background job ("Writing the files beside …"), so a picture being
fetched holds up neither the queue nor the person's own work; a model that job didn't add (the
app stopped first) is found by the next scan, from its record. The record's link is the one a finished download keeps, without its query: no token or
signed link is written beside a model.

Read when present, never written: A1111's `<stem>.json`, LoRA Manager's `<stem>.metadata.json`,
Stability Matrix's `<stem>.cm-info.json`, a `.civitai.info`, a same-named picture
(`<stem>.<png|jpg|jpeg|webp|gif|avif>` or `<stem>.preview.<ext>`, which is the model's local
preview). A `.json` named like our record that isn't one is read as A1111's. Each is read through
a 4 MiB limit; one that can't be read says nothing, and is logged.

What they say, merged: our record first (the service's word and the person's: source and
identity, title and version, trigger words, base model, note, adult mark, the kind the person
chose, and its SHA256 when its size is the file's), then other tools' files fill what it leaves
empty, in the order A1111's (the person's own words), LoRA Manager's, Stability Matrix's,
`.civitai.info`; what none says stays as the library had it. The note and the adult mark are the
person's: a scan takes them from our record alone, a non-empty note or a mark in it, and otherwise
leaves them as the library has them, even with records off; another tool's notes stay that
tool's. What is read is written over the model as it is then, not as the scan found it before
its walk: a note, a mark or an identity set meanwhile stays. Identify, a read again and Restore
rewrite our record keeping its note and mark, and read them as a scan does: one set meanwhile
stays. A model a delete has sent away meanwhile they leave as gone, writing nothing beside where
it was. A page
linked manually (our record's, else the library's) holds only while nothing gives the model an
identity. A hash another tool's
file names does so by unlinking the model first, as Unlink does (§ 7, "Identify"): the page's
word goes from its row and from our record with the link, and only then is the claim its
identity, with what the other tool's files say; until that is done it stays linked, never half
of each. A file downloaded onto the very path of a missing one (the add box, to its folder
under its name) is that row's file from then on, identified by its bytes, as for any missing
model; the app's own downloads of a page's file never take that name (§ 7, "Missing"). Other tools' base model comes after
the service's and before the header's. A Civitai identity from another tool's file (a
`.civitai.info`'s or LoRA Manager's file entries) holds only for the file whose hash it names: a
model of one file with such a file and no SHA256 yet is hashed by a background job, and identified if the
hash matches (a sharded set has no single hash, and is never hashed for it). The hashing is owed until a job is done with the model: a model the job didn't
get to, as it was stopped or the app closed, is queued again by the next scan. A model a job
holds, waiting or running, is queued by no scan, one that reads its files again included: the
job hashes the file as it is when it comes to it, going by the files beside it as the last scan
read them (one written there since the job was queued counts). A scan that queues again goes by the files' names, so the job reads a model's
`.civitai.info` and LoRA Manager's file first, and hashes only a model one of them names a hash
for. A model hashed keeps its SHA256 and isn't hashed again, whether the hash matched or not; one
whose file couldn't be hashed is tried again after the next start. The scan reads the files
beside a model again only when their names, sizes or times change.

A finished download is a model at once, once the files beside it are written: the library reads
the file and them as a scan does, with what the download knew (identity, source, title,
version, kind and base, hash) over them, so a scan afterwards changes nothing. A kind the person
chose in the add box stays theirs: their record says so.

### Working with models

- **Move** to another library folder, or anywhere through a folder dialog; a folder outside
  the library takes the model out of it (its files, record included, go there; a model with a
  record in the records folder and one beside it from before the folder was set takes the records
  folder's, which is its record, and the one beside it stays where it was, listed in Leftovers, as
  the preview says; with the records folder in a library folder, they may be one file, which
  goes once). Before anything
  moves, a preview says where each model goes and with which files, which will stay and
  why (a name taken there, no room on the other drive, in that folder already), and whether
  each file is renamed on one drive or copied to another; nothing moves until the person says
  Move. A folder picked in the dialog for it is kept by the app, so the move names it without
  a path. A move is a job the person can stop; what moved stays moved, and the model in hand stays where it was. Its
  sentence names the folder as the UI writes one ("Moved 2 models to loras / SDXL / styles.", the
  library folder first where there are several: "ComfyUI portable › loras / SDXL"). Never
  overwrites: a model one of whose names is taken where it goes, in any case, or by a missing
  model listed there, stays where it was, and so does one another app has open (ComfyUI keeps
  a loaded model open on Windows) or whose file is a link; the rest go on, and Activity says
  which stayed and why. On one drive each file is renamed. Across drives each is copied to
  `<name>.moving` beside where it goes, synced, and checked against the original (size and
  fingerprint), keeping its time and whether it is read-only, renamed into place, and only then
  is the original deleted, read-only or not, and only while its name still leads to the file
  that was copied: a file another app put at that name meanwhile stays. An original that still can't go undoes the move
  (the copies go, the model stays where it was) and Activity says why. A move the app was
  stopped in the middle of is undone at the next start while it was copying (the `.moving`
  copies go, the model stays where it was) and finished once its files were being put in
  place, when every one of the model's files is there and each copy is the same as its
  original; else undone too: either way the model is whole, in one place, a sharded set never
  split. A `.moving` copy goes only while its original is there. One whose original can't be
  found may be the only copy (a power cut can keep the original's removal and lose the last
  that was written of the move), or its original is on a drive that isn't connected: where it
  is the one file of a model, whole by the size and fingerprint the library has for it, the
  move is finished with it, and with each copy of a file beside it whose original is there and
  the same. A copy nothing proves whole is never given its final name: one whose original is
  there goes, and one whose original can't be found is left as it is and named in Activity, to
  keep until the original is found. A copy left on a drive that isn't there at that start is named in Activity, to delete
  once the drive is back while its original is there, and to keep where the original can't be
  found; so is an original, of a move finished in its new folder while its old
  one's drive isn't there, where its copy was put in place. A folder the scan leaves out (one starting with a dot, a hidden
  folder, one deeper than it looks) is refused: models moved there would leave the library.
  While a model is moved, its note and adult mark wait (the change is refused). Companions follow: our record (beside
  it, or its place in the records folder) always; `.civitai.info`, `<stem>.txt`, previews,
  same-named pictures and other tools' files when files beside a model move with it (setting),
  unless another model in the folder shares the stem. A sharded set moves whole or not at all.
  The model keeps its id, note, marks, collections and identity. Moving into a kind folder
  sets the kind, as a scan reads it there: unless its header, its service or the person says
  what it is. Its message, and its entry in Activity, have Undo, which moves the models back,
  each to its own folder and name, once; a move out of the library can't be undone from here,
  and a move back has no Undo of its own. A model that leaves the library (deleted, forgotten)
  leaves the Undo too, as it leaves the lists it was kept off: a new model may take its id.
- **Rename** keeps the extension (typed or not; another typed is part of the name), refuses
  `\/:*?"<>|`, control characters, a trailing dot or space and the names Windows keeps (`CON`),
  keeps to the length limit (229 characters, so the files beside it fit), and allows a change of
  case only (through `<name>.moving`, as some file systems take a name in another case for the
  file itself). Never over a file: a name taken in its folder, in any case, by it or by a file
  beside it, leaves it as it was. The files beside it are renamed with it, as a move takes them,
  and our record names the new file. Sharded sets aren't renamed. It
  is started from F2 or the menu (Rename the file) and its message has Undo, as a move's does.
- **Delete** shows every file it will remove (the model or each shard, the files beside it as a
  move would take them, its record in the records folder) and their total size first, and is
  confirmed by its own button, never by a key, then
  sends them to the Recycle Bin (on Linux, the freedesktop trash) as a job, if nothing changed
  since: a model, a file or a size that did refuses the delete, and the person looks again. The
  total says what the delete frees: every byte but those another model keeps, one whose file
  is, on disk as the preview is made, the same file under another name (a hard link), which the
  preview names. A file listed twice under one name, as a folder reached through two library
  folders lists it, is kept by nothing: its bytes count as freed. Each
  model's files, the ones beside it too, are held and looked at once more before any of them
  goes, and held until they have gone: with one changed while the delete ran, or a new file
  another app put at one's name, the model and all its files stay, and the delete says so. Our
  record made since (for a note saved meanwhile) goes with the model to the Recycle Bin, and
  keeps it, as a changed file does, where it would go for good; a `.civitai.info` made since
  (an identify meanwhile) keeps it too. The Recycle Bin takes files by
  their names, so a file put at one in the instant before it is
  called goes there in its place: the delete tells, the model and its row stay, and the file
  can be put back from the Recycle Bin. The
  model goes first; if it can't be deleted (another app has it open) nothing else of it is
  touched. A model whose folder can't be read (on a drive that isn't connected, or one that
  won't be listed) stays in the library, its file out of reach, not gone: the preview lists no
  file for it and says why it stays, as the delete does after. So does a model whose file
  can't be found when its turn comes, its drive gone while the delete ran or the file taken
  away since the preview: a file that isn't there didn't go to the Recycle Bin, and the delete
  says which model stayed and why. A drive without a Recycle Bin (some network and removable drives) says so in the
  preview, the dialog's edge is red, and its files go for good only once the person ticks a
  box that says so ("I understand these 7 files are deleted for good"), its button waiting until
  then; a selection on both kinds of drive asks once, listing which files go for good; a file Windows won't
  put in the Recycle Bin (larger than it holds) stays, and the delete says why. Each file is
  measured before any goes: one at a path of 260 characters or more, the model's own, one beside
  it or its record, keeps the model and all its files, and the delete names it and says to
  shorten a folder's name, then delete again. The models leave
  the library.
- **Offload** frees a model's space and keeps the model: its file goes to the Recycle Bin, and
  everything else stays (its row, note, marks, collections, use, pictures, record and the files
  beside it). Only a model its service can give again goes: one file identified at Civitai,
  Hugging Face or ModelScope, not linked manually, not listed by its last update check as gone
  from its service, and whose file is the one identified: its SHA256 is held for the size and
  time the file has on disk, and where our record of that identity keeps the SHA256 of the file
  identified or downloaded, it is that one. The others stay, each saying why (not identified, a direct link, a set of
  files, linked manually, no longer listed, its file changed since it was identified or never
  hashed, so that Bring back would download another file than the one that went, its file a
  symbolic link, which frees nothing, its drive
  has no Recycle Bin: an offload never deletes for good). It shows first the models that go with the space they free, and those that stay, and
  is confirmed by its button; it runs as a job, each file held and looked at as a delete does,
  one changed since, open in another app, or not found when its turn comes (its drive gone
  meanwhile) staying whole, as it was. The model is then **offloaded**: missing
  but not a problem, tagged Offloaded where File missing would be, left out of Tidy up's Missing
  files and of `state:missing` (`state:offloaded` finds it). **Bring back** (its page's notice,
  its menu or a selection's) is a job that queues its file from its source as Missing's Download
  again does, to its folder under its name, its Activity entry saying how many were queued and why
  any wasn't; once downloaded, as when its file is put back from the Recycle Bin
  or relinked, it is the model again, no longer offloaded.
- **A model's page** (Overview, Pictures, Versions, Files, Metadata): everything the library
  knows of a model (where its kind came from, both readings while header and service disagree,
  its header, whose keys a filter narrows as it is typed, a LoRA's training tags (the 16 most
  used, each copied by a click), its files and the files beside it, the other versions of it in
  the library), its service's suggested strength for a LoRA, and its trigger words, each copied
  by a click and all of them as one line, with a LoRA as a Forge or A1111 prompt names it
  (`<lora:name:0.8>`: its file's name less its extension and the suggested strength, else 1)
  while the folder layout is theirs.
  **Show in folder** shows its file selected in File Explorer, or its folder when the file is
  gone; each file its Files tab lists has its own, which shows that file (a record in the
  records folder there), and says it is no longer one of the model's files once it is gone. An
  `https://` address in its service's description is a link, opened in the default browser
  after the app's own confirm shows the whole address; its words, its path, its hash and
  its facts can be selected and copied. **Back**, at the start of its bar, goes to where the
  page was opened from (a list, Downloads, Activity, another model), as it was left; opened by a
  link, to the Library. Its tabs are one stop in the history, so the window's and the mouse's
  Back leave the page as its own Back does. Its page on its service is a button of its own in
  words ("Open on Civitai"), and a row's menu in the Library has it too. The Library keeps where
  each of its last 12 lists was left (scroll, focused row), so going back through several finds
  each as it was.
- **Notes** (at most 16 KB, saved as they are typed), **adult mark** (overrides the service's
  flag; adult pictures blurred until clicked; set on one model or on a selection at once, adult
  while any of them isn't, else not adult), **keep/remove mark**, **collections** (names 1 to 60 characters, unique ignoring
  case; Favourites always exists, and keeps its name). A collection takes models by hand, or
  everything a query matches when it is added; Favourite on several models makes them all
  favourites, and on one toggles it; removing a collection keeps its models. A note
  and an adult mark go into the model's record, so they travel with it: the record it has, or
  one made for them (beside it, or in the records folder) holding only them and its file name;
  with records off, or another tool's file at the record's name, they stay in the library
  alone. The keep or remove
  mark is the library's (and the export's), set on one model or many at once from a model's menu
  (Mark › Keep, Remove, Clear the mark); the adult mark is an item of its own beside it, Mark as
  adult or Unmark as adult, and a model's page shows Adult among its facts, which takes it off.
- **Previews** come only over https from Civitai, Hugging Face and ModelScope hosts (every
  redirect re-checked, at most 5 hops, 24 MB, a picture or video by its first bytes, never SVG),
  cached on disk by URL hash. A model's pictures, in order: the service's samples named in its
  record or kept description (the first 100 a record, another tool's file or a service's answer names), those of a page linked manually as any (fetched when the model's page opens or its row or tile shows, and
  the first of each model Identify all identified, or reading again read (§ 5, "Civitai"), when it ends, a
  few at a time, with Settings › Pictures › Download pictures on; one that fails isn't asked for again until
  the app restarts), same-named
  pictures beside it (`<stem>.preview.<ext>`, then `<stem>.<ext>`, each checked as a fetched
  one is: at most 24 MB, a picture by its first bytes), its header's thumbnail, and the person's
  own pictures that used it (§ 8). The person can choose any of them to show the model by (Show
  first, on the picture large): it goes first wherever its pictures show, and is its row's and
  tile's picture. It is kept by where it comes from, not by its place: a sample by its link, a
  picture beside it by what follows the model's name (`.preview.png`), so a rename or a move
  keeps it, one of the person's own by its file, saved again or not and however many pictures
  come after it (it is listed after the newest 24 then); one that is gone leaves the pictures in their
  own order until another is chosen. Shown first again, it goes back to its place. A model is
  adult by the person's mark, else the service's flag, for it or for one of its samples; with
  Cover adult pictures on, its pictures are covered until clicked. `has:preview` is a model with
  any of them but the person's own, or with one chosen to show it by. A picture on a model's page opens large on a click or Enter, a covered one only
  once uncovered, and ← and → step through them there; beside it, the prompt and settings a
  sample came with from its service, selectable, to copy (the prompt, or all of it as A1111
  writes it in a picture), hidden or shown as the person chose last while the app is open.

### Searching

One language serves the Library's filters, views and batch actions on "everything this query
matches". Search, on the rail, finds by name instead (§ 12, "Search").

- **Words** match names, file names, titles, trigger words and notes, ignoring case and accents.
  Every word must match. `"quoted words"` match as a phrase. `-word` excludes.
- **Filters** are `key:value`. All filters apply; `key:a|b` means either; `-key:value` excludes.
  Values with spaces are quoted: `collection:"portrait set"`.
- **Comparisons** for numbers, sizes and times: `size:>4gb`, `size:<=500mb`, `dim:>=64`,
  `used:0`. For times, `added:<7d` means within the last 7 days and `added:>1y` more than a year
  ago; a time without `<` or `>` means within it. Sizes take `kb`, `mb`, `gb`, `tb` (1 KB = 1024
  bytes, as Windows shows them) and decimals (`size:>1.5gb`); times take `h`, `d`, `w`, `mo` (30
  days), `y` (365 days).
- **Sort** with `sort:field` (ascending) or `sort:-field` (descending): `name`, `added`, `size`,
  `used` (how many pictures used it), `lastused` (its newest picture's time; never used, last),
  `version`, `kind`, `base`. Without one, `sort:-added`.

| Key | Values |
|---|---|
| `kind` | the kinds, by id, name or either layout's folder however it is spelled (`DiffusionModels`), with aliases (`ckpt`, `lycoris`, `unet`, `esrgan`) |
| `base` | base models, folded like their labels (`sdxl`, `sd15`, `flux1`, `pony`, `illustrious`, `qwenimage`, `krea2`, `moss-image`); a family's name (`flux1`, `sd3.5`, `wan`) matches every label of the family, as base subfolders do |
| `path` | a folder relative to a root, its subfolders included, in any root: `path:loras/SDXL` |
| `root` | a library folder by its label |
| `state` | `update`, `missing` (not offloaded), `offloaded`, `unidentified` (no identity, and no page kept by hand), `linked` (linked manually), `gone` (the version was removed), `present` |
| `source` | `civitai`, `huggingface`, `modelscope`, `direct`, `none` |
| `format` | `safetensors`, `gguf`, `pickle`, `onnx` |
| `prec` | `fp32`, `fp16`, `bf16`, `fp8`, or a GGUF quantisation (`q4_k_m`); a mixed file by its first type (`prec:int8`, not `prec:bf16`); `mixed` for every mixed file |
| `size`, `dim`, `used` | comparisons |
| `added` | a time comparison |
| `unused` | a time: not used in that long, counting from when it was added (`unused:90d`) |
| `collection` | a collection's name |
| `is` | `favourite`, `adult`, `keep`, `remove`, `duplicate`, `pickle` |
| `has` | `note`, `triggers`, `preview`, `record` |
| `hash` | the start of a SHA256 or AutoV2, at least 4 hex digits |

A query that can't be read (an unknown key, a bad value, a quote left open, more than 2,000
characters or 100 words and filters) is never half-applied: the Filter popover's query field
takes the Invalid edge and says why under it, the list stays as it was, and batch actions are
refused. Plain words and phrases ignore punctuation as they ignore case: `moonlit_lake` and
`"moonlit lake"` are one.

The Library's list follows what is chosen, a moment after each change:

- **Its scope** is the sidebar's item: All models, Favourites, Recently added (what came in
  the last 30 days, `added:<30d`), a view (its
  query), a kind (`kind:`), a collection (`collection:`) or a folder (`path:`, after `root:`
  naming its library folder when there are several; a library folder alone is `root:`). A
  folder and a collection are two scopes, so choosing one drops the other.
- **Its filters** narrow the scope: each is a pill in the tab row with its key and value and a
  × that removes it, chosen in the Filter popover (Kind, Base model, Folder, Collection, Added,
  Last used, Has an update, Not identified) or typed there as a query (its Query field); choosing
  writes the query, and typing it changes the choices. The query's words show in the tab row's
  Filter by name, not as pills, and are typed there too: it writes them in place of the words
  the filters had, a moment after typing stops. What is typed there is always words, so text
  that would read as a filter (`kind:lora`) is quoted and matched as a name, and a quote left
  open is closed. The tab row's base models (each with its count, in what the scope and filters
  hold) narrow it by `base:`.
- **Its order** is Display options' Order by (Newest first, `sort:-added`; Oldest first,
  `sort:added`; Name; Largest first, `sort:-size`; Last used, `sort:-lastused`), within the
  groups of its Group by (Date added: this week, each month before it, then earlier; Kind; Base
  model; Folder; or None), each group under a head with its count. The Pictures view is never
  grouped: Order by is its whole order. A sort typed in the query wins over Order by.

A selection is a set of models, or everything the query matches except some (Select all on a
query of 20,000 models names none of them), or the rows from one to another in the query's
order except some (Shift from the first row to the last of 15,000, most of them never shown,
names them by where they are; an action takes the models in those rows when it is asked for, so
a move waiting behind another can't shift them); a new query clears it, and so does a change
that would put other models in a range's rows (models come into the query or leave it, or a row
in the range or above it holds another), saying so in a message. A selection of models picked
one by one stays. Move or Add to collection, open for a range or for everything the query
matches, closes when the list changes in that way, and sends nothing: asked for again, it shows
the models as they are now. Open for models picked one by one, it stays. Going to another place
closes either, and a Move whose folders are still being read then doesn't open. Shift takes the
models from the one last ticked, opened or moved to without Shift, wherever models that came to
the list or left it have put that one since; when it has left the list, from the model that had
focus before the click.

### Views

A view is a named query: the filters shown, saved with Save as a view (the Filter popover) and
named in a dialog (1 to 60 characters, none a control character). Views are listed in the Library's sidebar under Views, by name, each with its
count, which updates a moment after the library changes (within a few seconds while a scan
writes). Choosing one shows its models, its filters as the tab row's pills; filters changed
there change the list, not the view, until they are saved as a view. The view's menu (the bar's
More, or a right click on it in the sidebar) renames it or removes it; a query that can't be
read is never saved. The bar's pin (Pin to the sidebar) adds the sidebar item shown (a view, a
kind, a collection or a folder) to the sidebar's first group, beside All models, Favourites and
Recently added, and takes it away again (Unpin from the sidebar); it doesn't touch the
Favourites collection. What the page last showed, the items added to the first group, the
groups folded and the Display options are kept with the page's state (§ 12, "Window"): one set
for the whole Library, and a saved view's own once they are changed there.

## 7. Tidy up: keeping the library healthy

One place, Tidy up, lists what could use a look, each list with its own fixes.

- **Updates.** Civitai models are checked in batches of 100 (`/api/v1/models?ids=…`), by the
  Civitai model their description names (else asked of their version first). A newer version is
  one for the same base model with a higher version number (read from `v1.2`, `ver 2`,
  `version 2.1`, part by part, so `v1.10` is after `v1.9`); unnumbered versions are never
  "behind". A version no longer listed, or of a model no longer listed, is **gone**. Hugging
  Face: the same path on the same branch with a
  different SHA256 (a file on a commit never changes, and one not hashed yet can't be told
  apart); a file no longer there is gone. Skipping a version also skips the older ones; the skip
  is kept with the model, and a version newer than it is an update again. Checked once a day at
  start (setting) and on request: Check for updates on the Library's selection or a model's
  menu, as one network job (a selection by query checked whole), or Check on the Updates list
  (named for how many models it asks about, "Check 19 models"); Activity says what each check found (the daily one's entry led by "Daily update check:", as in "Daily update check: no model could be checked, as none comes from Civitai or Hugging Face."). A model behind shows a tag on its
  row ("1.3 is out") and `state:update` finds it; its Overview has one notice ("Version 1.3 is
  out · 228 MB · your 1.2 file stays until you remove it") with Skip and Download 1.3, and its
  Versions tab lists the newer version. Download queues the newer version's files as
  its link ticks them, placed as a download is (where another version of it is); the old one
  stays until the person removes it, and Free up space lists it as an older version. A model linked by
  hand to a Civitai version (below, "Identify") is checked as that page: a newer version is
  listed, worded as what it is ("v4.0 is available on Civitai: a newer version of the page this model is
  linked to manually"), and Download downloads it beside the person's file, under its own name or
  the next free one, never over it; the file stays linked as it was, and Free up space lists it as
  no older version. One linked to a repository's file isn't checked: a newer file there is told by
  its bytes, which were never the model's. The Updates list
  acts at once, with no plan, as a download changes no file here: under "A newer version is out",
  each model behind with Skip and Download, and Download all for every one; under "Can't be
  checked", each gone model in a sentence ("Civitai no longer lists Vintage Poster v2, so there is
  nothing to compare it with."), with Show; the models not identified yet are Unidentified's, and
  aren't listed. With no newer version, the list says whether the models checked are up to date
  or were never checked.
- **Missing files.** A model whose file a scan didn't find (and couldn't follow by its file id, or its
  name and fingerprint), and that the person didn't offload (§ 6), is listed with what may fix it. Candidates, in every library folder, by
  SHA256 or fingerprint (the same bytes), then name and size, are files that came into the
  library after the scan that last saw the model: one there before is another model's, a copy,
  and is never taken from it, nor is one whose source names another model. **Relink** makes the
  file the model: one row stays, the missing model's, with its id, at the file, read as a scan
  would read it; the file's own note (after a blank line), marks, use and collections are merged
  in, inside one write, and the note goes into our record, which then names the file. **Download
  again** queues the file its identity names from its source, to its folder under its name; once
  done it is the model again, with its record (a name taken there takes the next free one).
  Only that file: where the source has no file of that identity, nothing is queued and the
  plan's result says its source no longer has that file, though the source has one file (a
  version's file replaced is another file). A direct link that is plain HTTP or leads to the
  person's own network (a NAS, ComfyUI on this PC) isn't downloaded again: the plan's result
  says to paste it in the add box if it is theirs (§ 5 "ModelScope and direct links").
  A missing model that was linked manually has no
  file to fetch again, its own being at no service: Download again refuses it, saying first
  that the file at its page is a different file from the one that was here and naming both
  ("the file on the page it was linked to manually, moonlit.safetensors, is a different file
  from mine.safetensors, which was here"). That file is queued only by a fix of its own, never
  the one suggested, **Page's file**, whose step names both again and is applied as any plan
  is: to the model's folder under the file's own name, a name taken there taking the next free
  one, so no file is written over; and the missing model's own name counts as taken, though no
  file has it, where the page's file is named alike (a download landing there would become
  that model's row, § 6). The download is a model of its own, identified by its
  bytes; the missing one stays missing, linked as it was.
  **Forget** removes the row, with its note, marks and collections; a record on disk stays, and
  Leftovers lists it.
- **Identify.** For files not downloaded here: a model of one file that no service is known for
  is looked up by its bytes. Civitai by its SHA256; a file of 1 GiB or more by its AutoV1 first,
  so one Civitai doesn't know isn't read whole for nothing, then proven by its SHA256; one
  whose AutoV1 is another file's is asked for by its SHA256 too.
  Hugging Face: the files of its name on the main branch of the repositories a search for its
  name finds, of its size and with its SHA256. A match fills it in as a download of it would
  have: our record (only where a record is ours; another tool's file of that name stays as it
  is), keeping the person's note and adult mark; a `.civitai.info` beside it when the settings
  write them and none is there; its details. A model being moved isn't filled in, linked
  manually (below) or restored until the move is done (one a move takes as its files are being
  written is filled in by the move, which carries them), as a note isn't: what is written beside it would be
  left where it was. What it was before is kept: **Restore the previous details**
  (the model's More) puts back its record as it was, with the note and mark as they
  are now, takes away a `.civitai.info` identify wrote that no one changed since, and puts back
  its details. An identify stopped half-way (its files written, not its details) and tried
  again keeps what the first one kept, so Restore still goes back to before either. A model identified by v0.11.1 or before whose identify wrote no record (records
  off then) may have been read again by v0.11 since, which wrote our record and kept nothing of
  the one before: where the record of ours there names the model's identity and was written
  since it was identified, Restore takes the service's word out of it, keeping the note, the
  adult mark and a kind the person chose (with the file's hash while one of those is left; with
  none, the record goes). It isn't restored while the folder its record is in, or would go in, in the
  records folder can't be reached (the records folder itself, or a link or junction on the way
  to that folder inside it), since its record there would say the service's word again once
  the folder is back; it says so in its own words ("The model's previous details can't be restored:
  its records folder can't be reached now."). One whose identify wrote no record (records off
  then), nor a read again since (§ 5, "Civitai"), isn't held back for it, unless it was
  identified by v0.11.1 or before: whether v0.11 read it again since can't be told, so it is. With no match, what its header calls it (its model spec's title, kohya's output
  name, a GGUF's name), else its file's name, is searched on both, and up to 5 pages, near
  misses first (a file of its name, or of its AutoV1, with other bytes), are offered to look
  at, never taken as a match. **Identify** on the Library's selection or a model's menu looks
  its files up as one network job; an unidentified model's Overview offers it in its notice. A
  model not looked up since its file last changed is told apart from one a look-up found nothing
  for: the Library shows it no tag, and Tidy up › Unidentified lists it under Not looked up yet. **Identify from a link…** takes what the person knows, for one unidentified
  model: a Civitai, Hugging Face or ModelScope link to the model, a version, a repository or a
  file in one, read as Add reads a link (§ 3, "Inputs"; a Civitai model's is its newest version):
  an address on the service's host, or a Civitai AIR, but not a bare `org/name`, which a
  relative path reads as too. It is looked up as one network job of the person's. The file
  there with the model's SHA256 (worked out, if it isn't known, once the link has answered, and
  in a repository only when a file there has its size), whatever its name and on whatever
  branch the link names, is the match, and fills the model in exactly as a match above does, kept to restore the same way.
  With no file of those bytes there, nothing changes, and the job's Activity entry says so in
  words to act on ("None of the 4 files at that link is mine.safetensors. mine.safetensors may be a
  converted copy of one of them, or a file from another version or branch."); never a match on a name. A file there
  of the model's size that the service gives no SHA256 for can't be told and isn't taken, and
  the entry says that instead; a link its service refuses or doesn't answer for is said the
  same way, the service's own words cut to 300 characters. A direct link is refused at once, saying why: nothing at it says what bytes it
  holds without downloading them. It is offered on an Unidentified row in Tidy up, for each page found
  by a name (Check this page, so a page found needs no pasting), in the notice on an
  unidentified model's Overview, and on the menu of such a model (a row's, a tile's and its
  page's More, after Identify; never a selection's).
  **Linked manually.** A converted or re-quantised copy, or a merge made at home, is at
  no service, though the person knows the page it came from. Where the answer above is that no
  file at the link is the model's (not where the service gives no SHA256 to tell by, nor where
  the link didn't answer), it offers **Link anyway…**, which says what that
  means before anything changes: "The page’s details and pictures will show for the model. The file on the page is a
  different file: nothing will be downloaded or replaced without asking." Kept, the link is read
  again as one network job of the person's (a file there with the model's bytes is still a
  match, taken as one), and the model is linked manually to the page's file: the one there of
  its name, else the version's own, else the first the link ticks. It takes the page's details
  (name, version, base model, trigger words, description, the page's address, its sample
  pictures) as a match gives them, in its row and in our record, which says the link was made
  by hand and holds the model's own SHA256, never the page's file's; no `.civitai.info` is
  written, as that file says what bytes a version has. Everywhere its source shows it says so
  ("Civitai" with a "Linked manually" tag), never as proven; it leaves the Unidentified list and
  `state:unidentified`, and `state:linked` finds it. A hand link is never a match: the model
  has no identity, and nothing that goes by an identity or by bytes reads the link (Free up space's
  proven duplicates, hard links, fp16 copies, older versions and large unidentified files;
  Relink's candidates; Download again). What reads it says so and asks: the update check and
  Update ("Updates"), a missing model's Page's file ("Missing"), an export and a restore (§ 10).
  **Unlink** (the model's menu) takes the link away and puts the model back as
  it was, as Restore the previous details does and from what was kept then; with nothing
  kept (a database made again from the records) it goes back to a file no service's word
  describes, its record keeping the note, the adult mark, a kind the person chose and its
  hash, and so does Restore after it is read again (§ 5, "Civitai") or identified over the link. A model linked manually whose file isn't there (missing, or gone since the last scan) is
  unlinked too, as a hand link needs no file to take back: its row loses the page (the page's
  file and its name, the source, title, version, trigger words, base, description and what an
  update check found) for what was kept (with nothing kept, it keeps its kind, no longer as
  the page's, and no base), our record where it was loses the link the same way, and the model
  stays missing; found again, it is read whole, as any unidentified file. Only a record that
  says the link (or the file an identify over the link stopped half-way was writing it
  for), and holds the model's hash where both have one, is the link's: one of another
  file now at its place stays as it is. While its library folder (or a link or junction on
  the way to its folder, as one to an unplugged drive) can't be reached, or its record can't
  be read, it isn't unlinked, since the record would say the link again once the file is
  back. Nor is it, its file there or not, while the folder its record is in, or would go in,
  in the records folder can't be reached (the records folder itself, or a link or junction
  on the way to that folder inside it), since its record there would say the link again once
  the folder is back. Restore the previous details still refuses a model
  identified by its bytes whose file isn't there, as its details from before are read again
  from its file, and does so before anything is changed. When Unlink can't, it says so in its
  own words ("It can't be unlinked from its page: its library folder can't be reached
  now.", or "… its records folder can't be reached now."). When its bytes are later found at a service (Identify on it; Identify from a link…, which the
  model's menu offers on it too, with a link that has them; a hash another tool's file names), it is identified in the ordinary
  way and the hand link goes, with everything the page said. After Identify, Restore goes back
  to what it was before the link, and an identify stopped half-way leaves it linked and to be
  unlinked as before. A hash another tool's file names unlinks it first, as Unlink does, and
  then identifies it as it does any file (§ 6, "Files beside a model"), which leaves nothing
  more to restore; a page isn't kept by hand at all for a model whose hash such a file
  already names. The
  background look-up and Identify all pass a model linked manually over.
  **Identify all** (Tidy up › Unidentified) looks up every file not looked up
  yet, or changed since, as one network job of the person's, paced as any look-up is; pressed
  again while it waits or runs it starts nothing, and with none to look up its job ends at once
  and says so. When it ends it fetches the first sample picture of each model it identified
  into the picture cache, as a preview is fetched (§ 6, "Previews") and with Download pictures on,
  so their rows show pictures at once, not as each scrolls into view. With the setting on, a background job looks up the files not
  looked up yet, one every 10 seconds, giving way to the person's jobs; Activity says what each
  found, or that none was left when its turn came. The Unidentified list holds the models still unknown: with pages to look at, not looked
  up yet (or changed since), or unknown; its fixes are identify (looked up when the plan is
  applied) and Ignore. A look-up keeps the Civitai site it asked: after a change of site, those
  found on neither service are offered to be looked up again (§ 5, "Civitai", reading again),
  and a model identified or linked manually from the other site, to be read again.
- **Free up space.** Models whose files may free space, each saying why, the most they free first:
  - **Proven duplicates.** Models of one file (not a sharded set) of the same size and
    fingerprint are hashed by a background disk job after a scan, a file at a time, giving way
    to the person's work; they are duplicates once their SHA256s are equal for the files as
    they are now. The copy kept is the one our record is beside, else the one in the main
    folder, else the oldest; the others are listed (a hard link to it isn't one). A symbolic
    link the person made is neither: not a duplicate, as deleting it frees nothing, nor the
    copy kept, wherever it leads.
  - **fp32 beside an fp16 or bf16** copy of the same model: of the same Civitai version, or the
    same file of a repository but for its precision words (`fp32`, `fp16`, `bf16`, `float32`,
    …), or of the same name but for them, kind and folder (listed, but not safe). Each is of
    its type throughout: a mixed file ("int8 + bf16", "fp16 + fp32") is neither the fp32 file
    nor the copy, and nor is a model whose header an older build read, which may be one,
    until a scan has read it again; a plan asks the same of both again before it deletes.
  - **Older versions**: a model with a version number (as Updates read it) beside one of the
    same Civitai model or repository and base model with a higher number. A model linked by
    hand is neither the older one nor the newer: its version is its page's.
  - **Models marked remove.**
  - **Large unidentified files**, of 1 GiB or more, with no page kept by hand: a working model
    no service is known for is a question, not spare bytes, so the reason is listed when the list
    shows it alone, not in the whole list or in what Free up space could free, and its first fix is
    identify (looked up as the Unidentified list's are) where that list could look it up: one
    file, not kept off it; a set of shards, or a file Ignored there, takes delete and Ignore
    alone. A pick never suggests a delete.
  - **Unused files**: no picture in the output folders has used them in 90 days (§ 8), once
    an output folder is set and read; safe only when marked remove. A reason of its own: listed
    when the list shows it alone, not in the whole list or in what Free up space could free (most of a
    large library may be unused). It follows the clock, worked out again every hour.

  A model with several reasons is listed once, under the first of those above (large
  unidentified and unused files aside), and under each when the list shows one reason. Tidy up
  shows All grouped by reason, with a tab for each reason while more than one holds anything, so
  there a model with several reasons is under each, as one pick;
  it is counted, and what it frees, once. Its fixes are delete (the model, the
  files beside it as a delete takes them, its record in the records folder, to the Recycle
  Bin) and Ignore; it frees every file the delete takes, less bytes a hard link keeps. The list
  follows the library a moment after it changes (at most every few seconds while a scan or
  hashing changes it), so a plan checks what put each model on it against the library as it
  is, and a delete checks it again just before it runs: the model's file on disk, of the size and
  time its row has (a set's files as the plan listed them); a duplicate's kept copy as its hash
  was worked out for, a file of its own; the newer version or the fp16 copy there as it was last
  scanned, every shard of a set (and neither linked manually since); no such copy the file that
  goes, reached through a link or another library folder; the mark, the model unidentified, with
  no page kept for it. A duplicate goes only on its bytes: just before, it is held so no other
  app has it open, and the SHA256 of each file is worked out again, the kept copy's too (once
  for the duplicates one plan removes of it), as a hash may be the word of a record beside the
  file and the duplicate may be the only other copy. Both must be the hash the two share, or
  the step is skipped and says which file to check; what goes is the file that was read. The
  step takes the time of reading both files.
- **Duplicates as hard links.** A duplicate on the same drive as the copy kept can become a hard
  link to it: another name of the kept file, so its bytes go while its name, the files beside it,
  its record and its row stay. That is its suggested fix, and a safe one; a duplicate on another
  drive, or a cloud file (OneDrive's), which can't be hard-linked, is offered delete
  only, its row saying why ("Copy of x.safetensors in loras / SDXL; can't be linked: on another
  drive"). Just before the swap the kept file's hash, size and time must be
  current, the duplicate is held so no other app has it open, and the SHA256 of each is worked
  out again from its bytes, the kept file's too, as a link is for good and a hash may be the
  word of a record beside the file: both must be the hash the two share, or the step is skipped
  and says they aren't identical. The link is made as `<name>.linking` beside it, a name of the
  kept file that was read, and renamed over
  it in one step, so its name always holds its bytes; a name taken there stops it. Either way the
  library knows which models share their bytes (the file id on Windows, the inode elsewhere): a
  hard link frees nothing more, so Free up space lists it under its own reason, **Hard links**, to
  separate, apart from what it counts, and a delete of one name says the others keep the bytes.
  A symbolic link the person made isn't one: it holds no bytes, so it frees nothing, keeps
  nothing, and is never a duplicate nor the copy a duplicate leaves. A file that has become a
  link since the list was worked out is refused by the plan, and skipped by the step, saying so
  ("it is now a link to another file, which holds no bytes of its own").
  **Separate** gives a hard link its own copy again: copied beside it as `<name>.separating`,
  synced, its SHA256 checked, renamed over it; it takes the space, so its drive must have room.
  A link or a separate the app is stopped in is finished or undone at the next start: the name
  holds the model's bytes, linked or its own, and nothing is left beside it (on a drive that
  isn't connected then, at the start that finds it; a file that has to stay, the last copy of
  a model whose own file went meanwhile, is said in Activity).
- **Leftovers.** Files a scan finds that no model is, each with when it was last written: a
  download's partial and resume files (`.part`, `.part.json`, a resume file left half written, and
  the `.part.stale` and `.part.corrupt` a download set aside) that no unfinished download fetches
  into; `.moving` copies no move under way makes; files named after a model that isn't in their
  folder, present, missing or a link that leads nowhere (our record `<model>.json`, `.civitai.info`, `.metadata.json`,
  `.cm-info.json`, `<stem>.preview.<ext>`; a `<stem>.json`, a picture or a `.txt` alone may be
  anything, as a repo's `config.json` is, and is left alone); and our records in the records
  folder whose model no library folder has where the record mirrors one, whichever library folder
  its place names, nor as a file there (records of files outside the library are left alone).
  Leftovers in a folder the scan couldn't read stay listed as they were. The fix is delete: of
  the file the scan read, by size and time. One written at its name since is no longer the file
  listed, nor as old as the list says: a plan lists it with why ("it changed since the last
  scan") until a scan has read it again, and a step takes it only as its plan had it, looked at
  once it is held so nothing can write to it. What made it a leftover is asked again by the
  plan and by each step. A model it is named after may be back in its folder: the folder is read
  once for a plan's leftovers there, and once more by the plan's run, whose steps also look
  for that model by its usual names (the leftover's stem with each model extension) each time.
  A run that waited between two steps, as a rule's job does when it gives way to one of the
  person's, reads the folder again at its next step, and so does a plan or a run that finds
  the folder's own modified time or size moved by anything but its own deletes (a download
  that finished there, another program's file). A file system that keeps a folder's time
  coarsely can miss a model that came within the same tick, unless it has one of the usual
  names.
- **Storage.** The bytes the present models hold (a hard link's once), by library
  folder, kind, base model and folder (the largest 50, the rest together), then the 20 largest
  files: each summed by the database, never a walk. Above them, each drive a library folder is
  on: the library's bytes there, the drive's other files and what is free, its free space read
  again each time Storage is.

### Plans

Nothing in Tidy up changes a file until the person applies a plan, but for Updates' downloads,
which change no file there.

- Picking items and their fixes (delete, Ignore, and each list's own) builds a **plan**: the
  steps in order, every file each step touches (the files beside a model included), the checks it
  relies on (those of every step: each file unchanged and open in no other app, identical before a
  link; and a step's own: the copy that stays, the other file, what is merged), and the space it
  frees. The plan shows each step with its own checks only; copied as text, it says them all. An
  item that can't be a step now is listed with why. A pick on Free up space is of the reason of
  the row it was made on (the row a fix was last chosen on, for a model under several), and stays
  of it while the list is worked out again: it is planned under that reason alone, with the
  fixes that row offers and its checks only, and a model no longer listed under it is listed
  with why ("it is no longer listed as a copy of another file"), whatever else it is listed
  under by then, as is one whose reason doesn't hold now ("the copy it leaves, x.safetensors,
  changed or is gone"). A pick that names no reason (the API allows it) stands for the reason
  the list shows its model under, the first of those it has: when that doesn't hold now, or a
  copy another of its reasons says stays has changed or gone, it is listed with why, never
  planned under another reason that does hold; a later reason that names no copy and doesn't
  hold now is left out of the step's checks. **Ignore** (the fix `keep`) takes an item off its list for good, from a plan
  or at once (Ignore the picked items now): a model whatever its reasons there, until it leaves the library; a leftover by its
  path.
- **Apply** takes the plan the person saw: it is made again from the same items, and one that
  changed since is refused, to be looked at again. Its steps run in order as a job, each checked
  again just before it runs: a step whose checks no longer hold is skipped, and the rest carry
  on. Activity says what the plan did and which steps were skipped and why, even when it did
  nothing. Deletes go to the Recycle Bin, never for good: a file on a drive without one isn't
  planned.
- **Pick the safe ones** picks exact duplicates on one drive (to hard-link), fp32 files with an
  fp16 or bf16 of the same version beside them, and leftovers older than a day, each with its
  suggested fix.

### Automatic rules

Each is a setting and runs as a background job that reports in Activity what it did, even
nothing; switched off, a rule never runs:

- Check models for new versions (on): at start when the last check was a day ago or more, and
  then a day after it, as Check on the Updates list does.
- Identify new files (off): looks up the files not looked up yet, one every 10 seconds in the
  background after models change, giving way, until none is left (§ 7, "Identify").
- Link exact duplicates (off): after a scan, once its duplicates are proven, hard-links the ones
  on the same drive that Pick the safe ones would link.
- Remove old leftovers (off; 30 days when turned on): after a whole scan, sends the leftovers
  older than that number of days to the Recycle Bin.

A rule that changes files makes a plan of its list's safe items only and applies it as Apply
does, each step checked again just before it runs. Rules give way to the person's jobs, and
none starts while one of the person's plans is being applied. They are switched in Settings ›
Automatic and in Tidy up's sidebar (Automatic). Settings says what each does and when, and
what it would find to do now; the sidebar says what each does in its tooltip and, only while it
is on, when it last ran (Identify new files how many files wait to be looked up).

## 8. Workflows and your own pictures

The app reads which models a workflow or a picture names: to say what a workflow needs, here or
missing; to write a copy of it with the local names; and to count how often each model is used.

### What is read

- **ComfyUI** keeps two things in what it saves: `workflow`, the graph as its editor has it
  (nodes, links, subgraphs), and `prompt`, what was sent to run. They are read from:
  - a PNG's `tEXt` and `iTXt` chunks of those names;
  - a WebP's or JPEG's EXIF, where ComfyUI's WebP save writes them: tag 0x0110 holds `prompt:`
    and the JSON, 0x010F and the tags below it `workflow:` and the JSON (ComfyUI itself saves
    no JPEG with them; one a custom node wrote this way is read);
  - a `.json`: a workflow (`nodes`, `links`, …), or a prompt (node ids, each with `class_type`
    and `inputs`).
- **A1111 and Forge** keep `parameters`: a PNG text chunk of that name, or the EXIF
  UserComment of a JPEG or WebP. From it: `Model hash` and `Model`, `Lora hashes`, `TI hashes`,
  and each `<lora:name:weight>` in the prompt. It says what a picture needs and counts uses; it
  gives no fixed copy.
- **Not read in 1.0**: video (MP4, WebM), AVIF, EXR, and the workflows inside a model's sample
  pictures.
- **Limits.** A picture is never decoded: its chunks and EXIF are found by their lengths, and
  its pixels skipped. The workflow, prompt or parameters text is read up to 8 MiB, and a
  dropped picture or `.json` up to 8 MiB too. A workflow of more than 10,000 nodes, 100
  subgraphs, or subgraphs nested deeper than 16, or one that names more than 10,000 files or
  declares more than 10,000 models, is refused, saying which. Each reader is
  fuzzed. A name from a workflow is text to match, never a path.

### What a workflow names

- **Files**: each value of a node's widgets (or of a prompt's inputs) that ends in a model
  extension: ComfyUI's (`.safetensors`, `.sft`, `.ckpt`, `.pt`, `.pt2`, `.pth`, `.bin`, `.pkl`)
  and `.gguf`. Each keeps the node and input it is for.
- **Models it declares**: `models` on the workflow and `properties.models` on a node, each with
  a name and its folder (`directory`), and maybe a link (`url`) and a hash (`hash` with its
  `hash_type`). A file it names and declares is one entry.
- **Embeddings** named in a prompt's text (`embedding:name`).
- **Subgraphs**: the nodes in `definitions.subgraphs` count where a node uses the subgraph, and
  each subgraph once however often it is used.
- **Its kind**: from the folder it declares, read as a library folder's name is (either
  layout's, or an alias); else from its node and input, by a table of ComfyUI's own loaders
  (`LoraLoader`'s `lora_name` is a LoRA, `VAELoader`'s `vae_name` a VAE, …); else unknown.
- **Nodes that are off.** In a workflow, a muted node (mode 2) or a bypassed one (mode 4), or
  any node inside a subgraph that is, needs nothing: its files are listed apart, as in a node
  that's off. A subgraph is on when a node that is on uses it; one no node uses is off.
- **One entry per file.** A file named by several nodes is one entry, off only when every node
  naming it is. A workflow's widget values have no names: a loader's k-th model file is its
  k-th model input in the table. In `parameters`, a `<lora:…>` tag and a `Lora hashes` name
  with the same file name are one LoRA, named as the tag has it (with its folder).
- **Use** is read from the prompt, which is what ran (bypassed nodes gone, subgraphs
  flattened); from the workflow, without the nodes that are off, when a picture has no prompt;
  and from `parameters` as it is.

### Matching to the library

A workflow names a file by its path inside its kind folder, with the separators of the PC
that saved it (`SDXL\juggernaut_v9.safetensors`). The first of these that finds a model is
taken:

1. **A hash**: a declared SHA256, or a short one (A1111's `Model hash`, 10 hex) as the start of
   a model's SHA256. A short hash that starts none (A1111 hashes a LoRA's tensors, not its
   file) leaves the match to the name, and so does the hash of a model whose file changed
   since it was hashed: a hash holds only for the file it was made for.
2. **The path** inside its kind's folder in any library folder (in any kind's, when the kind is
   unknown), ignoring case, with `\` and `/` the same.
3. **A former name**: a model moved, renamed or relinked here keeps the paths it had, so a
   workflow or a picture made before still finds it.
4. **The file's name** in the kind's folders.
5. **The file's name** in any folder, when the kind is unknown.

Several models found at the same step are all here, the one in the main library folder first.

### The Workflow tab

- A picture or `.json` dropped on the window, or chosen in the add box's Workflow tab (a file
  dialog; Choose another file), opens it there. The page sends a file's bytes, never its path.
  What was read is said at the well's head: a ComfyUI workflow, a ComfyUI prompt, or A1111
  parameters.
- The foot says how many of the models of nodes that are on have no link ("1 has no link"), and
  Look up (Look up 2, counting them) takes their links to the Link tab's rows.
- Each model it names is:
  - **here**: where, and Show opens the model;
  - **missing, with a link** (from what the workflow declares): Look up takes the link to the
    Link tab's rows, which resolve and place it as a pasted link is, but as one the person
    didn't type (§ 5 "ModelScope and direct links"): a direct link that is plain HTTP or leads to
    their own network is refused, saying to paste the link in the add box if it is theirs. Once
    the add box has been given a workflow's links, only what the person pastes or drops in it
    is typed until it closes; a link typed key by key there, or deleted and brought back,
    isn't. Its row shows the link's host, and it is queued only when the person does;
  - **missing**: neither ("No link").
- A model here in a library folder ComfyUI doesn't read (neither an install's `models` nor a
  folder its `extra_model_paths.yaml` names) says so, with Show the snippet (§ 9).
- The files of nodes that are muted or bypassed are listed after the rest, under "In muted or
  bypassed nodes", as Not needed.
- A file that isn't a workflow, or is too large, is said in the well ("No workflow in this
  file").

### Finding what is missing

- **Find online** (Find 3 online, counting them) asks the services for the models missing from
  nodes that are on and with no link, at most 20 at a press, 3 at once, only when the person
  presses it or a connected assistant asks (Assistants, § 12). For each, the first of these that answers:
  1. **Its hash on Civitai**: a declared SHA256, A1111's `Model hash` (Civitai's AutoV2), or the
     hash `Lora hashes` and `TI hashes` give a LoRA or an embedding (12 hex of its tensors,
     Civitai's AutoV3; it matches nothing in the library, which keeps the file's SHA256). A file
     Civitai has by that hash is the one: its row gets its link, "Found by its hash".
  2. **Its file's name on Hugging Face**: a file of that exact name (A1111's checkpoint, named
     without its extension, as `.safetensors`) on the main branch of a repository a search for
     its stem finds. Its row gets its link, "Found by its name": the bytes aren't proved, and
     the Link tab shows what it is before anything downloads.
  3. **Pages with a model of its name on Civitai** (one that shares a word of it), at most 3, listed under See the pages, each
     to open in the browser or to look up in the Link tab (a model's page there lists its
     files). A page is never taken as the file.
  Else it says Not found online, or Couldn't be looked up with the service's sentence when one
  didn't answer. A link found is looked up as a link the workflow declares (Look up), never
  queued without the person. What was found stays with the file while it is open, its rows
  read again as the library changes.

### Fixed copies

- A **fixed copy** is the workflow with each name that is here rewritten to the local one, as
  ComfyUI lists it on this PC: its path inside its kind folder, with `\` on Windows. Widget
  values and the names it declares are both rewritten; a missing name stays as it was. A prompt
  read alone gives a fixed prompt; `parameters` give no fixed copy.
- **Saved** through a save dialog, which starts in ComfyUI's `user/default/workflows` when the
  main library folder is an install's `models`, else in the workflows folder setting. It never
  writes over a file: a name taken gets the next free one (`flow-2.json`, `flow-3.json`), and
  the dialog doesn't ask to replace one. Or **copied** as JSON. Both are the Workflow tab's
  (Copy with your file paths, and Save to Workflows beside it once a workflows folder is set).

### Output folders

- **Output folders** (a setting, Settings › Pictures) hold the person's own pictures. A
  background disk job reads each PNG, WebP and JPEG in them and their subfolders (not hidden
  ones; through links and junctions, each folder once; not a cloud file whose bytes aren't on
  this PC) once, keeping what it read by path, size and time, and reads one again when it
  changes; a picture gone is dropped. A folder that can't be read (a drive gone, no access) keeps
  the pictures read there before as they were, and is said in Activity; until every output
  folder is read again, Unused files aren't listed. It runs at start, once, after the start's scan whether that ends or is stopped, after each scan and when the folders change,
  gives way to the person's work, and says in Activity what it read when that is news: a picture
  new, changed or gone, or a folder it can't read (or reads again) since the last read. A read
  that found none of that says nothing, as one runs after every scan; so does one with no output
  folder set and no pictures read before to drop. What each picture names is kept and matched
  again to the library as it is, so a model added or moved since counts; that a read's pictures
  now match other models isn't news of its own, as the models' use counts show it (so a first
  start says its pictures once, though they are matched again after the library's first scan).
- A picture **uses** each model its prompt (or parameters) names, matched as above. Each model
  gets:
  - its use count;
  - its last use: the newest such picture's modified time (ComfyUI stores no date);
  - its newest 24 pictures, and an older one chosen to show it by, on its Pictures tab under its
    service's ("Yours").
- **Unused files** (§ 7, "Space"): models no picture has used in 90 days, counted from when the
  model was added.

## 9. Living beside ComfyUI

- **Installs found** without walking the disk: ComfyUI Desktop's config, Stability Matrix's
  config, and the top level of home, Desktop, Downloads, Documents and the roots of fixed drives
  (`ComfyUI_windows_portable`, `ComfyUI`, `stable-diffusion-webui[-forge]`, `StabilityMatrix`,
  `webui_forge_*`, names ignoring case). Offered on first run and in Settings.
  - ComfyUI Desktop's `config.json` names its folder (`basePath`); Stability Matrix's
    `library.json` names its library (portable: `Data` beside it, marked by `.sm-portable`).
  - Stability Matrix keeps its models in one shared folder, `Models` in its library (or the
    full path its `settings.json` gives as `ModelDirectoryOverride`), which its packages link to
    (A1111, Forge) or are set up to read (ComfyUI, Fooocus, InvokeAI). That folder is offered as
    "Stability Matrix", with the Forge layout unless its folder names lean to ComfyUI's; a
    package (from `InstalledPackages`) is offered on its own, as its name and "(Stability
    Matrix)" ("Forge (Stability Matrix)"), only when it is set to keep its models itself
    (`PreferredSharedFolderMethod` `None`).
  - What is offered is the install's `models` folder (in `ComfyUI/` for the portable one,
    `webui/` for Forge's one-click package; Stability Matrix's shared `Models`), and only when it
    holds a kind folder of either layout: a folder named like an install without one isn't one.
    Each folder is offered once.
  - On Windows a folder these files name is looked at only on a drive (`D:\…`, a drive mapped
    to a share included): one named as a share (`\\host\share\…`) or a device path isn't read
    or offered.
  - Its layout comes from its folder names (`loras` is ComfyUI's, `Lora` Forge's), else from
    the app. Its models and size come from a shallow look: model files in each folder of
    `models` and one level below.
- **`extra_model_paths.yaml`** tells ComfyUI where else to look for models. It is read, never
  written: the one in each install found (beside ComfyUI's `main.py`), ComfyUI Desktop's
  `extra_models_config.yaml`, beside its `config.json`, which Desktop hands to ComfyUI at start,
  and the one Stability Matrix writes into each of its ComfyUI packages to point it at the
  shared `Models`.
  - What is read is the part of YAML these files use: sections (`comfyui:`, `a1111:`, any
    name), each of `key: value` lines. `base_path` is the folder the others are in, and
    `is_default` is read and ignored. Every other key is a kind folder's name (`loras`,
    `checkpoints`, …), its value one path, or several on the lines of a `|` block. Comments
    and quoted values are read too; anything else makes the file one that can't be read.
  - A relative `base_path` is from the file's folder, as ComfyUI takes it, after `~` and
    `%VAR%` are expanded; a path without a `base_path` is from the file's folder too. A
    relative path is used only when it stays inside the folder it is from: a `base_path`
    inside the file's folder, a kind folder inside its `base_path` (security.md, "Other apps'
    settings"). On Windows, a path rooted without a drive (`\Models`) takes the drive of the
    folder it is from, as ComfyUI's join does; a full path that is a share's or a device's
    (`\\host\share\…`), or under a `base_path` that is one, is left out with a log line.
  - A file is read up to 1 MiB, 1,000 keys and 1,000 paths; one that can't be opened or read
    is skipped with a log line.
  - **Offered.** The folders it names are offered as library folders beside the installs found
    (first run, and Settings › Library), named by the section ("a111") with the file's name
    beside it (`extra_model_paths.yaml`), each folder once, with the layout its folder names lean
    to. A section names kind folders, so what is offered is the folder they are in: in each
    section, the one holding most of them first, then any other not inside or around one
    offered (the a111 example's `models` holds its `Stable-diffusion` and `Lora`; the webui
    folder only its `embeddings`), and only one that holds a kind folder of either layout.
    `custom_nodes` names no models and is left out.
  - **The snippet.** For a library folder ComfyUI doesn't read yet (neither a ComfyUI install's
    `models` nor a folder holding one its files name), Settings › Library's ComfyUI group lists
    it under "Not in ComfyUI’s model paths" with Show the snippet: the section to paste into
    `extra_model_paths.yaml` and where that file is (each ComfyUI install's, and Desktop's;
    not Stability Matrix's, which it writes again), with Copy. The section is named
    `model_grimoire_`, the folder's label and 6 hex of its path, so two pasted never share a
    name (YAML keeps the last of two alike); its `base_path` is the folder, and under
    ComfyUI's keys come the kind folders it holds as they are spelled on disk (Forge's
    `Stable-diffusion` under both `checkpoints` and `diffusion_models`), or, with none yet,
    the layout's.
- Workflows are saved to ComfyUI's own `user/default/workflows` when the main folder is an
  install's `models`.

## 10. Export and restore

- **Export** (Settings › Advanced) writes `model-grimoire-library-YYYY-MM-DD.json`
  where the window's save dialog says, never over a file (a name taken takes the next free one,
  `-2`, `-3`): per present or offloaded model, its file name, size, SHA256, identity, or for a model linked
  by hand the page's file it is linked to and that file's name (never as its identity), source (a direct link's
  query and user name, which may sign it, left out), library folder name and relative folder,
  kind, base model, note, keep or remove mark, adult mark, title, collections; and every
  collection's name. It runs as a job; Activity says where it went. No path on this PC is in it.
  Whatever the library holds is written and reads back: a file's or a folder's name as it is
  on the disk, on Linux a colon, a backslash or a tab in it. Each model is read back as
  Restore reads it before it is written, so an export always restores; should a row hold what
  Restore refuses, that model is left out, and Activity says how many were, naming the first
  and why. A name in a file or on the disk is kept and matched as it is; where it is written
  into a sentence (an Activity entry, a refusal, an error) it is one line, as every such
  message is. A link longer than an identity is kept in (4 KB) is left out of its model,
  which keeps the rest.
- **Restore** reads an export chosen or dropped on the window (at most 32 MB, every field
  checked; a refusal names the field at fault; a file's or folder's name may be any a folder
  can hold on a system the app runs on: at most 255 characters, no `/`, not `.` or `..`, and
  otherwise a colon, a backslash, a tab or a dot at its end as Linux allows, as it is only
  matched against the names here and shown) and first shows what it would change: models
  already here (by SHA256, else file name and size where a hash doesn't prove them another file)
  get their notes, marks and collections, and collections that aren't here are made. A model
  whose SHA256 the file lists is matched by it first; where the file lists that SHA256 more than
  once, the model takes the entry of its own file name, library folder and folder, else of its
  name and folder, else of its name, else the first. Then the file's remaining models of one
  file name and size (a Hugging Face repository names a file in each of its folders
  `diffusion_pytorch_model.safetensors`) are paired with the models here of that name and
  size, one each: an entry goes to the model in its folder of the library folder of its label,
  else to one in its folder, and those pairs stand. The rest go, in the file's order, to the
  first model not yet paired, with one exception: an entry with a SHA256 can only be a model
  not hashed here, so an entry without one takes a hashed model where that leaves the other its
  only one, and as many entries are paired as can be. A
  model here left when every such entry is paired is a model of that name and size too: it
  takes the entry of its folder, else the first. An entry left with no model is not here, and
  is listed with the rest. It only adds: an empty note or mark in the file never
  clears one here, and a model is never taken out of a collection. A note or mark it would
  replace is marked as replacing yours. The rest are listed, each to tick for download (none ticked to start: a download costs time and space) into the
  folder of the same name in the library folder of the same label when that is a folder the app
  writes to (§ 3 "Placement"), else where its kind and base
  go; one with nothing to fetch it from says so, and so does one whose link isn't an https link
  to a public address (plain HTTP, or an address on the person's own network, which only a link
  they add themselves may reach), in the one sentence for such links (§ 5 "ModelScope and
  direct links"): theirs to paste in the add box. A link whose name turns out
  to lead there when it is looked up isn't queued either, and the restore's entry says why. A ticked one is queued as Tidy up's Download again
  queues a missing model (§ 7): the file its identity names, and no other file of its source.
  One the export says was linked manually is listed as that, left out of the box that ticks
  all, and ticked only after a second question that names both files ("moonlit.safetensors is
  a different file from mine.safetensors, the one this export lists"): what downloads is the
  page's file, under its own name (never the listed file's, where a missing model of that name
  is here), and the restore is refused when it asks for one without
  that yes. An export written by this build is version 2, which an older build refuses as made by a newer one.
  Restore applies exactly what was shown: a
  change since (a note set meanwhile) refuses it, and it is shown again as it is now. Its
  Activity entry says what it did. A model downloaded this way gets its note and marks when the
  export is restored again once it is here.

## 11. Settings

Saved to `settings.json` in the data folder, atomically; a file that isn't JSON, or that can't
be brought into shape, is kept as `settings.json.broken` and defaults are used, and the UI says
so: once at start as a problem message, and in a notice heading each Settings section (one kept there before isn't written over: it becomes `.broken-2`, `-3`, …). A file from a newer build, or one that can't be opened at all, stops the start with a
message saying why, as a database from a newer build does: neither is ever downgraded, since an
older build would drop what it doesn't know. The message names the newer version when the file
says: `settings.json` and the database keep the version of the app that last wrote them.
Nothing is written to the data folder and no window opens before it; only the older build that
an update stopped half way hands back to (§ 12, Self-update) first puts back the library as it
was before the update. A database from before
v0.12.0 stops the start too, naming the release that brings it up to date first (v0.12.6): once
an update stopped half way has been put back (§ 12, Self-update), so the older build it was
from opens it, and before the settings or the library are touched. A start that fails for any
other reason says why in the same message on Windows, where a window was expected and nothing
else would show: a library that is damaged and can't be read (the model files aren't affected;
the data folder is moved or renamed to start with an empty one, and kept), a full drive (free
some space and start again), or else the fault itself, with where the log is when the start
got as far as opening it. Started with
`-no-gui` it is printed, as before. Values out of range are brought into range. Service tokens are not in this file (see Accounts), and neither are the
library folders, hidden folders and remembered folders: they live in the library's database,
beside the models that refer to them, so a lost settings file loses no library. Every change in
the UI is saved at once. A save that crosses another change is refused rather than undoing it;
the UI then loads the settings again and names what had changed. A value out of range is
refused, and the reason shows under its field. A folder (the records, workflows and output
folders) is chosen in a folder dialog in the app's window, never typed; a save can clear or
remove one. Find a setting, at the top of Settings' sidebar, finds a setting in any section by
its name or hint, ignoring case and accents, every word typed matching, and opens it there.
Grouped as in the UI:

- **Library**, shown first: library folders (each with an id and a label) and the main one, hidden folders,
  the workflows folder (where the add box's Workflow tab saves a workflow; stored with the pictures'
  settings), layout (ComfyUI or Forge), base-model subfolders (on), remembered folders per kind
  and base.
  - A library folder is added by choosing it in a folder dialog, or by ticking an install found
    on this PC (on first run, or in Settings › Library); the first one becomes the main folder. A folder that is a library folder
    already, sits inside one or holds one is refused, whatever its case: its models would be
    listed twice.
  - Each has an id (`r` and 8 hex) that never changes, and a label: 1 to 60 characters, unique
    ignoring case, and usable as a folder name (it names the folder's records in a mirror). It
    starts as the folder's own name (an install's name, "ComfyUI" or "Forge", for an install
    added from the list; the folder before it for one called `models`, so `D:\ComfyUI\models`
    is "ComfyUI"), with ` 2`, ` 3`, … when that is taken.
  - Exactly one is the main folder while any exist; making another one main moves it. The
    folders can be put in any order.
  - Removing one keeps its files: its models leave the library (a scan running meanwhile adds
    none back), its hidden and remembered folders go, and downloads aimed there need a folder
    again. If it was the main folder, the first one left takes over.
- **Downloads** (all but Connections also set from Downloads' sidebar, Limits): Downloads at once (2), Connections for
  each file (16), Speed limit (no limit; a speed in MB/s, at most 100,000), Download hours (Any
  time, Slower or Only then; a limit starts at 5 MB/s, as high as the speed limit can be, and is
  set beside the hours), Start right away (on), where new downloads go
  in the queue (to the end), Try again by itself (on), Check each file once it has downloaded
  (its hash; on), Pause on a metered network (off; see Network in § 4), Tell me when a download
  finishes or fails (on; when the window isn't in front, a download finished or failed for
  good), Offer a link I copy (on; § 3, "Inputs"), the drive's type (automatic: found by itself) and Restart connections slower than (64 KB/s; a
  whole number from 0 to 1,000,000).
- **Files beside models**: Record file (on), Record location (beside the model), Civitai info
  and preview, `.civitai.info` and preview (on), Trigger words, a `.txt` (off), and Files beside a
  model move with it (on; stored with the library's settings).
- **Pictures**: Download pictures (on), Cover adult pictures (on), output folders.
- **Accounts**: Hugging Face and Civitai tokens, stored apart in `secrets.dat`, encrypted for
  the Windows user (on Linux readable only by the person); Civitai site (`civitai.com` or `civitai.red`), on first run's second step
  too, under the tokens; once changed, the offer to read again from it (§ 5, "Civitai"). A token is set or removed
  (after asking), never shown back: the UI says only whether one is set, where from, and its
  last four characters. One
  from `HF_TOKEN` or `CIVITAI_TOKEN` wins, is shown as such, and can't be changed in the app.
  One from `hf auth login` is shown as such; a token saved in the app wins over it.
- **Automatic**: Check models for new versions (on), Identify new files (off; also offered on
  first run's Scan step, as "Look up new models on Civitai and Hugging Face"), Link exact
  duplicates (off), Remove old leftovers older than N days (off; 30 when turned on).
  A switch whose save is refused goes back and says why under it.
- **Advanced**: the data folder (shown in File Explorer), Export… and Restore… (§ 10), and the
  app's log.
- **About**: Check for app updates (on; stored with the automatic rules' settings), with the
  version and the update's state (§ 12). There is no theme to choose: the app is dark, its title
  bar too.

## 12. The app around it

- **Server**: binds loopback only (127.0.0.1 and ::1, on one port) and answers API calls only
  with the per-launch token the app
  hands to its own window, so web pages and other users on the PC can't use it. GET requests
  have no side effects. The API never accepts a filesystem path; a folder outside the library
  enters only through a native dialog the person answers, or as an install the app found itself. The full rules are in
  [security.md](security.md).
- **Live updates**: one event stream; progress at most twice a second per download; the page
  reloads what it shows after a reconnect.
- **Dialogs** close by their ×, Cancel, `Esc`, or a click on the dimmed page beside them, which
  is `Esc`: the one on top closes as Cancel does. The action comes first and Cancel last; one
  that deletes files starts with focus on Cancel.
- **Search** (the rail's Search, or `Ctrl+F` from anywhere): one field that finds models (by
  name), folders and collections, which the server finds and ranks, and the app's actions
  ("Add a model from a link", "Check all for updates", "Scan for new files",
  "Open Tidy up"), which the page ranks by the same rules: a match at the start of a word first,
  then initials, then anywhere; at most 50 of each. The first result is current; the arrows move
  it and Enter opens it: a model opens its page, a folder or a collection shows it in the
  Library, an action runs. Moving, deleting and checking models for updates are offered only
  while models are selected in the Library, named for them ("Delete the 3 selected models…"):
  Search never acts on the row with focus, which it hides. With nothing typed it lists the last
  five things opened, then the five actions run from it most often, both kept across restarts;
  an action that opens a place ("Open Tidy up") waits until something is typed. While none run
  from it can be listed, it lists those of "Add a model from a link", "Scan for new files", "Check
  all for updates" and "Identify unidentified models" that can run where it is; with nothing to
  list it says only "Type to find models, folders and actions." What matched in each result's
  name is marked.
- **Keys**: no key system of the app's own and nothing to set: the keys Windows users expect.
  Tab and Shift+Tab move between controls; a list, a menu, the tab row and a segmented choice are
  one Tab stop each, with the arrows (and Home and End) inside; typing in a list (any character
  but a space) goes to the next row whose name starts with what was typed within a second, the
  same letter again to the next starting with it. `Enter` opens or does, `Space`
  ticks, switches, presses or selects the row with focus (pauses or resumes a download); held
  down, either presses once, so the press that opens a question or a menu never answers it. `Esc`
  closes what is on top, else clears the selection, else leaves a field. `Delete` deletes what is
  selected or the row with focus, after asking (cancels a download, after asking). `F2` renames
  the file of the row with focus. Neither acts from the add box, a menu or a popover. With focus
  on the rail or the sidebar, `Delete` still deletes what is selected, but neither acts on a row:
  the row with focus is one only with focus in the panel, or on nothing. `Ctrl+A` selects every model of the Library's list (not in
  Tidy up). `Ctrl+F` opens Search. The menu key or `Shift+F10` opens the
  row's menu. `Alt+Left`, the mouse's back button and `Backspace` (out of a field) go back to
  what was shown before; `Alt+Right` and the mouse's forward button go forward again, only
  through what the app showed since it opened, never out of it. Pasting a link anywhere but in a
  field opens the add box with it. In a field, its own keys win, but `Esc`, `Ctrl+F` and `Alt`
  with an arrow.
- **Messages**, at the panel's foot, at most three, in three levels: a problem (a job the
  person asked for that failed, a download that failed for good, settings that couldn't be
  read) says why and what to do and stays until closed; something finished (a move, a plan
  applied, the whole queue done) says what came of it, with Undo or Show where they help, and
  leaves after 6 seconds; a small thing the person did (a favourite, a collection, a switch)
  gets none: the control answers. A finished download gets none of its own.
- **Work where it shows**: what the person waits on shows where they look, from what the jobs
  report and never a guess. Work on the models that has run 400 ms (a scan, identifying, an
  update check, a move, a delete) is said in the Library's bar with how far it has got and a
  Stop, and the models being identified say so in their rows; a button whose work runs is busy
  until it ends; a list or a page whose read passes 400 ms says it is being read.
- **Activity**: a place on the rail, listing what the app did and is doing, newest first: the
  jobs running (each with its step, how far it has got and a Stop; a stopped job ends
  at a safe point: a move finishes or rolls back the file in hand), the download queue as one
  row while something downloads (how many files, how far the queue has got, and Show, which
  opens Downloads; Running counts it as one), and things worth knowing (a
  download finished, an update found, a rule applied), each with the one button that helps
  (Undo, Show, Add my key). Its sidebar has Everything, Running and Needs you. While work on the
  models runs (a scan, identifying, an update check, a move, a delete), every place says so: what
  it is and how far over the sidebar's foot, which opens Running, and a working dot on Activity's
  rail button. Downloads keeps
  its own queue and log (the log in its sidebar), and the app's log (the last 2,000 lines, as
  technical as they are, tokens redacted) is in Settings › Advanced. A job the person asked for
  that fails says why in a problem message, and Activity lists it with its details; a download
  waiting on the person is under Needs you until it is answered. A job the person asked for goes ahead of background
  work, which steps aside between items. Activity keeps the last 30 days, at most 1,000 entries,
  and the same for ended jobs. Jobs don't carry on after a restart: one the app closed in the
  middle of is listed as interrupted, and its service starts it again if it is still needed (a
  scan at start, an update check on its schedule).
- **One instance**: a second launch hands its arguments (a `modelgrimoire://` link) to the
  running one, prints its address with its token (in a terminal; elsewhere without the token,
  as the running one does), and quits. The running one shows itself: its
  window, or the browser again when it has none (one started with `-no-gui`, as on Linux, only
  has its address). A link handed over while no page is open, or while an open one reconnects, waits for the
  next to load. A launch
  while the app is stopping waits for it, then starts.
- **Data folder**: `-data DIR`; else beside the exe if writable and not in a temp folder (an exe
  started straight from its zip, or unpacked under `/tmp`); else
  `%LOCALAPPDATA%\Model Grimoire` (on Linux, § 12 "Linux"). An exe in a temp folder whose
  working folder holds `grimoire.db` keeps its data there, so an update, or a build unpacked
  over the one before, stays with the library an earlier build left; only a plain file counts,
  and on Linux only the person's own, as another user can leave one in `/tmp`. Holds `settings.json`, `secrets.dat`, `grimoire.db` (SQLite,
  WAL), `logs/` (1 MiB × 3, tokens redacted), `cache/previews/`, `cache/thumbnails/`, `webview2/`. See
  [architecture.md](architecture.md#storage). When other users of the PC can change the folder
  (anyone but the person, SYSTEM and Administrators may write there, as on a drive root such as
  `D:\`), a notice says so (Settings › Advanced, and first run's Folders step), and a problem
  message once at start, suggesting it is kept in the person's own profile; Keep this folder
  ends the warning for that folder (a copy of it elsewhere warns again).
- **Window**: the system WebView2, titled Model Grimoire, its title bar Windows' own in its
  dark colours (the app is dark only), 1360×860 by default (at 100% scale), size and place
  remembered and restored only onto a screen that still exists; a second launch brings it to the
  front. The page's own state is kept across restarts too: the place and the sidebar item shown
  last, Search's last five and how often each action was run from it, the sidebar items
  added to the Library's first group, the sidebar groups folded, and the Library's Display options, one set for every sidebar item, with a
  saved view's own once they are changed there (List or Pictures, Group by, Order by, Row
  height and what each row shows; a part that is on at first since the choices were kept, as
  Precision is, is turned on once, and stays as the person leaves it; an update and a file
  missing always show). Without WebView2 (or with `-browser`) the app opens in the
  default browser instead.
  Native folder and file dialogs. "Show in folder" selects the file in File Explorer. Notifications
  when a download finishes in the background: a balloon from an icon in the notification area,
  which Windows 10 and 11 show as a notification, the icon there only while it is.
- **Self-update** (portable build): checks for the latest release a minute after start and then
  daily (Settings › About, Check for app updates, on), or when Check now in Settings › About is pressed; a newer one
  is said once in Activity and shown in About with its notes. Install and restart downloads
  `ModelGrimoire-portable.zip` with `SHA256SUMS` and its Ed25519 signature (at most 100 MiB), and
  refuses it, saying why, unless the signature is valid for the key built into the app, the zip's
  hash is the one the sums name, every file in the zip is one a release holds, at its top, and
  the version the zip holds is the one released and newer. The new exe is written beside the
  running one and swapped in when the app next starts (at once, as it restarts): the old exe
  copies the database, puts the new one in its place and starts it, and when the new one hasn't
  reported in two minutes after, or closed first, puts itself back with that copy and starts as
  it was; Activity says which. An update stopped before the new one had reported in (the PC went
  off) is put back the same way at the next start, the new exe handing back to the old one; one
  from v0.9.0 or v0.9.1, which can't take that, keeps the new build, which refuses a library
  that old until it is opened in v0.12.6 (§ 11); one whose copy of the database is missing keeps
  the new build too, with the library as it is, and Activity says the old version wasn't
  restored.
  Otherwise user data is never touched. A development build, or one built without the release
  key, doesn't update itself, and About says so.
- **Assistants**: an assistant app that takes MCP servers (the Model Context Protocol) starts
  `ModelGrimoire.exe mcp -data <folder>`, which Settings › Advanced gives as the entry its
  settings take, with Copy. The command asks the app running on that data folder, and while
  none is, each tool says Model Grimoire isn't running; it starts nothing. It answers both the
  current protocol, each request naming its version, and the older one that opens with
  `initialize`. Its five tools: **search_library** (a query in the library's language, the
  first 20 models it matches, at most 100, with how many match, each saying whether it is
  offloaded), **get_model** (one model by
  its id: its file and folder, kind, base, header facts, triggers, the note, its service page
  and settings, a newer version), **check_workflow** (a workflow's or prompt's JSON text: each
  model it names, here (and where), with a link, or missing; with `find_online`, looked up as
  Find online does), **search_online** (Civitai or Hugging Face, as the add box's Search) and
  **propose_downloads** (1 to 20 https links, held in the add box as a `modelgrimoire://`
  link is (waiting for a page when none is open), the window shown: nothing is looked up or
  downloaded until the person asks). An assistant can't change, move or delete anything, or
  start a download.
- **Linux**: a build for Linux (amd64) runs the same app without a window, for a GPU server or a
  desktop: it prints its address with its token, as `-no-gui` does, and `-browser` opens the
  default browser. Where its output isn't a terminal (a file, a pipe, a service's journal) the
  address is printed without the token, with a line saying how to see it: run `modelgrimoire`
  again in a terminal, with the same `-data`, and that launch prints the running app's
  address whole. It is reached in a browser on the same machine, or through the person's own
  SSH tunnel that keeps the port (`ssh -L 7788:127.0.0.1:7788 server`): the server answers only
  its own port's name, so where the person's own copy has 7788, the server is started with
  `-port 7789` and that port is tunnelled. Outside pages open in the person's browser, beside
  the app's; Show in folder says the server has no desktop to show it on. There are no folder or save dialogs, so a library folder is added by
  `-library <folder>` (as many as needed) or as an install found in the person's home, and
  what a dialog would do (Export, a fixed workflow saved, a move outside the library) says it
  needs the window. Its data folder is found as "Data folder" above says: beside the program
  when it can write there and isn't in a temp folder, else `$XDG_DATA_HOME/model-grimoire`
  (`~/.local/share/model-grimoire`). Service tokens are kept in
  `secrets.dat` readable only by the person, not encrypted (§ 11 "Accounts"); the database,
  the settings and the logs it makes are readable only by the person too, and so is a data
  folder it makes. Deletes and
  offloads go to the freedesktop trash. It doesn't update itself: About says so, and a new
  release is unpacked over it by hand; it removes no file beside the program, so a release
  kept there under another name stays. Ctrl+C, a request to end (SIGTERM) and its terminal
  going (a dropped SSH session) each stop it as closing the window does: downloads keep their
  place and jobs stop at a safe point. Started with `nohup`, it runs on when the terminal goes.
- **Command line**: `-port` (7788; a busy port moves to +100, +200, …, then any), `-data`,
  `-browser`, `-no-gui` (prints the address, with its token in a terminal; the default on Linux),
  `-library <folder>` (adds a library folder as the app starts, given again for more; one
  already added is left as it is, one that can't be says why), `-version`, `-debug` (debug logs,
  dev tools), `-dev` (the UI from `web/static` on disk). Two commands work without
  the UI, printing to the terminal that started them. `download <link> [-to folder] [-data
  folder]` fetches a link's file into the folder (the working one by default) with the app's
  transfer and the data folder's settings: connections, the speed limit (and the timed one in
  its hours), the slow-connection floor and hash checks. It reads `settings.json` and nothing
  else there, so it runs beside the app, and it adds nothing to the library or the queue. It
  prints its progress (one line redrawn in place on a terminal, a line every 5 s into a file
  or a pipe); stopped (Ctrl C), it says so, and run again it carries on from its
  partial file when the validators match as described in §4. Without that proof, ranges or
  a known size, it starts again. The same file already in the folder is done; another file of that name stays,
  and this one takes the next free name. `probe <link>` prints the name, size, SHA256, ETag,
  whether ranges work and where the redirects lead, without the query that may sign the link.
  Both exit with 1 and the sentence the UI would show when they fail, 2 on a usage mistake.
  `mcp [-data folder]` is for an assistant app to start (Assistants, above): its standard input
  and output carry only the protocol's messages.
