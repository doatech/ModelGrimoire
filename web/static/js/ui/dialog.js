// Dialogs on the stage (docs/design.md, "Components", Dialogs): a head
// with the title, a line under it and a close; a body; a foot with what
// will happen, then the action, then Cancel, as Windows has them. Focus
// starts in the body's field (a dialog that asks for a name, where Enter
// takes the action), on Cancel in a dialog that deletes (Enter there
// presses what has focus), else on the body's first control. Esc, the close
// and a click on the scrim are Cancel. Deleting for good has a red edge and
// a box to tick before the action can run.

import { h } from '../core/dom.js';
import { button, iconButton, isDisabled, setBusy, setDisabled } from './button.js';
import { show } from './stage.js';
import { tickBox } from './switch.js';

let ids = 0;

const WIDTHS = { confirm: '', form: 'dialog-form', list: 'dialog-list', restore: 'dialog-restore' };

// dialogElement builds a dialog, not shown (the gallery draws it so):
//   title, line: its words; body: its elements
//   summary: what will happen, in the foot
//   action: {label, kind ('main' or 'danger'), disabled, why}, or null
//   cancel: Cancel's words, or null for a dialog that only shows
//   width: confirm (520), form (560), list (640) or restore (720)
//   forGood: the words beside the box to tick, for deleting for good
export function dialogElement({ title, line = '', body = [], summary = '', action = null, cancel = 'Cancel', width = 'confirm', forGood = '', alert = false }) {
  const id = `dialog-${++ids}`;
  const titleEl = h('h2', { class: 'dialog-title', id: `${id}-title` }, title);
  const lineEl = h('p', { class: 'dialog-line selectable', id: `${id}-line`, hidden: !line }, line);
  const summaryEl = h('span', { class: 'dialog-summary selectable' }, summary);
  const actionBtn = action
    ? button(action.label, { kind: forGood ? 'danger' : action.kind ?? 'main', class: 'dialog-action', disabled: action.disabled || Boolean(forGood), why: action.why })
    : null;
  const cancelBtn = cancel ? button(cancel, { kind: 'chosen', class: 'dialog-cancel' }) : null;
  const tick = forGood ? tickBox({ words: forGood, class: 'dialog-tick' }) : null;
  const bodyEl = h('div', { class: 'dialog-body selectable scrolls' }, body, tick?.el);
  const el = h('section', {
    class: ['dialog', WIDTHS[width], forGood && 'is-for-good'],
    role: alert || forGood ? 'alertdialog' : 'dialog',
    'aria-modal': 'true',
    'aria-labelledby': titleEl.id,
    'aria-describedby': line ? lineEl.id : null,
  },
  h('header', { class: 'dialog-head' }, titleEl, iconButton('close', 'Close', { class: 'dialog-close' })),
  lineEl,
  bodyEl,
  actionBtn || cancelBtn || summary ? h('footer', { class: 'dialog-foot' }, summaryEl, actionBtn, cancelBtn) : null);
  if (tick) {
    tick.input.addEventListener('change', () => setDisabled(actionBtn, !tick.input.checked || Boolean(action.disabled), action.why));
  }
  // A row's name cut short is shown whole in its tooltip (dialogRow):
  // whether it is cut is known only as drawn, so it is asked as the pointer
  // comes to it.
  el.addEventListener('pointerover', (ev) => {
    const name = ev.target.closest?.('.dialog-row-name');
    if (!name) return;
    if (name.scrollWidth > name.clientWidth) name.dataset.tip = name.textContent;
    else delete name.dataset.tip;
  });
  return { el, actionBtn, cancelBtn, summaryEl, bodyEl, tick };
}

// openDialog shows a dialog (dialogElement's spec, and): action.run, which
// may answer false, or a promise of it, to stay open; deletes, which starts
// focus on Cancel; focus, an element to start on; onClose, which hears it
// close whichever way. It answers {el, close, action, setSummary, setAction}.
export function openDialog({ onClose = () => {}, focus = null, deletes = false, returnTo, ...spec }) {
  const { el, actionBtn, cancelBtn, summaryEl, bodyEl } = dialogElement(spec);
  const action = spec.action;
  let closeStage = null;
  let busy = false;
  const close = () => closeStage?.();
  const run = async () => {
    if (!actionBtn || busy || isDisabled(actionBtn)) return;
    busy = true;
    setBusy(actionBtn, true);
    try {
      if ((await action.run?.()) !== false) close();
    } finally {
      busy = false;
      setBusy(actionBtn, false);
    }
  };
  el.addEventListener('click', (ev) => {
    if (ev.target.closest('.dialog-close, .dialog-cancel')) close();
    else if (ev.target.closest('.dialog-action')) run();
  });
  // Enter in a field takes the action, but in a dialog that deletes: there
  // Enter presses only what has focus. An Enter held down takes nothing: it
  // may be the one that opened the dialog (its buttons: ui/stage.js).
  el.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Enter' || ev.repeat || ev.isComposing || !ev.target.matches('input:not([type="checkbox"], [type="radio"])')) return;
    if (deletes || spec.forGood) return;
    ev.preventDefault();
    run();
  });
  const deleting = deletes || Boolean(spec.forGood);
  const first = focus
    ?? (deleting ? cancelBtn : null)
    ?? bodyEl.querySelector('input:not([type="checkbox"], [type="radio"]), textarea')
    ?? bodyEl.querySelector('input, select, button, [tabindex="0"]')
    ?? actionBtn ?? cancelBtn;
  closeStage = show(el, { focus: first, onClose, returnTo });
  return {
    el,
    close,
    action: actionBtn,
    setSummary: (s) => (summaryEl.textContent = s),
    // setAction changes the action's words, and whether it can run now.
    setAction(label, disabled = false, why = '') {
      if (!actionBtn) return;
      actionBtn.lastChild.textContent = label;
      setDisabled(actionBtn, disabled, why);
    },
  };
}

// confirmDialog asks yes or no and answers what the person chose.
export function confirmDialog({ yes, kind = 'main', ...spec }) {
  return new Promise((resolve) => {
    let chose = false;
    openDialog({
      ...spec,
      action: { label: yes, kind, run: () => (chose = true) },
      onClose: () => resolve(chose),
    });
  });
}

// dialogRow is a dialog's row: a picture or shape, a name over a line in
// --muted, and something at its end (a size). The name is cut at the end,
// whole in its tooltip where it is cut, which the dialog asks as the
// pointer comes to it (dialogElement).
export function dialogRow({ lead = null, name, line = '', end = '' }) {
  return h('div', { class: 'dialog-row' }, lead,
    h('div', { class: 'dialog-row-words' }, h('span', { class: 'dialog-row-name' }, name), line ? h('span', { class: 'dialog-row-line' }, line) : null),
    end ? h('span', { class: 'dialog-row-end' }, end) : null);
}
