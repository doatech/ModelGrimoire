// Activity (docs/design.md, "Activity"; docs/frontend.md, "Rendering"): what
// the app did and is doing, newest first, in one list: the jobs running,
// each with its step, how far, its bar and Stop, and the download queue
// while it downloads; then what happened under day heads, each with its
// mark, its sentence, one button where it helps and its time. The
// sidebar's Running and Needs you are filters of the same list, Everything's
// tabs the part of the app it is about.
//
// The entries are read whole (the server keeps at most 1,000) when Activity
// is first shown and after each load, and heard as activity.added from then
// on, while it is shown or not, so coming back reads nothing. A row heard
// from the stream fades in; the rows below move at once, but a reader
// scrolled down keeps the rows they read in place. A Stop pressed is
// kept by its job's id, so a row drawn on another element shows it pressed,
// and the Stop keeps focus while its job stops.

import { h, setText } from '../../core/dom.js';
import { count, hourMinute } from '../../core/format.js';
import { panelParts } from '../../frame/panel.js';
import { ACTIVITY_TABS, route } from '../../frame/routes.js';
import { button, isDisabled, setDisabled } from '../../ui/button.js';
import { openDialog } from '../../ui/dialog.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { empty, noneLine } from '../../ui/empty.js';
import { createListFocus } from '../../ui/listfocus.js';
import { progress } from '../../ui/progress.js';
import { drawHead, setFacts, tipWhenCut } from '../../ui/rows.js';
import { icon } from '../../ui/icons.js';
import { fillTo, stateMark, stateShape } from '../../ui/states.js';
import { createList } from '../../ui/vlist.js';
import { counts, failedJob, fraction, jobAmount, jobLine, listOf, problemFacts } from './rows.js';

export const ITEMS = { everything: 'Everything', running: 'Running', 'needs-you': 'Needs you' };
export const TABS = { all: 'All', downloads: 'Downloads', library: 'Library', tidy: 'Tidy up' };

// What a list with nothing in it says, by filter and tab.
const NONE = { running: 'Nothing is running.', 'needs-you': 'Nothing needs you.' };
const NONE_TAB = { downloads: 'Nothing from Downloads in the last 30 days.', library: 'Nothing from the Library in the last 30 days.', tidy: 'Nothing from Tidy up in the last 30 days.' };

export const READ_LIMIT = 1000; // the most the server keeps
export const SLOW = 400; // --delay-progress: a read longer says so

