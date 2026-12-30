// The add box's list (docs/spec.md, § 3 "Inputs"; docs/design.md, "The add
// box"): the links given to it, each looked up on its own, up to three at
// once, a row each. It holds no elements; the box draws it.
//
// An entry is a link, kept by its key, so the same thing named two ways is
// one entry, and one row. Its answer's files are offered as choices: the
// variants of a version, the quantisations of a GGUF repo, the one model of a
// repo with its config files; a repo of several models ticks none, and its
// row asks the person to pick its files. A row queued leaves the list.

import { ApiError } from '../../core/api.js';

export const AT_ONCE = 3;
export const MOST = 1000; // links read from what is given at once

const WEIGHTS = new Set(['.safetensors', '.sft', '.ckpt', '.pt', '.pth', '.gguf', '.onnx', '.bin']);
const extOf = (name) => (name.match(/\.[^./]+$/)?.[0] ?? '').toLowerCase();

// isWeights says whether a file is a model's weights rather than its config,
// as the server says it (a .bin only from 1 MiB).
export const isWeights = (f) => WEIGHTS.has(extOf(f.name)) && (extOf(f.name) !== '.bin' || f.size >= 1 << 20);

// stem is a model file's name without its shard number and extension.
const stem = (f) => [f.dir, f.name.replace(/-\d{3,5}-of-\d{3,5}(?=\.[^.]+$)/i, '')].filter(Boolean).join('/');

// choicesOf reads an answer's files into what the file select offers:
// {mode: 'one' | 'pick', options: [{id, files, variant}], extras, start}. In
// 'one' a row takes one option; in 'pick' (a repo of several models) any of
// them, and extras (its config files and readme) as one more.
export function choicesOf(res) {
  const files = res.files.map((f, i) => ({ ...f, i }));
  const weights = files.filter(isWeights);
  const extras = files.filter((f) => !isWeights(f));
  const picked = files.filter((f) => f.picked);
  const groups = (by) => {
    const m = new Map();
    for (const f of weights) {
      const k = by(f);
      if (!m.has(k)) m.set(k, []);
      m.get(k).push(f.i);
    }
    return [...m.entries()];
  };
  if (files.length === 1) return { mode: 'one', options: [{ id: '0', files: [0], variant: files[0].variant }], extras: [], start: '0' };
  const models = groups(stem);
  if (picked.length === 0 && models.length > 1) {
    return { mode: 'pick', options: models.map(([k, idx]) => ({ id: k, files: idx })), extras: extras.map((f) => f.i), start: null };
  }
  // The picked config files and readme go with whichever option is taken.
  const along = extras.filter((f) => f.picked).map((f) => f.i);
  // A variant is a choice: a Civitai file's, or a GGUF quantisation, whose
  // shards go together.
  const byVariant = weights.some((f) => f.variant) ? groups((f) => f.variant || `#${f.i}`) : null;
  let options;
  if (byVariant && byVariant.length > 1) options = byVariant.map(([k, idx]) => ({ id: k, files: [...idx, ...along], variant: res.files[idx[0]].variant }));
  else if (weights.length && picked.length) options = [{ id: 'all', files: picked.map((f) => f.i) }];
  else options = weights.map((f) => ({ id: String(f.i), files: [f.i, ...along], variant: f.variant }));
  if (options.length === 0) options = files.map((f) => ({ id: String(f.i), files: [f.i] }));
  const start = options.find((o) => o.files.some((i) => res.files[i].picked && isWeights(res.files[i])))?.id ?? options[0].id;
  return { mode: 'one', options, extras: [], start };
}

