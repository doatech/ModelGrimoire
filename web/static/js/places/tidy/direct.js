// The Tidy up lists that act at once, with no plan (docs/design.md, "Tidy
// up"): Updates (Skip, Download, Download all, Check 19 models: a download
// changes no file here) and Unidentified (Identify all, and each
// file's own: See the pages, From a link…, Identify, Ignore). Their rows are
// the one list, focus and row style; a row's buttons follow it in Tab order.

import { h, setText } from '../../core/dom.js';
import { count, counted } from '../../core/format.js';
import { perFrame, throttle } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { route } from '../../frame/routes.js';
import { button, iconButton, isDisabled, setBusy, setDisabled } from '../../ui/button.js';
import { empty } from '../../ui/empty.js';
import { identifyFromLink } from '../../ui/identifylink.js';
import { createListFocus } from '../../ui/listfocus.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { stateMark } from '../../ui/states.js';
import { createList } from '../../ui/vlist.js';
import { pagesDialog } from './dialogs.js';
import { createGroups } from './groups.js';
import { regainFocus, shownButton } from './regain.js';
import { readAll } from './picks.js';
import { drawGroupHead, drawLoading, drawUnidentifiedRow, drawUpdateRow, tipCutNames } from './rows.js';
import { barWords, countOf, emptyWords, groupsOf, listLabel, tabsOf } from './words.js';

const SHOW_DELAY = 400;

// A kind's id in a route's tab: a route's word takes no underscore.
export const kindTab = (k) => k.replace(/_/g, '-');
export const tabKind = (t) => t.replace(/-/g, '_');

// updateRows are Updates' rows for a tab (a kind, or '' for all): "A newer
// version is out" and its models, then "Can't be checked" and the gone
// ones. The models not identified yet are Unidentified's, counted in the
// sidebar: they aren't said again here.
export function updateRows(items, tab) {
  const ofTab = (it) => !tab || it.model?.kind === tabKind(tab);
  const behind = items.filter((it) => it.reason === 'update' && ofTab(it));
  const gone = items.filter((it) => it.reason === 'gone' && ofTab(it));
  const rows = [];
  if (behind.length) rows.push({ head: true, reason: 'update', count: behind.length }, ...behind);
  if (gone.length) rows.push({ head: true, reason: 'gone', count: gone.length }, ...gone);
  return rows;
}

// checkWords names the check by what it asks about: "Check 19 models", or
// "Check now" while that isn't known.
export const checkWords = (checkable) => (checkable ? `Check ${counted(checkable, 'model')}` : 'Check now');

// updateTabs are Updates' tabs: All, then each kind that has a newer
// version, with its count.
export function updateTabs(items, kindLabel = (k) => k) {
  const behind = items.filter((it) => it.reason === 'update');
  const kinds = new Map();
  for (const it of behind) {
    const k = it.model?.kind ?? '';
    kinds.set(k, (kinds.get(k) ?? 0) + 1);
  }
  return [{ id: '', label: 'All', count: count(behind.length) }, ...[...kinds].filter(([k]) => k).map(([k, n]) => ({ id: kindTab(k), label: kindLabel(k, true), count: count(n) }))];
}

