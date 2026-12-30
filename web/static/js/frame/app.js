// The app a place is given (docs/frontend.md, "State"): the API, the stores
// the frame reads, the actions, the events, where it is, and its messages.
// The stores the frame reads are made here, never by a place: the frame is
// built before the places and subscribes to what is there then.

import { createActions } from '../core/actions.js';
import { ApiError } from '../core/api.js';
import { count, counted, serviceName } from '../core/format.js';
import { createInStep, createJobsKeeper } from '../core/insync.js';
import { createLog } from '../core/log.js';
import { debounce } from '../core/schedule.js';
import { createStore } from '../core/store.js';
import { format, home, parse } from './routes.js';

// The states a download hasn't finished in: while one is in any of them,
// the queue isn't done.
export const UNFINISHED = new Set(['queued', 'needs_you', 'downloading', 'waiting', 'paused']);

// railDot is the Downloads button's mark: needs-you while a download waits
// for the person (which wins), working while one downloads, else none.
export function railDot(downloads) {
  if (downloads.some((d) => d.state === 'needs_you')) return 'needs-you';
  if (downloads.some((d) => d.state === 'downloading' || d.state === 'waiting')) return 'working';
  return '';
}

// railWords names the Downloads button as its dot reads, in a few words:
// how many need the person (which wins), else how many download, else how
// many wait for the network or a site ("Downloads: 2 need you", "Downloads:
// 2 downloading", "Downloads: 1 waiting"), and answers how many with it;
// with no dot, the place alone.
export function railWords(downloads, label = 'Downloads') {
  const of = (state) => downloads.filter((d) => d.state === state).length;
  const need = of('needs_you');
  if (need) return { words: `${label}: ${count(need)} ${need === 1 ? 'needs' : 'need'} you`, n: need };
  const down = of('downloading');
  if (down) return { words: `${label}: ${count(down)} downloading`, n: down };
  const wait = of('waiting');
  return { words: wait ? `${label}: ${count(wait)} waiting` : label, n: wait };
}

// queueDoneWords is the one message when the whole queue is done: that it
// is, in words; Done today has the rest.
export function queueDoneWords(finished) {
  if (finished.length === 1) return `${finished[0].title} is downloaded.`;
  return `${counted(finished.length, 'download')} finished.`;
}

// crossedWords is the one sentence for a save another change crossed,
// wherever the control is: what changed, and that this one wasn't saved.
// said is {mine, typed, value(settings), words(value)}: what the person
// typed or chose as the sentence names it, and how to read and name the
// setting. It names the newer value when the setting itself changed (it is
// neither what was held nor what was sent); else, and without value, it
// says only that another setting changed.
export function crossedWords(said, held, sent, now) {
  const mine = said?.mine ?? 'this';
  if (said?.value && now) {
    const is = (settings) => JSON.stringify(said.value(settings));
    if (is(now) !== is(held) && is(now) !== is(sent)) {
      const v = said.value(now);
      return `Changed elsewhere to ${said.words ? said.words(v) : v} while you ${said.typed ? 'typed' : 'chose'} ${mine}, so ${mine} wasn’t saved.`;
    }
  }
  return `Another setting changed at the same time, so ${mine} wasn’t saved. Make the change again to save it.`;
}

// The ui-state the server keeps (internal/server/uistate.go): the whole of it goes with
// each save, as the server checks it whole.
const uiBody = (u) => ({ route: u.route, recent: u.recent, pinned: u.pinned, folded: u.folded, display: u.display, used: u.used });

