// The frame (docs/design.md, "The frame"; docs/frontend.md, "Rendering"):
// the rail of places over the sidebar the place fills, in one column, the one
// panel the place draws, and what floats over it. The route says which place shows; a place
// is mounted when it is gone to and unmounted when left. Under 1100 the right
// pane is a sheet (is-sheet-pane) and under 900 the rail keeps its icons alone
// and the sidebar hides behind it (is-narrow-side), both from one ResizeObserver; a press outside a
// sheet puts it away, here and nowhere else.

import { KEYS, keyWords } from '../core/actions.js';
import { h, setText } from '../core/dom.js';
import { count } from '../core/format.js';
import { workOf, workWords } from '../core/work.js';
import { iconButton, setKey } from '../ui/button.js';
import { icon } from '../ui/icons.js';
import { arrive, land, takeOff } from '../ui/motion.js';
import { beforeStage } from '../ui/stage.js';
import { railDot, railWords } from './app.js';
import { inField } from './keys.js';
import { format, home, railOf } from './routes.js';
import { openSearch } from './search.js';
import { createSidebar } from './sidebar.js';

// The rail's places, in order, then Settings.
export const RAIL = [
  { id: 'library', label: 'Library', icon: 'tiles' },
  { id: 'downloads', label: 'Downloads', icon: 'download' },
  { id: 'tidy', label: 'Tidy up', icon: 'broom' },
  { id: 'activity', label: 'Activity', icon: 'tray' },
];

export const SHEET_PANE = 1100; // under it, the right pane is a sheet
export const NARROW_SIDE = 900; // under it, the sidebar hides behind the rail

