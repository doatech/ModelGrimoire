// Fields (docs/design.md, "Components" and "States", Invalid): a 32 input
// on --field, a hint under it, and the reason a value can't be used, under
// it in --danger with what to use. A value is checked when the person
// leaves the field (or presses Enter) and when it is saved, never while it
// is first typed; once it has been said to be wrong, it is checked as it is
// typed, so the reason goes the moment the value can be used.

import { h, setText } from '../core/dom.js';
import { stateShape } from './states.js';

let ids = 0;

// field({label, words, value, placeholder, hint, mono, type, check,
// onchange}): label is its name for a screen reader, words a label shown
// over it; check(value) answers why the value can't be used, or ''. onchange
// hears a value that can be used, when the person leaves the field or
// presses Enter. It answers {el, input, value, validate(), say(reason)}.
export function field({ label = '', words = '', value = '', placeholder = '', hint = '', mono = false, type = 'text', check = () => '', onchange = () => {}, class: cls } = {}) {
  const id = `field-${++ids}`;
  const input = h('input', {
    type,
    id,
    class: ['field-input', mono && 'is-mono'],
    value,
    placeholder: placeholder || null,
    'aria-label': words ? null : label || null,
    spellcheck: mono ? 'false' : null,
    autocomplete: 'off',
  });
  const hintEl = h('p', { class: 'field-hint', id: `${id}-hint`, hidden: !hint }, hint);
  const reasonEl = h('p', { class: 'field-reason selectable', id: `${id}-reason`, hidden: true }, stateShape('needs-you', { size: 12 }), h('span'));
  const el = h('div', { class: ['field', cls] }, words ? h('label', { class: 'field-label', for: id }, words) : null, input, hintEl, reasonEl);
  let said = false; // the value is said to be wrong now
  let live = false; // checked as it is typed, from a reason said until a good value is left

  const describe = () => {
    const by = [!hintEl.hidden && hintEl.id, !reasonEl.hidden && reasonEl.id].filter(Boolean).join(' ');
    if (by) input.setAttribute('aria-describedby', by);
    else input.removeAttribute('aria-describedby');
  };

  // say shows why the value can't be used (the field's own check, or the
  // server's refusal), or clears it with ''.
  const say = (reason) => {
    said = Boolean(reason);
    live ||= said;
    if (said) input.setAttribute('aria-invalid', 'true');
    else input.removeAttribute('aria-invalid');
    setText(reasonEl.lastChild, reason || '');
    reasonEl.hidden = !said;
    describe();
  };

  // validate checks the value now (on Save) and answers whether it can be
  // used.
  const validate = () => {
    const reason = check(input.value) || '';
    say(reason);
    return !reason;
  };

  input.addEventListener('input', () => {
    if (live) say(check(input.value) || '');
  });
  input.addEventListener('change', () => {
    if (!validate()) return;
    live = false;
    onchange(input.value);
  });
  describe();
  return {
    el,
    input,
    get value() {
      return input.value;
    },
    set value(v) {
      input.value = v;
      if (live) say(check(v) || '');
    },
    validate,
    say,
    hint(text) {
      setText(hintEl, text);
      hintEl.hidden = !text;
      describe();
    },
  };
}
