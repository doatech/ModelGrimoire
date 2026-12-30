// Tooltips (docs/design.md, "Components"): one at a time, 6 below its
// control (above where there is no room; beside it, centred, for one marked
// data-tip-at="right", as the rail's are, whose next button is below), after the pointer rests 500 ms on
// it, or at once when the keys bring focus to it. Going on to another
// control while one shows, or within WARM of it going, shows the next at
// once, so a row of icon buttons is read along without a wait at each. A control says what with
// data-tip (an icon button's is its name); one that can't act now says why
// with data-tip-why, which its tooltip shows instead; a shown tooltip
// follows them as they change. One whose action a key does
// (aria-keyshortcuts) says the key after its name, as Windows' tooltips do.

import { keyWords } from '../core/actions.js';
import { h } from '../core/dom.js';
import { layerHost } from './stage.js';

export const REST = 500;
export const WARM = 300;
const GAP = 6;
const EDGE = 8;

// createTooltips hears the pointer and focus under root; it answers
// {el, show, hide, stop}.
export function createTooltips(root = document) {
  const el = h('div', { class: 'tooltip', role: 'tooltip', popover: 'manual', id: 'tooltip' });
  let timer = null;
  let on = null;
  let wentAt = -Infinity; // when a shown tooltip last went

  const words = (t) => t.dataset.tipWhy || t.dataset.tip || '';
  // Its key, while it can act: one that can't says why instead.
  const keyOf = (t) => (t.dataset.tipWhy || t.getAttribute('aria-disabled') === 'true' ? '' : keyWords(t.getAttribute('aria-keyshortcuts') ?? ''));
  let said = ''; // the words and the key shown
  // A shown tooltip follows its control's words: a reason taken away when
  // the control can act again goes with it.
  const watch = new MutationObserver(() => {
    if (!on) return;
    if (!words(on)) hide();
    else if (`${words(on)}|${keyOf(on)}` !== said) show(on);
  });
  const show = (target) => {
    const text = words(target);
    if (!text) return;
    watch.disconnect();
    watch.observe(target, { attributes: true, attributeFilter: ['data-tip', 'data-tip-why', 'aria-keyshortcuts', 'aria-disabled'] });
    const key = keyOf(target);
    said = `${text}|${key}`;
    // The key is seen, not read: a screen reader has it from the control.
    el.replaceChildren(text, ...(key ? [h('span', { class: 'tooltip-key', 'aria-hidden': 'true' }, key)] : []));
    if (el.parentElement !== layerHost()) layerHost().append(el);
    if (!el.matches(':popover-open')) el.showPopover();
    const a = target.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    const right = target.dataset.tipAt === 'right';
    let top = right ? a.top + (a.height - r.height) / 2 : a.bottom + GAP;
    if (!right && top + r.height > innerHeight - EDGE) top = a.top - GAP - r.height;
    top = Math.max(EDGE, Math.min(top, innerHeight - EDGE - r.height));
    const left = Math.max(EDGE, Math.min(right ? a.right + GAP : a.left + (a.width - r.width) / 2, innerWidth - EDGE - r.width));
    el.style.left = `${left}px`;
    el.style.top = `${top}px`;
    on = target;
    // Said once: a tooltip that says what its control says already (an
    // icon button's name, a row's name cut short but whole in the row)
    // doesn't describe it again.
    const own = target.getAttribute('aria-label') ?? target.textContent;
    if (!own.includes(text)) target.setAttribute('aria-describedby', el.id);
    else if (target.getAttribute('aria-describedby') === el.id) target.removeAttribute('aria-describedby');
  };
  const hide = () => {
    watch.disconnect();
    clearTimeout(timer);
    timer = null;
    if (el.matches(':popover-open')) el.hidePopover();
    if (on?.getAttribute('aria-describedby') === el.id) on.removeAttribute('aria-describedby');
    if (on) wentAt = performance.now();
    on = null;
  };
  const tipOf = (t) => t?.closest?.('[data-tip], [data-tip-why]') ?? null;

  const over = (ev) => {
    const t = tipOf(ev.target);
    if (t === on) return;
    hide();
    if (!t) return;
    if (performance.now() - wentAt < WARM) show(t);
    else timer = setTimeout(() => show(t), REST);
  };
  const out = (ev) => {
    if (tipOf(ev.relatedTarget) !== on || !on) hide();
  };
  // Focus the keys brought: Chrome counts focus a script gives before any
  // input as seen too, so until the first key (is-keyless, ui/focus.js) the
  // row the app focuses on opening shows no tooltip, as it shows no ring.
  const focusIn = (ev) => {
    const t = tipOf(ev.target);
    if (t === on) return;
    hide();
    if (t && ev.target.matches(':focus-visible') && !ev.target.closest('.is-keyless')) show(t);
  };
  const key = (ev) => {
    if (ev.key === 'Escape' && on) hide();
  };
  root.addEventListener('pointerover', over);
  root.addEventListener('pointerout', out);
  root.addEventListener('focusin', focusIn);
  root.addEventListener('focusout', hide);
  root.addEventListener('pointerdown', hide, true);
  root.addEventListener('keydown', key, true);
  return {
    el,
    show,
    hide,
    stop() {
      hide();
      root.removeEventListener('pointerover', over);
      root.removeEventListener('pointerout', out);
      root.removeEventListener('focusin', focusIn);
      root.removeEventListener('focusout', hide);
      root.removeEventListener('pointerdown', hide, true);
      root.removeEventListener('keydown', key, true);
      el.remove();
    },
  };
}
