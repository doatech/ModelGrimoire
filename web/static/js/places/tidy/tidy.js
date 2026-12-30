// Tidy up (docs/design.md, "Tidy up"; spec § 7): pick, look at the plan,
// then apply it; nothing changes a file before Apply the plan. Its sidebar
// lists the lists with what each holds, Storage, and the Automatic rules as
// switches, each saying when it last ran while it is on. The
// panel shows one list at a time: Free up space, Missing files and Leftovers
// are picked and planned (list.js), Updates and Unidentified act at once
// (direct.js), Storage says where the bytes are (storage.js).

import { h } from '../../core/dom.js';
import { perFrame, throttle } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { route } from '../../frame/routes.js';
import { empty } from '../../ui/empty.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { mountUnidentified, mountUpdates } from './direct.js';
import { mountList } from './list.js';
import { createPics } from './pics.js';
import { regainFocus } from './regain.js';
import { createRules } from './rules.js';
import { STORAGE_TABS, createStorage, storageWords } from './storage.js';
import { LISTS, PLANNED, STORAGE, countOf, listLabel, plural, sideCount } from './words.js';

// The state shape a list's sidebar item draws in place of an icon: a file
// missing needs the person; an unidentified one waits for a look-up.
const SIDE_STATE = { missing: 'needs-you', unidentified: 'waiting' };