export function activityPlace(app) {
  app.actions.add({ id: 'activity.open', title: 'Open Activity', icon: 'tray', search: true, run: () => app.go('#/activity') });
  // Undo on a move's entry runs the Library's model.undo-move, as the
  // move's message does.

  // What the place holds while the app runs.
  const held = {
    entries: null, // newest first; null until read
    early: [], // heard while the first read is on its way, newest first
    failed: [], // jobs that failed with no entry of their own, newest first
    readError: null,
    reading: null, // the read on its way
    undone: new Set(), // moves whose Undo was pressed, by job
    undoable: null, // moves the server can still take back, by job
    pressed: new Set(), // jobs whose Stop was pressed, until they end
    fresh: new Set(), // rows heard from the stream, not drawn yet
    left: null, // where the list was when Activity was left: {item, tab, anchor, focused}
  };
  let shown = null; // the view, while Activity is shown

  // The sidebar's counts.
  let sideCounts = counts({});
  const recount = () => {
    const next = counts({ jobs: app.stores.jobs.get(), downloads: app.stores.downloads.get() });
    if (next.running === sideCounts.running && next.needs === sideCounts.needs) return;
    sideCounts = next;
    if (app.stores.route.get().place === 'activity') app.emit('sidebar.changed');
  };
  app.stores.jobs.subscribe(() => {
    const ids = new Set(app.stores.jobs.get().map((j) => j.id));
    for (const id of held.pressed) if (!ids.has(id)) held.pressed.delete(id);
    recount();
    shown?.ask();
  });
  app.stores.downloads.subscribe(() => {
    recount();
    shown?.ask();
  });

  // Reading: the entries and the jobs that ended, at once; an answer is
  // joined with what the stream told meanwhile.
  async function read() {
    const mine = {};
    held.reading = mine;
    held.readError = null;
    const undoMine = ++undoRead;
    shown?.ask();
    try {
      const [act, jobList, undo] = await Promise.all([app.api.get(`/api/activity?limit=${READ_LIMIT}`), app.api.get(`/api/jobs?limit=${READ_LIMIT}`),
        app.api.get('/api/models/move/undo')]);
      if (held.reading !== mine) return;
      if (undoRead === undoMine) held.undoable = new Set(undo.jobs);
      const items = act.items ?? [];
      const newest = items[0]?.id ?? 0;
      const heard = (held.entries ?? held.early).filter((e) => e.id > newest);
      held.early = [];
      held.entries = [...heard, ...items];
      const ids = new Set(jobList.items.map((j) => j.id));
      held.failed = [...held.failed.filter((j) => !ids.has(j.id)), ...jobList.items.filter(failedJob)];
    } catch (err) {
      if (held.reading !== mine) return;
      held.readError = err;
    } finally {
      if (held.reading === mine) held.reading = null;
    }
    shown?.ask();
  }

  // Which moves can still be undone: an entry's ref says whether it could
  // when it was written, the server whether it can now (undone before a
  // reload, past the last 20, its models gone). Read again as moves come
  // and models go.
  let undoRead = 0;
  async function readUndoable() {
    const mine = ++undoRead;
    try {
      const undo = await app.api.get('/api/models/move/undo');
      if (mine !== undoRead) return;
      held.undoable = new Set(undo.jobs);
      shown?.ask();
    } catch {
      // Kept as it was: an Undo pressed that can't be is told so.
    }
  }
  app.on('models.removed', () => {
    if (held.entries) readUndoable();
  });

  app.on('activity.added', (e) => {
    // Before the first read, nothing is held or asked; during it, an entry
    // is kept for the read to join.
    if (!held.entries && !held.reading) return;
    if ((held.entries ?? held.early).some((x) => x.id === e.id)) return;
    // A move heard during the first read may have ended after the read's
    // undo list was answered: that list is read again, as for one heard
    // later.
    if (e.kind.startsWith('models.')) {
      if (e.ref?.undo && e.ref.job) held.undoable?.add(e.ref.job);
      readUndoable();
    }
    if (!held.entries) {
      held.early = [e, ...held.early];
      return;
    }
    held.entries = [e, ...held.entries];
    held.fresh.add(`entry-${e.id}`);
    shown?.ask();
  });
  app.on('job.added', (j) => {
    held.fresh.add(`job-${j.id}`);
  });
  app.on('job.done', (j) => {
    held.pressed.delete(j.id);
    if (!failedJob(j) || held.failed.some((x) => x.id === j.id)) return;
    held.failed = [j, ...held.failed];
    held.fresh.add(`failed-${j.id}`);
    shown?.ask();
  });
  // A load reads what it shows again: entries the stream missed while it
  // was away.
  app.on('loaded', () => {
    if (held.entries || held.readError) read();
  });

  const sidebar = () => ({
    title: 'Activity',
    current: route('activity', { item: app.stores.route.get().item, tab: 'all' }),
    groups: [{ id: 'activity.filters', items: [
      { route: route('activity', { item: 'everything', tab: 'all' }), label: 'Everything', icon: 'tray' },
      { route: route('activity', { item: 'running', tab: 'all' }), label: 'Running', state: 'working', count: sideCounts.running ? count(sideCounts.running) : null },
      { route: route('activity', { item: 'needs-you', tab: 'all' }), label: 'Needs you', state: 'needs-you', count: sideCounts.needs ? count(sideCounts.needs) : null },
    ] }],
  });

  function mount(panel, r) {
    shown = createView(app, panel, r, held, read);
    if (!held.entries && !held.reading) read();
    // Rows held are drawn at once, so arriving finds the list where it was
    // left, its focused row there for focus.
    if (held.entries) shown.draw();
    else shown.ask();
    return {
      update: (next) => shown.update(next),
      unmount() {
        shown.destroy();
        shown = null;
      },
      context: () => ({ place: 'activity' }),
      home: () => shown?.home() ?? null,
    };
  }
  return { sidebar, mount, held };
}