export function createApp({ api, location = globalThis.location, history = globalThis.history }) {
  const listeners = new Map(); // event name → Set of handlers
  const stores = {
    ui: createStore({ route: '', recent: [], pinned: [], folded: [], display: {}, used: {} }),
    route: createStore(home()),
    info: createStore(null),
    settings: createStore(null), // {revision, settings}
    roots: createStore(null), // null until read
    kinds: createStore([]), // [{kind, label, folder}], from the layout
    space: createStore([]), // [{root, drive, free, total}]
    driveRoot: createStore(''), // the library folder whose drive the sidebar's foot shows: the place shown writes it
    downloads: createStore([]),
    jobs: createStore([]),
    connection: createStore('connecting'),
    // The tokens' status, {huggingface, civitai}: first run's Accounts step
    // and Settings › Accounts read and write the same, null until read.
    accounts: createStore(null),
  };
  const actions = createActions();
  const jobs = createJobsKeeper(stores.jobs);
  // The app's log, heard from the start and read when a part first shows it.
  const log = createLog((path) => api.get(path));
  let messages = null; // the frame's, once it is made
  let current = null; // the place shown's context()

  const on = (name, fn) => {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name).add(fn);
    return () => listeners.get(name).delete(fn);
  };
  const emit = (name, data, ev) => {
    for (const fn of [...(listeners.get(name) ?? [])]) {
      try {
        fn(data, ev);
      } catch (err) {
        console.error(`A ${name} event couldn’t be shown:`, err);
      }
    }
  };

  // ui-state is saved a moment after it changes, and at once as the page
  // goes (a reload, the window closed), its request let finish without it.
  let unsaved = false;
  const putUi = (opts) => {
    unsaved = false;
    api.send('PUT', '/api/ui-state', uiBody(stores.ui.get()), opts).catch(() => {
      // A layout that can't be kept isn't worth a word.
    });
  };
  const sendUi = debounce(putUi, 500);
  addEventListener('pagehide', () => {
    if (!unsaved) return;
    sendUi.cancel();
    putUi({ keepalive: true });
  });
  const saveUi = (change) => {
    stores.ui.update((u) => ({ ...u, ...(typeof change === 'function' ? change(u) : change) }));
    unsaved = true;
    sendUi({});
  };

  // The trail: the route of each history entry the page made, by its place
  // in the history, which each entry keeps in its state ({at}). Back and
  // Forward step through it, and only through it: never to a page before
  // the app, nor to entries from before a reload, whose routes are unknown.
  const trail = [];
  let at = -1; // the entry shown's place in the trail; -1 before the first

  // go shows a route ("#/library/kind/lora" or a route object). The address
  // follows, so Back and Forward step through what was shown.
  const go = (to, { replace = false } = {}) => {
    let r = typeof to === 'string' ? parse(to) : to;
    if (!r) return false;
    // First run is gone into only while there is no library folder (by the
    // address, or Back after it): the Library stands in its place. Its own
    // steps go on once its folders are added.
    if (r.place === 'first-run' && stores.route.get()?.place !== 'first-run' && stores.roots.get()?.length) {
      r = home();
      replace = true;
    }
    const hash = format(r);
    if (!replace && at >= 0 && location.hash !== hash) {
      at += 1;
      trail.length = at;
      history.pushState({ at }, '', hash);
    } else if (location.hash !== hash || at < 0) {
      at = Math.max(at, 0);
      history.replaceState({ at }, '', hash);
    }
    trail[at] = r;
    stores.route.set(r);
    if (r.place !== 'first-run') saveUi({ route: hash });
    return true;
  };

  // stepped shows the entry the history stepped to (popstate): its own
  // place in the trail, or, for one the app didn't make (a link followed by
  // the browser), the place after the one shown. An address that names
  // nothing changes nothing shown, but is still where the history is.
  const stepped = (state, hash) => {
    const r = parse(hash);
    if (Number.isInteger(state?.at) && state.at >= 0) at = state.at;
    else {
      at += 1;
      trail.length = at;
      history.replaceState({ at }, '', hash);
    }
    if (r) go(r, { replace: true });
  };

  // before answers the nearest route behind the one shown that leave(route)
  // says is somewhere else, and the steps back to it: {route, steps}, or
  // null where the trail doesn't reach one.
  const before = (leave) => {
    for (let i = at - 1; i >= 0 && trail[i]; i--) {
      if (leave(trail[i])) return { route: trail[i], steps: at - i };
    }
    return null;
  };

  // back and forward step through the trail; each answers false where
  // there is nothing that way.
  const back = (steps = 1) => {
    if (steps < 1 || at - steps < 0 || !trail[at - steps]) return false;
    history.go(-steps);
    return true;
  };
  const forward = () => {
    if (!trail[at + 1]) return false;
    history.forward();
    return true;
  };

  // The download store: the queue as the server lists it, each changed as
  // events say; one taken to history leaves it. An action's answer read
  // before an event about the same download is dropped: the event is newer.
  const finished = new Map(); // downloads done since the queue last had nothing to do
  const heardAt = new Map(); // download id → the sequence of the newest event about it
  const putDownload = (d, seq) => {
    if (seq !== undefined && seq < (heardAt.get(d.id) ?? 0)) return;
    const list = stores.downloads.get();
    const was = list.find((x) => x.id === d.id);
    if (d.removed) {
      if (was) stores.downloads.set(list.filter((x) => x.id !== d.id));
    } else {
      stores.downloads.set(was ? list.map((x) => (x.id === d.id ? { ...x, ...d } : x)) : [...list, d]);
    }
    heardDownload(was, d);
  };
  function heardDownload(was, d) {
    if (!was) return;
    if (d.state === 'done' && was.state !== 'done') finished.set(d.id, { ...was, ...d });
    if (d.state === 'failed' && was.state !== 'failed' && !d.retryAt) {
      messages?.problem({
        text: `${d.title} couldn’t be downloaded. ${d.error?.message ?? ''}`.trim(),
        actions: [
          { label: 'Try again', run: () => api.send('POST', `/api/downloads/${d.id}/retry`, {}).catch((err) => problem(err.message)) },
          { label: 'Show in Downloads', run: () => go('#/downloads') },
        ],
      });
    }
    if (finished.size && !stores.downloads.get().some((x) => UNFINISHED.has(x.state))) {
      const done = [...finished.values()];
      finished.clear();
      messages?.done({ text: queueDoneWords(done), action: { label: 'Show', run: () => go('#/downloads/queue/done-today') } });
    }
  }

  // A job the person asked for: its failure is a problem message, and its
  // Activity entry, once it ended well, a finished one (with Undo for a
  // move), or a problem when it changed nothing. The entry may come before the job's end or after it.
  const personal = new Set(); // the jobs the person asked for, heard of
  const entries = new Map(); // job id → its entry, till the job is heard to end
  const waiting = new Map(); // job id → the place's own answer to its entry (entryOf)
  const tellEntry = (entry) => {
    if (jobs.endedAs(entry.ref.job) !== 'done') return;
    const w = waiting.get(entry.ref.job);
    if (w) {
      waiting.delete(entry.ref.job);
      return w(entry);
    }
    // One that changed nothing (nothing moved, offloaded or brought back)
    // says why as a problem: no tick for what didn't happen.
    if (entry.kind === 'models.stayed') return messages?.problem({ text: entry.text, actions: [{ label: 'Show in Activity', run: () => go('#/activity') }] });
    const undo = entry.ref.undo && actions.get('model.undo-move');
    messages?.done({ text: entry.text, action: undo ? { label: 'Undo', run: () => actions.run('model.undo-move', { job: entry.ref.job }) } : null });
  };
  // tellEnded tells a job the person asked for that was heard to end, from
  // its event or, for one that ended while the stream was away, a load.
  const tellEnded = (j) => {
    if (!personal.has(j.id)) return;
    if (j.state === 'failed' && j.error && !['stopped', 'app_stopping'].includes(j.error.code)) {
      messages?.problem({ text: `${j.title} didn’t finish. ${j.error.message}`, actions: [{ label: 'Show in Activity', run: () => go('#/activity') }] });
    }
    const e = entries.get(j.id);
    entries.delete(j.id);
    if (e) tellEntry(e);
    else if (j.state !== 'done' && waiting.has(j.id)) {
      waiting.get(j.id)(null);
      waiting.delete(j.id);
    }
  };
  // entryOf(job) answers the Activity entry of a job the person asked for
  // once it ended well, or null once it ended otherwise; the place that
  // asks shows it in its own words (Identify from a link's Link anyway…),
  // and the frame doesn't. An entry is written before its job ends.
  const entryOf = (job) => new Promise((resolve) => {
    personal.add(job);
    const ended = jobs.endedAs(job);
    if (ended && ended !== 'done') return resolve(null);
    waiting.set(job, resolve);
    const e = entries.get(job);
    if (ended && e) {
      entries.delete(job);
      tellEntry(e);
    }
  });
  const heardEntry = (e) => {
    const job = e.ref?.job;
    if (!job || !personal.has(job)) return;
    if (jobs.ended(job)) tellEntry(e);
    else entries.set(job, e);
  };

  const apply = (ev) => {
    const data = ev.data ? JSON.parse(ev.data) : null;
    switch (ev.event) {
      case 'settings.changed':
        if (data.revision >= (stores.settings.get()?.revision ?? 0)) stores.settings.set(data);
        break;
      case 'roots.changed':
        stores.roots.set(data.items);
        readSpace();
        break;
      case 'download.added':
      case 'download.changed':
        heardAt.set(data.id, ev.id);
        putDownload(data);
        break;
      case 'download.progress':
        heardAt.set(data.id, ev.id);
        if (stores.downloads.get().some((d) => d.id === data.id)) {
          stores.downloads.update((list) => list.map((d) => (d.id === data.id ? { ...d, ...data } : d)));
        }
        break;
      case 'job.added':
      case 'job.changed':
      case 'job.done': {
        if (data.byPerson) personal.add(data.id);
        // Told once: a load may have told it (its job.done replayed after).
        const known = jobs.ended(data.id);
        jobs.upsert(data, ev.id);
        if (!known && jobs.ended(data.id)) tellEnded(data);
        break;
      }
      case 'activity.added':
        heardEntry(data);
        break;
      case 'log.line':
        log.heard(data);
        break;
      case 'app.open':
        actions.run('add.open', { text: data.link, held: true });
        break;
      case 'clipboard.link':
        messages?.done({ text: `You copied a ${serviceName(data.service)} link.`, action: { label: 'Add it', run: () => actions.run('add.open', { text: data.url }) } });
        break;
    }
    emit(ev.event, data, ev);
  };

  // load reads what the frame shows, and answers the sequence it was read
  // at; the places read their own. The jobs are read before the entries: an
  // entry is written before its job ends, so a job read as ended has its
  // entry in the read after.
  async function load() {
    const reads = await Promise.all([
      api.read('/api/app'), api.read('/api/settings'), api.read('/api/roots'), api.read('/api/layout'),
      api.read('/api/downloads?list=queue&limit=1000'),
      api.read('/api/jobs?limit=200').then(async (j) => [j, await api.read('/api/activity?limit=50')]),
    ]).then((r) => r.flat());
    const [info, settings, roots, layout, downloads, jobList, entryList] = reads.map((r) => r.data);
    stores.info.set(info);
    if (settings.revision >= (stores.settings.get()?.revision ?? 0)) stores.settings.set(settings);
    stores.roots.set(roots.items);
    stores.kinds.set(layout.kinds);
    stores.downloads.set(downloads.items);
    // The person's jobs the page followed that ended while the stream was
    // away are told as their job.done would have told them, once the
    // stores hold what was read; their entries, and those of the jobs still
    // running, are held as the stream's would be.
    const followed = new Set([...personal].filter((id) => !jobs.ended(id)));
    jobs.load(jobList.items);
    for (const e of entryList.items) if (followed.has(e.ref?.job) && !entries.has(e.ref.job)) entries.set(e.ref.job, e);
    if (log.wasRead()) log.read();
    for (const j of jobList.items) if (j.byPerson) personal.add(j.id);
    for (const j of jobList.items) if (followed.has(j.id) && jobs.ended(j.id)) tellEnded(j);
    readSpace();
    emit('loaded');
    return Math.min(...reads.map((r) => r.seq));
  }

  const failed = (err, tries) => {
    if (tries === 0) console.error('The app’s state couldn’t be read:', err.message);
  };
  const inStep = createInStep({ load, apply, failed });

  // readSpace reads the drives' free space. Each read is numbered and only
  // the newest one's answer kept: a slow drive's answer to an earlier read
  // would put back the space from before a delete.
  let spaceAsk = 0;
  async function readSpace() {
    const mine = ++spaceAsk;
    try {
      const { items } = await api.get('/api/space');
      if (mine === spaceAsk) stores.space.set(items);
    } catch {
      // The foot says nothing it can't read.
    }
  }

  // saveSettings saves a change to one group of settings against the
  // revision held, one save at a time across the page, each against the one
  // before (frontend.md, "State"): change holds only what changed, or is a
  // function of the settings held in the save's turn, so a quick second
  // change keeps the first. It answers null, or what to show under the
  // control: a refusal ({message, field}, the server's reason), or a save
  // another change crossed ({crossed: true, message}), after reading the
  // settings again. said is how the control names its change in that
  // sentence (crossedWords).
  let saving = Promise.resolve();
  function saveSettings(group, change, said = null) {
    const run = async () => {
      const held = stores.settings.get();
      if (!held) return { message: 'The settings haven’t been read yet. Try again in a moment.' };
      const part = typeof change === 'function' ? change(held.settings) : change;
      const settings = { ...held.settings, [group]: { ...held.settings[group], ...part } };
      try {
        const next = await api.send('PUT', '/api/settings', { revision: held.revision, settings });
        if (next.revision >= (stores.settings.get()?.revision ?? 0)) stores.settings.set(next);
        return null;
      } catch (err) {
        if (err instanceof ApiError && err.code === 'stale') {
          try {
            const now = await api.get('/api/settings');
            if (now.revision >= (stores.settings.get()?.revision ?? 0)) stores.settings.set(now);
          } catch {
            // settings.changed brings them
          }
          return { crossed: true, message: crossedWords(said, held.settings, settings, stores.settings.get()?.settings) };
        }
        return err instanceof ApiError ? { message: err.message, field: err.field } : { message: 'The setting couldn’t be saved.' };
      }
    };
    saving = saving.then(run, run);
    return saving;
  }

  // inSettingsTurn runs fn in the same line as the saves: a folder dialog
  // answers a new revision, which a save sent meanwhile would cross.
  function inSettingsTurn(fn) {
    const p = saving.then(fn, fn);
    saving = p.then(() => {}, () => {});
    return p;
  }

  // context is what an action is run with: where the page is, and what the
  // place shown says of itself (its selection, the model it shows).
  const context = (more = {}) => ({ route: stores.route.get(), ...(current?.() ?? {}), ...more });
  const problem = (text, acts = []) => messages?.problem({ text, actions: acts });

  return {
    api,
    stores,
    actions,
    on,
    emit,
    go,
    stepped,
    before,
    back,
    forward,
    saveUi,
    context,
    // run runs an action in the place's context, more added.
    run: (id, more = {}) => actions.run(id, context(more)),
    // event and reload are the event stream's: every event, and each hello.
    event: (ev) => inStep.event(ev),
    reload: () => inStep.reload(),
    readSpace,
    // setContext is the place shown's context(), for actions and Search.
    setContext(fn) {
      current = fn;
    },
    setMessages(m) {
      messages = m;
    },
    problem,
    done: (text, action = null) => messages?.done({ text, action }),
    // putDownload takes a download an action answered with, and the
    // sequence it was read at.
    putDownload,
    entryOf,
    // jobEnded(id) answers the state a job ended in once it is heard to
    // have ended, from its events or a load (frontend.md, "State").
    jobEnded: (id) => jobs.whenEnded(id),
    saveSettings,
    inSettingsTurn,
    log,
  };
}
