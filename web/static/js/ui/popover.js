// Popovers (docs/design.md, "Components"): a menu's surface with controls
// in it (Display options, Filter, Add to collection, a Limits row), under
// the pill that opened it, its right edge at the pill's, kept inside the
// window, and following its pill as the window changes size. It fades in
// (motion.css) but takes focus at once: focus goes into it, and Esc, a
// press outside or focus leaving it closes it, focus going back to the pill
// (Tab past its last control too, which would leave focus on the page); it
// fades out where it was (motion.js, leave). One
// at a time; a menu or a select's list opened from it sits over it and
// keeps it.

import { h } from '../core/dom.js';
import { backFromPage, focusables } from './focus.js';
import { leave } from './motion.js';
import { beforeStage, layerHost } from './stage.js';

const GAP = 4;
const EDGE = 8;

let open = null;

// openPopover(content, {anchor, label, width, focus, onClose}) answers
// {el, close}. The anchor shows aria-expanded while it is open.
export function openPopover(content, { anchor, label, width = 320, focus = null, returnTo = document.activeElement, onClose = () => {} }) {
  closePopover();
  const el = h('div', { class: 'popover', role: 'dialog', 'aria-label': label, popover: 'manual', tabindex: '-1' }, content);
  el.style.width = `${width}px`;
  layerHost().append(el);
  el.showPopover();
  place(el, anchor);
  anchor?.setAttribute('aria-expanded', 'true');

  // What sits over it (a menu, a select's list, a tooltip) is still in it.
  const inside = (node) => el.contains(node) || Boolean(node?.closest?.('.menu, .tooltip'));
  let closed = false;
  const close = ({ refocus = true } = {}) => {
    if (closed) return;
    closed = true;
    if (open?.close === close) open = null;
    document.removeEventListener('pointerdown', outside, true);
    removeEventListener('resize', follow);
    const had = el.contains(document.activeElement);
    leave(el);
    anchor?.setAttribute('aria-expanded', 'false');
    if (refocus && (had || document.activeElement === document.body) && returnTo?.isConnected) returnTo.focus({ preventScroll: true });
    onClose();
  };
  // A press on its pill is the pill's: it closes the popover itself. A
  // press elsewhere keeps the focus it moves, or gives it back to the pill
  // where it fell to the page.
  const outside = (ev) => {
    if (inside(ev.target) || anchor?.contains(ev.target)) return;
    close({ refocus: false });
    setTimeout(() => backFromPage(returnTo));
  };
  el.addEventListener('keydown', (ev) => {
    if (ev.defaultPrevented) return;
    // Tab past its last control would leave focus on the page (the popover is
    // last in the document): it goes back to the pill instead, as a menu's
    // Tab does. Focus moves before the popover goes, so a field saves on it.
    if (ev.key === 'Tab' && !ev.shiftKey && ev.target === focusables(el).at(-1)) {
      ev.preventDefault();
      if (returnTo?.isConnected) returnTo.focus({ preventScroll: true });
      close();
      return;
    }
    if (ev.key !== 'Escape') return;
    ev.preventDefault();
    ev.stopPropagation();
    close();
  });
  el.addEventListener('focusout', (ev) => {
    if (ev.relatedTarget && !inside(ev.relatedTarget)) close({ refocus: false });
  });
  document.addEventListener('pointerdown', outside, true);
  // The window made narrower moves its pill: it follows, inside the window.
  const follow = () => place(el, anchor?.isConnected ? anchor : null);
  addEventListener('resize', follow);
  (focus ?? focusables(el)[0] ?? el).focus({ preventScroll: true });
  open = { el, close, anchor };
  return open;
}

// togglePopover opens a popover from its pill, or closes the one it opened.
export function togglePopover(anchor, make, opts = {}) {
  if (open?.anchor === anchor) {
    open.close();
    return null;
  }
  return openPopover(make(), { ...opts, anchor });
}

function place(el, anchor) {
  // Its size as laid out: it is drawn smaller as it comes, from its corner
  // at what opened it (motion.css).
  const r = { width: el.offsetWidth, height: el.offsetHeight };
  const a = anchor ? anchor.getBoundingClientRect() : { left: EDGE, right: EDGE + r.width, top: EDGE, bottom: EDGE };
  const top = a.bottom + GAP + r.height <= innerHeight - EDGE ? a.bottom + GAP : a.top - GAP - r.height;
  el.style.left = `${Math.max(EDGE, Math.min(a.right - r.width, innerWidth - EDGE - r.width))}px`;
  el.style.top = `${Math.max(EDGE, top)}px`;
  el.style.transformOrigin = `right ${top < a.top ? 'bottom' : 'top'}`;
}

export function closePopover() {
  open?.close({ refocus: false });
}

// A dialog or Search opened from inside a popover (Ctrl F in its field)
// closes it first, focus going back to its pill, so the stage gives focus
// back to the pill when it closes, not to a field that went with it.
beforeStage(() => open?.close());
