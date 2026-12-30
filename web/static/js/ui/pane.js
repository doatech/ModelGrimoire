// The right pane (docs/design.md, "The frame", The right pane, and
// "Interaction", Narrow windows): the details of what is chosen, or the
// plan, beside the list. Under 1100 the frame marks itself is-sheet-pane and
// the pane is a sheet over the list's right edge, closed until asked for: it
// slides out with focus in it, and Esc, its close or a press outside (the
// frame's) puts it away, focus going back where it was.

import { h, setText } from '../core/dom.js';
import { iconButton } from './button.js';
import { focusables } from './focus.js';

// createPane({label, title}) answers {el, body, setTitle, sheet}: sheet is
// {el, out, toggle(), show(), putAway()}, as a place's sheet() names it.
export function createPane({ label, title = '' }) {
  const titleEl = h('h2', { class: 'pane-title' }, title);
  const body = h('div', { class: 'pane-body' });
  const el = h('aside', { class: 'pane scrolls', 'aria-label': label },
    h('div', { class: 'pane-head' }, titleEl, iconButton('close', 'Close', { class: 'pane-close', onclick: () => putAway() })),
    body);
  let returnTo = null;

  const isSheet = () => el.closest('.is-sheet-pane') !== null;
  const show = () => {
    if (el.classList.contains('is-out')) return;
    returnTo = document.activeElement;
    el.classList.add('is-out');
    if (isSheet()) (focusables(body)[0] ?? focusables(el)[0])?.focus({ preventScroll: true });
  };
  const putAway = () => {
    if (!el.classList.contains('is-out')) return;
    const had = el.contains(document.activeElement);
    el.classList.remove('is-out');
    if (had && returnTo?.isConnected) returnTo.focus({ preventScroll: true });
    returnTo = null;
  };
  el.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape' || ev.defaultPrevented || !isSheet()) return;
    ev.preventDefault();
    putAway();
  });
  return {
    el,
    body,
    setTitle: (t) => setText(titleEl, t),
    sheet: {
      el,
      get out() {
        return el.classList.contains('is-out');
      },
      show,
      putAway,
      toggle: () => (el.classList.contains('is-out') ? putAway() : show()),
    },
  };
}
