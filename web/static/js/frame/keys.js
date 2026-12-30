// The fixed keys (docs/design.md, "Interaction"; docs/frontend.md, "Actions
// and keys"): no key map and nothing to set. One keydown listener on the
// document answers the app's few keys: Ctrl F opens Search; Esc puts the
// sidebar's sheet away, else the add box, else the place's sheet, else hands
// itself to the place (which clears its selection), else leaves a field;
// Delete and F2 (for the focused row, from the place's panel or with focus
// on nothing; Delete for a selection, from the rail and the sidebar too;
// neither from a menu, a popover or the add box), Ctrl A
// (Select all, but from a menu, a popover or the add box) and the menu key
// or Shift F10 go to the place shown, and a place with no
// answer leaves the key alone. A list's own keys are the list's, a menu's
// the menu's: a key one of them took (its default prevented) isn't answered
// again. In a text field its own keys win, but Esc, Ctrl F and Alt with an
// arrow. Back is Alt ←, the keyboard's Back key, the mouse's back button,
// and Backspace out of a field; Forward is Alt → and the mouse's forward
// button: each steps through the app's own history, so none leaves the app.
// Keys pressed on the stage never reach here: the stage answers them.

import { focusables } from '../ui/focus.js';

// inField says whether el takes typing: a text field, or something editable.
export function inField(el) {
  if (!el || !(el instanceof Element)) return false;
  if (el.isContentEditable) return true;
  if (el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') return true;
  return el.tagName === 'INPUT' && !['checkbox', 'radio', 'button', 'submit', 'reset', 'range', 'color', 'file'].includes(el.type);
}

// keyName names a keydown as Windows writes keys: "Ctrl+F", "Shift+F10",
// "Delete", "Escape". With Ctrl on a layout whose letters aren't Latin (a
// Cyrillic F key gives "а"), a letter is named by the key pressed, as
// Windows' own Ctrl F works there; AltGr, which Windows reports as Ctrl Alt,
// names a character to type and never reads as a Ctrl chord of the app's.
export function keyName(ev) {
  const mods = [ev.ctrlKey && 'Ctrl', ev.altKey && 'Alt', ev.shiftKey && 'Shift'].filter(Boolean);
  let key = ev.key.length === 1 ? ev.key.toUpperCase() : ev.key;
  if (ev.ctrlKey && !ev.altKey && key.length === 1 && !/^[\x20-\x7e]$/.test(key) && /^Key[A-Z]$/.test(ev.code ?? '')) key = ev.code.slice(3);
  return [...mods, key].join('+');
}

// STEPS are the keys and the mouse's buttons that step through the history.
const STEPS = { 'Alt+ArrowLeft': 'back', BrowserBack: 'back', 'Alt+ArrowRight': 'forward', BrowserForward: 'forward' };
const BUTTONS = { 3: 'back', 4: 'forward' };

// inLayer says whether el is in what sits over the page (a menu, a popover,
// a dialog): the page behind isn't stepped away from under it.
const inLayer = (el) => Boolean(el?.closest?.('.layers, [popover], dialog'));

// watchKeys(frame, {search, add, back, forward}) listens on doc; add is the
// add box's {shown(), putAway()}, back and forward the app's. It answers a
// function that stops.
export function watchKeys(frame, { search, add = null, back = () => false, forward = () => false, doc = document }) {
  const step = { back, forward };
  const onKey = (ev) => {
    if (ev.defaultPrevented || ev.isComposing) return;
    const name = keyName(ev);
    const view = frame.view;
    if (name === 'Ctrl+F') {
      ev.preventDefault();
      search();
      return;
    }
    const way = STEPS[name] ?? (name === 'Backspace' && !inField(ev.target) && 'back');
    if (way) {
      if (!inLayer(ev.target)) step[way]();
      ev.preventDefault();
      return;
    }
    if (name === 'Escape') {
      if (frame.putSideAway()) return ev.preventDefault();
      if (add?.shown()) {
        ev.preventDefault();
        add.putAway();
        return;
      }
      const sheet = view?.sheet?.();
      if (sheet?.out) {
        ev.preventDefault();
        sheet.putAway();
        return;
      }
      if (view?.keys?.escape?.(ev)) return ev.preventDefault();
      if (inField(ev.target)) {
        ev.preventDefault();
        leaveField(ev.target, frame.panel);
      }
      return;
    }
    if (inField(ev.target)) return;
    const handler = { Delete: 'delete', F2: 'rename', ContextMenu: 'menu', 'Shift+F10': 'menu', 'Ctrl+A': 'selectAll' }[name];
    // Ctrl A in a menu, a popover or the add box would select the list
    // under it, which isn't what has focus.
    if (handler === 'selectAll' && (inLayer(ev.target) || frame.floats?.contains(ev.target))) return;
    // Delete and F2 aren't heard from a menu, a popover or the add box, nor
    // for the place's focused row from the rail or the sidebar, where that
    // row isn't what has focus: only from its panel, or the page itself
    // with focus on nothing. What is selected is deleted from the rail or
    // the sidebar too, where a click on them leaves focus.
    if (handler === 'delete' || handler === 'rename') {
      if (inLayer(ev.target) || frame.floats?.contains(ev.target)) return;
      const onRows = ev.target === doc.body || Boolean(frame.panel?.contains(ev.target));
      if (!onRows && !(handler === 'delete' && view?.context?.().selected > 0)) return;
    }
    if (handler && view?.keys?.[handler]?.(ev)) ev.preventDefault();
  };
  // The mouse's back and forward buttons: the browser's own step (WebView2's
  // too) is held back on the press and the release, and the app's taken on
  // the release, so the step stays in the app's history.
  const onButton = (ev) => {
    const way = BUTTONS[ev.button];
    if (!way) return;
    ev.preventDefault();
    if (ev.type === 'mouseup' && !inLayer(ev.target)) step[way]();
  };
  doc.addEventListener('keydown', onKey);
  doc.addEventListener('mousedown', onButton);
  doc.addEventListener('mouseup', onButton);
  return () => {
    doc.removeEventListener('keydown', onKey);
    doc.removeEventListener('mousedown', onButton);
    doc.removeEventListener('mouseup', onButton);
  };
}

// leaveField takes focus out of a field to the control nearest it that
// takes no typing, the one before it first, in the panel when it is there:
// the caret goes, focus stays where keys can go on from.
function leaveField(el, panel) {
  const all = focusables(panel?.contains(el) ? panel : document.body);
  const i = all.indexOf(el);
  const before = all.slice(0, Math.max(i, 0)).reverse();
  const after = i < 0 ? [] : all.slice(i + 1);
  const to = [...before, ...after].find((f) => !inField(f));
  if (to) to.focus({ preventScroll: true });
  else el.blur();
}
