// History (docs/design.md, "Downloads", History; not drawn, built from the
// queue's rows): the downloads that finished, failed or were cancelled
// before today, the last 30 days, newest first under a head for each day.
// It reads the server's history whole (up to 1,000), with the finished ones
// still in the queue from before today, and reads again a moment after a
// download leaves the queue. A click opens a finished one's model; its menu
// has Show in folder, Download again (for one that failed or was
// cancelled) and Remove from the list (for one still in the queue).

import { h } from '../../core/dom.js';
import { bytes } from '../../core/format.js';
import { throttle } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { empty, noneLine } from '../../ui/empty.js';
import { createListFocus } from '../../ui/listfocus.js';
import { openMenu } from '../../ui/menu.js';
import { thumb } from '../../ui/pictures.js';
import { drawHead, facts } from '../../ui/rows.js';
import { stateMark } from '../../ui/states.js';
import { createList } from '../../ui/vlist.js';
import { HISTORY_DAYS, historyBar, historyDays, historyLine, lineSaid, nameOf } from './words.js';

// historyMenu is a History row's menu.
export function historyMenu(d, { inQueue }, run) {
  const first = [];
  if (d.state === 'done') first.push({ label: 'Open', action: 'download.open', run: () => run('open') }, { label: 'Show in folder', icon: 'folder', run: () => run('reveal') });
  else first.push({ label: 'Download again', icon: 'download', action: 'download.again', run: () => run('again') });
  return [first, inQueue ? [{ label: 'Remove from the list', action: 'download.remove', run: () => run('remove') }] : []];
}

