# Security

What Model Grimoire protects, from whom, and how. Every change that touches the server, the
network, files on disk or outside input is checked against this file; a new risk or control
updates it in the same commit.

## What we protect

| Asset | Why it matters |
|---|---|
| The person's files | Model libraries are large and slow to replace; other tools' files sit beside them. |
| Service tokens | A Civitai or Hugging Face token can buy, download or publish as the person. |
| Integrity of downloads | A file swapped in transit, or a pickle that runs code, harms the person's PC. |
| The PC itself | The app must never become a way to run code, read files or reach the local network. |
| Privacy | What someone downloads and keeps is their business. No telemetry. |

## Who we defend against

| Actor | Can | Out of scope |
|---|---|---|
| A web page in the person's browser | Send requests to `127.0.0.1:<port>`, try DNS rebinding; open `modelgrimoire://` links only where the person registered the scheme themselves | |
| Another user on the same PC | Connect to `127.0.0.1:<port>` (loopback is shared between users), listen on a loopback address or port the app doesn't hold, read world-readable files | Administrators; links they plant in a library folder in a shared place the person chose |
| A hostile or hacked service, CDN, mirror or direct link | Answer with anything: huge or malformed JSON, wrong sizes, HTML, redirects, pickles, crafted headers, hostile names | |
| Someone on the network path | Read or change plain HTTP | Breaking TLS |
| A hacked dependency or build | Ship code in our binary or a fake release | A compromised GitHub account and signing key together |
| An assistant the person connected (the `mcp` command), or what it read that steers it | Call the five assistant tools with any arguments | The rest of the API: the command holds the token but sends only what its tools ask |
| Programs running as the same Windows user | | Out of scope: they can already read and change everything the person can. We still avoid making it easier (secrets are encrypted, the token is not served over HTTP). |

## Trust boundaries

```
 browser page ─┐                  ┌─ Civitai, Hugging Face, ModelScope, CDNs, direct links
 other users ──┼─▶ local server ──┤
 our window ───┘   (guards)       └─ files: library roots, data folder, other tools' files
```

Everything that crosses a boundary is untrusted until checked: requests to the server,
responses from the network, and the contents of files we didn't write.

## The local server

The server has no login. It defends itself with layers that each stop a different attack:

1. **Bound to loopback only**, never `0.0.0.0` or `::`. Not reachable from the network. The
   app holds `127.0.0.1` and `::1` on the same port: the name `localhost` leads to either, so
   an address the app left free could be taken by another user, who would then answer a
   browser or a tunnel that says `localhost` and be handed the token. A port taken on either
   address counts as taken. A request is guarded and answered the same at both, and both
   share the limit on connections (9). A computer with no IPv6 loopback has `127.0.0.1`
   alone, which the log says: that is when the system says it has no such address or
   family, and no other failure to listen there, so someone holding every port of `::1`
   stops the start rather than leaving that address to them.
2. **Host check.** A request whose `Host` isn't `127.0.0.1:<port>` or `localhost:<port>` gets
   421. This stops DNS rebinding, where a page's own domain is pointed at 127.0.0.1. The
   address `[::1]:<port>` is no name of the app's: it gets 421 too.
3. **Token on every API request.** A random 128-bit token, new on every launch, must arrive in
   the `X-Grimoire-Token` header on every `/api/` request, reads included, or the answer is
   401. It is compared in constant time. Because it is a custom header, a browser can't send it
   cross-origin without a CORS preflight, and the server never answers preflights.
4. **The token is never served over HTTP.** The app opens its window (or the browser) at
   `http://127.0.0.1:<port>/#token=…`; a URL fragment never leaves the page. The page keeps it
   in `sessionStorage` and removes it from the address, keeping only a route written beside it
   (`#/settings&token=…` becomes `#/settings`). A browser's own history may still hold the
   address it was opened at, token and all, until the app next starts: it is as private as
   the person's browser profile. So another user on the PC, who can
   connect to the port, can't fetch the token, and a page can't read it. `-no-gui` prints the
   URL with the token to the console. A second launch reads it from `instance.json`, which only
   the person can read, and prints it too. Both print it whole only to a terminal: to a file,
   a pipe or a service's journal, which others may read, they print the address without the
   token and say to run the app again in a terminal.
   On Linux the app prints the address rather than open a browser: `-browser` hands it to
   `xdg-open`, whose command line other users can read for the moment it runs (`/proc` shows
   it), so it is the person's choice there. Through an SSH tunnel the address is the same:
   the tunnel must keep the port (another one is picked with `-port`), as the Host check
   answers only `127.0.0.1:<port>` and `localhost:<port>`, and the server still listens on
   loopback alone. There the page opens outside pages itself (`window.open`, no opener), so
   they open on the person's computer, not the server's.
5. **Origin and fetch metadata.** A request carrying an `Origin` must come from this server, and
   `Sec-Fetch-Site`, when present, must be `same-origin` or `none`. `http.CrossOriginProtection`
   adds the same check for every unsafe method.
6. **No CORS, ever.** No `Access-Control-Allow-*` header is sent on any response.
7. **Reads have no side effects.** `GET` and `HEAD` never change anything; changes are `POST`,
   `PUT` or `PATCH` with a JSON body (`Content-Type: application/json`, else 415), so
   plain HTML forms can't reach them, or a `DELETE` with no body, which a form can't send.
   A test sends every route of the table a form's body, none, and one over its limit.
8. **No filesystem paths in the API.** Models are named by id; folders by a root id and a
   relative path that `safepath` validates and keeps inside the root. An absolute path enters
   the app only through a native folder dialog the person answers, or as an install the app
   found on this PC itself, which the page names by the id the app gave it. Settings that
   hold a folder (records, output and workflow folders) can be cleared or removed through the
   settings save, never added or changed; library folders are added only through their own
   route.
