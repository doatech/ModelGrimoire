// Find a setting (docs/design.md, "Settings"): a field at the top of
// Settings' sidebar. As it is typed, the sidebar lists the boxes and rows of
// every section that match, by their name and hint, under their section's
// name, in place of the sections; the first is current. The field keeps
// focus: the arrows move the current one, Enter chooses it, a click too, and
// the place opens it (settings.js). Esc clears the field, then leaves it as
// it leaves any field. What can be found is read from the sections as they
// are drawn (entriesOf), so a row renamed or added is found without a list
// of its own.

import { h, setText } from '../../core/dom.js';
import { counted } from '../../core/format.js';
import { icon } from '../../ui/icons.js';

// fold is text as it is matched: lower case, without accents, and every run
// of what isn't a letter or a digit one space, as the library's plain words
// are (spec.md § 6, "Searching").
export function fold(text) {
  return String(text ?? '').normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
}

// finds says whether every word typed is in text, anywhere, as the
// library's words match; nothing typed finds nothing.
export function finds(typed, text) {
  const words = fold(typed).split(' ').filter(Boolean);
  const t = fold(text);
  return words.length > 0 && words.every((w) => t.includes(w));
}

// entriesOf lists what can be found in a section's groups (root holds
// them), in the page's order: each labelled box that shows, by its label and
// hint, then each row in it that shows, by its name and the hints it shows.
// A row named by a path or by words that aren't a name (an install, a
// remembered folder, where the app stands on updates) is found by its box.
// An entry is keyed by its kind, its name and how many before it share
// them, so the same one is known in another drawing of the section.
export function entriesOf(root) {
  const out = [];
  const seen = new Map();
  const shows = (el) => !el.closest('[hidden]');
  const add = (kind, el, name, hint) => {
    const k = `${kind}:${name}`;
    const n = seen.get(k) ?? 0;
    seen.set(k, n + 1);
    out.push({ key: `${k}:${n}`, kind, el, name, hint });
  };
  for (const g of root.querySelectorAll('.settings-group')) {
    if (!shows(g)) continue;
    const label = g.querySelector(':scope > .settings-group-label')?.textContent.trim();
    if (label) add('box', g, label, g.querySelector(':scope > .settings-group-hint')?.textContent ?? '');
    for (const r of g.querySelectorAll('.settings-row')) {
      const name = r.querySelector('.settings-row-name');
      const words = name?.textContent.trim();
      if (!words || name.matches('.mono, .is-plain') || !shows(r)) continue;
      const hints = [...r.querySelectorAll('.settings-row-words > .settings-row-hint')].filter(shows).map((x) => x.textContent);
      add('row', r, words, hints.join(' '));
    }
  }
  return out;
}

// noneWords is the line where the matches would be when nothing matches.
export const noneWords = (typed) => `No setting matches “${typed.trim()}”.`;

// foundWords says what matched, for a screen reader.
export const foundWords = (n, typed) => (n ? `${counted(n, 'setting')} ${n === 1 ? 'matches' : 'match'} “${typed.trim()}”` : noneWords(typed));

