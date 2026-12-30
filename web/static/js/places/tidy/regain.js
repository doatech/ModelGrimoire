// Focus never falls to the page (docs/frontend.md, "Accessibility"): a
// Tidy up view that hides or drops what had focus (Apply once the plan
// applies, a row that left the list, the list emptied) gives it to the
// place in its place. regainFocus(panel, home) answers check(), to call after
// each drawing: when focus was in the panel and what has it is gone or
// hidden, home() answers what takes it.

import { stageOpen } from '../../ui/stage.js';

// shownButton is the first button in el that is drawn: one in a hidden
// part (a tab row's tabs hidden whole) can't take focus.
export const shownButton = (el) => [...(el?.querySelectorAll('button') ?? [])].find((b) => b.checkVisibility());

export function regainFocus(panel, home) {
  let inside = false;
  panel.addEventListener('focusin', () => {
    inside = true;
  });
  panel.addEventListener('focusout', (ev) => {
    if (ev.relatedTarget && !panel.contains(ev.relatedTarget)) inside = false;
  });
  return function check() {
    if (!inside || stageOpen()) return;
    const at = document.activeElement;
    const lost = !at || at === document.body || !at.isConnected || Boolean(at.closest('[hidden]')) || at.checkVisibility?.() === false;
    if (!lost) return;
    // After the drawing has settled: a row the list is drawing again is in
    // the page by then.
    requestAnimationFrame(() => {
      const now = document.activeElement;
      if (now && now !== document.body && now.isConnected && !now.closest('[hidden]') && now.checkVisibility?.() !== false && now !== at) return;
      home()?.focus({ preventScroll: true });
    });
  };
}