// scaffold is what both lists share: the panel, the list and its focus.
function scaffold(app, panel, r, ctx, { label, tools, state, draw, open }) {
  const tabs = pillTabs({ label, tabs: [{ id: '', label: 'All', count: null }], chosen: '', onchange: (id) => app.go(route('tidy', { item: r.item, tab: id }), { replace: true }) });
  const parts = panelParts({ crumbs: ctx.crumbs(r.item), tabs: tabs.el, tools }, app.go);
  const scroller = h('div', { class: 'tidy-scroll scrolls', role: 'grid', 'aria-label': listLabel(r.item) });
  const none = h('div', { class: 'tidy-none', hidden: true });
  const waiting = h('p', { class: 'tidy-reading', hidden: true }, stateMark('working', 'Reading the list…'));
  parts.list.append(waiting, none, scroller);
  panel.replaceChildren(...parts.parts);
  panel.classList.add('is-tidy');
  let source = { total: 0, at: () => undefined, isHead: () => false, need: () => {} };
  // A group head takes --group-h, its 36 with 1 clear over and under it, as the
  // Library's does.
  const headH = () => parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 38;
  const list = createList(scroller, {
    height: '--row-h',
    extra: (it, i) => (source.isHead(i) ? headH() - list.rowH : 0),
    make: () => h('div', { role: 'row' }),
    need: (a, b) => source.need(a, b),
    state: (i, it) => (it ? state(it) : 'loading'),
    draw: (el, it, i) => {
      el.setAttribute('aria-rowindex', String(i + 1));
      if (!it) return drawLoading(el);
      if (it.head) return drawGroupHead(el, it);
      draw(el, it);
    },
    // The focused row's own buttons follow it in Tab order; set here, not
    // drawn, so a press on a row isn't lost to its redraw.
    placed: (el, i) => {
      focus.placed(el, i);
      for (const b of el.querySelectorAll('[data-act]')) b.tabIndex = el.tabIndex;
    },
  });
  tipCutNames(scroller);
  const focus = createListFocus(list, scroller, {
    count: () => source.total,
    isHead: (i) => source.isHead(i),
    open: (i) => open(source.at(i)),
    name: (i) => source.at(i)?.model?.name || source.at(i)?.name || '',
  });
  // A row that left the list with focus in it hands focus on.
  const regain = regainFocus(panel, () => {
    if (!scroller.hidden && source.total) return { focus: () => focus.focus({ scroll: false }) };
    return shownButton(none) ?? shownButton(parts.tabRow) ?? shownButton(parts.tools);
  });
  return {
    tabs, parts, scroller, none, waiting, list, focus,
    setSource(s) {
      source = s;
      scroller.setAttribute('aria-rowcount', String(s.total));
      list.set(s);
      regain();
    },
    get source() {
      return source;
    },
    // act is the row's button pressed: its data-act and the row's item.
    onAct(fn) {
      scroller.addEventListener('click', (ev) => {
        const b = ev.target.closest('[data-act]');
        if (!b || isDisabled(b)) return;
        const row = b.closest('.vlist-slot > *');
        if (row && row._row >= 0) fn(b.dataset.act, source.at(row._row), b);
      });
    },
    home: () => (source.total ? { focus: () => focus.focus({ scroll: false }) } : shownButton(parts.tabRow) ?? shownButton(parts.tools) ?? null),
    // place is where the rows are scrolled to and the focused row;
    // setPlace puts them back there.
    place: () => ({ top: scroller.scrollTop, at: focus.at }),
    setPlace({ top, at }) {
      scroller.scrollTop = top;
      focus.set(at);
    },
    destroy() {
      list.destroy();
      focus.destroy();
      panel.classList.remove('is-tidy');
    },
  };
}

// arrayOf makes a list's rows an array the list reads.
const arrayOf = (rows) => ({ total: rows.length, at: (i) => rows[i], isHead: (i) => Boolean(rows[i]?.head), need: () => {} });

