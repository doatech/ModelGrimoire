// One focus per list (docs/frontend.md, "Rendering"; docs/design.md,
// "Interaction"): the list is one Tab stop, its focused row; the arrows,
// Home, End, Page Up and Down move it, passing over group heads, and Shift
// with them takes the rows between in the selection. Characters typed go
// to the next row whose name starts with them, as in File Explorer. Space
// ticks the row, Enter opens it (each once for a key held down), Delete
// deletes and F2 renames, where the place supplies them. A click with Ctrl
// ticks, with Shift takes the rows between, on the row's box ticks, and
// else opens; a right press takes no focus. Tab goes on into the focused
// row's own buttons. Keys never animate: focus jumps.

// TYPED is how long characters typed one after another add up to one name.
export const TYPED = 1000;

// typed says whether a keydown types a character a name may start with or
// hold, as "4x-u" for "4x-UltraSharp": a letter, a digit, a mark. Space
// keeps its own meaning, and a chord with Ctrl or Alt is a command.
export const typed = (ev) => !ev.ctrlKey && !ev.altKey && !ev.metaKey && !ev.isComposing && /^\S$/u.test(ev.key);

// typeAhead answers find(key, at, count, name), the row a character typed
// with focus on row at goes to, or -1 for none. What was typed within
// TYPED of the key before is matched from row at on, so the row stays while
// its name still starts with it; one letter, or the same one again, goes on
// past row at to the next row starting with it, round to the top. name(i)
// is row i's name, empty where it is a head or isn't read yet. Case is
// ignored.
export function typeAhead() {
  let words = '';
  let last = -Infinity;
  return (key, at, count, name) => {
    const now = Date.now();
    words = (now - last > TYPED ? '' : words) + key.toLocaleLowerCase();
    last = now;
    const chars = [...words];
    const again = chars.every((c) => c === chars[0]);
    const start = again ? chars[0] : words;
    const from = again ? at + 1 : Math.max(at, 0);
    for (let k = 0; k < count; k++) {
      const i = (from + k) % count;
      if (name(i)?.toLocaleLowerCase().startsWith(start)) return i;
    }
    return -1;
  };
}

