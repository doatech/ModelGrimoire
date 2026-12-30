// The sidebar's Limits and Sites (docs/design.md, "Downloads", Sidebar):
// Speed, At once and Hours, each a row with its value that
// opens a 280 popover with that setting's control as Settings › Downloads
// has it, saved through app.saveSettings (the page's one line of saves); and
// each paced site with its requests in use, and until when it asked the app
// to slow down.

import { h } from '../../core/dom.js';
import { field } from '../../ui/field.js';
import { openPopover } from '../../ui/popover.js';
import { segmented } from '../../ui/segmented.js';
import { LIMITS } from './words.js';

const MB = 1024 ** 2;
const CLOCK = /^([01]\d|2[0-3]):[0-5]\d$/;

// The settings each row opens, as Settings › Downloads names them.
// Connections for each file is set once, so it is Settings' alone.
export const LIMIT_ROWS = [
  { id: 'speed', label: 'Speed', title: 'Speed limit', hint: 'All downloads together, in MB/s.' },
  { id: 'atOnce', label: 'At once', title: 'Downloads at once', hint: 'Any more wait in the queue, in order.' },
  { id: 'hours', label: 'Hours', title: 'Download hours' },
];

// numberCheck says why typed words aren't a number the setting takes.
export function numberCheck(id, text) {
  const t = text.trim();
  if (id === 'speed') return t === '' || (/^\d+(\.\d+)?$/.test(t) && Number(t) >= 0) ? '' : 'Type a speed in MB/s, like 5, or leave it empty for no limit.';
  if (!/^\d+$/.test(t)) return 'Type a whole number.';
  if (id === 'atOnce' && (Number(t) < 1 || Number(t) > 8)) return 'Use 1 to 8.';
  return '';
}

// what a number field saves, and how its value reads in it.
const NUMBERS = {
  speed: { key: 'speedLimit', read: (v) => (v > 0 ? String(Number((v / MB).toFixed(2))) : ''), write: (t) => Math.round(Number(t.trim() || 0) * MB), words: (v) => LIMITS.speed({ speedLimit: v }) },
  atOnce: { key: 'filesAtOnce', read: (v) => String(v ?? ''), write: (t) => Number(t), words: String },
};

// limitPopover opens the popover of a Limits row under its anchor.
export function limitPopover(app, row, anchor, { onClose = () => {} } = {}) {
  const held = () => app.stores.settings.get()?.settings?.downloads ?? {};
  const said = (n, mine, typed) => ({ mine, typed, value: (all) => all.downloads?.[n.key], words: n.words });
  const answer = (f, err) => f.say(err ? err.message.replace(/^.* must be between (\d+) and (\d+)\.$/, 'Use $1 to $2.') : '');
  let content;
  if (row.id in NUMBERS) {
    const n = NUMBERS[row.id];
    const f = field({ words: row.title, value: n.read(held()[n.key]), placeholder: row.id === 'speed' ? 'No limit' : '', hint: row.hint,
      check: (t) => numberCheck(row.id, t),
      onchange: async (t) => {
        const v = n.write(t);
        if (v === held()[n.key]) return;
        const err = await app.saveSettings('downloads', { [n.key]: v }, said(n, t.trim() || 'no limit', true));
        if (err?.crossed) f.value = n.read(held()[n.key]);
        answer(f, err);
      } });
    f.input.inputMode = row.id === 'speed' ? 'decimal' : 'numeric';
    content = [f.el];
  } else {
    content = hoursControl(app, held, answer);
  }
  return openPopover(h('div', { class: 'limit-popover' }, ...content), { anchor, label: row.title, width: 280, onClose });
}

// hoursControl is Download hours: Any time, Slower or Only then, then the
// hours and, for Slower, the speed in them. Its first choice says what the
// sidebar's row says, so the two read as one.
function hoursControl(app, held, answer) {
  const t = () => held().timed ?? { mode: 'off', start: '09:00', end: '18:00', limit: 0 };
  const from = field({ words: 'From', value: t().start, mono: true, check: (v) => (CLOCK.test(v.trim()) ? '' : 'Type a time like 09:00.'), onchange: () => save() });
  const to = field({ words: 'To', value: t().end, mono: true, check: (v) => (CLOCK.test(v.trim()) ? '' : 'Type a time like 18:00.'), onchange: () => save() });
  // A limit starts at 5 MB/s (spec.md § 11).
  const most = field({ words: 'Speed then, MB/s', value: String(Number(((t().limit > 0 ? t().limit : 5 * MB) / MB).toFixed(2))), mono: true,
    check: (v) => (/^\d+(\.\d+)?$/.test(v.trim()) && Number(v) > 0 ? '' : 'Type a speed in MB/s, like 5.'), onchange: () => save() });
  const line = h('p', { class: 'limit-reason', hidden: true });
  const say = { say: (m) => {
    line.textContent = m;
    line.hidden = !m;
  } };
  const mode = segmented({ label: 'Download hours', value: t().mode,
    options: [{ value: 'off', label: 'Any time' }, { value: 'limit', label: 'Slower' }, { value: 'window', label: 'Only then' }],
    onchange: () => {
      draw();
      save();
    } });
  const hoursRow = h('div', { class: 'limit-hours' }, from.el, to.el);
  const draw = () => {
    hoursRow.hidden = mode.value === 'off';
    most.el.hidden = mode.value !== 'limit';
  };
  async function save() {
    const fields = mode.value === 'off' ? [] : mode.value === 'limit' ? [from, to, most] : [from, to];
    if (!fields.every((f) => f.validate())) return;
    const next = { mode: mode.value, start: from.value.trim(), end: to.value.trim(), limit: mode.value === 'limit' ? Math.round(Number(most.value) * MB) : t().limit };
    if (JSON.stringify(next) === JSON.stringify(t())) return;
    const err = await app.saveSettings('downloads', { timed: next }, { mine: 'these hours', value: (all) => all.downloads?.timed, words: (v) => LIMITS.hours({ timed: v }) });
    if (err?.crossed) mode.set(t().mode);
    answer(say, err);
    draw();
  }
  draw();
  return [h('p', { class: 'limit-title' }, 'Download hours'), mode.el, hoursRow, most.el, line];
}