// createAddList keeps the list. resolve(entry) looks a link up (POST
// /api/resolve, typed as the entry says); changed() is called after anything
// changes.
export function createAddList({ resolve, changed, atOnce = AT_ONCE }) {
  let entries = []; // in the order they were given
  const byKey = new Map();
  let running = 0;
  let rows = null; // made again after a change

  const touch = () => {
    rows = null;
    changed();
  };

  // add takes links found in what was given ({url, service, key}, as POST
  // /api/links answers). typed says they are the person's own; held, that
  // they wait until lookAll (a modelgrimoire:// link). A link listed already
  // stays where it is; given again as the person's own, one looked up as
  // not is looked up again as typed.
  function add(found, { typed = false, held = false } = {}) {
    const again = [];
    for (const f of found) {
      let e = byKey.get(f.key);
      if (e) {
        if (typed && !e.typed && !e.queueing) {
          e.typed = true;
          if (e.state !== 'held') again.push(e);
        }
        continue;
      }
      e = { key: f.key, url: f.url, service: f.service, typed, state: held ? 'held' : 'waiting', res: null, error: null, tries: 0, choices: null, choice: null, ticked: new Set(), extras: false, take: true, dest: null, kind: '', failed: null, queueing: false };
      byKey.set(f.key, e);
      entries.push(e);
    }
    for (const e of again) lookAgain(e);
    pump();
    touch();
  }

  // remove leaves an entry out: it leaves the list, and an answer on its way
  // is dropped.
  function remove(e) {
    if (byKey.get(e.key) !== e || e.queueing) return;
    byKey.delete(e.key);
    e.gone = true;
    entries = entries.filter((x) => x !== e);
    touch();
  }

  // lookAll looks up every entry held so far.
  function lookAll() {
    for (const e of entries) if (e.state === 'held') e.state = 'waiting';
    pump();
    touch();
  }

  function lookAgain(e) {
    e.tries++; // an answer to the earlier look is dropped
    e.state = 'waiting';
    e.failed = null;
  }

  // again looks up again the entries which says (by default every one not
  // held or on its way to the queue).
  function again(which = () => true) {
    for (const e of entries) {
      if (e.state === 'held' || e.queueing || !which(e)) continue;
      lookAgain(e);
    }
    pump();
    touch();
  }

  function pump() {
    while (running < atOnce) {
      const e = entries.find((x) => x.state === 'waiting');
      if (!e) return;
      look(e);
    }
  }

  async function look(e) {
    e.state = 'looking';
    const tries = ++e.tries;
    running++;
    let res = null;
    let error = null;
    try {
      res = await resolve(e);
    } catch (err) {
      error = err instanceof ApiError ? err : new ApiError(0, 'internal', 'The link couldn’t be looked up.');
    }
    running--;
    if (!e.gone && tries === e.tries) {
      if (res && !res.files?.length) error = new ApiError(0, 'empty', 'There is no file at this link.');
      e.state = error ? 'failed' : 'done';
      e.error = error;
      if (res && !error) answer(e, res);
      else e.res = null;
      touch();
    }
    pump();
  }

  // answer takes a link's answer. Looked up again, a row keeps the option
  // the person chose (by its id), its folder and its kind.
  function answer(e, res) {
    const had = e.res ? { choice: e.choice, dest: e.dest, kind: e.kind, take: e.take, ticked: e.ticked, extras: e.extras } : null;
    e.res = res;
    e.choices = choicesOf(res);
    e.failed = null;
    pickOption(e, e.choices.start);
    if (had && e.choices.options.some((o) => o.id === had.choice)) {
      pickOption(e, had.choice);
      e.dest = had.dest ?? e.dest;
      e.kind = had.kind || e.kind;
      e.take = had.take;
    }
    if (had && e.choices.mode === 'pick') {
      // A repo of several models takes no option: its ticks say what it is.
      e.ticked = new Set([...had.ticked].filter((id) => e.choices.options.some((o) => o.id === id)));
      e.extras = had.extras;
      e.take = e.ticked.size > 0;
      e.dest = had.dest ?? e.dest;
      e.kind = had.kind || e.kind;
    }
  }

  // rowsNow lists the rows, each marked when another row before it has the
  // same file: that one is left out, as listed already.
  function rowsNow() {
    if (rows) return rows;
    rows = [];
    const first = new Map(); // a file's key → the entry that has it
    for (const e of entries) {
      e.same = null;
      if (e.state === 'done' && !e.queueing) {
        for (const i of filesOf(e)) {
          const k = e.res.files[i].key;
          const had = first.get(k);
          if (had && had !== e) e.same = had;
          else first.set(k, e);
        }
      }
      rows.push(e);
    }
    return rows;
  }

  return {
    add,
    remove,
    lookAll,
    again,
    rows: rowsNow,
    // queued takes a row out of the list: it is in the queue now.
    queued(e) {
      e.queueing = false;
      byKey.delete(e.key);
      e.gone = true;
      entries = entries.filter((x) => x !== e);
      touch();
    },
    get entries() {
      return entries;
    },
    get held() {
      return entries.some((e) => e.state === 'held');
    },
    // busy says whether any link is being looked up or waits to be.
    get busy() {
      return entries.some((e) => e.state === 'waiting' || e.state === 'looking');
    },
    touch,
  };
}