export function historyView(app, panel, _route, { acts, kept = {} }) {
  const parts = panelParts({ crumbs: [{ label: 'History', icon: 'clock' }] }, app.go);
  const scroller = h('div', { class: 'download-list scrolls', role: 'list', 'aria-label': 'History', hidden: true });
  const nothing = h('div', { class: 'download-nothing' });
  parts.list.append(scroller, nothing);
  panel.replaceChildren(...parts.parts);

  let read = null; // the server's history, null until read
  let failed = false;
  let items = [];
  let readNo = 0;
  let restore = { ...kept }; // where it was left, given back once it is read
  const queued = () => app.stores.downloads.get();
  const inQueue = (id) => queued().some((d) => d.id === id);

  // A head takes --group-h, its 36 and the 1 clear over and under it.
  const headH = () => parseFloat(getComputedStyle(scroller).getPropertyValue('--group-h')) || 36;
  const list = createList(scroller, {
    height: '--row-h',
    extra: (item) => (item?.head ? headH() - list.rowH : 0),
    draw: (el, item) => {
      if (item.head) {
        drawHead(el, { title: item.title, count: item.count });
        el.setAttribute('role', 'presentation');
        el.removeAttribute('data-id');
        el.removeAttribute('aria-label');
        return;
      }
      const d = item.d;
      el.className = 'row download-row is-history';
      el.setAttribute('role', 'listitem');
      el.dataset.id = String(d.id);
      const line = historyLine(d, app.stores.roots.get() ?? []);
      el.setAttribute('aria-label', `${nameOf(d)}: ${lineSaid(line)}`);
      el.replaceChildren(...[
        h('span', { class: 'download-row-picture' }, thumb({ kind: d.kind })),
        h('span', { class: 'row-name', 'data-tip': d.file || nameOf(d) }, nameOf(d)),
        h('span', { class: 'row-line' }, facts(line)),
        h('span', { class: 'row-size' }, d.size > 0 ? bytes(d.size) : ''),
      ].filter(Boolean));
    },
    placed: (el, i) => focus.placed(el, i),
  });
  const focus = createListFocus(list, scroller, {
    count: () => items.length,
    isHead: (i) => Boolean(items[i]?.head),
    open: (i) => run(items[i].d.state === 'done' ? 'open' : 'again', items[i].d, list.el(i)),
    toggle: (i) => run(items[i].d.state === 'done' ? 'open' : 'again', items[i].d, list.el(i)),
    remove: (i) => {
      if (inQueue(items[i].d.id)) run('remove', items[i].d, list.el(i));
    },
    moved: (i) => (kept.id = items[i]?.d?.id ?? null),
    name: (i) => nameOf(items[i].d),
  });
  scroller.addEventListener('scroll', () => (kept.top = scroller.scrollTop), { passive: true });

  function run(act, d, from) {
    if (act === 'again') return app.run('add.open', { text: d.link });
    if ((act === 'open' || act === 'reveal') && !inQueue(d.id)) return openOrReveal(act, d);
    return acts.run(act, d.id, { returnTo: from });
  }
  // A finished one taken off the list isn't in the store: it is opened from
  // its own details.
  async function openOrReveal(act, d) {
    try {
      const det = await app.api.get(`/api/downloads/${d.id}`);
      if (act === 'open' && det.model) return app.go(`#/model/${det.model}`);
      if (act === 'reveal' && det.model) return app.api.send('POST', `/api/models/${det.model}/reveal`, {});
      if (act === 'reveal' && d.dest) return app.api.send('POST', '/api/folders/reveal', d.dest);
      app.problem(`${nameOf(d)} isn’t in the library any more, or was moved since: look for it in the library.`);
    } catch (err) {
      app.problem(`${nameOf(d)} couldn’t be shown. ${err.message ?? ''}`.trim());
    }
  }

  function draw() {
    if (read === null) {
      scroller.hidden = true;
      nothing.replaceChildren(failed
        ? empty({ title: 'History couldn’t be read', words: 'The app couldn’t read what it downloaded before. It may be busy; try again in a moment.', main: { label: 'Try again', run: load } })
        : h('p', { class: 'download-reading' }, stateMark('working', 'Reading what was downloaded…')));
      nothing.hidden = false;
      return;
    }
    const days = historyDays([...queued(), ...read]);
    items = [];
    for (const day of days) {
      items.push({ head: true, title: day.head, count: day.items.length });
      for (const d of day.items) items.push({ d });
    }
    const n = items.filter((x) => !x.head).length;
    parts.setWords(n ? historyBar(n) : '');
    scroller.hidden = !n;
    nothing.hidden = Boolean(n);
    if (!n && !nothing.querySelector('.download-history-none')) {
      // Focus may wait on the line, its ring round its words alone. Drawn
      // once: a draw for each change in the queue keeps the one that has
      // focus rather than make it again.
      const line = noneLine(`Nothing downloaded in the last ${HISTORY_DAYS} days`);
      line.classList.add('download-history-none');
      line.firstChild.tabIndex = -1;
      nothing.replaceChildren(line);
    }
    // Focus that was in the list, or fell to the page while it was read,
    // goes to its row.
    const had = scroller.contains(document.activeElement) || document.activeElement === document.body;
    list.set(items);
    let at = Math.max(0, focus.at);
    if (restore) {
      const j = items.findIndex((x) => x.d && x.d.id === restore.id);
      if (j >= 0) at = j;
      if (restore.top) scroller.scrollTop = restore.top;
      restore = null;
    }
    focus.set(at);
    kept.id = items[focus.at]?.d?.id ?? null;
    if (had && !scroller.contains(document.activeElement)) {
      // With no row left, the line that says so takes it.
      if (n) focus.focus({ scroll: false });
      else nothing.querySelector('[tabindex="-1"]')?.focus();
    }
  }

  async function load() {
    const n = ++readNo;
    failed = false;
    try {
      const got = await app.api.get('/api/downloads?list=history&limit=1000');
      if (n !== readNo) return;
      read = got.items ?? [];
    } catch {
      if (n !== readNo) return;
      failed = read === null;
    }
    draw();
  }
  // "Reading…" shows only once a read has taken 400 ms.
  const slow = setTimeout(() => {
    if (read === null && !failed) draw();
  }, 400);
  nothing.hidden = true;
  const again = throttle(load, 500);

  scroller.addEventListener('contextmenu', (ev) => {
    const row = ev.target.closest('.download-row');
    if (!row) return;
    ev.preventDefault();
    menuAt(row._row, { x: ev.clientX, y: ev.clientY, returnTo: document.activeElement });
  });
  function menuAt(i, at) {
    const d = items[i]?.d;
    if (!d) return false;
    const groups = historyMenu(d, { inQueue: inQueue(d.id) }, (act) => run(act, d, list.el(i)));
    openMenu(groups, { ...at, label: `${nameOf(d)} menu` });
    return true;
  }

  const offs = [
    app.on('download.changed', (d) => {
      if (d.removed || d.state === 'cancelled') again();
    }),
    app.on('loaded', () => load()),
    app.stores.downloads.subscribe(() => {
      if (read !== null) draw();
    }),
  ];
  load();

  return {
    update() {},
    unmount() {
      clearTimeout(slow);
      again.cancel?.();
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