// findBox(app, {index, choose}) answers {field, list, finding(), clear()}:
// field goes at the sidebar's top, list in the sections' place while
// finding() (something is typed). index(cache) answers [{section,
// entries}], every section in the sidebar's order; cache is kept while one
// thing is looked for, for what is costly to read again. choose(section,
// entry) opens one. The sidebar is drawn again as finding starts and ends;
// clear() empties the field without drawing it, for Settings left.
export function findBox(app, { index, choose }) {
  const input = h('input', { class: 'settings-find-input', type: 'text', role: 'combobox', 'aria-label': 'Find a setting', placeholder: 'Find a setting',
    'aria-expanded': 'false', 'aria-controls': 'settings-matches', 'aria-autocomplete': 'list', autocomplete: 'off', spellcheck: 'false' });
  // What matched is said beside the field, which stays in the page as the
  // list comes and goes.
  const said = h('div', { class: 'visually-hidden', 'aria-live': 'polite' });
  const field = h('div', { class: 'settings-find-wrap' }, h('label', { class: 'settings-find' }, icon('search'), input), said);
  const options = h('div', { class: 'settings-matches-options', id: 'settings-matches', role: 'listbox', 'aria-label': 'Settings found' });
  const none = h('p', { class: 'settings-matches-none', hidden: true });
  const list = h('div', { class: 'settings-matches' }, options, none);

  const finding = () => fold(input.value) !== '';
  let was = false;
  let cache = new Map();
  let flat = []; // the matches in order: {section, entry}
  let at = 0; // the current one's place in flat

  function draw() {
    const typed = input.value;
    const groups = finding()
      ? index(cache).map(({ section, entries }) => ({ section, entries: entries.filter((e) => finds(typed, `${e.name} ${e.hint}`)) })).filter((g) => g.entries.length)
      : [];
    flat = groups.flatMap((g) => g.entries.map((entry) => ({ section: g.section, entry })));
    at = Math.min(at, Math.max(0, flat.length - 1));
    let i = 0;
    options.replaceChildren(...groups.map((g) => {
      const label = h('div', { class: 'settings-match-label', id: `settings-matches-${g.section.id}`, role: 'presentation' }, g.section.label);
      return h('div', { class: 'settings-match-group', role: 'group', 'aria-labelledby': label.id }, label,
        ...g.entries.map((e) => h('div', { class: 'settings-match', id: `settings-match-${i}`, role: 'option', 'data-i': String(i++), 'aria-selected': 'false' }, e.name)));
    }));
    none.hidden = !finding() || flat.length > 0;
    setText(none, none.hidden ? '' : noneWords(typed));
    setText(said, finding() ? foundWords(flat.length, typed) : '');
    input.setAttribute('aria-expanded', String(finding()));
    current();
  }

  // current marks the current match and keeps it in view.
  function current() {
    for (const el of options.querySelectorAll('[aria-selected="true"]')) el.setAttribute('aria-selected', 'false');
    const el = options.querySelector(`[data-i="${at}"]`);
    if (!el) return input.removeAttribute('aria-activedescendant');
    el.setAttribute('aria-selected', 'true');
    input.setAttribute('aria-activedescendant', el.id);
    el.scrollIntoView({ block: 'nearest' });
  }

  // changed draws the matches again; finding starts afresh, and the
  // sidebar puts the matches in the sections' place, or back.
  function changed() {
    const now = finding();
    if (now && !was) cache = new Map();
    draw();
    if (now === was) return;
    was = now;
    app.emit('sidebar.changed');
  }

  function pick(m) {
    if (!m) return;
    input.value = '';
    at = 0;
    changed();
    choose(m.section, m.entry);
  }

  input.addEventListener('input', () => {
    at = 0;
    changed();
  });
  input.addEventListener('keydown', (ev) => {
    if (ev.isComposing) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[ev.key];
    if (step && flat.length) {
      ev.preventDefault();
      at = (at + step + flat.length) % flat.length;
      current();
    } else if (ev.key === 'Enter' && flat.length) {
      ev.preventDefault();
      pick(flat[at]);
    } else if (ev.key === 'Escape' && input.value) {
      // Esc clears the field first; the frame's Esc then leaves it.
      ev.preventDefault();
      input.value = '';
      at = 0;
      changed();
    }
  });
  options.addEventListener('pointermove', (ev) => {
    const el = ev.target.closest('[data-i]');
    if (el && Number(el.dataset.i) !== at) {
      at = Number(el.dataset.i);
      current();
    }
  });
  options.addEventListener('mousedown', (ev) => ev.preventDefault()); // the field keeps focus
  options.addEventListener('click', (ev) => {
    const el = ev.target.closest('[data-i]');
    if (el) pick(flat[Number(el.dataset.i)]);
  });

  return {
    field,
    list,
    finding,
    clear() {
      input.value = '';
      at = 0;
      was = false;
      draw();
    },
  };
}