// createFrame(app, {root, firstRun}) builds the frame in root (index.html's
// .frame) and answers {addPlace, show, panel, floats, sidebar, view, putAway}.
// A place is {sidebar(route), mount(panel, route) → view}, and a view
// {update(route), unmount(), context(), sheet(), keys: {escape, delete,
// rename, menu}, home()}, each but update and unmount optional.
export function createFrame(app, { root, firstRunHost }) {
  const places = new Map();
  const last = new Map(); // the rail's place → the route last shown there
  let shownRail = null; // the rail's place shown
  const lastOwn = new Map(); // the rail's place → the route of its own last shown there (a list, not a model)

  // The rail.
  const button = (p) => {
    const b = h('button', { type: 'button', class: 'rail-place', 'aria-label': p.label, 'data-tip-at': 'right', 'data-place': p.id },
      icon(p.icon), h('span', { class: 'rail-name' }, p.label));
    b.addEventListener('click', () => railPressed(p.id));
    return b;
  };
  // name says what a place's button is, with what its dot shows, and how
  // many beside the dot where the names show.
  const name = (b, words, n = 0) => {
    b.setAttribute('aria-label', words);
    setText(b.querySelector('.rail-count'), n ? count(n) : '');
    tip(b);
  };
  // tip gives a button its tooltip where its name isn't beside its icon, or
  // where its dot says more than the name.
  const tip = (b) => {
    const words = b.getAttribute('aria-label');
    if (root.classList.contains('is-narrow-side') || words !== b.querySelector('.rail-name').textContent) b.dataset.tip = words;
    else delete b.dataset.tip;
  };
  const dot = h('span', { class: 'rail-dot', hidden: true, 'aria-hidden': 'true' });
  const railButtons = RAIL.map(button);
  railButtons[1].append(h('span', { class: 'rail-count' }), dot);
  const searchButton = h('button', { type: 'button', class: 'rail-place', 'aria-label': 'Search', 'data-tip-at': 'right', 'aria-haspopup': 'dialog' },
    icon('search'), h('span', { class: 'rail-name' }, 'Search'), h('span', { class: 'rail-key' }, keyWords(KEYS['search.open'])));
  setKey(searchButton, 'search.open');
  searchButton.addEventListener('click', () => openSearch(app));
  const settingsButton = button({ id: 'settings', label: 'Settings', icon: 'gear' });
  const allRail = [...railButtons, settingsButton];
  const railTop = h('div', { class: 'rail-top' }, searchButton);
  const railItems = new Map(allRail.map((b) => [b.dataset.place, h('div', { class: 'rail-item' }, b)]));
  const rail = h('nav', { class: 'rail', 'aria-label': 'Places' }, railTop, ...railItems.values());

  // An item chosen in the sidebar's sheet puts the sheet back, and focus,
  // which was in it, goes to what the item shows: the place's list or first
  // control, never a text field; else, while that is still being read, the
  // rail button that slid the sheet out.
  const sidebar = createSidebar(app, { chosen: (hash) => {
    const inSheet = root.classList.contains('is-side-out') && sidebar.el.contains(document.activeElement);
    putSideAway({ refocus: false });
    app.go(hash);
    if (!inSheet) return;
    const to = view?.home?.();
    if (to && !inField(to)) to.focus({ preventScroll: true });
    const now = document.activeElement;
    if (!now || now === document.body || sidebar.el.contains(now)) allRail.find((b) => b.getAttribute('aria-current') === 'page')?.focus({ preventScroll: true });
  }, adding: () => {
    // Add a model in the sheet puts it back first, focus going to the rail
    // button, so the box isn't under it and gives focus back there.
    putSideAway();
    app.run('add.open', {});
  } });
  const panel = h('main', { class: 'panel', id: 'content' });
  const floats = h('div', { class: 'floats' });
  root.replaceChildren(rail, sidebar.el, h('div', { class: 'frame-main' }, panel, floats));

  // The Downloads dot: needs-you wins over working.
  const drawDot = () => {
    const state = railDot(app.stores.downloads.get());
    dot.hidden = !state;
    dot.className = `rail-dot ${state ? `is-${state}` : ''}`;
    const { words, n } = railWords(app.stores.downloads.get(), RAIL[1].label);
    name(railButtons[1], words, n);
  };
  app.stores.downloads.subscribe(drawDot);
  drawDot();

  // The Activity dot: working while work on the models runs (core/work.js),
  // which the sidebar's foot says too, where the sidebar shows.
  const workDot = h('span', { class: 'rail-dot is-working', hidden: true, 'aria-hidden': 'true' });
  railButtons[3].append(h('span', { class: 'rail-count' }), workDot);
  let workTimer = 0;
  const drawWorkDot = () => {
    const { job, soon } = workOf(app.stores.jobs.get());
    clearTimeout(workTimer);
    if (soon) workTimer = setTimeout(drawWorkDot, soon - Date.now());
    workDot.hidden = !job;
    name(railButtons[3], job ? `${RAIL[3].label}: ${workWords(job)}` : RAIL[3].label);
  };
  app.stores.jobs.subscribe(drawWorkDot);
  drawWorkDot();

  // The place's More and Add a model: on the rail while its names show, More
  // on the current place's line and Add a model beside Search; in the
  // sidebar's head while that is a sheet. One of each, moved, so what one
  // opened gives focus back to it.
  function placeButtons() {
    const { more, add, head } = sidebar;
    const narrow = root.classList.contains('is-narrow-side');
    const item = narrow ? head : railItems.get(shownRail) ?? head;
    const top = narrow ? head : railTop;
    if (more.parentNode === item && add.parentNode === top) return;
    const had = [more, add].find((b) => b === document.activeElement);
    item.append(more);
    top.append(add);
    had?.focus({ preventScroll: true });
  }

  // Narrow windows: classes from one ResizeObserver.
  const sized = (width) => {
    root.classList.toggle('is-sheet-pane', width < SHEET_PANE);
    root.classList.toggle('is-narrow-side', width < NARROW_SIDE);
    if (width >= NARROW_SIDE) putSideAway({ refocus: false });
    for (const b of [...allRail, searchButton]) tip(b);
    placeButtons();
  };
  new ResizeObserver((entries) => sized(entries.at(-1).contentRect.width)).observe(root);
  sized(root.getBoundingClientRect().width || innerWidth);

  // The sidebar as a sheet: out from the current place's rail button.
  let sideFrom = null;
  function sideOut() {
    sideFrom = document.activeElement;
    root.classList.add('is-side-out');
    sidebar.focusCurrent();
  }
  function putSideAway({ refocus = true } = {}) {
    if (!root.classList.contains('is-side-out')) return false;
    const had = sidebar.el.contains(document.activeElement);
    root.classList.remove('is-side-out');
    if (refocus && had && sideFrom?.isConnected) sideFrom.focus({ preventScroll: true });
    sideFrom = null;
    return true;
  }

  // Focus leaving the sheet for the panel (Tab, or Add a model opening the
  // box) puts it back, so what has focus isn't under it; for a layer over
  // it (a menu, a popover) or for the button that slid it out, it stays.
  sidebar.el.addEventListener('focusout', (ev) => {
    const to = ev.relatedTarget;
    if (!to || sidebar.el.contains(to) || to.closest('.layers, dialog, [popover], .rail-place[aria-current="page"]')) return;
    putSideAway({ refocus: false });
  });

  function railPressed(id) {
    const r = app.stores.route.get();
    if (railOf(r) === id && root.classList.contains('is-narrow-side')) {
      if (!putSideAway()) sideOut();
      return;
    }
    putSideAway({ refocus: false });
    // Pressed where a page within it shows (a model, in the Library), it
    // goes to the place's own list that page was opened over; from another
    // place, to what was last shown there, that page too.
    if (railOf(r) === id && r.place !== id) app.go(lastOwn.get(id) ?? `#/${id}`);
    else app.go(last.get(id) ?? `#/${id}`);
  }

  // A press outside a sheet puts it away, once the press has moved focus,
  // so the control it landed on keeps it; focus that was in the sheet and
  // fell to the page goes back into it first, and is given back as Esc
  // gives it. A press in a layer, or on what opens the sheet, leaves it.
  document.addEventListener('pointerdown', (ev) => {
    const t = ev.target;
    if (t.closest?.('.layers, dialog, [popover]')) return;
    const side = root.classList.contains('is-side-out') && !sidebar.el.contains(t) && !t.closest('.rail-place[aria-current="page"]');
    const sheet = view?.sheet?.();
    const out = sheet?.out && !sheet.el.contains(t) && !(sheet.toggle && sheet.toggle.contains?.(t));
    if (!side && !out) return;
    const was = document.activeElement;
    const back = (el) => {
      const now = document.activeElement;
      if ((!now || now === document.body) && el.contains(was) && was.isConnected) was.focus({ preventScroll: true });
    };
    setTimeout(() => {
      if (side) {
        back(sidebar.el);
        putSideAway();
      }
      if (out) {
        back(sheet.el);
        sheet.putAway();
      }
    });
  }, true);
  // A dialog or Search opened while a sheet is out puts it away first, so
  // focus given back comes back to what opened it.
  beforeStage(() => {
    putSideAway();
    const sheet = view?.sheet?.();
    if (sheet?.out) sheet.putAway();
  });

  // Showing a route.
  let view = null;
  let shownPlace = null;

  function show(r) {
    const rail = railOf(r);
    if (r.place === 'first-run') {
      root.hidden = true;
      firstRunHost.hidden = false;
      mount(r, firstRunHost);
      return;
    }
    firstRunHost.hidden = true;
    root.hidden = false;
    last.set(rail, r);
    if (r.place === rail) lastOwn.set(rail, r);
    for (const b of allRail) {
      if (b.dataset.place === rail) b.setAttribute('aria-current', 'page');
      else b.removeAttribute('aria-current');
    }
    const p = places.get(rail);
    if (p) sidebar.show(p.sidebar(r), r);
    shownRail = rail;
    placeButtons();
    mount(r, panel);
  }

  function mount(r, host) {
    const p = places.get(r.place);
    if (!p) return;
    if (shownPlace === r.place && view?.host === host) {
      // Another route of the same place: focus in the panel that the new
      // route drew away (a row of the list it left) goes to its home.
      const had = host.contains(document.activeElement);
      view.update?.(r);
      if (had && (document.activeElement ?? document.body) === document.body) view.home?.()?.focus({ preventScroll: true });
      return;
    }
    // Focus in the place left counts, first run's too: its host is hidden
    // by now, and the browser may still name its button as focused.
    const active = document.activeElement;
    const had = [host, panel, view?.host].some((el) => el?.contains(active)) || active === document.body;
    // A model's picture shown here and in the place to come flies there.
    const taken = view?.host === host ? takeOff(host) : null;
    view?.unmount?.();
    app.setContext(null);
    app.stores.driveRoot.set('');
    view?.host?.replaceChildren();
    host.replaceChildren();
    shownPlace = r.place;
    view = p.mount(host, r) ?? {};
    view.host = host;
    // The place shown fades in, its parts not its ground (motion.js).
    arrive(...host.children);
    land(host, taken, r.place === 'model' ? `model:${r.id}` : '');
    if (view.context) app.setContext(() => view.context());
    // Arriving on a place puts focus on its list or its first control, never
    // in a text field; a click on the sidebar keeps focus where it was.
    if (had) view.home?.()?.focus({ preventScroll: true });
  }

  app.stores.route.subscribe(show);
  app.on('sidebar.changed', () => {
    const r = app.stores.route.get();
    const p = places.get(railOf(r));
    if (p && r.place !== 'first-run') sidebar.show(p.sidebar(r), r);
  });

  return {
    addPlace(id, place) {
      places.set(id, place);
    },
    // start shows the route the app opens at.
    start: (r) => app.go(r ?? home(), { replace: true }),
    panel,
    floats,
    root,
    sidebarEl: sidebar.el,
    get view() {
      return view;
    },
    putSideAway,
    railButton: (id) => allRail.find((b) => b.dataset.place === id),
    format,
  };
}