// mountUpdates draws Updates.
export function mountUpdates(app, panel, r, ctx) {
  const { api } = app;
  let tab = r.tab;
  let items = null; // every item, read whole: Updates is short
  let failed = '';
  let mounted = true;
  const sent = new Map(); // id → 'update' or 'skip', on its way or done
  const offs = [];

  const checkBtn = button('Check now', { kind: 'pill', class: 'tidy-check', onclick: () => checkAll() });
  const allBtn = button('Download all', { kind: 'main', icon: '', class: 'tidy-download-all', onclick: () => downloadAll() });
  const s = scaffold(app, panel, r, ctx, {
    label: 'Kinds',
    tools: [checkBtn, allBtn],
    state: (it) => ({ id: it.id, sent: sent.get(it.id) ?? '', pic: it.model ? ctx.pics.url(it.model) : '', v: it.newer }),
    draw: (el, it) => drawUpdateRow(el, it, { sent: sent.get(it.id) ?? '' }, { roots: ctx.roots(), pics: ctx.pics }),
    open: (it) => it?.id && app.go(route('model', { id: it.id, tab: 'overview' })),
  });

  let reading = 0;
  async function read() {
    const mine = ++reading;
    try {
      const got = await readAll(api, 'updates', '');
      if (mine !== reading || !mounted) return;
      items = got;
      failed = '';
    } catch (err) {
      if (mine !== reading || !mounted) return;
      failed = err.message;
    }
    schedule();
  }
  const readLater = throttle(read, 500);

  async function send(it, what) {
    if (sent.has(it.id)) return;
    sent.set(it.id, what);
    s.list.redraw();
    try {
      await api.send('POST', `/api/models/${it.id}/${what === 'update' ? 'update' : 'skip-update'}`, {});
      if (what === 'skip') readLater();
    } catch (err) {
      sent.delete(it.id);
      app.problem(`${it.model?.name || it.name}: ${err.message}`);
    }
    s.list.redraw();
  }

  // A kind's tab left with no newer version is gone from the row, which
  // then shows All chosen: so does the list, rather than an Empty saying
  // every model is up to date over the other kinds' tabs.
  const shownTab = (list) => (updateTabs(list).some((t) => t.id === tab) ? tab : '');

  let allSending = false;
  async function downloadAll() {
    if (allSending || !items) return;
    const todo = updateRows(items, shownTab(items)).filter((x) => x.reason === 'update' && !x.head && !sent.has(x.id));
    if (!todo.length) return;
    allSending = true;
    setBusy(allBtn, true);
    for (const it of todo) {
      if (!mounted) break;
      await send(it, 'update');
    }
    allSending = false;
    setBusy(allBtn, false);
    schedule();
  }

  let checking = false;
  async function checkAll() {
    if (checking) return;
    checking = true;
    setBusy(checkBtn, true);
    try {
      await api.send('POST', '/api/models/update-check', { query: '' });
    } catch (err) {
      app.problem(`The update check couldn’t start. ${err.message}`);
    } finally {
      checking = false;
      schedule();
    }
  }
  // Busy while a check runs, whoever started it.
  const checkRunning = () => app.stores.jobs.get().some((j) => j.kind === 'update-check' && (j.state === 'queued' || j.state === 'running'));

  s.onAct((act, it) => {
    if (act === 'update' || act === 'skip') send(it, act);
    else if (act === 'show') app.go(route('model', { id: it.id, tab: 'overview' }));
  });

  let shownAt = performance.now();
  let noneKey = '';
  const draw = () => {
    if (!mounted) return;
    const counts = ctx.counts();
    // How many models a check asks about; null until the counts are read.
    const checkable = counts ? countOf(counts, 'updates').checkable ?? 0 : null;
    // When the last check ended well: undefined until that is read.
    const last = ctx.lastCheck();
    const running = checking || checkRunning();
    s.parts.setWords(last === undefined ? '' : barWords('updates', { lastCheck: last }));
    if (!items) {
      s.waiting.hidden = failed ? true : performance.now() - shownAt < SHOW_DELAY;
      s.none.hidden = !failed;
      if (failed) s.none.replaceChildren(empty({ title: 'The updates couldn’t be read', words: failed, main: { label: 'Try again', run: () => read() } }));
      allBtn.hidden = true;
      checkBtn.hidden = true;
      return;
    }
    s.waiting.hidden = true;
    const tabsNow = updateTabs(items, ctx.kindLabel);
    const rows = updateRows(items, shownTab(items));
    const behind = rows.filter((x) => x.reason === 'update' && !x.head).length;
    s.tabs.update(tabsNow, shownTab(items));
    // With no newer version, no tabs: the check goes to the bar.
    s.parts.showTabs(tabsNow.length > 1 || behind > 0);
    const left = rows.filter((x) => x.reason === 'update' && !x.head && !sent.has(x.id)).length;
    allBtn.hidden = !behind;
    setText(allBtn.lastChild, left ? `Download all ${count(left)}` : 'All queued');
    setDisabled(allBtn, !left || allSending, 'Every one is queued');
    // With no newer version listed, the frame's Empty says why, above what
    // can't be checked: nothing to check, never checked (with the check as
    // its button), or every model up to date.
    // Up to date are those checked that aren't gone; with none, the rows
    // that can't be checked say it all.
    const never = last === null && checkable > 0;
    const upToDate = (checkable ?? 0) - items.filter((it) => it.reason === 'gone').length;
    const w = behind || last === undefined ? null : checkable === 0 ? emptyWords('updates', { checkable })
      : never ? emptyWords('updates', { checkable, never }) : upToDate > 0 ? emptyWords('updates', { checkable: upToDate }) : null;
    const key = w ? `${w.title}|${w.words}|${never ? checkWords(checkable) : ''}` : '';
    if (key !== noneKey) {
      noneKey = key;
      const had = s.none.contains(document.activeElement);
      s.none.replaceChildren(...(w ? [empty({ ...w, main: never ? { label: checkWords(checkable), run: () => checkAll() } : undefined })] : []));
      if (had) s.none.querySelector('button')?.focus();
    }
    const emptyCheck = s.none.querySelector('button');
    if (emptyCheck) setBusy(emptyCheck, running);
    s.none.hidden = !w;
    // Rows that can't be checked follow the Empty, which then takes only its
    // own height.
    s.none.classList.toggle('is-above', Boolean(w) && rows.length > 0);
    s.scroller.hidden = !rows.length;
    // The check is the Empty's button while nothing was checked, and isn't
    // offered where no model can be checked.
    checkBtn.hidden = checkable === 0 || never;
    setText(checkBtn.lastChild, checkWords(checkable));
    setBusy(checkBtn, running);
    s.setSource(arrayOf(rows));
  };
  const schedule = perFrame(draw);

  offs.push(ctx.onCounts(schedule));
  offs.push(app.on('tend.changed', (d) => d?.kind === 'updates' && readLater()));
  offs.push(app.on('models.changed', () => readLater()));
  offs.push(app.on('models.removed', () => readLater()));
  offs.push(app.on('loaded', () => read()));
  offs.push(app.stores.jobs.subscribe(schedule));
  // Coming back: what it showed, where it was left, then read again.
  const back = ctx.kept?.(`updates|${tab}`);
  if (back) {
    items = back.data;
    draw();
    s.setPlace(back);
  }
  setTimeout(schedule, SHOW_DELAY);
  read();
  schedule();

  return {
    update(next) {
      tab = next.tab;
      shownAt = performance.now();
      schedule();
    },
    redraw: () => {
      s.list.redraw();
      schedule();
    },
    unmount() {
      if (items) ctx.keep?.(`updates|${tab}`, { ...s.place(), data: items });
      mounted = false;
      readLater.cancel();
      for (const off of offs) off();
      s.destroy();
    },
    home: () => s.home(),
    context: () => ({ place: 'tidy', list: 'updates' }),
  };
}