export function tidyPlace(app) {
  const { api, stores } = app;
  app.actions.add({ id: 'tidy.open', title: 'Open Tidy up', icon: 'broom', search: true, run: () => app.go('#/tidy') });
  for (const l of [...LISTS, STORAGE]) {
    app.actions.add({ id: `tidy.${l.id}`, title: `Open ${l.label}`, icon: 'broom', search: true, run: () => app.go(route('tidy', { item: l.id })) });
  }

  // What the lists hold (GET /api/tend), read while Tidy up is shown, and
  // the rules (GET /api/tend/rules): the place's, kept while the app runs,
  // so coming back shows the last counts at once.
  let counts = null;
  let countsFailed = '';
  let rules = [];
  const heard = new Set();
  const onCounts = (fn) => {
    heard.add(fn);
    return () => heard.delete(fn);
  };
  let shown = false; // Tidy up is the place shown
  let countAsk = 0;
  async function readCounts() {
    const mine = ++countAsk;
    try {
      const c = await api.get('/api/tend');
      if (mine !== countAsk) return;
      const was = countsFailed;
      counts = c.kinds;
      countsFailed = '';
      if (was) reopen?.();
    } catch (err) {
      if (mine !== countAsk) return;
      countsFailed = err.message;
      // Nothing read yet: the view says so, with Try again.
      if (!counts) reopen?.();
    }
    app.emit('sidebar.changed');
    for (const fn of [...heard]) fn();
    drawRules();
  }
  const readCountsLater = throttle(readCounts, 1000);
  let ruleAsk = 0;
  let rulesKnown = false; // read once, so when the update check ran is known
  async function readRules() {
    const mine = ++ruleAsk;
    try {
      const r = await api.get('/api/tend/rules');
      if (mine === ruleAsk) rules = r.rules;
    } catch {
      // The lines keep what they said.
    }
    rulesKnown = true;
    drawRules();
    for (const fn of [...heard]) fn();
  }
  const readRulesLater = throttle(readRules, 1000);

  const automatic = createRules(app);
  // Identify new files counts those not looked up yet; null until the
  // counts are read.
  const drawRules = () => automatic.draw({
    rules,
    unchecked: counts ? countOf(counts, 'unidentified', 'unchecked').count : null,
  });
  stores.settings.subscribe(() => drawRules());

  // Heard only while shown: a place that isn't open asks for nothing. A
  // rule's line changes only when it runs (tend.rules).
  app.on('tend.changed', () => shown && readCountsLater());
  app.on('tend.rules', () => shown && readRulesLater());
  for (const name of ['models.changed', 'models.removed']) app.on(name, () => shown && readCountsLater());
  app.on('loaded', () => {
    if (!shown) return;
    readCountsLater();
    readRulesLater();
  });

  const sidebar = (r) => ({
    title: 'Tidy up',
    current: route('tidy', { item: r.item }),
    groups: [
      { id: 'tidy.lists', items: LISTS.map((l) => ({ route: route('tidy', { item: l.id }), label: l.label, icon: l.icon, state: SIDE_STATE[l.id], count: sideCount(counts?.find((c) => c.kind === l.id)) })) },
      { id: 'tidy.storage', items: [{ route: route('tidy', { item: STORAGE.id }), label: STORAGE.label, icon: STORAGE.icon }] },
      { id: 'tidy.rules', label: 'Automatic', el: automatic.el },
    ],
  });

  // What every view of the place is given.
  const kindLabel = (k, many = false) => {
    const l = stores.kinds.get().find((x) => x.kind === k)?.label ?? k;
    return many ? plural(l) : l;
  };
  // When a scan and an update check last ended well: the jobs store holds
  // only jobs that wait or run, so the ended are read once and then heard.
  const lastDone = new Map(); // job kind → when one last ended well
  const heardJob = (j) => {
    if (j.state !== 'done' || !j.finished) return;
    if (!lastDone.has(j.kind) || lastDone.get(j.kind) < j.finished) lastDone.set(j.kind, j.finished);
  };
  app.on('job.done', heardJob);
  let jobsRead = false;
  let jobsKnown = false;
  async function readJobs() {
    if (jobsRead) return;
    jobsRead = true;
    try {
      (await api.get('/api/jobs?limit=200')).items.forEach(heardJob);
    } catch {
      jobsRead = false;
    }
    jobsKnown = true;
  }
  const lastJob = (kind) => lastDone.get(kind) ?? null;
  // Where each list was left, by its item and tab: its scroll, its focused
  // row and, for those read whole, what it showed. Kept while the page is
  // open, so coming back from a model opened from a list finds its place.
  const places = new Map();
  const ctxFor = (pics) => ({
    keep: (key, at) => places.set(key, at),
    kept: (key) => places.get(key) ?? null,
    counts: () => counts,
    readCounts,
    onCounts,
    pics,
    roots: () => stores.roots.get() ?? [],
    kindLabel,
    scanTime: () => lastJob('scan'),
    // When the update check last ended well: null for never, undefined until
    // the rules and the jobs are read, so "Not checked yet" isn't said early.
    lastCheck: () => (!rulesKnown || !jobsKnown ? undefined
      : [rules.find((x) => x.rule === 'updates')?.ran, lastJob('update-check')].filter(Boolean).sort().at(-1) ?? null),
    // The list names itself alone, as the boards draw it: the sidebar takes the place back.
    // Its mark is the sidebar's: a state's shape where the item is one.
    crumbs: (item) => [{ label: listLabel(item), icon: LISTS.find((l) => l.id === item)?.icon ?? STORAGE.icon, state: SIDE_STATE[item] }],
  });

  let reopen = null; // the view shown, mounted again
  function mount(panel, r) {
    shown = true;
    let view = null;
    let kind = '';
    let pics = null;
    const open = (next) => {
      view?.unmount();
      pics?.free();
      kind = next.item;
      pics = createPics({ api, drawn: () => view?.redraw?.(), cover: () => stores.settings.get()?.settings?.pictures?.coverAdult !== false });
      const ctx = ctxFor(pics);
      if (countsFailed && !counts) view = mountFailed(app, panel, next, ctx, countsFailed);
      else if (kind === 'storage') view = mountStorage(app, panel, next, ctx);
      else if (kind === 'updates') view = mountUpdates(app, panel, next, ctx);
      else if (PLANNED.has(kind)) view = mountList(app, panel, next, ctx);
      else view = mountUnidentified(app, panel, next, ctx);
      const root = stores.roots.get()?.find((x) => x.main)?.id ?? '';
      stores.driveRoot.set(root);
    };
    open(r);
    reopen = () => {
      const had = panel.contains(document.activeElement);
      open(stores.route.get());
      if (had) view.home?.()?.focus({ preventScroll: true });
    };
    readCounts();
    readRules();
    readJobs().then(() => view?.redraw?.());
    return {
      update(next) {
        if (next.item !== kind) {
          const had = panel.contains(document.activeElement);
          open(next);
          readCounts();
          if (had) view.home?.()?.focus({ preventScroll: true });
        } else view.update?.(next);
      },
      unmount() {
        shown = false;
        reopen = null;
        view?.unmount();
        pics?.free();
      },
      context: () => view?.context?.() ?? { place: 'tidy' },
      home: () => view?.home?.() ?? null,
      sheet: () => view?.sheet?.() ?? null,
      get keys() {
        return view?.keys ?? {};
      },
    };
  }
  return { sidebar, mount };
}

