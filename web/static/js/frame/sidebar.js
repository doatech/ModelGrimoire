// The sidebar (docs/design.md, "The frame"): it follows the place, under the
// rail. As a sheet it has a head: the place's name, its More (the place's
// menu) and Add a model, which are on the rail else (frame.js); under it
// what the place puts at its top (Settings' Find a setting), which stays as
// the groups scroll; then the
// place's own groups of 28 items, a group folded by its caret (kept in
// ui-state); at its foot the drive of what the place shows and its free
// space. The items are one Tab stop, the current one's, with the arrows
// inside; when the groups don't fit they scroll between the head and the foot.

import { h, setText } from '../core/dom.js';
import { bytes } from '../core/format.js';
import { workCount, workOf, workWords } from '../core/work.js';
import { iconButton } from '../ui/button.js';
import { icon, kindIcon } from '../ui/icons.js';
import { openMenu } from '../ui/menu.js';
import { createGlide } from '../ui/motion.js';
import { progress } from '../ui/progress.js';
import { fillTo, stateShape } from '../ui/states.js';
import { format, same } from './routes.js';

// createSidebar(app, {chosen, adding}) answers {el, show(spec, route)}: spec is the
// place's sidebar(route), {title, menu, top, groups: [{id, label, add, items:
// [{route, label, icon, kind, state, count, level, open, toggle, menu,
// drop}]}]}, or a group's own element in place of its items ({id, label,
// el}); top is an element the place keeps, never moved while it stays, so
// a field there keeps its focus and caret as the groups are drawn again;
// chosen(route) runs when an item is chosen, adding() when its Add a
// model is pressed. A group's add ({label,
// icon, run}) is an icon button in its label: a + (Collections'), or the
// icon it names (Folders' Unfold every folder). An item's state draws a state's
// shape in place of its icon (Tidy up's Missing files), in its colour only
// while the item has a count (sideState). An item of a tree has
// its level (0 at the top) and, with folders inside, open and toggle(): its
// caret, or → and ←, open and close it. menu(el, {pointer}) opens its menu (a
// right click, the menu key, Shift F10); drop is a drop target for the
// place's own drag: {over(ev)} answers what a drop would do, in words, or
// null where it can't take one, and {drop(ev)} takes it.
// An item with no route is a setting or a fact, {id, label, value, line,
// run}: its value at the right in --text-3 and a line under it in --muted;
// with run(el), a button that runs it (Downloads' Limits open their
// popover there), else words (Downloads' Sites).
// sideState is an item's state shape. With nothing in it (no count) the
// state isn't happening, so it is quiet: the shape takes the item's colour,
// as an icon does, and a working circle stands still at its third rather
// than turning as though something ran.
export function sideState(it) {
  const idle = it.count === undefined || it.count === null;
  return h('span', { class: ['sidebar-state', idle && 'is-idle'] }, stateShape(it.state, idle && it.state === 'working' ? { fraction: 1 / 3 } : {}));
}