// mountUnidentified draws Unidentified.
export function mountUnidentified(app, panel, r, ctx) {
  const { api, stores } = app;
  let tab = r.tab;
  let mounted = true;
  const asked = new Set(); // ids whose Identify is on its way or running
  const offs = [];

  const allBtn = button('Identify all', { kind: 'main', class: 'tidy-identify-all', onclick: () => identifyAll() });
  const groups = createGroups({
    read: (k, reason, offset, limit) => api.read(`/api/tend/${k}?reason=${encodeURIComponent(reason)}&offset=${offset}&limit=${limit}`),
    changed: () => schedule(),
    // A list with no rows read says so in its place, with Try again.
    failed: (err) => (groups.error ? schedule() : app.problem(`The list couldn’t be read. ${err.message}`)),
  });
  const s = scaffold(app, panel, r, ctx, {
    label: 'What a look-up found',
    tools: [allBtn],
    state: (it) => ({ id: it.id, busy: asked.has(it.id) || allRunning(), asking: asked.has(it.id), now: inHand(it), p: it.pages?.length ?? 0 }),
    draw: (el, it) => drawUnidentifiedRow(el, it, { busy: asked.has(it.id) || allRunning(), asking: asked.has(it.id), now: inHand(it) },
      { roots: ctx.roots(), kindLabel: it.model ? ctx.kindLabel(it.model.kind) : '' }),
    open: (it) => it?.id && app.go(route('model', { id: it.id, tab: 'overview' })),
  });
  s.setSource({ get total() {
    return groups.total;
  }, at: (i) => groups.at(i), isHead: (i) => groups.isHead(i), need: (a, b) => groups.need(a, b) });

  const allRunning = () => stores.jobs.get().some((j) => j.kind === 'identify-all' && (j.state === 'queued' || j.state === 'running'));
  // The file a running identify has in hand, as its progress names it.
  const inHand = (it) => stores.jobs.get().some((j) => /^identify/.test(j.kind) && j.state === 'running' && j.progress?.note === it.name);
  let allSent = false;
  async function identifyAll() {
    if (allSent || allRunning()) return;
    allSent = true;
    schedule();
    try {
      await api.send('POST', '/api/models/identify', { all: true });
    } catch (err) {
      app.problem(`Identify all couldn’t start. ${err.message}`);
    } finally {
      allSent = false;
      schedule();
    }
  }

  async function identify(it) {
    if (asked.has(it.id)) return;
    asked.add(it.id);
    s.list.redraw();
    try {
      const { job } = await api.send('POST', '/api/models/identify', { ids: [it.id] });
      // Its end may be heard before this answer, or by a load.
      app.jobEnded(job).then(() => {
        asked.delete(it.id);
        if (!mounted) return;
        refreshLater();
        ctx.readCounts();
        schedule();
      });
    } catch (err) {
      asked.delete(it.id);
      app.problem(`${it.name}: ${err.message}`);
      s.list.redraw();
    }
  }

  let keeping = false;
  async function keep(it) {
    if (keeping) return;
    keeping = true;
    try {
      await api.send('POST', '/api/tend/unidentified/keep', { ids: [it.id] });
      await groups.refresh();
      ctx.readCounts();
    } catch (err) {
      app.problem(err.message);
    } finally {
      keeping = false;
    }
  }

  s.onAct((act, it, b) => {
    if (act === 'identify') identify(it);
    else if (act === 'keep') keep(it);
    else if (act === 'pages') pagesDialog(app, it, { returnTo: b });
    else if (act === 'link') identifyFromLink(app, { id: it.id, name: it.name }, { returnTo: b });
  });

  let shownAt = performance.now();
  let noneKey = '';
  const draw = () => {
    if (!mounted) return;
    const counts = ctx.counts();
    const c = countOf(counts ?? [], 'unidentified');
    const known = counts !== null;
    const isEmpty = known && c.count === 0;
    // Rows that couldn't be read: said in words, with Try again.
    const failed = known && !isEmpty && !groups.read && groups.error;
    s.parts.setWords(isEmpty || failed ? '' : barWords('unidentified', { scan: ctx.scanTime() }));
    // One reason: no tabs, as its tab would be All again; Identify all goes
    // to the bar.
    const shownTabs = known && !isEmpty ? tabsOf(c, tab) : [];
    s.parts.showTabs(shownTabs.length > 0);
    if (shownTabs.length) s.tabs.update(shownTabs, tab);
    const waitingN = c.reasons.find((x) => x.reason === 'unchecked')?.count ?? 0;
    const running = allRunning();
    allBtn.hidden = (!waitingN && !running) || Boolean(failed);
    setText(allBtn.lastChild, running ? 'Identifying…' : `Identify all ${count(waitingN)}`);
    setBusy(allBtn, running || allSent);
    setDisabled(allBtn, running || allSent, 'Looking them up now');
    s.none.hidden = !isEmpty && !failed;
    s.scroller.hidden = isEmpty || Boolean(failed);
    const key = failed ? `failed|${failed.message}` : isEmpty ? `empty|${ctx.scanTime()}` : '';
    if (key !== noneKey) {
      noneKey = key;
      const had = s.none.contains(document.activeElement);
      const w = failed ? { title: 'The list couldn’t be read', words: failed.message } : isEmpty ? emptyWords('unidentified', { scan: ctx.scanTime() }) : null;
      s.none.replaceChildren(...(w ? [empty({ ...w, main: failed ? { label: 'Try again', run: () => groups.refresh() } : undefined })] : []));
      if (had) s.none.querySelector('button')?.focus();
    }
    s.waiting.hidden = (known && groups.read) || failed ? true : performance.now() - shownAt < SHOW_DELAY;
    s.setSource(s.source);
  };
  const schedule = perFrame(draw);

  function show(t) {
    tab = t;
    const counts = ctx.counts();
    if (counts) groups.set('unidentified', groupsOf(countOf(counts, 'unidentified'), tab));
    shownAt = performance.now();
    schedule();
  }

  const refreshLater = throttle(() => groups.refresh(), 500);
  offs.push(ctx.onCounts(() => show(tab)));
  offs.push(app.on('tend.changed', (d) => d?.kind === 'unidentified' && refreshLater()));
  offs.push(app.on('models.changed', (d) => (d?.ids ? groups.modelsChanged(d.ids) : refreshLater())));
  offs.push(app.on('models.removed', (d) => (d?.ids ? groups.modelsChanged(d.ids) : refreshLater())));
  offs.push(app.on('loaded', () => groups.refresh()));
  offs.push(stores.jobs.subscribe(schedule));
  setTimeout(schedule, SHOW_DELAY);
  show(tab);
  // Coming back: the rows where they were left, focus's row with them.
  const back = ctx.kept?.(`unidentified|${tab}`);
  if (back && groups.total) {
    s.setSource(s.source);
    s.setPlace(back);
  }

  return {
    update(next) {
      if (next.tab !== tab) show(next.tab);
    },
    redraw: () => {
      s.list.redraw();
      schedule();
    },
    unmount() {
      ctx.keep?.(`unidentified|${tab}`, s.place());
      mounted = false;
      refreshLater.cancel();
      for (const off of offs) off();
      groups.destroy();
      s.destroy();
    },
    home: () => s.home(),
    context: () => ({ place: 'tidy', list: 'unidentified' }),
  };
}