9. **Limits.** A request's body is at most 1 MiB; the three workflow routes take 12 MiB (a
   file of 8 MiB in base64) and an export's preview 32 MiB. Headers are at most 64 KiB and
   have 10 s to arrive. A body has 30 s for each MiB its route takes; reading its last byte
   lifts that, so an answer (a folder dialog) takes as long as it needs. A request refused
   before its body is read (401, 403, 415, 421) is answered with `Connection: close` and no
   wait for the body. A connection idle for 2 minutes is closed.
   The server serves at most 128 connections at once, whichever address they come to: a
   browser opens six to one host, so that is room for the window, several browsers and an
   assistant together. With 128 open, each address holds one more, accepted and waiting for
   one of them to close, and the rest wait in the system's queue: 130 held at the most. So a
   program without the token can't use up the files the app may have open; holding all 128,
   it can keep the page waiting, as anything that reaches the port can.

Every response carries:

```
Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self';
  img-src 'self' blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self';
  base-uri 'none'; form-action 'none'; frame-ancestors 'none'
X-Content-Type-Options: nosniff
Referrer-Policy: no-referrer
Cross-Origin-Opener-Policy: same-origin
Cross-Origin-Resource-Policy: same-origin
Permissions-Policy: camera=(), microphone=(), geolocation=(), usb=(), serial=(), hid=()
Cache-Control: no-store   (API responses)
```

### Assistants

- The `mcp` command is started by an assistant app the person set up, and speaks to it on its
  standard input and output only: it opens no port. It reaches the running app as a second
  launch does, with the address and token in `instance.json`, read again for each call, over
  `httpx`'s loopback client, through the same guards as the page.