// pickOption makes the row's choice the option with id: its folder is the
// first ranked one when it can go without asking, and a file already here
// starts left out.
export function pickOption(e, id) {
  e.choice = id;
  e.failed = null;
  if (e.choices.mode === 'pick') {
    const f = firstFile(e);
    e.kind = f?.kind ?? '';
    e.dest = f?.folders?.length ? f.folders[0].folder : null;
    e.take = e.ticked.size > 0;
    return;
  }
  const f = firstFile(e);
  e.kind = f.kind;
  e.dest = f.confident && f.folders?.length ? f.folders[0].folder : null;
  e.take = !f.here && !f.refused;
}

// tick ticks or unticks a file of a repo of several models ('extras' for its
// config files and readme); the row is taken while any is ticked. Its kind
// and folder are those of the first ticked file, as pickOption ranks them,
// until the person chooses a folder (placed).
export function tick(e, id) {
  if (id === 'extras') e.extras = !e.extras;
  else if (e.ticked.has(id)) e.ticked.delete(id);
  else e.ticked.add(id);
  e.take = e.ticked.size > 0;
  e.failed = null;
  if (e.placed) return;
  const f = firstFile(e);
  e.kind = f?.kind ?? '';
  e.dest = f?.folders?.length ? f.folders[0].folder : null;
}

export const optionOf = (e) => e.choices?.options.find((o) => o.id === e.choice) ?? null;

// filesOf is the files a row queues, by their index in its answer.
export function filesOf(e) {
  if (!e.res) return [];
  if (e.choices.mode === 'pick') {
    const out = e.choices.options.filter((o) => e.ticked.has(o.id)).flatMap((o) => o.files);
    return e.extras ? [...out, ...e.choices.extras] : out;
  }
  return optionOf(e)?.files ?? [];
}

// firstFile is the model file a row is shown by: its kind, base, folders,
// whether it is here already.
export function firstFile(e) {
  if (!e.res) return null;
  const idx = e.choices.mode === 'pick' ? (filesOf(e).length ? filesOf(e) : e.choices.options[0].files) : optionOf(e)?.files ?? [];
  const i = idx.find((j) => isWeights(e.res.files[j])) ?? idx[0];
  return i === undefined ? null : e.res.files[i];
}

// sizeOf is what a row's files hold together; -1 when one won't say.
export function sizeOf(e) {
  let n = 0;
  for (const i of filesOf(e)) {
    const s = e.res.files[i].size;
    if (s < 0) return -1;
    n += s;
  }
  return n;
}

// refusalOf is why a row's service won't give its file, read with its header.
export const refusalOf = (e) => filesOf(e).map((i) => e.res.files[i].refused).find(Boolean) ?? null;

// stateOf says where a row is: held, waiting, looking, failed (the link or
// queueing it), refused (its service won't give a file), queueing, pick (a
// repo of several models, nothing ticked), queued (in the queue already),
// same (another row has its file), here (in the library already), needs (a
// folder), or ready.
export function stateOf(e) {
  if (e.state !== 'done') return e.state;
  if (e.queueing) return 'queueing';
  if (e.failed) return 'failed';
  if (refusalOf(e)) return 'refused';
  if (e.choices.mode === 'pick' && e.ticked.size === 0) return 'pick';
  if (firstFile(e)?.queued) return 'queued';
  if (e.same) return 'same';
  if (!e.take) return 'here';
  if (!e.dest) return 'needs';
  return 'ready';
}

// totals counts the rows by what they wait for, and what Download takes:
// rows, and the space their files need; queueing, those it is taking now.
export function totals(rows) {
  const t = { ready: 0, bytes: 0, unknown: 0, needs: 0, pick: 0, here: 0, queued: 0, same: 0, failed: 0, looking: 0, waiting: 0, held: 0, queueing: 0 };
  for (const e of rows) {
    const s = stateOf(e);
    if (s === 'ready') {
      t.ready++;
      const n = sizeOf(e);
      if (n >= 0) t.bytes += n;
      else t.unknown++;
    } else if (s === 'refused') t.failed++;
    else if (s in t) t[s]++;
  }
  return t;
}
