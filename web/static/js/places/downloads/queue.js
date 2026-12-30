// The queue (docs/design.md, "Downloads"; the Downloads board): the bar, the
// summary with how far the queue is, the total speed and when it should be
// done, the tab row with its counts and Pause all, the downloads grouped by state
// in the one list (44 rows under 36 heads, one Tab stop), and the download
// chosen in the right pane. A row is drawn again only when its download is
// a new object, which the store makes only for the one that changed, or
// when what it shows beside it changed. Space does a row's first act,
// Enter shows it in the pane (opens a finished one's model), Delete asks to
// cancel it; a row dragged up or down moves it, a 2 --accent line where it
// lands.

import { h, setText } from '../../core/dom.js';
import { speed } from '../../core/format.js';
import { paced, perFrame } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { route } from '../../frame/routes.js';
import { button, iconButton, setDisabled } from '../../ui/button.js';
import { empty, noneLine } from '../../ui/empty.js';
import { createListFocus } from '../../ui/listfocus.js';
import { openMenu } from '../../ui/menu.js';
import { burst } from '../../ui/motion.js';
import { thumb } from '../../ui/pictures.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { progress } from '../../ui/progress.js';
import { drawHead, setFacts } from '../../ui/rows.js';
import { createSummary } from '../../ui/summary.js';
import { createList } from '../../ui/vlist.js';
import { createDownloadPane } from './pane.js';
import { createRecent } from './recent.js';
import { TABS, barWords, canBeNext, createSpeedHold, firstAct, forecast, groupOf, grouped, lineOf, lineSaid, nameOf, needsWords, percentOf, tabCounts, totalSpeed } from './words.js';
import { bytes } from '../../core/format.js';

const DRAG = 'application/x-modelgrimoire-download';
const FINISHING = 2000; // ms a finished download's row keeps its moment: --duration-moment, and a little

// queueMenu is the bar's More: Pause all and Resume all are the tab row's
// button, so it holds what that doesn't, Clear finished.
export function queueMenu(app, acts) {
  const doneToday = app.stores.downloads.get().filter((d) => groupOf(d) === 'done').map((d) => d.id);
  return [[
    { label: 'Clear finished', disabled: !doneToday.length, why: 'Nothing has finished today', run: () => acts.all('clear', doneToday) },
  ]];
}

// rowMenu is a download's menu: its first act, Download next and its page,
// then Cancel…; a finished one's Open and Show in folder, then Remove from
// the list.
export function rowMenu(d, list, run) {
  if (d.state === 'done') {
    return [[{ label: 'Open', action: 'download.open', run: () => run('open') }, { label: 'Show in folder', icon: 'folder', run: () => run('reveal') }],
      [{ label: 'Remove from the list', action: 'download.remove', run: () => run('remove') }]];
  }
  const first = firstAct(d);
  const items = [{ label: first.label, icon: { pause: 'pause', resume: 'resume', retry: 'retry', choose: 'folder' }[first.act], action: `download.${first.act}`, run: () => run(first.act) }];
  if (canBeNext(d, list)) items.push({ label: 'Download next', icon: 'arrowDown', run: () => run('next') });
  // A direct link has no page of its own to look up.
  // It asks before the browser opens: a menu item that asks ends in "…".
  if (d.source !== 'direct') items.push({ label: 'Open its page…', icon: 'external', run: () => run('page') });
  return [items, [{ label: 'Cancel…', danger: true, action: 'download.cancel', run: () => run('cancel') }]];
}

