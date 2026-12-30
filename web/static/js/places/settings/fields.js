// Settings' controls, bound to the settings held (docs/frontend.md, "State":
// "A save is written once"). Every change saves at once through the page's
// one line of saves (app.saveSettings) and answers in its row: a value that
// can't be used takes the invalid edge and says why under the row; a save
// another change crossed shows the value as it is now and says so under the
// row in --text-3, gone at the next change wherever it is made. A control
// reads its value when it changes, and each draws again from the settings
// held when they change.

import { button } from '../../ui/button.js';
import { field } from '../../ui/field.js';
import { segmented } from '../../ui/segmented.js';
import { toggle } from '../../ui/switch.js';
import { h, setText } from '../../core/dom.js';
import { row } from './rows.js';
import { NUMBERS, clockCheck, hoursWords, speedCheck } from './words.js';

const MB = 1024 ** 2;

// The rows whose crossed line shows: the next change clears them all.
const crossedRows = new Set();

export const held = (app) => app.stores.settings.get()?.settings ?? null;

// saveRow saves a change made in row r's control: it clears the crossed
// lines, saves, and shows the answer under the row. It answers whether it
// was saved.
export async function saveRow(app, r, group, change, said = null) {
  for (const x of crossedRows) x.cross('');
  crossedRows.clear();
  r.say('');
  const answer = await app.saveSettings(group, change, said);
  if (!answer) return true;
  if (answer.crossed) {
    r.cross(answer.message);
    crossedRows.add(r);
  } else r.say(answer.message);
  return false;
}

// switchRow is a setting that is on or off. read and write map it to the
// settings when it isn't one field (Civitai info and preview is two).
export function switchRow(app, { group, key, name, hint = '', read = (s) => s?.[group]?.[key], write = (on) => ({ [key]: on }) }) {
  const sw = toggle({ label: name });
  const r = row({ name, hint, end: sw.el });
  r.describe(sw.input);
  sw.input.removeAttribute('aria-label');
  sw.input.addEventListener('change', async () => {
    const on = sw.input.checked;
    await saveRow(app, r, group, write(on), { mine: 'this', value: (s) => Boolean(read(s)), words: (v) => (v ? 'on' : 'off') });
    update();
  });
  // A switch that wasn't saved goes back: it shows what is held.
  const update = () => {
    sw.input.checked = Boolean(read(held(app)));
  };
  update();
  return { row: r, input: sw.input, update };
}

// choiceRow is a segmented choice of a few values.
export function choiceRow(app, { group, key, name, hint = '', options, read = (s) => s?.[group]?.[key], write = (v) => ({ [key]: v }) }) {
  const words = (v) => options.find((o) => o.value === v)?.label ?? String(v);
  const seg = segmented({ label: name, options, value: read(held(app)), onchange: async (v) => {
    await saveRow(app, r, group, write(v), { mine: words(v), value: read, words });
    update();
  } });
  const r = row({ name, hint, end: seg.el });
  const update = () => seg.set(read(held(app)));
  return { row: r, seg, update };
}

// numberRow is a 96 field with its unit after it (Downloads at once,
// Connections for each file, Speed limit, Restart connections slower than). Its value is checked as the
// person leaves it or presses Enter, and its reason shows under the row.
export function numberRow(app, { group, key, name, hint = '', unit = '', placeholder = '' }) {
  const n = NUMBERS[key];
  const f = field({ label: name, value: n.read(held(app)?.[group]?.[key]), placeholder, check: n.check, onchange: async (t) => {
    const v = n.write(t);
    if (v === held(app)?.[group]?.[key]) return;
    const saved = await saveRow(app, r, group, { [key]: v }, { mine: t.trim() || 'no limit', typed: true, value: (s) => s?.[group]?.[key], words: n.words ?? String });
    // Crossed: the field shows the value as it is now.
    if (!saved && !r.crossed.hidden) f.value = n.read(held(app)?.[group]?.[key]);
  } });
  f.input.inputMode = key === 'speedLimit' ? 'decimal' : 'numeric';
  f.input.classList.add('settings-number');
  const r = row({ name, hint, end: [f.input, h('span', { class: 'settings-unit', 'aria-hidden': unit ? null : 'true' }, unit)] });
  numberReason(r, f);
  const update = () => {
    if (document.activeElement !== f.input) f.value = n.read(held(app)?.[group]?.[key]);
  };
  return { row: r, field: f, update };
}

// numberReason puts a field's own reason under its row, in the row's
// place for it, so the server's refusal and the field's check are one line.
function numberReason(r, f) {
  const own = f.el.querySelector('.field-reason');
  own.classList.add('settings-reason');
  r.reason.replaceWith(own);
  r.reason = own;
  r.say = (text) => f.say(text || '');
  r.describe(f.input);
  f.input.setAttribute('aria-describedby', [r.hintEl.id, own.id, r.crossed.id].join(' '));
}