// createView draws Activity in panel for route r.
function createView(app, panel, r, held, read) {
  let at = r;
  const tabs = makeTabs(app, at);
  const parts = panelParts({ crumbs: [{ label: ITEMS[at.item], icon: 'tray' }], tabs: tabs.el }, app.go);
  const scroller = h('div', { class: 'activity-list scrolls', role: 'list', 'aria-label': 'Activity' });
  const aside = h('div', { class: 'activity-aside' }); // empty, reading, can't be read
  parts.list.append(scroller, aside);
  panel.replaceChildren(...parts.parts);
  const crumbHere = parts.bar.querySelector('.crumbs-here');
  const crumbIcon = parts.bar.querySelector('.crumbs-icon');
  // The crumb leads with the sidebar item's own shape: Running's circle
  // standing still at its third, as on its head.
  const drawCrumb = () => {
    const shape = at.item === 'everything' ? icon('tray') : stateShape(at.item === 'running' ? 'working' : 'needs-you', { fraction: at.item === 'running' ? 1 / 3 : undefined });
    crumbIcon.replaceChildren(shape);
    setText(crumbHere, ITEMS[at.item]);
  };
  drawCrumb();
  // The tabs sort Everything only: under Running and Needs you there is
  // too little to sort, and Needs you holds downloads alone.
  const drawTabs = () => {
    const show = at.item === 'everything' && !(at.tab === 'all' && held.entries && items.length === 0);
    if (show && !parts.tabRow.isConnected) panel.insertBefore(parts.tabRow, parts.main);
    else if (!show) parts.tabRow.remove();
  };

  const since = Date.now(); // shown since: a read longer than SLOW says so
  let restore = held.left; // the list as it was left, for the first rows drawn
  held.left = null;
  let items = [];
  let groupH = 36; // --group-h, read as the list draws
  const byKey = new Map(); // key → the item drawn last, kept while it shows the same
  const list = createList(scroller, {
    height: '--row-h',
    extra: (it) => (it?.type === 'head' ? groupH - list.rowH : 0),
    make: () => h('div'),
    draw: (el, it) => drawItem(el, it),
    // The focused row's own buttons follow it in Tab order, the others'
    // aren't stops: the list is one. Set here, not drawn, so a press isn't
    // lost to a redraw.
    placed: (el, i) => {
      focus.placed(el, i);
      for (const b of el.querySelectorAll('button')) if (b.tabIndex !== el.tabIndex) b.tabIndex = el.tabIndex;
    },
    state: (i, it) => (it?.type === 'job' ? held.pressed.has(it.job.id) : ''),
  });
  const focus = createListFocus(list, scroller, {
    count: () => items.length,
    isHead: (i) => items[i]?.type === 'head',
    open: (i, ev) => openRow(items[i], ev),
    name: (i) => (items[i]?.type === 'job' ? items[i].job.title : items[i]?.type === 'queue' ? items[i].title : items[i]?.text ?? ''),
  });

  // An item keeps its object while what it shows is the same, so the list
  // draws again only what changed.
  const keep = (it) => {
    const was = byKey.get(it.key);
    const same = was && (it.type === 'job' ? was.job === it.job
      : it.type === 'queue' ? was.title === it.title && was.amount === it.amount && was.fraction === it.fraction
      : it.type === 'head' ? was.title === it.title
        : was.text === it.text && was.mark === it.mark && was.time === it.time && JSON.stringify(was.act) === JSON.stringify(it.act));
    return same ? was : it;
  };

  let asked = false;
  let slowTimer = null;
  function ask() {
    if (asked) return;
    asked = true;
    requestAnimationFrame(draw);
  }

  // Where a row starts in the list: heads are --group-h, rows --row-h.
  const topOf = (i) => {
    let y = 0;
    for (let j = 0; j < i; j++) y += items[j]?.type === 'head' ? groupH : list.rowH;
    return y;
  };
  // The first row in view, and how far the list is scrolled past its top.
  const anchorOf = () => {
    const [first] = list.visible();
    return items[first] ? { key: items[first].key, offset: scroller.scrollTop - topOf(first) } : null;
  };
  const toAnchor = (a) => {
    const i = a ? items.findIndex((it) => it.key === a.key) : -1;
    if (i < 0) return;
    scroller.scrollTop = topOf(i) + a.offset;
    list.redraw();
  };

  function draw() {
    asked = false;
    if (!scroller.isConnected) return;
    // A reader scrolled down keeps the rows they read in place as rows come
    // above them; one at the top sees them arrive.
    let anchor = scroller.scrollTop > 0 ? anchorOf() : null;
    // Coming back to the list as it was left: its first row in view and
    // its focused row, once there are rows to find them in.
    const back = held.entries && restore?.item === at.item && restore.tab === at.tab ? restore : null;
    if (held.entries) restore = null;
    if (back) anchor = back.anchor;
    groupH = parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 36;
    const had = parts.list.contains(document.activeElement);
    const hadTab = parts.tabRow.contains(document.activeElement);
    const focusedKey = back ? back.focused : focus.at >= 0 ? items[focus.at]?.key : '';
    const next = listOf({
      jobs: app.stores.jobs.get(), failed: held.failed, entries: held.entries ?? [], downloads: app.stores.downloads.get(),
      item: at.item, tab: at.tab, undone: held.undone, undoable: held.undoable,
    }).map(keep);
    byKey.clear();
    for (const it of next) byKey.set(it.key, it);
    items = next;
    // Focus stays on its row by key, else on the row in its place.
    const was = focus.at;
    const now = focusedKey ? items.findIndex((it) => it.key === focusedKey) : -1;
    focus.set(now >= 0 ? now : Math.min(Math.max(was, 0), items.length - 1));
    list.set(items);
    toAnchor(anchor);
    drawTabs();
    drawAside();
    // Focus that was in the list stays there: on the row in its place, else
    // on what the list says instead, never on the page.
    // So does focus on a tab whose row went (Running, Needs you, Everything
    // with nothing at all).
    // Arrived on while still read, with nothing to take focus yet: the
    // first drawing that has something takes it, if focus is nowhere.
    const waited = waiting && (document.activeElement ?? document.body) === document.body;
    if ((had && !parts.list.contains(document.activeElement)) || (hadTab && !parts.tabRow.isConnected) || waited) {
      const to = toHome();
      if (to) {
        waiting = false;
        to.focus();
      }
    }
  }
  let waiting = false;

  // toHome is what takes focus in the panel: the focused row; with none,
  // what the list says instead, else the chosen tab where the tabs show.
  function toHome() {
    if (items.some((it) => it.type !== 'head')) return { focus: () => focus.focus({ scroll: false }) };
    return focusables().find((el) => aside.contains(el)) ?? (parts.tabRow.isConnected ? panel.querySelector('.pill-tab[aria-selected="true"]') : null);
  }

  // What shows where the rows would be: nothing yet, while reading (after
  // --delay-progress), can't be read, or nothing in this filter.
  function drawAside() {
    clearTimeout(slowTimer);
    let show = null;
    if (held.readError && !held.entries) {
      show = empty({ title: 'Activity couldn’t be read', words: held.readError.message, main: { label: 'Try again', run: read } });
    } else if (!held.entries) {
      const reading = h('div', { class: 'rows-none activity-reading' }, stateMark('working', 'Reading what happened…'));
      const wait = SLOW - (Date.now() - since);
      if (wait <= 0) show = reading;
      else slowTimer = setTimeout(() => aside.replaceChildren(reading), wait);
    } else if (items.length === 0) {
      if (at.item === 'everything' && at.tab === 'all') {
        show = empty({ title: 'Nothing has happened yet', words: 'What the app does shows here.', mark: 'plus',
          main: { label: 'Add a model', run: () => app.run('add.open', {}) } });
      } else {
        const words = NONE[at.item] ?? NONE_TAB[at.tab];
        const all = at.tab !== 'all' ? { label: 'Show all', run: () => app.go(route('activity', { item: at.item, tab: 'all' }), { replace: true }) }
          : { label: 'Show everything', run: () => app.go(route('activity', { item: 'everything', tab: 'all' })) };
        show = noneLine(words, all);
      }
    }
    aside.replaceChildren(...(show ? [show] : []));
    scroller.hidden = Boolean(show) || (!held.entries && items.length === 0);
  }
  const focusables = () => [...panel.querySelectorAll('button, a[href], [tabindex]')].filter((el) => el.tabIndex >= 0 && el.checkVisibility());

  // Drawing a row.
  function drawItem(el, it) {
    if (!it) return;
    const fresh = held.fresh.delete(it.key);
    if (it.type === 'head') {
      drawHead(el, { title: it.title, state: it.state ?? '' });
      // The board's working circle at its third, standing still: the rows
      // say how far each job is.
      const shape = el.querySelector('.state-working');
      if (shape) fillTo(shape, 1 / 3);
      el.setAttribute('role', 'listitem');
      el.dataset.key = it.key;
    } else if (it.type === 'job') drawJobRow(el, it, { stopping: it.job.stopping || held.pressed.has(it.job.id) });
    else if (it.type === 'queue') drawQueueRow(el, it);
    else drawEntryRow(el, it);
    if (fresh) el.classList.add('is-new');
  }

  // A sentence or a job's name cut short is shown whole in its tooltip,
  // and only then: whether it is cut is known only as drawn, so it is asked
  // as the pointer comes to it or focus to its row.
  scroller.addEventListener('pointerover', (ev) => {
    const words = ev.target.closest?.('.activity-text, .activity-job-name');
    if (!words) return;
    if (words.scrollWidth > words.clientWidth) words.dataset.tip = words.textContent;
    else delete words.dataset.tip;
  });
  tipWhenCut(scroller, '.activity-row', '.activity-text, .activity-job-name');

  // A press on a row's own button.
  scroller.addEventListener('click', (ev) => {
    const stop = ev.target.closest('[data-stop]');
    if (stop) {
      if (!isDisabled(stop)) stopJob(Number(stop.dataset.stop));
      return;
    }
    const act = ev.target.closest('[data-act]');
    if (!act || isDisabled(act)) return;
    const el = act.closest('.activity-row');
    const it = items.find((x) => x.key === el?.dataset.key);
    if (it) runAct(it);
  });

  async function stopJob(id) {
    held.pressed.add(id);
    list.redraw();
    try {
      await app.api.send('POST', `/api/jobs/${id}/stop`, {});
    } catch (err) {
      // Refused: it isn't stopping, and Stop can be pressed again.
      held.pressed.delete(id);
      list.redraw();
      app.problem(err.message);
    }
  }

  function runAct(it) {
    const a = it.act;
    if (a.go) app.go(a.go);
    else if (a.details) details(it);
    else if (a.undo && !held.undone.has(a.undo)) {
      // Pressed once: it goes, the control answering; what the move back
      // did is its own entry.
      held.undone.add(a.undo);
      ask();
      app.actions.run('model.undo-move', { job: a.undo });
    }
  }

  // Enter on a row does what its button would, but Undo, which is pressed
  // only on purpose; a click on a problem's row shows its details.
  function openRow(it, ev) {
    if (!it?.act) return;
    if (ev?.type === 'click') {
      if (it.act.details) details(it);
      return;
    }
    if (!it.act.undo) runAct(it);
  }

  // A problem's details: why, when it ran, and the code its failure
  // carries where the reason doesn't say it already.
  function details(it) {
    const { why, when, code } = problemFacts(it.job);
    const facts = [['When', when], ['Code', code]].filter(([, v]) => v);
    openDialog({
      title: it.job.title,
      line: why,
      body: [h('dl', { class: 'activity-facts' }, ...facts.flatMap(([k, v]) => [h('dt', null, k), h('dd', { class: k === 'Code' ? 'mono' : null }, v)]))],
      cancel: 'Close',
    });
  }

  return {
    ask,
    update(next) {
      at = next;
      tabs.update(next);
      drawCrumb();
      scroller.scrollTop = 0;
      focus.set(0);
      ask();
    },
    // Arriving puts focus on the list's focused row; with no rows yet, on
    // what the list says instead or the chosen tab.
    home() {
      if (!items.some((it) => it.type !== 'head')) {
        const to = toHome();
        waiting = !to;
        return to;
      }
      focus.focus({ scroll: false });
      return list.el(focus.at);
    },
    draw,
    destroy() {
      // Kept while the page is open: the list as it is left.
      if (items.length) held.left = { item: at.item, tab: at.tab, anchor: scroller.scrollTop > 0 ? anchorOf() : null, focused: focus.at >= 0 ? items[focus.at]?.key ?? '' : '' };
      clearTimeout(slowTimer);
      list.destroy();
      focus.destroy();
    },
  };
}

