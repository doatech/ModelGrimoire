# HTTP API

The contract between the UI and the server. Both ship in the same exe, so the API is not
versioned: a change updates the server, the UI and this file in one commit. Security rules are
in [security.md](security.md); this file is about shape.

## Conventions

- **Where**: `http://127.0.0.1:<port>/api/…`. Everything else under `/` is the UI's static files,
  each with `Cache-Control: no-cache` and an `ETag` of its bytes: the page asks again on each load
  and is answered 304 for a file it has.
- **Auth**: every `/api/` request carries `X-Grimoire-Token: <token>`; without it, 401.
- **Bodies** are JSON (`Content-Type: application/json`, else 415), UTF-8, at most 1 MiB unless a
  route says otherwise. Unknown fields are refused (400), so a typo in the UI fails loudly.
  A body has 30 s for each MiB its route takes to arrive, and a request refused before its
  body is read (401, 403, 415, 421) closes its connection
  ([security.md](security.md#the-local-server), 9).
- **Names**: `camelCase` fields. Ids are JSON numbers (all below 2^53). Times are RFC 3339 strings
  in UTC, to the millisecond, with trailing zeros of the fraction left out
  (`2026-10-28T14:02:31.25Z`, `2026-10-28T14:02:31Z`). Sizes and speeds are numbers in bytes
  and bytes per second; the UI formats them. Durations are milliseconds.
- **Folders** are `{"root": "r1a2b3c4d", "path": "loras/SDXL"}`: a root id and a relative path
  with forward slashes, `""` for the root itself. Never a filesystem path.
- **Methods**: `GET` reads and changes nothing. `POST` creates or runs an action, `PUT` replaces,
  `PATCH` changes some fields, `DELETE` removes.
- **Actions** on one item: `POST /api/<things>/{id}/<action>`. On many: `POST
  /api/<things>/<action>` with either `{"ids": [1, 2]}` or `{"query": "kind:lora unused:90d"}`
  (exactly one); a query may add `"except": [3, 4]`, which is how "select all, then untick a few"
  is sent, and `"range": [100, 15099]`, the rows from the first to the last (from 0) in the
  query's order as its windows give them, which is how Shift selects rows the page hasn't read
  (`except` then leaves some of them out). A range taken from a grouped list adds `"group"`
  (`added`, `kind`, `base` or `folder`, as `GET /api/models` takes it): its rows are counted in
  that list's order, group by group; a `group` without a range is refused (400 `invalid`,
  `group`). A range also sends back the list's `at`, the clock it was read by, so "this week"
  and a query's days name the rows it showed (the server's clock when left out; `at` without
  a range is 400 `invalid`, `at`). A range, like a query alone, takes any number of rows; one past the end takes the
  rows there are. An action that can't fail item by item
  (adding to a collection) answers how many changed; others list a result per item:

  ```json
  {"results": [{"id": 1, "ok": true}, {"id": 2, "error": {"code": "in_use", "message": "…"}}]}
  ```

  Work that takes more than a moment answers 202 with `{"job": 17}`; progress arrives as
  `job.*` events.
- **Lists** take `offset` and `limit` (at most 1,000) and answer with a window:

  ```json
  {"total": 64, "offset": 0, "items": [ … ]}
  ```

- **Two-step destructive actions.** Deleting files or applying a Tidy up plan first asks for a
  preview (`…/preview`), which answers with exactly what will happen and a `confirm` value; the
  action then needs that value. A stale preview (anything changed) is refused with 409.
