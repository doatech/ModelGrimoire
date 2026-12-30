-- Schema 23, the baseline: the schema v0.12.0 to v0.12.6 left, written as one
-- file. A new database starts here; one at schema 23 is already here; one
-- older is refused (docs/architecture.md, "Migrations").
--
-- Conventions (docs/architecture.md, "Storage"): STRICT tables, INTEGER
-- PRIMARY KEY ids, times as Unix milliseconds (UTC), booleans as 0/1, enums
-- as text with a check, JSON as text with json_valid. Each table has one
-- owning package, named above it; others go through that package.

-- app: small pieces of app state (window place, pane and panel sizes).
CREATE TABLE app_state (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL CHECK (json_valid(value))
) STRICT;

-- library: the library folders. Models, hidden folders, destinations and
-- downloads refer to them by id, so they live here and not in settings.json.
CREATE TABLE roots (
    id       TEXT    PRIMARY KEY CHECK (id GLOB 'r[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]'),
    path     TEXT    NOT NULL UNIQUE COLLATE NOCASE,  -- absolute, chosen through a folder dialog
    label    TEXT    NOT NULL UNIQUE COLLATE NOCASE CHECK (length(label) BETWEEN 1 AND 60), -- root:label in queries
    main     INTEGER NOT NULL DEFAULT 0 CHECK (main IN (0, 1)), -- downloads go to the main one
    position INTEGER NOT NULL,                        -- order in the tree
    added_ms INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

CREATE UNIQUE INDEX roots_one_main ON roots (main) WHERE main = 1;

-- library: folders the person hid; the walk skips them.
CREATE TABLE hidden_folders (
    root_id  TEXT NOT NULL REFERENCES roots (id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL COLLATE NOCASE,
    PRIMARY KEY (root_id, rel_path)
) STRICT, WITHOUT ROWID;

-- library: "send this kind here from now on", per kind and base model.
CREATE TABLE destinations (
    kind     TEXT NOT NULL,
    base     TEXT NOT NULL,                           -- '' for every base
    root_id  TEXT NOT NULL REFERENCES roots (id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL,
    PRIMARY KEY (kind, base)
) STRICT, WITHOUT ROWID;

-- library: one row per model (a file, or a sharded set named by its first file).
-- Kept narrow, since every list and search reads it; what only the inspector
-- shows is in model_details. The update_* columns are Tend's, written through
-- library.
CREATE TABLE models (
    id              INTEGER PRIMARY KEY,
    root_id         TEXT    NOT NULL REFERENCES roots (id) ON DELETE CASCADE,
    rel_path        TEXT    NOT NULL COLLATE NOCASE,  -- forward slashes, inside the root
    name            TEXT    NOT NULL,                 -- file name
    shards          INTEGER NOT NULL DEFAULT 1 CHECK (shards >= 1),
    size            INTEGER NOT NULL CHECK (size >= 0), -- all shards together
    mtime_ms        INTEGER NOT NULL,
    file_key        TEXT,                             -- volume serial and file id, to follow moves
    state           TEXT    NOT NULL DEFAULT 'present' CHECK (state IN ('present', 'missing')),
    kind            TEXT    NOT NULL DEFAULT 'other',
    kind_source     TEXT    NOT NULL DEFAULT '' CHECK (kind_source IN ('', 'header', 'service', 'folder', 'name', 'person')),
    kind_disagrees  INTEGER NOT NULL DEFAULT 0 CHECK (kind_disagrees IN (0, 1)),
    base            TEXT    NOT NULL DEFAULT '',
    format          TEXT    NOT NULL DEFAULT '' CHECK (format IN ('', 'safetensors', 'gguf', 'pickle', 'onnx', 'other')),
    precision       TEXT    NOT NULL DEFAULT '',
    dim             INTEGER,                          -- LoRA network dim
    fingerprint     TEXT,
    autov1          TEXT,
    sha256          TEXT,
    sha256_mtime_ms INTEGER,                          -- the modified time the hash was computed for
    identity        TEXT CHECK (identity IS NULL OR json_valid(identity)), -- canonical JSON
    source          TEXT    NOT NULL DEFAULT '' CHECK (source IN ('', 'civitai', 'huggingface', 'modelscope', 'direct')),
    title           TEXT    NOT NULL DEFAULT '',
    version_name    TEXT    NOT NULL DEFAULT '',
    version_num     REAL,                             -- read from version_name (v1.2 → 1.2); NULL when it has none
    triggers        TEXT    NOT NULL DEFAULT '',      -- trigger words, comma-separated
    service_adult   INTEGER NOT NULL DEFAULT 0 CHECK (service_adult IN (0, 1)),
    adult           INTEGER CHECK (adult IS NULL OR adult IN (0, 1)), -- the person's mark; NULL: as the service says
    has_record      INTEGER NOT NULL DEFAULT 0 CHECK (has_record IN (0, 1)),
    has_preview     INTEGER NOT NULL DEFAULT 0 CHECK (has_preview IN (0, 1)), -- a picture beside it or a cached sample
    update_state    TEXT    NOT NULL DEFAULT '' CHECK (update_state IN ('', 'update', 'gone')),
    update_to       TEXT CHECK (update_to IS NULL OR json_valid(update_to)),     -- the newer version: identity, name, number
    update_skip     TEXT CHECK (update_skip IS NULL OR json_valid(update_skip)), -- the version skipped; older ones are skipped too
    checked_ms      INTEGER,                          -- the last update check
    note            TEXT    NOT NULL DEFAULT '',
    mark            TEXT    NOT NULL DEFAULT '' CHECK (mark IN ('', 'keep', 'remove')),
    used_count      INTEGER NOT NULL DEFAULT 0,
    last_used_ms    INTEGER,
    added_ms        INTEGER NOT NULL,
    seen_ms         INTEGER NOT NULL,                 -- last scan that found it
    search          TEXT    NOT NULL DEFAULT '',      -- folded words for plain-word search
    -- The names, sizes and times of the files beside the model when they
    -- were last read, hashed, so a scan reads them again only when they change.
    besides         TEXT    NOT NULL DEFAULT '',
    -- The folder the model is in, up to its last slash: grouped through
    -- models_dir, not computed from every path at each read.
    dir             TEXT GENERATED ALWAYS AS (rtrim(rel_path, replace(rel_path, '/', ''))) VIRTUAL,
    -- Which reading of its header the row holds: a scan reads again a file
    -- whose row is behind the build's reading.
    header_read     INTEGER NOT NULL DEFAULT 0,
    -- A page the person keeps for a file whose bytes the page's file doesn't
    -- have (docs/spec.md, § 7 "Identify"): that file's identity, as identity
    -- holds one, and its name there. Never a row's identity too, so nothing
    -- that reads identity as proof of a model's bytes reads a hand link.
    linked          TEXT CHECK (linked IS NULL OR (json_valid(linked) AND identity IS NULL)),
    linked_file     TEXT    NOT NULL DEFAULT '',
    -- The host of the page the model's details came from, as our record names
    -- it (civitai.com or civitai.red for Civitai's), '' for none known.
    site            TEXT    NOT NULL DEFAULT '',
    UNIQUE (root_id, rel_path)
) STRICT;

CREATE INDEX models_added ON models (added_ms);
CREATE INDEX models_size ON models (size);
CREATE INDEX models_update ON models (update_state) WHERE update_state != '';
CREATE INDEX models_sha256 ON models (sha256) WHERE sha256 IS NOT NULL;
CREATE INDEX models_fingerprint ON models (fingerprint) WHERE fingerprint IS NOT NULL;
CREATE INDEX models_file_key ON models (file_key) WHERE file_key IS NOT NULL;
CREATE INDEX models_identity ON models (identity) WHERE identity IS NOT NULL;
-- The Hugging Face or ModelScope repository a model's identity names.
CREATE INDEX models_repo ON models (json_extract(identity, '$.service'), json_extract(identity, '$.repo'));
CREATE INDEX models_dir ON models (root_id, dir, size);
-- The present models' sizes by folder (where the space goes), read in the
-- index's order. Through models_dir the sum read the missing rows too.
CREATE INDEX models_present_dir ON models (root_id, dir, size) WHERE state = 'present';
-- sort:used and sort:-used read the models in this order, the newest last on
-- a tie, rather than sorting every model. Nothing filters or sorts by the last
-- use alone: unused:<age> compares it with when the model was added.
CREATE INDEX models_used ON models (used_count, last_used_ms);
-- Models by their file's name, whatever its case: where a model of a file's
-- name is, for a file placed.
CREATE INDEX models_name ON models (name COLLATE NOCASE);
-- Nearly every model is present, so an index led by state turned a read of
-- the present models into a lookup per row, and the planner took it for any
-- state = 'present'. Kind and base lead instead, and the present models'
-- sizes by kind and base (where the space goes) are one covering index.
CREATE INDEX models_kind_base ON models (kind, base);
CREATE INDEX models_present_kind_base ON models (kind, base, size) WHERE state = 'present';
-- The missing models, by name: what Tend's Missing list windows, without
-- reading every row (a folder renamed outside the app makes thousands).
CREATE INDEX models_missing ON models (name COLLATE NOCASE, id) WHERE state = 'missing';
-- The models no service is known for and no page is kept for, of one file,
-- present, by name: what Tend's Unidentified list counts and windows.
CREATE INDEX models_unidentified ON models (name COLLATE NOCASE, id)
    WHERE identity IS NULL AND linked IS NULL AND state = 'present' AND shards = 1;
-- The models of Civitai's by the site their details came from: what reading
-- again counts, without reading every row.
CREATE INDEX models_site ON models (site, id) WHERE source = 'civitai';

-- library: what only the inspector shows, read one model at a time.
CREATE TABLE model_details (
    model_id INTEGER PRIMARY KEY REFERENCES models (id) ON DELETE CASCADE,
    header   TEXT CHECK (header IS NULL OR json_valid(header)), -- the header summary; an embedded thumbnail goes to cache/, not here
    meta     TEXT CHECK (meta IS NULL OR json_valid(meta))      -- the service's description, versions and samples
) STRICT;

-- The Civitai model a description names: our record's, else another tool's
-- file's. The Versions tab finds a model's other files by it.
CREATE INDEX model_details_civitai_model ON model_details (
    coalesce(json_extract(meta, '$.modelId'), json_extract(meta, '$.civitai.Model')));

-- library: named sets of models. Favourites always exists.
CREATE TABLE collections (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 60),
    builtin    TEXT    NOT NULL DEFAULT '' CHECK (builtin IN ('', 'favourites')),
    created_ms INTEGER NOT NULL
) STRICT;

INSERT INTO collections (name, builtin, created_ms) VALUES ('Favourites', 'favourites', unixepoch() * 1000);

CREATE TABLE collection_models (
    collection_id INTEGER NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
    model_id      INTEGER NOT NULL REFERENCES models (id) ON DELETE CASCADE,
    added_ms      INTEGER NOT NULL,
    PRIMARY KEY (collection_id, model_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX collection_models_model ON collection_models (model_id);

-- library: saved queries and the open view tabs.
CREATE TABLE views (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    query        TEXT    NOT NULL,
    saved        INTEGER NOT NULL CHECK (saved IN (0, 1)),
    tab_position INTEGER,                             -- NULL when not open as a tab
    created_ms   INTEGER NOT NULL
) STRICT;

-- library: a model being moved or renamed, its files from and to as absolute
-- paths, and how far it got: copying to <name>.moving beside where each goes
-- (undone: the copies are removed), or placing them (finished). No foreign
-- key: a model removed meanwhile still leaves files to tidy.
CREATE TABLE moves (
    model_id INTEGER PRIMARY KEY,
    plan     TEXT    NOT NULL CHECK (json_valid(plan)),
    phase    TEXT    NOT NULL CHECK (phase IN ('copying', 'placing'))
) STRICT;

-- library: a model whose file is being made another name of a kept model's
-- file (link), or given its own copy again (separate): its file and the
-- temporary name beside it, as absolute paths, the kept file, and for a link
-- the SHA256 the two share. No foreign key: a model removed meanwhile still
-- leaves a file to tidy.
CREATE TABLE links (
    model_id INTEGER PRIMARY KEY,
    op       TEXT    NOT NULL CHECK (op IN ('link', 'separate')),
    path     TEXT    NOT NULL,
    temp     TEXT    NOT NULL,
    keeper   TEXT    NOT NULL,
    sha256   TEXT    NOT NULL DEFAULT ''
) STRICT;

-- library: what a model was before identify filled it in, so Restore can put
-- it back: the identity identify gave it (a restore checks it still has
-- it), our record's bytes before (NULL when it had none), whether identify
-- wrote our record, the SHA256 of the .civitai.info it wrote beside it (''
-- for none), and the details a service's word changes, as JSON.
CREATE TABLE identified (
    model_id      INTEGER PRIMARY KEY REFERENCES models (id) ON DELETE CASCADE,
    identity      TEXT    NOT NULL,
    record        BLOB,
    wrote_record  INTEGER NOT NULL CHECK (wrote_record IN (0, 1)),
    info_sha256   TEXT    NOT NULL DEFAULT '',
    was           TEXT    NOT NULL CHECK (json_valid(was)),
    identified_ms INTEGER NOT NULL,
    -- The SHA256 of the .civitai.info a read again is writing over identify's
    -- own, '' for none: kept beside info_sha256 until the file is written, so
    -- whatever a stop leaves there, Restore knows it for identify's.
    info_pending  TEXT    NOT NULL DEFAULT ''
) STRICT;

-- library: each path a model had, written with the change that left it, and
-- gone with the model. rel_path is inside the root, with forward slashes;
-- name is its file name, which matching looks it up by.
CREATE TABLE former_names (
    model_id INTEGER NOT NULL REFERENCES models (id) ON DELETE CASCADE,
    root_id  TEXT    NOT NULL,
    rel_path TEXT    NOT NULL COLLATE NOCASE,
    name     TEXT    NOT NULL COLLATE NOCASE,
    left_ms  INTEGER NOT NULL,
    PRIMARY KEY (model_id, root_id, rel_path)
) STRICT;

CREATE INDEX former_names_name ON former_names (name);

-- queue: the download queue and its history.
CREATE TABLE downloads (
    id           INTEGER PRIMARY KEY,
    state        TEXT    NOT NULL CHECK (state IN ('queued', 'needs_you', 'downloading', 'waiting', 'paused', 'failed', 'done', 'cancelled')),
    position     REAL    NOT NULL,                     -- queue order; a move takes a value between neighbours
    identity     TEXT    NOT NULL CHECK (json_valid(identity)),
    source       TEXT    NOT NULL CHECK (source IN ('civitai', 'huggingface', 'modelscope', 'direct')),
    url          TEXT    NOT NULL,                     -- what the person gave, without user:password; a signed query stays, resuming needs it
    title        TEXT    NOT NULL DEFAULT '',
    file_name    TEXT    NOT NULL,
    dest_root    TEXT REFERENCES roots (id) ON DELETE SET NULL, -- NULL while it needs a folder
    dest_path    TEXT,
    size         INTEGER CHECK (size IS NULL OR size >= 0), -- NULL when the server won't say
    done_bytes   INTEGER NOT NULL DEFAULT 0 CHECK (done_bytes >= 0),
    sha256       TEXT,                                 -- expected, from the service
    etag         TEXT,
    attempts     INTEGER NOT NULL DEFAULT 0,
    retry_at     INTEGER,                              -- when a failed download tries again by itself
    error_code   TEXT    NOT NULL DEFAULT '',
    error_text   TEXT    NOT NULL DEFAULT '',
    info         TEXT CHECK (info IS NULL OR json_valid(info)), -- the resolved description, for the record
    model_id     INTEGER REFERENCES models (id) ON DELETE SET NULL,
    created_ms   INTEGER NOT NULL,
    started_ms   INTEGER,
    finished_ms  INTEGER,
    removed_ms   INTEGER,                              -- "Remove from list": history only from then on
    -- The kind and base it was placed by, how its header and its service read
    -- it, and its version, which a name that is taken gets first.
    kind         TEXT    NOT NULL DEFAULT '',
    base         TEXT    NOT NULL DEFAULT '',
    reading      TEXT CHECK (reading IS NULL OR json_valid(reading)),
    version      TEXT    NOT NULL DEFAULT '',
    -- Whether its SHA256 was compared with the one its service gave: the row
    -- keeps the hash it was read with in any case.
    hash_checked INTEGER NOT NULL DEFAULT 0 CHECK (hash_checked IN (0, 1)),
    -- Whether its link was one the person typed to their own network, decided
    -- once as it was added (docs/security.md, "The network").
    local        INTEGER NOT NULL DEFAULT 0 CHECK (local IN (0, 1))
) STRICT;

-- The same identity can't be queued twice while unfinished. A failed download
-- is unfinished: it retries by itself or waits for Retry.
CREATE UNIQUE INDEX downloads_open_identity ON downloads (identity)
    WHERE state NOT IN ('done', 'cancelled');
CREATE INDEX downloads_state_position ON downloads (state, position);
CREATE INDEX downloads_finished ON downloads (finished_ms) WHERE finished_ms IS NOT NULL;
-- Where the last download of a kind and base went.
CREATE INDEX downloads_kind_base ON downloads (kind, base, finished_ms) WHERE state = 'done';
-- Deleting a model sets its downloads' model_id to NULL: without an index,
-- every delete would read the whole download history.
CREATE INDEX downloads_model ON downloads (model_id) WHERE model_id IS NOT NULL;
-- The queue (in its order) and history (newest first, scanned backwards).
CREATE INDEX downloads_queue ON downloads (position) WHERE removed_ms IS NULL;
CREATE INDEX downloads_history ON downloads (removed_ms) WHERE removed_ms IS NOT NULL;

-- queue: the variant picked last time for a base model (precision, pruned or
-- full, format), ticked first next time.
CREATE TABLE variant_choices (
    base   TEXT PRIMARY KEY,
    choice TEXT NOT NULL CHECK (json_valid(choice))
) STRICT, WITHOUT ROWID;

-- jobs: background work and its history. One disk job and one network job run
-- at a time; light ones run beside them.
CREATE TABLE jobs (
    id          INTEGER PRIMARY KEY,
    kind        TEXT    NOT NULL,
    lane        TEXT    NOT NULL CHECK (lane IN ('disk', 'network', 'light')),
    state       TEXT    NOT NULL CHECK (state IN ('queued', 'running', 'done', 'failed', 'cancelled')),
    title       TEXT    NOT NULL,
    by_person   INTEGER NOT NULL CHECK (by_person IN (0, 1)),
    progress    TEXT CHECK (progress IS NULL OR json_valid(progress)),
    error_code  TEXT    NOT NULL DEFAULT '',
    error_text  TEXT    NOT NULL DEFAULT '',
    created_ms  INTEGER NOT NULL,
    started_ms  INTEGER,
    finished_ms INTEGER
) STRICT;

CREATE INDEX jobs_state ON jobs (state, by_person DESC, id);

-- jobs: the Activity list, things worth knowing (a download finished, an update
-- found, a rule applied). Every service adds to it through jobs.
CREATE TABLE activity (
    id      INTEGER PRIMARY KEY,
    time_ms INTEGER NOT NULL,
    kind    TEXT    NOT NULL,                         -- download.done, update.found, rule.applied, …
    text    TEXT    NOT NULL,                         -- a sentence for people
    ref     TEXT CHECK (ref IS NULL OR json_valid(ref)) -- what it's about: {"model": 41}, {"download": 12}, {"job": 7}
) STRICT;

CREATE INDEX activity_time ON activity (time_ms);

-- tend: files a scan found that no model is (library.Leftover): partial files
-- of no download, files beside no model, records with no model, copies no
-- move names. Kept between scans, so an item's id holds while its file does.
CREATE TABLE tend_leftovers (
    id       INTEGER PRIMARY KEY,
    root_id  TEXT REFERENCES roots (id) ON DELETE CASCADE, -- NULL: in the records folder
    rel_path TEXT    NOT NULL,                  -- inside its root or the records folder, forward slashes
    path     TEXT    NOT NULL,                  -- absolute, as the scan found it
    key      TEXT    NOT NULL UNIQUE,           -- the path lower-cased, as Windows tells files apart
    reason   TEXT    NOT NULL CHECK (reason IN ('partial', 'beside', 'record', 'moving')),
    size     INTEGER NOT NULL CHECK (size >= 0),
    mtime_ms INTEGER NOT NULL,                  -- when it was last written
    found_ms INTEGER NOT NULL
) STRICT;

CREATE INDEX tend_leftovers_reason ON tend_leftovers (reason, mtime_ms);

-- tend: items taken off a list for good (Keep): by the list's kind and the
-- item's key, a model's id or a leftover's key.
CREATE TABLE tend_kept (
    kind    TEXT    NOT NULL,
    key     TEXT    NOT NULL,
    kept_ms INTEGER NOT NULL,
    PRIMARY KEY (kind, key)
) STRICT, WITHOUT ROWID;

-- tend: a model kept off a list is kept by its id, and SQLite gives the next
-- new model the highest id once its row goes: the keep goes with the row, as
-- tend_space's rows do, so no new model is kept off by chance.
CREATE TRIGGER tend_kept_model_gone AFTER DELETE ON models BEGIN
    DELETE FROM tend_kept WHERE kind IN ('space', 'updates', 'missing', 'unidentified') AND key = CAST(old.id AS TEXT);
END;

-- tend: Space's list as last worked out, a row for each of a model's reasons.
-- Worked out again after the models change, off the read path: reading it is
-- a window of an index. Its order is what each row frees and its model's
-- name, folded, so a work-out writes only the rows that changed. Unused files
-- and hard links are never a model's row in the whole list (spec § 7), and a
-- model kept off the list has no rows.
CREATE TABLE tend_space (
    model_id INTEGER NOT NULL REFERENCES models (id) ON DELETE CASCADE,
    reason   TEXT    NOT NULL CHECK (reason IN ('duplicate', 'fp32', 'older', 'marked', 'unidentified', 'unused', 'linked')),
    first    INTEGER NOT NULL CHECK (first IN (0, 1)), -- the row the whole list shows: the model's first reason but unused and linked
    of_id    INTEGER REFERENCES models (id) ON DELETE CASCADE, -- what it is weighed against: the copy kept, the fp16 one, the newer version
    why      TEXT    NOT NULL,
    note     TEXT    NOT NULL,
    fixes    TEXT    NOT NULL,                         -- comma-separated, the suggested one first
    frees    INTEGER NOT NULL,                         -- bytes the suggested fix frees; less than 0 takes them
    safe     INTEGER NOT NULL CHECK (safe IN (0, 1)),
    lname    TEXT    NOT NULL,                         -- the model's name, folded: the order after what it frees
    PRIMARY KEY (model_id, reason)
) STRICT, WITHOUT ROWID;

CREATE INDEX tend_space_first ON tend_space (first, frees DESC, lname, model_id);
CREATE INDEX tend_space_reason ON tend_space (reason, frees DESC, lname, model_id);
CREATE INDEX tend_space_of ON tend_space (of_id) WHERE of_id IS NOT NULL;

-- tend: what the last look-up of a model no service is known for found, for
-- its file as it was then (a file changed since is looked up again): the
-- pages offered to look at, a JSON array of {title, url}, empty for none, and
-- the Civitai site it asked.
CREATE TABLE tend_lookups (
    model_id  INTEGER PRIMARY KEY REFERENCES models (id) ON DELETE CASCADE,
    size      INTEGER NOT NULL,
    mtime_ms  INTEGER NOT NULL,
    looked_ms INTEGER NOT NULL,
    pages     TEXT    NOT NULL CHECK (json_valid(pages)),
    site      TEXT    NOT NULL DEFAULT ''
) STRICT;

-- tend: when each automatic rule last ran (docs/spec.md, § 7 "Automatic
-- rules").
CREATE TABLE tend_rules (
    rule   TEXT    PRIMARY KEY CHECK (rule IN ('updates', 'links', 'leftovers')),
    ran_ms INTEGER NOT NULL
) STRICT;

-- tend: a model of Civitai's that a site was asked to read again and
-- refused (no such version or file there now, or one it shows only on its
-- own pages): it keeps what it had, and isn't offered again for that site
-- while it is the file asked for (identity: the model's file's, or the
-- page's file's it is linked to by hand).
CREATE TABLE tend_reread (
    model_id INTEGER PRIMARY KEY REFERENCES models (id) ON DELETE CASCADE,
    site     TEXT    NOT NULL,
    asked_ms INTEGER NOT NULL,
    identity TEXT    NOT NULL DEFAULT ''
) STRICT;

-- workflow: each picture read in the output folders, by its path, with the
-- size and time it was read at (read again when either changes) and the
-- models it names, as read ([{name, kind, hash, short}]), matched again when
-- the library changes.
CREATE TABLE outputs (
    id       INTEGER PRIMARY KEY,
    path     TEXT    NOT NULL UNIQUE COLLATE NOCASE, -- absolute, inside an output folder
    size     INTEGER NOT NULL,
    mtime_ms INTEGER NOT NULL,
    names    TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(names))
) STRICT;

-- workflow: which models each picture used, with the picture's time, for a
-- model's newest pictures. Gone with the picture or the model.
CREATE TABLE output_uses (
    model_id  INTEGER NOT NULL REFERENCES models (id) ON DELETE CASCADE,
    output_id INTEGER NOT NULL REFERENCES outputs (id) ON DELETE CASCADE,
    mtime_ms  INTEGER NOT NULL,
    PRIMARY KEY (model_id, output_id)
) STRICT;

CREATE INDEX output_uses_newest ON output_uses (model_id, mtime_ms DESC);
CREATE INDEX output_uses_output ON output_uses (output_id);