export function createSidebar(app, { chosen, adding = () => app.run('add.open', {}) }) {
  const title = h('h2', { class: 'sidebar-title' });
  let menu = null;
  const more = iconButton('more', 'More', { class: 'sidebar-more', 'aria-haspopup': 'menu', onclick: () => {
    if (menu) openMenu(menu(), { anchor: more, label: `${title.textContent} menu` });
  } });
  const add = iconButton('plus', 'Add a model', { class: 'sidebar-add', onclick: () => adding() });
  const top = h('div', { class: 'sidebar-top', hidden: true });
  const groupsEl = h('div', { class: 'sidebar-groups scrolls' });
  const glide = createGlide(groupsEl, '[aria-current="page"]');
  const driveName = h('span');
  const driveFree = h('span');
  const used = h('span', { class: 'sidebar-meter-used' });
  const foot = h('div', { class: 'sidebar-foot', hidden: true },
    h('div', { class: 'sidebar-drive' }, driveName, driveFree),
    h('div', { class: 'sidebar-meter', 'aria-hidden': 'true' }, used));
  // Over the foot, in every place: the work on the models while it runs
  // (core/work.js), as the Library's bar says it, so a long job is seen
  // wherever the person is; a press shows it in Activity › Running.
  let workShape = stateShape('working');
  const workWordsEl = h('span', { class: 'sidebar-work-words' });
  const workCountEl = h('span', { class: 'sidebar-work-count' });
  const workBar = progress({ label: '', wide: true });
  const work = h('button', { type: 'button', class: 'sidebar-work', hidden: true },
    h('span', { class: 'sidebar-work-line' }, workShape, workWordsEl, workCountEl), workBar.el);
  work.addEventListener('click', () => app.go('#/activity/running'));
  const head = h('div', { class: 'sidebar-head' }, title, more, add);
  const el = h('nav', { class: 'sidebar' }, head, top, groupsEl, work, foot);

  let spec = null;
  let route = null;

  const folded = (id) => app.stores.ui.get().folded.includes(id);
  const fold = (id) => app.saveUi((u) => ({ folded: u.folded.includes(id) ? u.folded.filter((x) => x !== id) : [...u.folded, id].slice(-32) }));

  const byKey = new Map(); // an item's key → the item, as drawn
  let drawn = new Map(); // a control's key → its element, kept across draws
  const adds = new Map(); // a group's id → its add's run, as drawn

  // keep answers the element drawn last time under fresh's key, made to say
  // what fresh says, so a control that opened a dialog, a menu or a popover
  // is still in the page when that gives focus back; else fresh.
  function keep(fresh, next) {
    const key = fresh.dataset.key;
    const old = drawn.get(key);
    let el = fresh;
    if (old && old.tagName === fresh.tagName && !next.has(key)) {
      for (const a of [...old.attributes]) if (!fresh.hasAttribute(a.name)) old.removeAttribute(a.name);
      for (const a of fresh.attributes) if (old.getAttribute(a.name) !== a.value) old.setAttribute(a.name, a.value);
      old.replaceChildren(...fresh.childNodes);
      el = old;
    }
    next.set(key, el);
    return el;
  }

  // other says the items are another place's: they are there at once.
  function draw(other = false) {
    if (!spec) return;
    byKey.clear();
    adds.clear();
    const next = new Map();
    const had = groupsEl.contains(document.activeElement) ? document.activeElement.dataset.key : null;
    const hadAt = had ? shownNavs().indexOf(document.activeElement) : -1;
    // A control in a group's own element, moved with it, keeps focus.
    const hadOwn = !had && groupsEl.contains(document.activeElement) ? document.activeElement : null;
    setText(title, spec.title);
    el.setAttribute('aria-label', spec.title);
    menu = spec.menu ?? null;
    more.hidden = !menu;
    if (top.firstChild !== (spec.top ?? null)) top.replaceChildren(...(spec.top ? [spec.top] : []));
    top.hidden = !spec.top;
    const nodes = [];
    for (const g of spec.groups) {
      const isFolded = Boolean(g.label) && folded(g.id);
      const items = h('div', { class: 'sidebar-items', role: 'list', id: `side-${g.id}` });
      if (g.label) {
        const label = keep(h('button', { type: 'button', class: 'sidebar-label', 'data-nav': '', 'data-key': `group:${g.id}`, 'data-fold': g.id,
          'aria-expanded': String(!isFolded), 'aria-controls': items.id },
        g.label, h('span', { class: 'sidebar-caret' }, icon('caret'))), next);
        if (g.add) adds.set(g.id, g.add.run);
        const add = g.add ? keep(iconButton(g.add.icon ?? 'plus', g.add.label, { small: true, class: 'sidebar-group-add', 'data-nav': '', 'data-key': `add:${g.id}`, onclick: (ev) => adds.get(g.id)?.(ev) }), next) : null;
        nodes.push(h('div', { class: 'sidebar-group' }, add ? h('div', { class: 'sidebar-group-head' }, label, add) : label, items));
      } else nodes.push(h('div', { class: 'sidebar-group' }, items));
      items.hidden = isFolded;
      // A group of the place's own controls (Tidy up's rules as switches)
      // is its element, kept by the place, so a switch keeps its state and
      // focus across a redraw.
      if (g.el) {
        items.removeAttribute('role');
        items.append(g.el);
        continue;
      }
      for (const it of g.items) {
        if (!it.route) {
          items.append(settingItem(g, it));
          continue;
        }
        const current = route && same(it.route, spec.current ?? route);
        const key = format(it.route);
        byKey.set(key, it);
        const tree = it.level !== undefined;
        items.append(keep(h('a', { class: 'sidebar-item', role: 'listitem', href: key, 'data-nav': '', 'data-key': key,
          'data-level': tree ? String(Math.min(it.level, 6)) : null,
          'aria-current': current ? 'page' : null, 'aria-expanded': it.toggle ? String(Boolean(it.open)) : null },
        tree ? h('span', { class: ['sidebar-tree-caret', !it.toggle && 'is-blank'], 'data-caret': '', 'aria-hidden': 'true' }, icon('caret')) : null,
        // A state's shape where the item is a state (Tidy up's Missing files,
        // Activity's Running and Needs you), a kind's, else its icon.
        it.state ? sideState(it) : it.kind ? kindIcon(it.kind, 16) : icon(it.icon ?? 'folder', 16),
        h('span', { class: 'sidebar-item-name' }, it.label),
        it.count === undefined || it.count === null ? null : h('span', { class: 'sidebar-item-count' }, it.count)), next));
      }
    }
    groupsEl.replaceChildren(...nodes);
    glide(other);
    drawn = next;
    // One Tab stop: the current item, else the first.
    const navs = shownNavs();
    const stop = navs.find((n) => n.getAttribute('aria-current') === 'page') ?? navs[0];
    for (const n of groupsEl.querySelectorAll('[data-nav]')) n.tabIndex = n === stop ? 0 : -1;
    // An item gone (a collection removed) hands focus to the one in its place.
    if (had) (groupsEl.querySelector(`[data-key="${CSS.escape(had)}"]`) ?? navs[Math.min(hadAt, navs.length - 1)] ?? stop)?.focus();
    else if (hadOwn?.isConnected && document.activeElement !== hadOwn) hadOwn.focus({ preventScroll: true });
  }

  // settingItem draws an item that is a setting or a fact, not a place.
  function settingItem(g, it) {
    const parts = [h('span', { class: 'sidebar-item-name' }, it.label), it.value ? h('span', { class: 'sidebar-item-value' }, it.value) : null];
    const row = it.run
      ? h('button', { type: 'button', class: 'sidebar-item sidebar-setting', 'data-nav': '', 'data-key': `${g.id}:${it.id}`, 'aria-haspopup': 'dialog',
        'aria-expanded': 'false', onclick: (ev) => it.run(ev.currentTarget) }, ...parts)
      : h('div', { class: 'sidebar-item sidebar-fact' }, ...parts);
    return h('div', { role: 'listitem', class: 'sidebar-entry' }, row, it.line ? h('span', { class: 'sidebar-item-line' }, it.line) : null);
  }

  const shownNavs = () => [...groupsEl.querySelectorAll('[data-nav]')].filter((n) => !n.closest('[hidden]'));

  const itemOf = (el) => byKey.get(el?.closest?.('a.sidebar-item')?.dataset.key) ?? null;
  groupsEl.addEventListener('click', (ev) => {
    const f = ev.target.closest('[data-fold]');
    if (f) return fold(f.dataset.fold);
    if (ev.target.closest('[data-caret]')) {
      ev.preventDefault();
      itemOf(ev.target)?.toggle?.();
      return;
    }
    const a = ev.target.closest('a.sidebar-item');
    if (!a || ev.ctrlKey || ev.shiftKey || ev.metaKey || ev.button !== 0) return;
    ev.preventDefault();
    chosen(a.getAttribute('href'));
  });
  groupsEl.addEventListener('keydown', (ev) => {
    const navs = shownNavs();
    const i = navs.indexOf(document.activeElement);
    if (i < 0) return;
    const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: navs.length - 1 }[ev.key];
    if (to !== undefined) {
      ev.preventDefault();
      const next = navs[Math.max(0, Math.min(to, navs.length - 1))];
      for (const n of navs) n.tabIndex = n === next ? 0 : -1;
      next.focus();
      next.scrollIntoView({ block: 'nearest' });
    } else if (ev.key === ' ' && document.activeElement.matches('a.sidebar-item')) {
      ev.preventDefault();
      document.activeElement.click();
    } else if ((ev.key === 'ArrowRight' || ev.key === 'ArrowLeft') && !ev.altKey && itemOf(document.activeElement)?.toggle) {
      // A tree's folder opens with → and closes with ←.
      const it = itemOf(document.activeElement);
      ev.preventDefault();
      if (Boolean(it.open) !== (ev.key === 'ArrowRight')) it.toggle();
    } else if ((ev.key === 'ContextMenu' || (ev.key === 'F10' && ev.shiftKey)) && itemOf(document.activeElement)?.menu) {
      ev.preventDefault();
      itemOf(document.activeElement).menu(document.activeElement, { pointer: false });
    }
  });
  // An item's menu, on a right click: focus stays where it was.
  groupsEl.addEventListener('contextmenu', (ev) => {
    const it = itemOf(ev.target);
    if (!it?.menu) return;
    ev.preventDefault();
    it.menu(ev.target.closest('a.sidebar-item'), { pointer: true, x: ev.clientX, y: ev.clientY });
  });
  // A drop target for the place's own drag: the item says what a drop would
  // do, and washes while it would take it.
  let over = null;
  const leave = () => {
    over?.classList.remove('is-drop');
    over = null;
  };
  groupsEl.addEventListener('dragover', (ev) => {
    const a = ev.target.closest('a.sidebar-item');
    const it = itemOf(a);
    if (!it?.drop) return leave();
    const words = it.drop.over(ev);
    if (a !== over) {
      leave();
      if (words !== null) {
        over = a;
        a.classList.add('is-drop');
      }
    }
    if (words !== null) ev.preventDefault();
  });
  groupsEl.addEventListener('dragleave', (ev) => {
    if (over && !over.contains(ev.relatedTarget)) leave();
  });
  groupsEl.addEventListener('drop', (ev) => {
    const it = itemOf(ev.target);
    leave();
    if (!it?.drop) return;
    ev.preventDefault();
    it.drop.drop(ev);
  });
  addEventListener('dragend', leave);

  // The foot: the drive of what the place shows, else the main library
  // folder's.
  function drawFoot() {
    const space = app.stores.space.get();
    const roots = app.stores.roots.get() ?? [];
    const want = app.stores.driveRoot.get() || roots.find((r) => r.main)?.id;
    const s = space.find((x) => x.root === want) ?? space[0];
    foot.hidden = !s || s.free === null || !s.total;
    if (foot.hidden) return;
    // The drive's letter says it is a drive ("D:"); with none known, the
    // library folder's name says which.
    setText(driveName, s.drive || roots.find((r) => r.id === s.root)?.label || 'Drive');
    setText(driveFree, `${bytes(s.free)} free`);
    used.style.transform = `scaleX(${Math.min(1, Math.max(0, 1 - s.free / s.total))})`;
    foot.setAttribute('aria-label', `${driveName.textContent} ${driveFree.textContent}`);
  }
  // The work shows once it has run 400 ms, so a quick one doesn't flash.
  let workTimer = 0;
  function drawWork() {
    const { job, soon } = workOf(app.stores.jobs.get());
    clearTimeout(workTimer);
    if (soon) workTimer = setTimeout(drawWork, soon - Date.now());
    // Gone with focus on it, it hands focus to the sidebar's current item
    // (else its first, else Add a model), never to the page.
    if (!job && !work.hidden && work.contains(document.activeElement)) {
      work.hidden = true;
      const navs = shownNavs();
      (navs.find((n) => n.tabIndex === 0) ?? navs[0] ?? add).focus({ preventScroll: true });
    }
    work.hidden = !job;
    if (!job) return;
    const p = job.progress;
    const words = workWords(job);
    setText(workWordsEl, words);
    setText(workCountEl, workCount(job));
    workCountEl.hidden = !workCount(job);
    // The bar stays, empty while no end is known, so the button keeps its
    // height as a job's total comes or goes.
    workBar.set(p?.total ? p.done / p.total : 0);
    workBar.el.setAttribute('aria-label', job.title);
    if (p?.total) fillTo(workShape, p.done / p.total);
    else if (!workShape.classList.contains('is-turning')) {
      const turning = stateShape('working');
      workShape.replaceWith(turning);
      workShape = turning;
    }
    const tip = `${words}${workCount(job) ? `, ${workCount(job)}` : ''}. Show in Activity`;
    work.setAttribute('aria-label', tip);
    work.dataset.tip = 'Show in Activity';
  }
  app.stores.jobs.subscribe(drawWork);
  drawWork();
  app.stores.space.subscribe(drawFoot);
  app.stores.driveRoot.subscribe(drawFoot);
  app.stores.roots.subscribe(drawFoot);
  app.stores.ui.subscribe(() => draw());

  return {
    el,
    head,
    more,
    add,
    show(next, r) {
      const other = spec?.title !== next.title;
      spec = next;
      route = r;
      draw(other);
      drawFoot();
    },
    // focusCurrent puts focus on the current item, for the sidebar as a sheet;
    // with none shown (Settings' matches in the sections' place), on the
    // field at its top.
    focusCurrent: () => (shownNavs().find((n) => n.tabIndex === 0) ?? top.querySelector('input') ?? add).focus(),
  };
}