// createListFocus(list, root, opts) over a virtual list (vlist.js) whose
// scroller is root:
//   count(): how many rows
//   isHead(i): row i is a group head, which isn't a stop
//   toggle(i): Space, a Ctrl click or a click on the row's box
//   extend(from, to): Shift with a move or a click: from is where it
//     started (the last row ticked, opened or moved to without Shift)
//   open(i): Enter, or a click; remove(i): Delete; rename(i): F2
//   moved(i): hears the focused row change
//   name(i): the name letters typed find row i by, '' while it isn't read
//   id(i), where(id): row i's item and the row an item is in now, -1 for
//     none, where rows come and go: Shift then starts from the item it
//     started on, not from the row that item had
// Draw rows through the list's placed hook: focus.placed(el, i).
export function createListFocus(list, root, { count, isHead = () => false, toggle = null, extend = null, open = null, remove = null, rename = null, moved = () => {}, name = null, id = null, where = null }) {
  let at = -1;
  let anchor = -1;
  let anchorId; // the item Shift starts from, where the place names items
  const find = typeAhead();
  const anchorTo = (i) => {
    anchor = i;
    anchorId = id?.(i);
  };
  // start is the row Shift starts from: its item's row now, the focused
  // row's when that item left the list. It is asked before the focused row
  // changes, as a press gives its row focus before its click comes: the
  // row that had focus is the start, not the one pressed.
  const start = () => {
    if (anchorId !== undefined && where) {
      const i = where(anchorId);
      anchorTo(i >= 0 ? i : at);
    }
    return anchor;
  };

  const stop = (i) => i >= 0 && i < count() && !isHead(i);
  // nearest is the stop at i, else the next one in dir, else the other way.
  const nearest = (i, dir) => {
    const n = count();
    i = Math.max(0, Math.min(i, n - 1));
    for (let j = i; j >= 0 && j < n; j += dir) if (stop(j)) return j;
    for (let j = i; j >= 0 && j < n; j -= dir) if (stop(j)) return j;
    return -1;
  };

  // set puts focus's row at i (rows came, a new list) without moving the
  // page's focus there, unless the page's focus was on the focused row: a
  // row's element is kept by its place, so it would stay on the element now
  // drawing another item, and the keys would act on that (#300).
  const set = (i) => {
    const was = at >= 0 ? list.el(at) : null;
    const had = Boolean(was) && document.activeElement === was;
    at = count() > 0 ? nearest(i, 1) : -1;
    const a = start();
    if (a < 0 || a >= count()) anchorTo(at);
    list.keep(at);
    list.redraw();
    if (had && at >= 0 && list.el(at) !== was) list.el(at)?.focus({ preventScroll: true });
  };

  // go moves focus to row i: into view, then focused.
  const go = (i, { scroll = true } = {}) => {
    if (i < 0) return;
    const from = at;
    at = i;
    list.keep(i);
    // The first row brings the list's top end with it: its group's head.
    if (scroll) list.scrollTo(i === nearest(0, 1) ? 0 : i);
    else list.redraw();
    list.el(i)?.focus({ preventScroll: true });
    if (from !== i) moved(i);
  };

  // targetOf is where a key moves focus, or undefined for a key that
  // doesn't move it.
  const targetOf = (key) => {
    const n = count();
    const page = list.page();
    switch (key) {
      case 'ArrowDown':
        return nearest(at + 1, 1) > at ? nearest(at + 1, 1) : at;
      case 'ArrowUp':
        return nearest(at - 1, -1) < at ? nearest(at - 1, -1) : at;
      case 'Home':
        return nearest(0, 1);
      case 'End':
        return nearest(n - 1, -1);
      case 'PageDown':
        return nearest(at + page, 1);
      case 'PageUp':
        return nearest(at - page, -1);
    }
    return undefined;
  };

  const rowOf = (target) => {
    const el = target.closest?.('.vlist-slot > *');
    return el && root.contains(el) && el._row >= 0 ? el._row : -1;
  };

  const onKey = (ev) => {
    if (ev.defaultPrevented || ev.altKey || ev.metaKey || count() === 0) return;
    const i = rowOf(ev.target);
    if (i < 0) return;
    // Keys pressed in a row's own controls are theirs.
    const own = ev.target !== list.el(i);
    start();
    if (at !== i) at = i;
    const to = targetOf(ev.key);
    if (to !== undefined && !own) {
      ev.preventDefault();
      if (to < 0) return;
      const from = start();
      go(to);
      if (ev.shiftKey && extend) extend(from, to);
      else anchorTo(to);
      return;
    }
    if (own || ev.ctrlKey) return;
    if (name && typed(ev)) {
      ev.preventDefault();
      const to = find(ev.key, i, count(), (j) => (isHead(j) ? '' : name(j)));
      if (to < 0) return;
      go(to);
      anchorTo(to);
      return;
    }
    const act = { ' ': toggle, Enter: open, Delete: remove, F2: rename }[ev.key];
    // Space is the list's even where it ticks nothing: the browser's would
    // scroll a page, taking the focused row out of view.
    if (ev.key === ' ') ev.preventDefault();
    if (!act) return;
    ev.preventDefault();
    if (ev.key === ' ' || ev.key === 'Enter') {
      // Held down, they act once: a repeat would untick what the press
      // ticked, or open the row again.
      if (ev.repeat) return;
      anchorTo(i);
    }
    act(i, ev);
  };

  const onClick = (ev) => {
    const i = rowOf(ev.target);
    if (i < 0 || isHead(i)) return;
    // A press on one of the row's own buttons is the button's.
    const on = ev.target.closest('button, a, input, select, textarea, [role="button"]');
    const box = ev.target.closest('.row-box');
    // Its row becomes the focused one, so focus handed on when the button
    // goes lands on that row, not on one far from it.
    if (on && !box && on !== list.el(i)) {
      if (at !== i) {
        start();
        at = i;
        list.keep(i);
        list.redraw();
        moved(i);
      }
      return;
    }
    // A click on the box's label comes again on its input: that one counts.
    if (box && ev.target.tagName !== 'INPUT') return;
    const from = start();
    if (at !== i) go(i, { scroll: false });
    if (ev.shiftKey && extend) extend(from, i);
    else {
      anchorTo(i);
      if ((ev.ctrlKey || box) && toggle) toggle(i, ev);
      else if (!ev.ctrlKey && !box) return open?.(i, ev);
    }
    // The row drawn again keeps focus: the box pressed may be gone.
    list.el(i)?.focus({ preventScroll: true });
  };

  // A row focused by the pointer or the browser is the focused row.
  const onFocus = (ev) => {
    const i = rowOf(ev.target);
    if (i >= 0 && i !== at && ev.target === list.el(i)) {
      start();
      at = i;
      list.keep(i);
      list.redraw();
      moved(i);
    }
  };

  // A right press takes no focus (docs/frontend.md, "Context menus"): the
  // row's menu gives focus back where it was. The row pressed would take it,
  // or the page would, and the menu would give it back there.
  const onDown = (ev) => {
    if (ev.button === 2) ev.preventDefault();
  };

  root.addEventListener('keydown', onKey);
  root.addEventListener('click', onClick);
  root.addEventListener('focusin', onFocus);
  root.addEventListener('mousedown', onDown);
  return {
    get at() {
      return at;
    },
    get anchor() {
      return start();
    },
    set,
    // focus gives the page's focus to the focused row.
    focus: ({ scroll = true } = {}) => go(at < 0 ? nearest(0, 1) : at, { scroll }),
    // placed sets a row's Tab stop: the focused row's alone, the first
    // row's until one is focused.
    placed(el, i) {
      const t = i === (at >= 0 ? at : nearest(0, 1)) ? 0 : -1;
      // By the attribute: a new row's element reads -1 without one, and
      // isn't focusable until it has it, so a press on it would take focus
      // to none.
      if (el.getAttribute('tabindex') !== String(t)) el.tabIndex = t;
    },
    destroy() {
      root.removeEventListener('keydown', onKey);
      root.removeEventListener('click', onClick);
      root.removeEventListener('focusin', onFocus);
      root.removeEventListener('mousedown', onDown);
    },
  };
}