// mountFailed says the lists couldn't be read, in words, with Try again.
function mountFailed(app, panel, r, ctx, why) {
  const parts = panelParts({ crumbs: ctx.crumbs(r.item) }, app.go);
  parts.list.append(empty({ title: 'Tidy up couldn’t be read', words: why, main: { label: 'Try again', run: () => ctx.readCounts() } }));
  panel.replaceChildren(...parts.parts);
  return { unmount() {}, home: () => parts.list.querySelector('button') };
}

// mountStorage draws Storage: read when shown, and again, at most once a
// second, after model events or Free up space's change; each time, the
// drives' free space with it.
function mountStorage(app, panel, r, ctx) {
  const { api, stores } = app;
  let tab = r.tab;
  let where = null;
  let failed = '';
  let mounted = true;
  const offs = [];
  const tabs = pillTabs({ label: 'Grouped', tabs: STORAGE_TABS, chosen: tab, onchange: (id) => app.go(route('tidy', { item: 'storage', tab: id }), { replace: true }) });
  const storage = createStorage({ go: app.go, pics: ctx.pics });
  const parts = panelParts({ crumbs: ctx.crumbs('storage'), summary: storage.drives, tabs: tabs.el }, app.go);
  const none = h('div', { class: 'tidy-none', hidden: true });
  parts.list.append(none, storage.el);
  panel.replaceChildren(...parts.parts);

  // Coming back: what it showed, where it was left, then read again.
  const back = ctx.kept?.(`storage|${tab}`);
  if (back) where = back.data;

  let ask = 0;
  async function read() {
    const mine = ++ask;
    app.readSpace?.();
    try {
      const w = await api.get('/api/tend/space/where');
      if (mine !== ask || !mounted) return;
      where = w;
      failed = '';
    } catch (err) {
      if (mine !== ask || !mounted) return;
      failed = err.message;
    }
    schedule();
  }
  const readLater = throttle(read, 1000);
  const draw = () => {
    if (!mounted) return;
    const roots = stores.roots.get() ?? [];
    parts.setWords(storageWords(where));
    tabs.update(STORAGE_TABS, tab);
    none.hidden = !failed && !(where && !where.total.count);
    storage.el.hidden = !none.hidden;
    storage.drives.classList.toggle('is-off', storage.el.hidden);
    if (failed) none.replaceChildren(empty({ title: 'Storage couldn’t be read', words: failed, main: { label: 'Try again', run: () => read() } }));
    else if (where && !where.total.count) none.replaceChildren(empty({ title: 'Nothing in the library yet', words: 'Models you add show here by what they take.', mark: 'plus', main: { label: 'Open the library', run: () => app.go('#/library') } }));
    if (where) storage.draw(where, tab, { kindLabel: ctx.kindLabel, roots, space: stores.space.get() ?? [] });
    regain();
  };
  const schedule = perFrame(draw);
  // Try again, gone once Storage is read, hands focus to the rows, else the
  // empty state's button, else the tab row.
  const regain = regainFocus(panel, () => storage.home() ?? none.querySelector('button:not([hidden])') ?? tabs.el.querySelector('[tabindex="0"]'));
  offs.push(app.on('models.changed', readLater), app.on('models.removed', readLater), app.on('loaded', read));
  offs.push(app.on('tend.changed', (d) => d?.kind === 'space' && readLater()));
  offs.push(stores.kinds.subscribe(schedule), stores.space.subscribe(schedule));
  if (back) {
    draw();
    storage.setPlace(back);
  }
  read();
  return {
    update(next) {
      tab = next.tab;
      schedule();
    },
    redraw: schedule,
    unmount() {
      mounted = false;
      readLater.cancel();
      for (const off of offs) off();
      if (where) ctx.keep?.(`storage|${tab}`, { ...storage.place(), data: where });
      storage.destroy();
    },
    home: () => storage.home() ?? tabs.el.querySelector('[tabindex="0"]'),
    context: () => ({ place: 'tidy', list: 'storage' }),
  };
}