- **Consistency with events.** Every response carries `X-Grimoire-Seq`, the sequence number of the
  last event published before the read. See [Events](#events).

## Errors

```json
{"error": {"code": "invalid", "message": "Connections must be between 1 and 64.", "field": "downloads.connections"}}
```

`code` is stable and meant for code; `message` is a sentence for people; `field` names the input
at fault when there is one; `link`, when there is one, is a service's page that helps (accept a
gated model's terms, buy a file, wait for its early access), opened outside after asking. A query
that can't be read adds `at`, `{start, length}`: where in the text it goes wrong, in UTF-16 units
as JavaScript counts them; its `field` is where the request carries the query, `q` for a `GET`
(the query string) and `query` for every other method (the JSON body). The wrapper around every
route writes that answer: a handler only returns the error.

| Status | Code | When |
|---|---|---|
| 400 | `bad_request`, `invalid` | Malformed JSON, unknown field, a value out of range, a body that took too long to arrive |
| 401 | `unauthorized` | Missing or wrong token |
| 403 | `cross_origin` | A request from another site |
| 404 | `not_found` | Unknown route or id |
| 409 | `conflict`, `stale`, `busy` | Not possible in the current state; a preview went stale; the item is in use |
| 413 | `too_large` | Body over the route's limit |
| 415 | `not_json` | A body that isn't JSON |
| 421 | (plain text) | The `Host` isn't this server |
| 500 | `internal` | A bug; the details are in the log |
| 502 | `service_error` | A service answered with something unusable |
| 503 | `unreachable` | A service can't be reached (the network may be down) |
| 504 | `service_timeout` | A service took too long |

Services and downloads add their own codes (`token_needed`, `early_access`, `range_ignored`,
`hash_mismatch`, …); they are listed with their packages and in the spec.

## Events

`GET /api/events` is a stream of
[server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html), read with
`fetch` (so it can carry the token header):

```
retry: 2000

id: 1041
event: hello
data: {"run": "k3j9…", "seq": 1041}

id: 1042
event: download.progress
data: {"id": 12, "doneBytes": 4620000000, "speed": 41300000, "eta": 58000}

: ping
```

- `id` is the event's sequence number: it rises by one per event within a run. `run` changes on
  every launch.
- **Published after the commit.** A change is announced only once it is in the database, so a
  read made on hearing an event sees it. Changes written in one transaction are announced in one
  event per kind of change: removing a library folder sends `models.removed`, then
  `roots.changed`. A running job's progress is the exception: it is kept in memory, and reads include it.
- A comment line (`: ping`) every 15 seconds keeps the connection alive.
- **Keeping in step.** The page connects first and buffers events; then it loads what it shows
  (each read says its `X-Grimoire-Seq`); then it applies buffered and new events whose `id` is
  greater than the read's. After a reconnect with the same `run` it reloads what it shows the
  same way; a new `run` means a full reload.
- **Events carry the new state**, not a change to apply ("the download is now 4.62 GB done",
  not "add 1 MB"). Applying one twice, or after a read that already includes it, is harmless.
- **Slow readers** are dropped: the server sends `resync` and closes; the page reconnects at
  once, without saying the connection was lost, and the `hello` that follows reloads it, once.
- **Throttled at the source**: download progress at most twice a second per download, scan and
  job progress a few times a second.

| Event | Data |
|---|---|
| `hello` | `{run, seq}` |
| `resync` | `{}`; reload everything shown |
| `app.open` | `{link}`: a second launch handed over a `modelgrimoire://` link |
| `clipboard.link` | `{url, service}`: a service's link was copied while the window was at the back (spec § 3, "Inputs") |
| `settings.changed` | the new settings |
| `log.line` | `{seq, time, level, component, message, attrs}`: `level` `debug`, `info`, `warn` or `error` |
| `activity.added` | the Activity entry; the page places it by `id` |
| `job.added`, `job.changed`, `job.done` | the job: added, changed (started, gave way, progress, stopping), ended |
| `download.added`, `download.changed` | the download; one moved to history has `removed` set, and leaves the queue. A download's row is never deleted, so no event removes one |
| `download.progress` | `{id, doneBytes, speed, eta, connections}` |
| `downloads.held` | `{held}`: why the whole queue waits now changed, as `GET /api/downloads` says it |
| `models.changed` | `{ids}`: models added or changed, one event per committed batch (a scan sends one per 500); an update check names only the models whose update it changed |
| `models.removed` | `{ids}` |
| `roots.changed` | `{items}`: the library folders, as `GET /api/roots` answers, after one is added, changed or removed |
| `library.changed` | `{roots}`: counts or folders changed (after a scan that changed anything); reload the tree |
| `collections.changed` | `{items}`: the collections, as `GET /api/collections` answers, after one is added, renamed or removed, or its models change |
| `views.counted` | `{items}`: every view's `{id, query, count}`, counted again after the library changed, when a count changed. The page takes a count only for a view whose query is still that one |
| `host.changed` | `{host, inUse, limit, waitUntil}`: a service's API requests under way against its limit, and the end of a pause it asked for (`null` for none). No event marks a pause's end: the page drops it at `waitUntil` |
| `outputs.read` | `{pictures, models}`: a read of the output folders ended: the pictures in them, and the models they used |
| `tend.changed` | `{kind}`: a Tidy up list changed |
| `tend.rules` | `{rule}`: an automatic rule ran (`GET /api/tend/rules` says when) |
| `update.available` | `{version, notes}`: a check found a newer release |
| `update.changed` | the app update status, as `GET /api/update` answers |

**Models in a list.** A model event says which ids changed, not where they belong: whether a
model now matches the open view's query, and where it sorts, is the server's to say. So on
`models.changed` or `models.removed` the page reads the rows it shows again at once if any of
those ids are among them, and otherwise reads them and the total again at most once per 500 ms,
as any change may add a model to the query or take one out. It never filters or sorts on its
own. The tree is read again at most once a second after a change; the views' counts come
counted in `views.counted`.

## Routes and shapes

The code is the source of truth for each route and shape, and this file doesn't repeat it:

- **Routes**: `internal/server/routes.go` lists every route, one line each, so each gets the same
  guards. Its handler is in the area's file beside it (`roots.go`, `downloads.go`, `tend.go`, …),
  with the request it reads, its limits and the errors it answers.
- **Shapes** are Go structs in the package that owns them (a model in `internal/library`, a job in
  `internal/jobs`, a download in `internal/queue`, a Tidy up item and plan in `internal/tend`, an
  export in `internal/export`), their fields' meaning in comments beside them. The UI reads them
  as they are (`web/static/js/core/api.js`, and the fake API in `js/test/`).
- **What holds them**: each route's tests in `internal/server`, and the UI's tests against the
  fake API.

Rules every route keeps, beyond the conventions above:

- **Folders by dialog, never by path.** A route that adds a folder takes `{dialog: true}`, a
  pick or an install's id, never a path; it answers 204 when the dialog is cancelled, 409 `busy`
  while another folder dialog is open, and 409 `conflict` where there is no window. Paths in an
  answer are for showing only. Settings' folder paths can be cleared or removed through
  `PUT /api/settings`, never added or changed.
- **Saves against a revision.** Settings are saved whole against the revision read; another
  revision is refused with 409 `stale`.
- **Lengths are the server's.** A limit on text counts bytes or characters, as the route says,
  never UTF-16 units.
- **Tokens never leave.** Accounts answer whether a token is set, where from, and its last four
  characters (none for a token under 12), never the token.
- **Links are kept without their query or user name**, which may hold a token.
- **A Tidy up pick names its row.** An item of `POST /api/tend/plan` is `{kind, id, fix}` and the
  `reason` of the row it was picked on, as the list gave it. Free up space plans the pick under
  that reason alone and lists it as refused when the model isn't under it now; without `reason`
  the pick stands for the reason the whole list shows the model under (spec § 7, "Plans").