// queueView draws the queue in panel at route r.
export function queueView(app, panel, r, { acts, hostSpeeds, steady = createSpeedHold(), kept = {} }) {
  let tab = r.tab || 'all';
  let chosenId = null; // the download the pane shows
  let menuId = null; // the row whose menu is open
  let dragging = null; // the download being dragged
  let items = [];
  const heads = new Map(); // a group's head item, kept while its count stays, so its row isn't drawn again
  const pace = paced(1000);

  // The bar: Queue and More. Under it, while anything is left, the whole
  // queue's summary: how far it is, how much that is of what, the total
  // speed and when it should be done, over its bar.
  const more = iconButton('more', 'More', { 'aria-haspopup': 'menu', onclick: () => openMenu(queueMenu(app, acts), { anchor: more, label: 'Queue menu' }) });
  const speedEl = h('span', { class: 'queue-speed' });
  const queueBar = progress({ label: 'How much of the queue is done', wide: true });
  const when = h('span', { class: 'queue-when' });
  const summary = createSummary({ facts: [speedEl, when], bar: queueBar.el });
  // The tab row, while the queue has anything: the tabs, each with its
  // count while it has one; Pause all at the right.
  const tabs = pillTabs({ label: 'Downloads', tabs: TABS.map((t) => ({ id: t.id, label: t.label })), chosen: tab,
    onchange: (id) => app.go(route('downloads', { item: 'queue', tab: id }), { replace: true }) });
  const allButton = button('Pause all', { icon: 'pause', onclick: () => acts.all(allButton.dataset.what) });
  const parts = panelParts({ crumbs: [{ label: 'Queue', icon: 'download' }], buttons: [more], summary: summary.el, tabs: tabs.el, tools: [allButton] }, app.go);

  // The list and the pane beside it.
  const scroller = h('div', { class: 'download-list scrolls', role: 'list', 'aria-label': 'The queue' });
  const nothing = h('div', { class: 'download-nothing', hidden: true });
  const recent = createRecent(app); // under an empty queue: what finished last
  const dropLine = h('div', { class: 'download-drop-line', hidden: true, 'aria-hidden': 'true' });
  parts.list.append(scroller, nothing);
  const pane = createDownloadPane(app, { act: (name, id, b) => run(name, id, b), steady,
    line: () => ({ held: held(), starts: plan.starts, windowStart: windowStart() }) });
  parts.main.append(pane.el);
  panel.replaceChildren(...parts.parts);

  const downloads = () => app.stores.downloads.get();
  const shownDownloads = () => items.filter((x) => !x.head).map((x) => x.d);
  const roots = () => app.stores.roots.get() ?? [];
  let heldNow = ''; // why the whole queue waits: window, metered or ''
  const held = () => heldNow;
  // A row's item: the download and the group it is drawn in, kept while
  // both stay, so a row is drawn again only when either changed.
  const wrapped = new WeakMap();
  const itemOf = (d, group) => {
    let w = wrapped.get(d);
    if (!w || w.group !== group) wrapped.set(d, (w = { d, group }));
    return w;
  };
  let plan = { starts: new Map(), end: null };
  const windowStart = () => app.stores.settings.get()?.settings?.downloads?.timed?.start ?? '';

  // A head takes --group-h, its 36 and the 1 clear over and under it.
  const headH = () => parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 36;
  const list = createList(scroller, {
    height: '--row-h',
    extra: (item) => (item?.head ? headH() - list.rowH : 0),
    make: () => makeRow(),
    draw: (el, item, i, st) => drawItem(el, item, i, st),
    state: (i, item) => (item?.head ? '' : {
      // The row shown in the pane, while the pane shows: as a sheet, only
      // while it is out.
      chosen: item.d.id === chosenId && (!panel.closest('.is-sheet-pane') || pane.sheet.out),
      menu: item.d.id === menuId,
      drag: item.d.id === dragging,
      line: lineOf(item.d, item.group.id, { held: held(), roots: roots(), starts: plan.starts, windowStart: windowStart() }),
    }),
    placed: (el, i) => {
      focus.placed(el, i);
      const t = el.tabIndex === 0 ? 0 : -1;
      for (const b of el.querySelectorAll('button')) if (b.tabIndex !== t) b.tabIndex = t;
    },
  });
  list.body.append(dropLine);
  const focus = createListFocus(list, scroller, {
    count: () => items.length,
    isHead: (i) => Boolean(items[i]?.head),
    toggle: (i) => {
      const d = items[i].d;
      const a = firstAct(d);
      if (a) run(a.act, d.id, list.el(i));
    },
    open: (i) => choose(items[i].d, list.el(i)),
    remove: (i) => run(items[i].d.state === 'done' ? 'remove' : 'cancel', items[i].d.id, list.el(i)),
    moved: (i) => (kept.id = items[i]?.d?.id ?? null),
    name: (i) => nameOf(items[i].d),
  });
  scroller.addEventListener('scroll', () => (kept.top = scroller.scrollTop), { passive: true });

  // makeRow is a row's element, its parts made once: a row drawn again
  // fills them, so the speed's pace and the bar's motion hold.
  function makeRow() {
    const el = h('div');
    el._parts = {
      pic: h('span', { class: 'download-row-picture' }),
      name: h('span', { class: 'row-name' }),
      line: h('span', { class: 'row-line' }),
      bar: progress({ label: 'How far it has got' }),
      pct: h('span', { class: 'download-row-pct' }),
      size: h('span', { class: 'row-size' }),
      end: h('span', { class: 'download-row-end' }),
    };
    el._parts.bar.el.classList.add('download-row-bar');
    return el;
  }

  function drawItem(el, item, i, st) {
    if (item.head) {
      drawHead(el, { title: item.group.title, count: item.count, state: item.group.state });
      // A group's working circle stands still: its rows say how far each is.
      el.querySelector('.is-turning')?.classList.remove('is-turning');
      el.setAttribute('role', 'presentation');
      for (const a of ['aria-setsize', 'aria-posinset', 'aria-label', 'draggable', 'data-id']) el.removeAttribute(a);
      return;
    }
    const d = item.d;
    const g = item.group.id;
    const p = el._parts;
    el.className = ['row', 'download-row', `is-${g}`, st.chosen && 'is-chosen', st.menu && 'is-menu', st.drag && 'is-dragging',
      Date.now() - (finishing.get(d.id) ?? -Infinity) < FINISHING && 'is-finishing'].filter(Boolean).join(' ');
    if (sparks.delete(d.id)) burst(p.pic, { colour: '--done' });
    el.setAttribute('role', 'listitem');
    el.dataset.id = String(d.id);
    el.draggable = d.state !== 'done';
    const shown = shownDownloads();
    el.setAttribute('aria-setsize', String(shown.length));
    el.setAttribute('aria-posinset', String(shown.indexOf(d) + 1));
    // A row with no words of its own says how far it has got.
    const pc = percentOf(d);
    const said = lineSaid(st.line) || (pc !== null && g !== 'next' ? `${pc}%` : '');
    el.setAttribute('aria-label', `${nameOf(d)}, ${item.group.title.toLowerCase()}${said ? `: ${said}` : ''}`);
    if (p.pic.dataset.kind !== (d.kind ?? '')) {
      p.pic.dataset.kind = d.kind ?? '';
      p.pic.replaceChildren(thumb({ kind: d.kind }));
    }
    setText(p.name, nameOf(d));
    p.name.dataset.tip = d.file || nameOf(d);
    // The speed and time left at most once a second; another line at once.
    pace(p.line, `${d.id}:${g}`, () => setFacts(p.line, st.line));
    const ends = [];
    // One running, or paused partway, shows how far it has got: a paused
    // one's bar and percentage in --muted, as its head's shape is.
    const partway = g === 'downloading' || (g === 'paused' && d.doneBytes > 0);
    if (partway) {
      p.bar.set((pc ?? 0) / 100);
      p.bar.el.classList.toggle('is-flowing', g === 'downloading' && d.speed > 0);
      p.bar.el.setAttribute('aria-label', `${nameOf(d)}: how far it has got`);
      setText(p.pct, pc === null ? '' : `${pc}%`);
      ends.push(p.bar.el, p.pct, g === 'paused' ? rowButton('resume', `Resume ${nameOf(d)}`) : rowButton('pause', `Pause ${nameOf(d)}`));
    } else if (g === 'needs') {
      // Its answer is a chosen pill: the screen's one main button is Add a
      // model's, however many downloads need the person.
      const n = needsWords(d);
      ends.push(button(n.button.label, { kind: 'chosen', small: true, 'data-act': n.button.act }));
    } else {
      setText(p.size, d.size > 0 ? bytes(d.size) : '');
      ends.push(p.size);
      if (g === 'paused') ends.push(rowButton('resume', `Resume ${nameOf(d)}`));
      else if (g === 'waiting') ends.push(rowButton('pause', `Pause ${nameOf(d)}`));
    }
    // A row is kept by its place, so the download it draws changes under
    // it: its buttons, named for their download, go with that.
    const key = `${d.id}|${nameOf(d)}|${g}|${partway}|${ends.length}|${g === 'needs' ? needsWords(d).button.label : ''}`;
    if (p.end.dataset.key !== key || g === 'needs') {
      p.end.dataset.key = key;
      p.end.replaceChildren(...ends);
    }
    if (el.firstChild !== p.pic) el.replaceChildren(p.pic, p.name, p.line, p.end);
  }

  const rowButton = (name, label) => iconButton(name, label, { class: 'download-row-button', 'data-act': name });

  // A download seen to finish while the queue shows has its moment: its row
  // washed in done's colour, its tick drawn (motion.css), for FINISHING.
  let states = new Map(); // id → its state when last drawn
  const sparks = new Set(); // ids of those finished, their sparks not yet thrown
  const finishing = new Map(); // id → when it was seen to finish
  const heard = (all, now) => {
    const was = states;
    states = new Map(all.map((d) => [d.id, d.state]));
    for (const [id, at] of finishing) if (now - at > FINISHING) finishing.delete(id);
    for (const d of all) if (d.state === 'done' && was.has(d.id) && was.get(d.id) !== 'done') {
      finishing.set(d.id, now);
      sparks.add(d.id);
    }
  };

  // render builds the rows from the store: groups, each head, the counts.
  const draw = () => {
    const now = Date.now();
    // A running download's last speed is kept between its bytes' steps.
    const all = downloads().map((d) => steady.of(d, now));
    heard(all, now);
    const lanes = app.stores.settings.get()?.settings?.downloads?.filesAtOnce ?? 2;
    plan = forecast(all, { lanes, now, speedOf: (host) => hostSpeeds.of(host, now) });
    const groups = grouped(all, tab, now);
    // Focus stays on its download when rows move under it: the row's, or
    // that of a button in a row (pressed with the pointer, it may not be the
    // focused row).
    const active = document.activeElement;
    const inRow = scroller.contains(active) ? active.closest('.download-row') : null;
    const focusedId = inRow ? Number(inRow.dataset.id) : items[focus.at]?.d?.id ?? kept.id ?? null;
    const onButton = Boolean(inRow) && active !== inRow;
    items = [];
    for (const { group, items: ds } of groups) {
      let head = heads.get(group.id);
      if (!head || head.count !== ds.length) heads.set(group.id, (head = { head: true, group, count: ds.length }));
      items.push(head);
      for (const d of ds) items.push(itemOf(d, group));
    }
    // The pane shows a row of the list: one that left it, or isn't in the
    // tab shown, gives the pane to the first that is.
    if (chosenId !== null && !shownDownloads().some((d) => d.id === chosenId)) chosenId = null;
    if (chosenId === null) chosenId = (shownDownloads().find((d) => d.state !== 'done') ?? shownDownloads()[0])?.id ?? null;
    pane.show(chosenId);
    pane.redraw();
    // Focus in the list, or on what the empty list offered (Show all).
    const had = scroller.contains(active) || nothing.contains(active);
    list.set(items);
    const at = items.findIndex((x) => x.d?.id === focusedId);
    focus.set(at >= 0 ? at : focus.at < 0 ? 0 : Math.min(focus.at, items.length - 1));
    kept.id = items[focus.at]?.d?.id ?? null;
    // A button whose row now draws another download, or that went with its
    // own, gives focus to its download's row: its button, else the row, so
    // the next press acts on the download pressed, not the one in its place.
    const own = at >= 0 ? list.el(at) : null;
    if (onButton && own && !own.contains(document.activeElement)) (own.querySelector('[data-act]') ?? own).focus({ preventScroll: true });
    app.stores.driveRoot.set(all.find((d) => d.dest && d.state !== 'done' && groupOf(d, now))?.dest.root ?? '');
    drawTop(all, now, groups);
    drawNothing(all, now);
    // Focus that was on a row that went, or on Show all as rows came, goes
    // to the row in its place, or, with none left, to what the empty list
    // offers.
    const still = document.activeElement;
    if (had && !scroller.contains(still) && !(nothing.contains(still) && !nothing.hidden)) {
      if (items.length) focus.focus({ scroll: false });
      else (nothing.querySelector('button') ?? tabs.el.querySelector('[tabindex="0"]'))?.focus();
    }
  };
  const render = perFrame(draw);

  function drawTop(all, now) {
    const counts = tabCounts(all, now);
    tabs.update(TABS.map((t) => ({ id: t.id, label: t.label, count: counts[t.id] || null })), tab);
    parts.tabRow.hidden = !all.some((d) => groupOf(d, now));
    const b = barWords(all, { held: held(), windowStart: windowStart(), end: plan.end, now });
    summary.set(b);
    queueBar.el.hidden = b.fraction === null;
    queueBar.set(b.fraction ?? 0);
    setText(when, b.when);
    const s = totalSpeed(all);
    queueBar.el.classList.toggle('is-flowing', s > 0);
    pace(speedEl, 'speed', () => setText(speedEl, s > 0 ? speed(s) : ''));
    const pausable = all.some((d) => ['queued', 'downloading', 'waiting'].includes(d.state) || (d.state === 'failed' && d.retryAt));
    const paused = all.some((d) => d.state === 'paused');
    const what = pausable ? 'pause-all' : paused ? 'resume-all' : '';
    allButton.hidden = !what;
    if (what && allButton.dataset.what !== what) {
      allButton.dataset.what = what;
      allButton.replaceChildren(...button(what === 'pause-all' ? 'Pause all' : 'Resume all', { icon: what === 'pause-all' ? 'pause' : 'resume' }).childNodes);
    }
  }

  // drawNothing says so where a tab has nothing: Empty for an empty queue,
  // one line for a tab with none of its kind.
  function drawNothing(all) {
    const none = items.length === 0;
    scroller.hidden = none;
    pane.el.hidden = none || chosenId === null;
    // Messages sit left of the pane while it shows beside the list.
    panel.closest('.frame')?.classList.toggle('has-pane', !pane.el.hidden);
    nothing.hidden = !none;
    if (!none) return;
    const queueEmpty = !all.some((d) => groupOf(d));
    const key = queueEmpty ? 'empty' : tab;
    if (nothing.dataset.key === key) return;
    nothing.dataset.key = key;
    if (queueEmpty) recent.load();
    nothing.replaceChildren(queueEmpty
      ? h('div', { class: 'download-idle' },
        empty({ title: 'Nothing downloading', words: 'Paste a link anywhere to download a model.', mark: 'plus',
          main: { label: 'Add a model', run: () => app.run('add.open', {}) }, ghost: { label: 'Show History', run: () => app.go(route('downloads', { item: 'history' })) } }),
        recent.el)
      : noneLine({ 'needs-you': 'Nothing needs you.', 'done-today': 'Nothing has finished today.' }[tab] ?? 'Nothing here.',
        { label: 'Show all', run: () => app.go(route('downloads', { item: 'queue', tab: 'all' }), { replace: true }) }));
  }

  // choose shows a download in the pane (out as a sheet under 1100); a
  // finished one opens its model.
  function choose(d, from) {
    if (!d || d.head) return;
    if (d.state === 'done') return run('open', d.id, from);
    chosenId = d.id;
    pane.show(d.id);
    list.redraw();
    if (panel.closest('.is-sheet-pane')) pane.sheet.show();
  }

  // run does an act on download id, focus kept in the list: one that takes
  // the download away leaves focus on the row in its place.
  function run(name, id, from = document.activeElement) {
    return acts.run(name, id, { returnTo: from });
  }

  // A press on a row's own button.
  scroller.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-act]');
    const row = ev.target.closest('.download-row');
    if (!b || !row) return;
    run(b.dataset.act, Number(row.dataset.id), b);
  });

  // A row's menu: a right click (focus stays where it was), the menu key or
  // Shift F10 (at the row).
  function menuAt(i, at) {
    const d = items[i]?.d;
    if (!d) return false;
    menuId = d.id;
    list.redraw();
    openMenu(rowMenu(d, downloads(), (act) => run(act, d.id, list.el(i))), { ...at, label: `${nameOf(d)} menu`,
      onClose: () => {
        menuId = null;
        list.redraw();
      } });
    return true;
  }
  scroller.addEventListener('contextmenu', (ev) => {
    const row = ev.target.closest('.download-row');
    if (!row) return;
    ev.preventDefault();
    menuAt(row._row, { x: ev.clientX, y: ev.clientY, returnTo: document.activeElement });
  });

  // Dragging a row up or down the queue: the line shows where it lands.
  let dropBefore = undefined; // the download it goes before; null for the end
  scroller.addEventListener('dragstart', (ev) => {
    const row = ev.target.closest?.('.download-row');
    if (!row || !row.draggable) return;
    dragging = Number(row.dataset.id);
    ev.dataTransfer.setData(DRAG, String(dragging));
    ev.dataTransfer.effectAllowed = 'move';
    list.redraw();
  });
  scroller.addEventListener('dragover', (ev) => {
    if (dragging === null || !ev.dataTransfer.types.includes(DRAG)) return;
    ev.preventDefault();
    ev.dataTransfer.dropEffect = 'move';
    const row = ev.target.closest?.('.download-row');
    if (!row) return;
    const i = row._row;
    const r = row.getBoundingClientRect();
    const after = ev.clientY > r.top + r.height / 2;
    const unfinished = items.filter((x) => !x.head && x.d.state !== 'done');
    const at = unfinished.indexOf(items[i]);
    if (at < 0) return;
    const before = after ? unfinished[at + 1] ?? null : items[i];
    dropBefore = before ? before.d.id : null;
    const ref = before ? items.indexOf(before) : i;
    const y = before ? list.el(ref)?._top ?? 0 : (list.el(i)?._top ?? 0) + list.rowH;
    dropLine.style.transform = `translateY(${y - 1}px)`;
    dropLine.hidden = false;
  });
  const endDrag = () => {
    dragging = null;
    dropBefore = undefined;
    dropLine.hidden = true;
    list.redraw();
  };
  scroller.addEventListener('drop', (ev) => {
    if (dragging === null) return;
    ev.preventDefault();
    const id = dragging;
    const before = dropBefore;
    endDrag();
    if (before !== undefined && before !== id) acts.moveTo(id, before);
  });
  scroller.addEventListener('dragend', endDrag);

  // Every second: the countdowns and the forecast.
  const tick = setInterval(() => {
    if (items.some((x) => x.group?.id === 'waiting' || x.group?.id === 'next')) render();
  }, 1000);

  const offs = [
    app.stores.downloads.subscribe(render),
    app.stores.settings.subscribe(render),
    app.stores.roots.subscribe(render),
    app.on('downloads.held', (data) => {
      heldNow = data.held ?? '';
      render();
    }),
  ];
  app.api.get('/api/downloads?list=queue&limit=1').then((x) => {
    heldNow = x.held ?? '';
    render();
  }).catch(() => {});
  draw(); // now: the frame puts focus on a row as the place shows
  if (kept.top) scroller.scrollTop = kept.top;

  return {
    update(next) {
      tab = next.tab || 'all';
      render();
    },
    unmount() {
      panel.closest('.frame')?.classList.remove('has-pane');
      clearInterval(tick);
      pace.cancel();
      pane.destroy();
      focus.destroy();
      list.destroy();
      for (const off of offs) off();
    },
    home: () => {
      if (items.length) {
        focus.focus({ scroll: false });
        return list.el(focus.at);
      }
      return nothing.querySelector('button');
    },
    sheet: () => (pane.sheet.out ? pane.sheet : null),
    keys: {
      menu: () => {
        const i = focus.at;
        if (!scroller.contains(document.activeElement) || i < 0) return false;
        const r = list.el(i)?.getBoundingClientRect();
        return menuAt(i, r ? { x: r.left + 48, y: r.bottom, returnTo: list.el(i) } : {});
      },
    },
  };
}