- An assistant can be steered by what it reads (a page, a file, a model's description), so the
  command gives it five fixed tools and nothing else: reads of the library and of a workflow it
  sends as text, a search of one service by words, and a proposal of links. Each argument is
  read strictly (an unknown field, a wrong type or a value past its limit is refused), and
  paths, the token and the rest of the API are never reached. A tool answers only the fields
  it lists of what the app returns.
- A proposal downloads nothing: its links (1 to 20, each one `https://` link of at most 4 KB)
  are handed over as a second launch's link is, held in the add box until the person looks them
  up, and never as a link the person typed, so one to their own network or over plain HTTP is
  refused there.

## The window

- WebView2 shows only our origin, `http://127.0.0.1:<port>`. Any other navigation is cancelled
  before it starts, and its request is answered inside the app (WebView2 may send it even for a
  cancelled navigation), so a script can't carry data out by navigating. A link to an `https:`
  page that the person clicked opens in the default browser after they confirm in a box that
  shows the full address; plain `http:`, `file:`, `data:`, `javascript:` and other schemes, and
  addresses with a user name, go nowhere.
- New windows (`window.open`, `target="_blank"`, Ctrl-, Shift- or middle-click on a link) are
  refused, downloads started by the page are cancelled, and permission requests (camera,
  microphone, location, notifications, reading the clipboard, …) are denied. The app itself
  reads the clipboard's text only as its window comes to the front after something was copied,
  and only when Offer a link I copy is on; text that isn't one Civitai, Hugging Face or ModelScope
  link goes no further than that check: it isn't kept, logged or sent to the page.
- The browser's own keys are off (print, find, reload, history, dev tools) while the page still
  gets every key; so are its context menu (reload, print, save), status bar, swipe navigation,
  password saving and autofill, which would store what is typed, tokens included. Copy and paste
  work as in any field; zoom works with Ctrl+wheel, pinch, and Ctrl+Plus, Minus and 0 (the keys
  handled by the app, on x64). Dev tools, the context menu and the browser's keys only with
  `-debug`.
- The page reaches the app only over HTTP with its token: WebView2's web messages and host
  objects are off.
- The WebView2 profile lives in `<data>/webview2`, so it travels with the portable folder and
  isn't shared with Edge. It holds the page's address with its token, so only the person and
  SYSTEM may open it (see Files on disk).
- A page process that crashes or hangs is loaded again; if WebView2's browser process ends, the
  window closes and the app carries on in the default browser.
- A confirmed link is percent-encoded where it holds characters a URL can't carry unescaped
  (`|`, `^`, `{`, spaces, quotes), so nothing in it can be read as a second argument; one with
  control characters or a backslash is refused.
- The runtime is loaded by its full path, from where Edge Update installed it (Program Files, or
  the person's local app data), never by name through the DLL search path, so a DLL left beside
  the exe is never loaded.
- The box a refused start shows opens the data folder by its path ending in a separator, which
  the shell can read only as a folder: never as a program beside the folder with its name.

## The UI

- **No HTML from data, ever.** Text from services, files and people is put into the page with
  `textContent` or as attribute values. `innerHTML`, `outerHTML`, `insertAdjacentHTML`,
  `document.write`, `eval`, `new Function`, string timers and `on…` attributes are banned, and a
  test fails the build if they appear in `web/static`.
- **Service descriptions** (Civitai's are HTML) are turned into plain text on the server
  (tags dropped, entities read), keeping paragraphs and link targets as text. They are never
  rendered as HTML: whatever the stripping leaves, the page shows as text.
- **No inline scripts or styles** in the HTML, so the strict CSP above holds. Styles change
  through CSS classes or the `element.style` properties, which the CSP allows.
- Links shown from service text, and a refusal's page (gated, early access, a purchase), open in
  the default browser after a confirmation that shows the full address. An `https://` address in
  a description's plain text becomes a link the page makes itself: text nodes and an
  `<a>` whose words are the address, never markup from outside, any other scheme left as text;
  a click opens our own confirm, which names the host the browser will go to (a lookalike or
  escaped host is never marked as if it were where the link goes), and only then
  `POST /api/app/open-external`, which takes `https:` alone. Off Windows the page opens the
  address itself, by the rule the route holds: `https:`, a host and no user name. A press with
  the wheel is asked about as a click is.
- **Show in File Explorer** names a model by its id, and one of its files by the name its Files
  listing gives it, matched against that listing and never joined to a path; the server joins
  its library folder and its path inside (kept inside the folder), or takes the listed file's
  place, and hands the shell an item, never a command line
  (`SHOpenFolderAndSelectItems`), so nothing in a file's name can be read as an argument.
- **Pictures** reach the page as blobs read with the token and shown through `blob:` URLs, which
  the CSP allows for images and media; they are revoked when the tile, the picture large or the
  page that showed them lets go of them. A row's or a tile's is first drawn small on a canvas in
  the page, by the browser's own decoder, with no worker and nothing more allowed by the CSP.
- **A `modelgrimoire://` link is only shown.** The app registers no scheme and writes nothing to
  the registry, but a launch can carry one, or a paste; the add box lists its link, held, and
  fetches nothing until the person asks (Look it up, Look them up). A link the person gives may reach their own network; one handed over is never typed,
  looked up or not (see "The network").

## The network

- **HTTPS only** for services, previews, self-update and direct links on public hosts. Plain
  HTTP is allowed only for a direct link the person typed whose host is on their own network.
- **What counts as typed.** Only a direct link the person types in the add box's field, or
  pastes or drops in the add box or anywhere on the window (or gives the `download` and `probe`
  commands), and only as it is when
  added: the page says so of each look-up (`POST /api/resolve`'s `typed`, false when left
  out), which is then marked (`source.Typed`), and whether it is on their own network (its host
  such an address, or a name with at least one such address) is decided then, once, and kept
  in the download's row (`local`, schema 23). Every later probe and fresh link of that download
  takes the kept answer (`httpx.AllowLocal`), never what the name resolves to by then. A local download's requests
  connect only to the name's addresses on the person's network, never a public one and never
  through the proxy (a NAS on a dual-stack LAN is reached at its private address, its global
  IPv6 address never tried); one added as public connects only to public addresses, so one that
  leads into the person's network later (DNS rebinding) is refused when it connects. The
  transfer refuses an address plainly, knowing no service; the direct service, asked by the
  queue, says what it means: where the link's own host has moved into the network or out of it,
  it says both ways on (`add_again`): tried again once the name leads where it did (a captive
  portal, a DNS filter or a VPN can move it for a while; each try is refused before any
  connection), or cancelled and its link added again in the add box, decided afresh. At a look-up, with
  no download yet, a link that moves is a plain refusal, and so is a redirect refused. Nothing
  else is typed: once the add box has been handed links it didn't get from the person (a
  workflow's declared links, a `modelgrimoire://` link, launched or pasted: a paste or a drop
  whose text holds one is handed, not theirs), only what the person pastes or drops is typed
  until it is put away (Close or Esc), whatever else it lists (a link typed key by key in its
  field then isn't; one typed before anything was handed stays typed); a link it lists already
  as not typed that the person then pastes or drops is looked up again, as typed; a download row's
  own link (Open the model's page), Tidy up's Download again, a restore's download, an update, and any link
  read back from a model's row, a record or another file are looked up unmarked, and a direct
  link among them that is plain HTTP or leads to such an address is refused there, before any
  request (`denied`: the person pastes it in the add box if it is theirs).
- **Certificates** are verified against the Windows certificate store (so company proxies with
  their own root work); TLS 1.2 or newer. No option turns verification off.
- **Address policy** (`httpx`): after DNS resolution, connections to loopback, private
  (RFC 1918, ULA), link-local, site-local, carrier-grade NAT, multicast and unspecified addresses
  are refused, and so are the IPv6 forms that carry an IPv4 address inside (NAT64, 6to4, Teredo,
  IPv4-mapped and -compatible), which a tunnel on the PC could carry to its network, unless the
  request is for a download whose direct link the person typed to such a host, which then
  reaches only those addresses. It runs at
  connect time, so DNS rebinding and redirects to `127.0.0.1` are caught too. An idle connection
  is reused by its host and port alone, so requests that may reach local addresses and those
  that may not go through pools of their own: a connection dialled for one never carries the
  other. Through a proxy the dialer only sees the proxy, so the target is checked before the
  request is handed over: an address, or a name with any blocked address, is refused (a name
  only the proxy can resolve goes ahead). A host that spells an address in a form DNS doesn't
  answer for (`localhost.` and names under `localhost`, `127.1`, `2130706433`, `0x7f.0.0.1`,
  `0177.0.0.1`, a final dot) is read as that address, before the proxy and the dialer alike,
  and refused as one, never taken for a name only the proxy can resolve. The proxy's address
  is let through only as the proxy, for a request sent through it, never as a request's own
  target: a link or a redirect to the proxy's host and port that the proxy settings send
  direct (a loopback address always is) is checked like any other. A proxy whose name has
  non-ASCII characters is written in its ASCII form (`xn--…`): the name as written isn't the
  one dialled, so it gets the address check and a proxy on the person's network is refused.
  A request on a connection already made through the proxy (HTTP/2) is checked when that
  connection was.
  A refused address is never taken for the network being down (`httpx.Unreachable`), so a
  download sent there by its link or a redirect stops as denied rather than waiting to try again.
- **Service hosts**: Hugging Face's API and files at `huggingface.co`; Civitai's at the site in
  settings, `civitai.com` or `civitai.red`, whichever host a link names; ModelScope's at
  `modelscope.cn`, which takes no token. Each API is paced (`polite`): Civitai 2 requests at a
  time, Hugging Face and ModelScope 4; its CDN isn't. A service's token goes to its own API host
  and nowhere else: not to its CDN, whose signed link needs none, and not after a redirect
  leaves the host.
- **Redirects** are followed one hop at a time: at most 10 are followed and the 11th is refused,
  by every client alike; HTTPS only, each hop rechecked by the address policy. `Authorization`
  and tokens are dropped when the origin changes.
- **Preview hosts.** Sample pictures come only from the services' hosts: a host that is, or is
  under, `civitai.com`, `civitai.red`, `huggingface.co`, `hf.co`, `modelscope.cn` or
  `modelscope.ai` (Civitai's pictures are on `image.civitai.com`, Hugging Face's on
  `cdn-uploads.huggingface.co` and `*.hf.co`, ModelScope's on `resouces.modelscope.cn`). The
  link and every redirect hop are checked against that list, at most 5 hops, HTTPS only. No
  token or cookie is sent with them.
- **Limits on everything read**: service JSON 8 MiB (more only where the spec says), previews
  24 MiB, a model header 64 MiB, an export 32 MiB, a self-update archive 100 MiB. Readers use
  `io.LimitReader` or `http.MaxBytesReader`; nothing reads an unbounded body.
- **A web page is not a file.** A `text/html` answer to a file request stops the download (a
  login or consent page).

## Files on disk

- **Never overwrite without proof.** A partial file is extended only after a 206 answer proves
  the range; an existing file is replaced only when its hash matches. A download carries on
  from a partial file, or removes it at Cancel, only when its resume file names that download,
  which is written before the partial file is made and removed after it. One that can be
  carried on, with bytes in it, goes at Cancel only when the person was asked and chose that;
  one of a file that comes whole (no ranges, or no size) can't be, and goes whenever its
  download stops. A name with any other partial file beside it is taken, as a file's is, when
  the name is given; as the download starts it takes the next name if a resume file there is
  another download's, and a partial file with no resume file, which no download carries on
  from, is set aside (`.part.stale`), never removed or written over. Moves use renames that
  fail if the target exists (`fsx.RenameNoReplace`, or a rename through the file's own handle
  that never replaces), after checking every name a model needs is free in any case; a copy
  across drives goes to a new `<name>.moving` (created only if nothing is there) and is checked
  against its original before it is put in place and the original deleted: through its handle
  on Windows, and by its name elsewhere, after a look just before that the name still leads to
  the file held (`Held.Named`), so a file put at the name since stays. A copy a stopped
  move left is removed at the next start only while its original is there. A move names its
  folder by a root id and a path inside it, or by the folder the person picked in the dialog;
  a folder on the way that is a link leading nowhere is refused, not made. A folder picked for
  a move's preview is kept by the server under a random token (`dest.pick`, 30 minutes), so the
  move that follows names it by the token, never by a path the page could change.
- **Atomic writes** for our own files; a crash leaves the old file or the new one, never half.
- **Other tools' files beside a model are theirs.** A `.civitai.info`, a preview or a `.txt` is
  written only when missing, by a rename that fails when a file of that name appeared
  meanwhile. Our record is rewritten only when the file at its name is a record of ours. One
  exception, with proof: reading a model again from another Civitai site writes over the
  `.civitai.info` identify wrote, only while its SHA256 is the one identify kept, checked again
  just before the write; it keeps the new one's beside the old (`identified.info_pending`)
  before it writes and settles on one after, so whatever a stop leaves there, Restore takes it.
- **Deletes go to the Recycle Bin** (through the Windows shell), after a confirmation that lists
  every file and the total size; the delete carries the preview's `confirm` value and is refused
  when anything changed since, so nothing goes that the person didn't see. Bytes are said to
  be kept by another model only when that model's file is, on disk as the preview is made, the
  same file at another name in a folder: a row with the same file id is where to look, not
  proof. Every file of a
  model, its own and those beside it, is held (`fsx.Hold`) and looked at by size and time
  before any goes, and held until it has gone; one changed, or replaced at its name, keeps the
  model and all its files. Our record made since the confirmation (for a note saved while the
  delete ran) goes with the model only to the Recycle Bin: where it would go for good it keeps the
  model, as a changed file does. On Windows the hold is a handle that shares delete: no app can
  open the file meanwhile unless it lets it be deleted, and the file is told by its file id. On
  Linux it is the file kept open, which stops no app but keeps its inode from going to a file
  made at its name, and the file is told by its device and inode. Just before the Recycle Bin's
  call, which takes paths, each name must still lead to the file held; after it, the held file
  must be the one that went (on Windows its handle's path is in the Recycle Bin; on Linux the
  trash entry is it), and the name gone. What this narrows and doesn't close: a file put at
  the name in the instant before the call goes to the Recycle Bin in its place, where it can
  be restored, and the model counts as changed. A file deleted for good goes through its
  handle on Windows, so a file put at its name stays; on Linux it goes by its name, after the
  same check. Either way the name is looked for once the hold is let go. A link goes by its
  name, never what it leads to (on Windows the hold is of what it leads to, so only its name
  is checked gone). A file Windows would delete for good rather than recycle is stopped
  before it goes; a drive without a Recycle Bin loses files for good only after the person
  agreed in a second question.
- **An offload** sends a model's own file to the Recycle Bin by the same path as a delete: the
  preview's `confirm`, the file held and looked at, a link sent by its name. It never deletes
  for good: a model on a drive without a Recycle Bin, or whose file is a symbolic link, stays.
  An identity alone doesn't send a file away: the model's SHA256 must be held for the file as
  it is on disk (its size and time as the preview read them), in the preview and again at its
  turn, or the file may not be the one its service gives back. Where our record of that
  identity keeps the SHA256 of the file identified or downloaded, the one held must be that
  one too; a model with no such record is held to the first alone.
  The model is marked before its file goes, so a stop between the two is put right at the next
  start: offloaded when the file went, as it was when it is still there.
- **Tidy up's plans** name their items by list and id, never by a path; the page sends back only
  the plan's `confirm` value, and the server makes the plan again from the items it kept and
  refuses one that changed. Each step checks its files again just before it touches them: the
  file that goes on disk against its row, by size and time (what its hash and everything else
  read of it hold for), and a copy the step leaves the same way, which must not be the file that
  goes reached another way (a link put in its place); a duplicate and its kept copy are plain files,
  never a link, which is no duplicate and keeps nothing. A leftover goes as the scan read it, by size and time, compared again once the
  file is held: the list's age is that file's, and another app's file at its name since isn't
  it. A duplicate is deleted only on bytes read then: a row's hash can be the word of a
  record beside the file, which is outside content and no proof, so both
  files are hashed again just before (`library.DeleteDuplicate`), the one that goes held from
  before it is read until it has gone, and both must be the hash their rows share. The file
  deleted is the one that was read: the delete takes it through the hold it was read under and
  takes no hold of its own by name, so a file put at its name since, whatever its size and
  time, stays, and so does the model.
  Tidy up deletes nothing for good: a file on a drive without a Recycle Bin isn't planned.
- **Names from outside are made safe** (`safepath`): separators, `<>:"|?*`, control characters
  and alternate data streams (`name:stream`) are replaced; trailing dots and spaces removed;
  reserved device names (`CON`, `NUL`, `COM1`, `LPT1`, … with any extension) get a `_`; length
  kept under 255 UTF-16 units. A service's file name never contains a folder; a Hugging Face path
  is validated segment by segment.
- **Relative paths from the API** (`safepath.Rel`) use forward slashes; empty, `.` and `..`
  segments, absolute paths, drive letters, UNC and device paths are refused; the joined path must
  stay inside the root (compared case-insensitively on Windows). A folder the person types for a
  download (Choose a folder's "New folder…") is such a path and nothing more: the page says why a
  name won't do as it is typed, but the server's check is the one that counts, and its refusal
  carries the reason (`safepath.Say`). The folder is made only when the download starts, or for a partial file moving into it; the
  folders a refused move made are removed, empty, by the call that made them. The library folder
  itself is never made: a download to one that isn't there (its drive unplugged) fails instead.
- **The person's own links are followed.** A junction or symbolic link inside a library root
  that the person made (to keep models on another drive) is used as it is. This is a choice:
  in the person's own folders only programs running as them can create links, and those are out
  of scope. In a library folder in a shared place (a drive root such as `D:\`) other users can
  make a junction too, and the app follows it as the person's: who may change such a folder is
  for the people sharing the PC to settle, not the app. The app's confirmations list
  every path it would change. A library folder is added by what it is on disk (its file id,
  and those of the folders above it, as its path names them and with links and junctions
  followed): a second path to a folder already added is refused, by a link, a junction,
  another drive letter or a second mount, and so is a path to a folder inside it or holding
  it where going up from the inner folder reaches the outer one, as two library folders that
  are one folder list each file as two models. Going up ends at a drive letter or a mount:
  an inner folder reached by a drive letter or second mount of a folder inside the outer one
  isn't known to be inside it, and is not refused.
- **Hard links** are made only between plain files on the same volume whose SHA256s match: each
  worked out again from its bytes just before the swap, whatever its row holds (a row's hash may
  come from a record beside the file, which is outside content), the duplicate's while it is held
  so no other app has it open, the kept file's through a handle kept open until the link is
  made. The link is made under a
  temporary name (`<name>.linking`, which must not be there), must be a name of the kept file
  that was read, of its size and time still, and is renamed over the duplicate in
  one step, the duplicate looked at once more just before (still the file that was hashed); it
  never takes a name that holds another file, and a journal (`links`) finishes or
  undoes a swap a crash stops. Only models the scan found in a library folder are linked, each by
  its id: the API names no path.
- **A page linked manually proves nothing.** A model the person links to a page whose
  file has other bytes keeps no identity: the page's file is held in a column of its own
  (`linked`, which the schema allows only on a row with no identity), so whatever goes by an
  identity or by a SHA256 can't read it: hard links, duplicates and every reason Space deletes
  for, Relink, a download's "the same file". Its record says the link was made by hand and
  holds the model's own hash, never the page's file's, so a database made again from the
  records reads it the same. What the link can cause: the page's details and pictures to show
  (outside content, kept and escaped as an identified model's are); an update check to ask
  Civitai about the page; and a download of the page's file, only when the person asks for
  that file as a different one (Update, a missing model's Page's file, a restore's second
  question), to a name that is free there. What it can't: delete, link, replace or rename a
  file; make the model a duplicate, an older version or an fp32 copy of anything, or the newer
  one another is deleted for; or fetch a file "again" as the model's own, which Download again
  and a restore refuse. The page's file never takes the missing model's own name, though no file has it, so
  the download can't become that model's row and carry its note and marks. Another tool's file
  that names the model's hash identifies it only after it is unlinked, so the page's version
  never stays under an identity that Space or an update check would then read.
- **Private files** (`secrets.dat`, `instance.json`) are created with an access list that allows
  only the person and SYSTEM (mode 0600 elsewhere), and opened unshared while they are written,
  so there is no moment in which another user could open one.
- **On Linux what the app makes in the data folder is the person's alone**: the database (an
  empty file made 0600 before SQLite opens it, so its WAL and SHM are too), each copy of it,
  `settings.json`, the log, `crash.txt`, each picture kept under `cache/` and each note in
  `update/` are made 0600, and the folders `logs/`, `cache/` with the two in it, and `update/`
  0700, as the data folder is when the app makes it. On a shared server whose home folders
  others can walk into, another user reads none of the library, its pictures, the log (which
  names models and folders) or the settings. A folder or a file that is there keeps the access
  the person gave it: the app sets a mode only as it makes something.
- **The data folder takes the access of where it is.** In a shared place (a drive root such as
  `D:\`, where Windows lets every signed-in user change files), other users of the PC can read
  the database and logs and change `settings.json` and `grimoire.db`; secrets and the token stay
  private. The token reaches the disk only in `instance.json` and in the window's profile
  (`webview2\`, where WebView2 keeps the page's address in its history and session storage),
  so that folder is made private like `secrets.dat` (only the person and SYSTEM, inherited by
  everything in it) before the window opens; if it can't be, the app opens the browser instead.
  The app warns at start when other users can change its data folder (on Windows, when its
  owner, or an allow entry granting write, delete or a change of access, is anyone
  but the person, SYSTEM, Administrators or CREATOR OWNER, which stands for whoever makes each
  file; a folder with no access list at all counts as shared; elsewhere, group or other write),
  and suggests keeping it in the person's own profile. The person may keep it there; the
  warning then stops for that folder. The app never changes the folder's access itself: a
  folder it makes is made private (above), and one that is there is left as it is.
- **Another user's file doesn't pick the data folder off Windows.** An exe in a temp folder
  keeps its data in its working folder only when `grimoire.db` is already there (spec.md § 11,
  "Data folder"), and the working folder may be `/tmp`, where every user can leave a file. So
  only a plain file counts, read without following a link, and off Windows only one the person
  owns: a database another user made ready, a link or a pipe leaves the data in the person's own
  folder. On Windows the owner isn't read: an exe opened from its zip starts in its own temp
  folder, in the person's profile, but one started with a working folder others write to takes
  a database found there.

## Outside content

- **Pickles never run.** `.ckpt`, `.pt`, `.pth` and `.bin` files are recognised as zip or pickle
  streams and listed with their entry names; they are never unpickled. The UI marks them "can run
  code" and prefers a safetensors variant when one exists.
- **A download's size** is the server's word. One over 1 TiB is refused before a partial file
  or a chunk table is made for it, and the free-space check takes sizes from what is free rather
  than adding them up, so no size wraps into one that seems to fit.
- **Header readers** (safetensors, GGUF) check every length against the file size and a cap
  before allocating: safetensors header ≤ 64 MiB; GGUF ≤ 1 M key/values, strings ≤ 1 MiB, arrays
  ≤ 16 M elements, tensor names ≤ 64 KiB. They are fuzzed. A pickle's opcodes are stepped over,
  never run, keeping at most 1 M key-like strings of ≤ 512 bytes. What the summary keeps of a
  header's text is cut short (`modelspec` fields to 4 KiB, tags to 256 bytes, other metadata
  values kept for a model's Metadata tab to 2 KiB), and an embedded thumbnail over 8 MB is dropped; one
  is kept (as a file in the cache, named by the model's fingerprint) only when its first bytes
  show a picture we keep, never SVG.
- **Pictures**: only PNG, JPEG, WebP, GIF and AVIF stills and MP4 or WebM video, recognised by
  their first bytes (not the server's type or the link's name); never SVG. One that is too large
  or of another type is not kept. They are cached under the SHA256 of their link, so a key from
  the API can only name a cached picture, and served from our origin with `nosniff` and the type
  we detected. A model's pictures are named by the model's id and an index, never a path; a
  picture beside a model is checked as a fetched one is (size, first bytes, never SVG), again as
  it is served.
- **Workflows and the pictures that carry them** (dropped on the window, or in the output
  folders) come from anywhere. A picture is never decoded: its text is found by chunk and
  EXIF lengths, and read up to 8 MiB; a workflow's nodes and subgraphs are capped (spec § 8).
  Each reader is fuzzed; a cap holds against many small parts as well as one large one (only
  each name's first text chunk is inflated, a broken one too; EXIF entries read no more text
  than their structure holds, however many point at one; a workflow names at most 10,000
  files and declares at most 10,000 models, each looked up by an index, so the work is capped
  as well as what is kept). A name in a workflow is text to match, never a path; a fixed copy is written only
  where the person chose, never over a file. A download link a workflow declares is kept only
  when it is `http` or `https` with a host and no user info, and is offered, never followed: it
  goes to Add, is looked up there as a link the person didn't type (see "The network"), and is
  queued only by the person.
- **A service's refusals** may hold a name from outside. Where a service makes a name it sent
  part of its sentence (Civitai's model with no versions), the name is one line of at most 100
  characters, as any short text from a service is (`source.Label`). Where a refusal is written
  down for later (an Activity entry, a plan's result: identify from a link, Download again,
  Update, reading a model again, the update check), it is one line of at most 300 characters
  (`apperr.Said`). What the API answers for a link it refuses is still the service's sentence.
- **Other tools' files beside a model** (A1111's, LoRA Manager's, Stability Matrix's,
  `.civitai.info`, and our own records) are read through a 4 MiB limit and decoded loosely: an id
  must be a positive number, a hash 64 hex, a picture's link and a record's page https, the
  pictures the first 100 (as a service's answer is cut to), and text is cut short. What a
  model's row keeps of the page and the pictures is held to the same, as it is written and as
  it is read: a row may be older than a rule. Each
  reader is fuzzed. A Civitai identity one names is taken only when the model's own SHA256
  matches the hash it gives. A hand link in our own record is read by the rule an export is
  read back by (a service's page with a file's ids, its file's name plain text of at most 255
  characters): one that isn't says nothing for any service.
- **Identify** takes a service's word for a file only when the model's own SHA256 is the one
  the service has for that file (an AutoV1 or a name and size only find it). Civitai is asked
  by a hash (checked as 64 or 8 hex); Hugging Face is sent the file's name, and when no service
  knows its bytes both are sent a search for its name (what its header calls it, else its file's
  name, without the folder it is in): the person asks for that with Identify, or with its
  background setting, which is off by default. What a search answers is checked as a link would
  be (a repository's id read as `org/name`, a Civitai model's id a positive number) and its name
  cut short; the pages offered are links we make from those ids, on the service's own site, and
  are offered, never followed or taken. Restore removes only a `.civitai.info` whose SHA256 is
  the one identify wrote, and only our own record.
- **Identify from a link** (`POST /api/models/{id}/identify`) takes the model's id and a link,
  never a path. The link is an address on a service's host in a form that service has, or a
  Civitai AIR, read as Add reads one before any request. Anything else is refused: a direct
  link, as nothing at it proves bytes without the download, and a bare `org/name`, which Add
  takes as a Hugging Face repository but a relative path (`loras/a.safetensors`) reads as too.
  So the requests go only to that service's own host, made from the
  ids the link names, through its client in `internal/httpx` and its pacing, and nothing about
  the file is sent. What the link lists is only where to look: a file there is taken when the
  model's own SHA256, for its file as it is now, is the one the service has for it; a file the
  service has no SHA256 for is never taken, and a name or a size proves nothing. Its refusal is
  kept as any service's is (above). Keeping the page for a file no file there is
  (`POST /api/models/{id}/link`) takes the same two things and reads the link the same way, before any request; the page's
  title and its file's name go into Activity and a plan as one line of at most 100 characters.
- **Other apps' settings** (ComfyUI Desktop's `config.json` and `extra_models_config.yaml`,
  an install's `extra_model_paths.yaml`, Stability Matrix's `library.json` and
  `settings.json`) are read with a size cap (1 MiB, 8 MiB) and never written. A path in
  them is used only when absolute, or, when relative, if it stays inside its folder; a broken
  file is skipped. On Windows an absolute one is used only on a drive: a share
  (`\\host\share\…`, `//host/share/…`) or a device path (`\\?\…`, `\\.\…`, `\??\…`) is never
  listed, from any of these files, so a file can't choose a host the app connects to as the
  person. A drive the person mapped to a share is theirs, and is read. In
  `extra_model_paths.yaml`, a relative `base_path` must stay inside the
  file's folder, and a relative kind folder inside its `base_path` (or the file's folder);
  only `base_path` has `~` and `%VAR%` expanded, as ComfyUI does. The parser reads the subset
  of YAML the files use and refuses the rest (anchors, tags, flow collections), and a file of
  more than 1,000 keys or paths, so a file can't make it do more work than a real one needs.
- **Exports and restores** are JSON only, with a size cap and every field validated; nothing in
  them is a path that gets written to directly. An export is written only where the person chose
  in the window's save dialog, never over a file, and holds no path on this PC; a direct link's
  query and user name (which may sign it) are left out of it. A restore's file is sent by the
  page as data, never by its path, and read strictly: unknown fields, a value of the wrong type,
  a file or folder name no folder holds (empty, `.` or `..`, with a `/` or a NUL, over 255
  characters), a folder that starts or ends with `/` or holds `//`, an identity that isn't a service's, a library folder's or a collection's name with
  a control character, text over its length or not valid text are each refused, naming the field
  (a title, a base or a note keeps what a service gave, tabs and all: it is shown, never used as
  a name, and an export this app wrote reads back: each model is read back before it is written,
  and one that wouldn't be is left out). A file's or folder's name is otherwise whatever a
  library folder can hold, as conventions.md asks of a file we write: on Linux a colon, a
  backslash, a tab or a device's name, so `..\x` and `C:` are read as the names they are
  there. The reader's check of a name guards no path: a name is matched against the names here
  and shown as a name. Written into a sentence (an Activity entry of an export or a restore, a
  refusal, an error), a name from a file or a folder is one line (`apperr.Said`), so its line
  breaks can't end the app's sentence and begin others. What guards one is where a path is made: a folder from the file is a download's
  only when `safepath` takes it (no `..`, drive, backslash or character Windows refuses), else
  the model goes where its kind and base go, and the queue makes the file's name safe as it
  does any. A download it queues goes to a library folder's id
  and a checked relative path, through the queue's own checks, and never from a link in the file
  that is plain HTTP or leads to a loopback or private address: the person didn't type it (see
  "The network"). The preview says so of one that names such an address, and the look-up that
  queues it is not typed (`source.Typed`), so a name that resolves to one is refused there,
  before any request. It only adds what the person
  confirmed in its preview, and refuses when a row changed since.
- **Self-update archives** are checked before they are opened: signature, then hash, then each
  zip entry's name (no absolute paths, no `..`, no folders, only the expected files), then the
  version the zip's `VERSION` file holds: it must be the tag released and newer than the one
  running, so an older release's signed files can't be offered under a newer tag. Each file has
  a size cap. The zip is held in memory from its download until its exe is written, and read
  once (`cmd/release verify` reads its file through one handle): the exe unpacked comes from
  the bytes that were checked, never from a file opened again by name. The new exe's SHA256
  is kept when it is staged and checked again just before the
  swap; the swap starts only that exe, by the path it put it at, and a hand-back only
  `<exe>.old`, the path the swap renamed the old exe to, which puts back only itself, at its
  own path without `.old`. The report file the new exe writes is in the data folder's `update/`
  and says only "started". The swap's journal is a file in the data folder, so no path is taken
  from it: the path it holds is compared as text (its last part must be the copy's name) and
  never handed to the system, not to open and not to look up. The database copy a rollback
  puts back is opened only at the name the swap gives it, in the data folder's `update/`, as a
  plain file and never a link; a journal whose copy has another name, or whose version isn't
  one, is removed, and that start changes nothing else: the database and both exes stay. The
  old exe of a release up to v0.13.5 opens the copy at the path the journal holds, without
  that check, so the new exe hands back only where the copy at the name it built is a plain
  file, and first writes that path into the journal: an old exe is never started with a
  journal that names anything else. The new exe puts that copy back itself before it hands
  back, read through the same check, so the old exe starts on the library it knows.

## Secrets

- Service tokens are stored in `secrets.dat`, encrypted with DPAPI for the current Windows
  user, so a copied portable folder doesn't carry usable tokens. On Linux the file is plain,
  created with mode 0600 as `hf auth login`'s own token file is, like everything else the app
  makes in the data folder ("Files on disk"): other users can't read it,
  but a copy of the data folder carries the tokens. `HF_TOKEN` and `CIVITAI_TOKEN` keep them
  out of the folder there.
- Tokens from `HF_TOKEN` and `CIVITAI_TOKEN` are used and never saved; while one is set, the API
  refuses to set or clear that service's token, which would change nothing. The token
  `hf auth login` saved is read from its file (at most 64 KiB) when needed, and never written or
  copied into `secrets.dat`.
- A token goes only to its own service's hosts, over HTTPS, never after a redirect leaves them.
- Tokens never appear in logs (redacted by value; and, for one the app wasn't told, under the
  names services give one, as a log attribute, as `name=value` and in JSON, and after
  `Bearer`), API responses (only "set", where from and
  the last four characters), exports, records, crash files or the page. The last four tell
  the person which key is set (Settings › Accounts, "••••••••b71c"); they are given only for a
  token of 12 characters or more, so at least 8 stay unknown, and never for a shorter one.
  The page takes a token in a password field that is emptied once it is saved, and keeps nothing of it; a smoke test saves one and looks for it
  in the page's markup, fields, storage and JavaScript heap.
- Signed CDN URLs are credentials too: they are logged without their query, and not stored after
  the download.

## Supply chain and releases

- **Dependencies**: few, pure Go, GPL-compatible, each with a reason in
  [architecture.md](architecture.md). `go.sum` is committed; CI runs `go mod verify` on every pull
  request that is ready and changes more than docs, and `govulncheck` weekly and whenever `go.mod`
  or `go.sum` change. Dependabot proposes updates monthly; a new version is taken after a look
  at its changes, not blindly. Its pull request for a module can't pass: the notices name each
  version, and CI checks them against the exe (architecture.md, "Dependencies"). So the version is
  taken on a branch of ours, with `go.mod`'s `toolchain` moved to the newest patch when
  `govulncheck` names the Go, and the notices made again from a Windows and a Linux build
  (`GOOS=windows` and `GOOS=linux`, then `go run ./cmd/release notices -o` with both); Dependabot's own is closed.
- **CI**: workflows run with read-only permissions by default; third-party actions are pinned to
  a commit hash; secrets are available only to the Release workflow, on tags.
- **Builds** are reproducible from the tag (`-trimpath`, no cgo, the toolchain pinned in
  `go.mod`).
- **Releases** ship `SHA256SUMS` and `SHA256SUMS.sig`, an Ed25519 signature made with a key held
  only by the release workflow. Self-update refuses a
  release whose signature or hash doesn't match, or whose version is older than the running one.
  The new exe is swapped in on restart and the old one kept until the new one has started once.
  The public key is `selfupdate.ReleaseKey` in the source; a build without it doesn't update
  itself. A release is withdrawn (made a draft again) when the previous one can't update to it, or it
  can't roll back a broken build: the Release workflow checks both once it is out, and a check
  stopped or out of time withdraws it too. While the repository is private no app can see
  a release, so neither is checked.
- **Code signing** (Authenticode) isn't planned: SmartScreen warns on the first download of
  each release, and [install.md](install.md) says how to run the app anyway. An update the app installs
  itself doesn't meet the warning, and is checked against the Ed25519 signature.
- The **release environment** holds the signing key, and its deployment rule lets only `v*`
  tags use it: the rule is the repository's setting, so a workflow file changed on a branch
  can't reach the key. Only the Release workflow's release job names the environment and has
  `contents: write`, and it checks the tag is on `main` before it builds. The dry run
  (`dry-run.yml`) is read-only, names no environment, signs with a key it makes and deletes, and
  publishes nothing.
- The **Tag a release** workflow runs only on `main`, and tags only the commit its dry run
  passed on. The job that does has `contents: write` for the tag and
  `actions: write` to start the Release workflow on it, and names no environment: the key stays
  where the release job's rule puts it. The Release workflow started on a tag with `publish`
  doesn't test it again: it trusts the tag, and the owner's approval. Anyone who can run it
  could push the tag themselves.

## Privacy

- No telemetry, analytics or crash upload. The app contacts only the services the person uses,
  the preview hosts, and (if allowed) GitHub for app updates. Identify sends those services the
  hash and name of a file not downloaded here (above), only when the person asks for it;
  Identify from a link sends a service only what the link itself names. Find online sends
  Civitai and Hugging Face the hashes and file names a workflow or picture names for its missing
  models, only when the person presses it. The add box's Search sends Civitai or Hugging Face
  the words typed, only when the person searches. An assistant the person connects can ask for
  the same two (`search_online`, `check_workflow` finding online) without a press.
- An assistant the person connects sees what its tools answer (names, folders, notes, the
  models a workflow needs), and its own provider may keep that; the app sends it nothing else.
- Once a day, while Settings › Automatic's "Check models for new versions" is on, as it is
  until the person turns it off, the app asks without a press: Civitai about the library's
  models that come from it or are linked to it, by their model ids (a version's id where the
  model's isn't known), and Hugging Face about each file that comes from it and isn't on a
  commit, by its repository, branch and path, each with that service's token when one is set.
  No hash, and no name or folder on this PC, goes with them.
- The log's Copy puts log lines on the clipboard, for the person to share by hand: in
  Downloads' Log the lines shown, in Settings › Advanced every line the page holds (the last
  2,000 at most). They are the log's own lines, with tokens redacted and links without their
  query ("Secrets"); they hold the names of models, files and folders, the hosts asked and, in
  the line each start writes, the version, the platform and the data folder's path.

## Reporting a vulnerability

See [SECURITY.md](../SECURITY.md).

## Checklist for every change

- Does it read outside input? Bound its size before reading it (a limited reader, never a whole
  file or body measured after), validate it, and add a fuzz test if it parses.
- Does it add an API route? It goes through the route table (guards, token, body limit), takes
  ids and `{root, path}`, never a filesystem path, and `GET` changes nothing. A change takes a
  JSON body through `decode`; the route sweep (`TestEveryRouteKeepsTheGuards`) proves it.
- Does it write files? Atomically, never over another file without proof, through `safepath`.
- Does it change a model's files? The bytes checked again just before each step, the result
  checked on disk after it, and, for several steps, a journal recovered at start and a test that
  kills a child process at each step.
- Does it touch the network? Through `httpx`, HTTPS, with a body limit; tokens only to their own
  hosts.
- Does it log? No tokens, no signed URLs, no full query strings.
- Does it show outside text in the UI? `textContent` only.
- Does it add a dependency? Reason, license, pure Go, `govulncheck` clean.