// The rows, each drawn on the element the list gives it; exported for the
// gallery. A job's or the queue's row on the element that showed it is
// changed in place, so the button with focus stays.

// barRow makes el a row of something running: its name, its line, how far
// in words, its bar and its button, made once for el and kept.
function barRow(el, kind, key, makeButton) {
  if (el._kind !== kind || el.dataset.key !== key) {
    el._kind = kind;
    el._name = h('span', { class: 'activity-job-name' });
    el._line = h('span', { class: 'activity-job-line selectable' });
    el._amount = h('span', { class: 'activity-amount' });
    el._bar = progress({ label: '' });
    el._button = makeButton();
    el.replaceChildren(el._name, el._line, el._amount, el._bar.el, el._button);
  }
  el.className = `row activity-row activity-job${kind === 'queue' ? ' activity-queue' : ''}`;
  el.setAttribute('role', 'listitem');
  el.dataset.key = key;
}

// setBar shows how far: a fraction, or null with no end known.
function setBar(el, label, f) {
  el._bar.el.setAttribute('aria-label', label);
  el._bar.el.classList.toggle('is-unknown', f === null);
  el._bar.set(f ?? 0);
}

// drawJobRow is a running job: its step, how far, and Stop, disabled while
// it stops.
export function drawJobRow(el, it, { stopping = false } = {}) {
  const j = it.job;
  barRow(el, 'job', it.key, () => button('Stop', { small: true, class: 'activity-stop' }));
  setText(el._name, j.title);
  setFacts(el._line, jobLine(j, { stopping }));
  setText(el._amount, jobAmount(j));
  setBar(el, j.title, fraction(j));
  el._button.dataset.stop = String(j.id);
  setDisabled(el._button, stopping, 'It stops once the file in hand is done.');
  el._button.setAttribute('aria-label', `Stop ${j.title}`);
}