// hoursRow is Download hours: Any time, Slower or Only then, the words
// Downloads' sidebar uses, and but for Any time a second line, "From [09:00]
// to [18:00]", with Slower "at most [5] MB/s". A limit starts at 5 MB/s.
export function hoursRow(app) {
  const t = () => held(app)?.downloads?.timed ?? { mode: 'off', start: '01:00', end: '07:00', limit: 0 };
  const said = { mine: 'these hours', value: (s) => s?.downloads?.timed, words: hoursWords };
  const small = (label, value, check, cls) => {
    const f = field({ label, value, check, onchange: () => save() });
    f.input.classList.add('settings-number', cls);
    return f;
  };
  const from = small('From', t().start, clockCheck, 'settings-clock');
  const to = small('To', t().end, clockCheck, 'settings-clock');
  const most = small('At most, in MB/s', limitText(t().limit), (v) => speedCheck(v, false), 'settings-most');
  most.input.inputMode = 'decimal';
  const mostWords = h('span', { class: 'settings-hours-most' }, 'at most', most.input, 'MB/s');
  const line = h('div', { class: 'settings-hours' }, 'From', from.input, 'to', to.input, mostWords);
  const mode = segmented({ label: 'Download hours', value: t().mode,
    options: [{ value: 'off', label: 'Any time' }, { value: 'limit', label: 'Slower' }, { value: 'window', label: 'Only then' }],
    onchange: () => {
      draw();
      save();
    } });
  const r = row({ name: 'Download hours', end: mode.el, more: line, cls: 'settings-row-wraps' });
  // The three fields' reasons are the row's one line: the first that holds.
  const fields = [from, to, most];
  for (const f of fields) {
    const own = f.el.querySelector('.field-reason');
    own.classList.add('settings-reason');
    r.el.insertBefore(own, r.reason);
    f.input.setAttribute('aria-describedby', [own.id, r.reason.id, r.crossed.id].join(' '));
  }
  function draw() {
    line.hidden = mode.value === 'off';
    mostWords.hidden = mode.value !== 'limit';
  }
  async function save() {
    const asked = mode.value === 'off' ? [] : mode.value === 'limit' ? fields : [from, to];
    if (!asked.every((f) => f.validate())) return;
    const was = t();
    const next = { mode: mode.value, start: from.value.trim(), end: to.value.trim(), limit: mode.value === 'limit' ? Math.round(Number(most.value) * MB) : was.limit };
    if (JSON.stringify(next) === JSON.stringify({ mode: was.mode, start: was.start, end: was.end, limit: was.limit })) return;
    const saved = await saveRow(app, r, 'downloads', { timed: next }, said);
    if (!saved && !r.crossed.hidden) update({ force: true });
  }
  function update({ force = false } = {}) {
    const now = t();
    mode.set(now.mode);
    for (const [f, v] of [[from, now.start], [to, now.end], [most, limitText(now.limit)]]) {
      if (force || document.activeElement !== f.input) f.value = v;
    }
    draw();
  }
  draw();
  return { row: r, update };
}

const limitText = (v) => String(Number(((v > 0 ? v : 5 * MB) / MB).toFixed(2)));

// folderRow is a folder chosen in Windows' folder dialog, never typed: its
// path in mono, or "Not set", then Choose, and Clear while one is set.
export function folderRow(app, { group, key, name, hint = '', none = 'Not set' }) {
  const path = h('span', { class: 'settings-path mono selectable' });
  const choose = button('Choose', { small: true, onclick: () => chooseFolder(app, r, `${group}.${key}`, choose) });
  const clear = button('Clear', { kind: 'ghost', small: true, 'aria-label': `Clear the ${name.toLowerCase()}`, onclick: async () => {
    await saveRow(app, r, group, { [key]: '' }, { mine: 'this folder' });
    if (clear.hidden || !held(app)?.[group]?.[key]) choose.focus();
  } });
  const r = row({ name, hint, end: [path, clear, choose] });
  const update = () => {
    const p = held(app)?.[group]?.[key] ?? '';
    setText(path, p || none);
    path.classList.toggle('is-none', !p);
    clear.hidden = !p;
  };
  update();
  return { row: r, update };
}

// chooseFolder asks Windows' folder dialog for one of the settings' folders
// (sidecars.recordsFolder, pictures.workflowsFolder, or one more of
// pictures.outputFolders), in the line of saves: its answer is a new
// revision a save sent meanwhile would cross. It answers whether one was
// chosen.
export async function chooseFolder(app, r, name) {
  r.say('');
  return app.inSettingsTurn(async () => {
    try {
      const next = await app.api.send('POST', '/api/settings/folder', { field: name, dialog: true });
      if (!next) return false;
      if (next.revision >= (app.stores.settings.get()?.revision ?? 0)) app.stores.settings.set(next);
      return true;
    } catch (err) {
      r.say(err.message);
      return false;
    }
  });
}