// drawQueueRow is the download queue while something downloads: how many
// files, the queue's bar, and Show, which leads to it.
export function drawQueueRow(el, it) {
  barRow(el, 'queue', it.key, () => button(it.act.label, { small: true, class: 'activity-act', 'data-act': '', 'data-tip': it.act.tip }));
  setText(el._name, it.title);
  setText(el._amount, it.amount);
  setBar(el, it.title, it.fraction);
}

// drawEntryRow is what happened: its mark, its sentence, its one button
// and its time.
export function drawEntryRow(el, it) {
  el._kind = 'entry';
  el.className = 'row activity-row activity-entry';
  el.setAttribute('role', 'listitem');
  el.dataset.key = it.key;
  const act = it.act ? button(it.act.label, { small: true, class: 'activity-act', 'data-act': '', 'data-tip': it.act.tip ?? null }) : null;
  // A problem's mark is a shape of its own, not a colour on the ring
  // that says nothing changed.
  const mark = it.mark === 'problem' ? h('span', { class: 'activity-problem' }, stateShape('needs-you', { size: 12 }))
    : h('span', { class: `activity-mark is-${it.mark}`, 'aria-hidden': 'true' });
  el.replaceChildren(...[
    mark,
    h('span', { class: 'activity-text selectable' }, it.text),
    act,
    // Its hour: the day's head says the day.
    h('span', { class: 'activity-time' }, hourMinute(it.time)),
  ].filter(Boolean));
}

// makeTabs is the tab row: All, Downloads, Library, Tidy up.
function makeTabs(app, r) {
  let at = r;
  const tabs = pillTabs({ label: 'What it is about', tabs: ACTIVITY_TABS.map((id) => ({ id, label: TABS[id] })), chosen: r.tab,
    onchange: (tab) => app.go(route('activity', { item: at.item, tab }), { replace: true }) });
  return {
    el: tabs.el,
    update(next) {
      at = next;
      tabs.update(ACTIVITY_TABS.map((id) => ({ id, label: TABS[id] })), next.tab);
    },
  };
}
