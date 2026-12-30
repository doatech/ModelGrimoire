// How the screens write what they show (docs/design.md, "Formats";
// docs/conventions.md, "Text people read"). British English, a space between
// a number and its unit, an en dash for no value.

export const NONE = '–';

// SERVICES is every service the app asks, in the order the page shows them:
// the id the API sends, its name as people know it and its site. The one
// place a service is named: a place words `direct` (a link, no service)
// itself.
export const SERVICES = [
  { id: 'civitai', name: 'Civitai', site: 'civitai.com' },
  { id: 'huggingface', name: 'Hugging Face', site: 'huggingface.co' },
  { id: 'modelscope', name: 'ModelScope', site: 'modelscope.cn' },
];

// serviceName is a service's name by its id, or undefined for none of them.
export const serviceName = (id) => SERVICES.find((s) => s.id === id)?.name;

// kindsWord is a kind's label said of many, as the sidebars name them:
// "LoRAs", "VAEs".
export const kindsWord = (label) => (/s$|vision$|^Other$|^LLM$/.test(label) ? label : `${label}s`);

// versionWords writes a version with one v ("v1.2", "V5.0").
export const versionWords = (v) => (!v ? '' : /^v/i.test(v) ? v : `v${v}`);

// precisionWord is a model's precision as a column and a badge show it. A
// mixed file's is its lowest type, then what it is mixed with ("int8 +
// bf16"): they show the first and a plus ("int8+"), and the tooltip and the
// model's details the whole of it.
export function precisionWord(name) {
  const i = (name ?? '').indexOf(' + ');
  return i < 0 ? name ?? '' : `${name.slice(0, i)}+`;
}

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const counts = new Intl.NumberFormat('en-GB');

const trimZeros = (s) => (s.includes('.') ? s.replace(/\.?0+$/, '') : s);
const pad = (n) => String(n).padStart(2, '0');
const toDate = (d) => (d instanceof Date ? d : new Date(d));
const valid = (n) => Number.isFinite(n) && n >= 0;

// unitOf is the 1024-based unit a size is written in, and its value there:
// three figures at most, so from 1000 of a unit, rounding carried, the next
// (1000 KB is 0.98 MB, 1023.99 KB is 1 MB).
function unitOf(n) {
  let v = n;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  if (Number(v.toFixed(digits(v))) >= 1000 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return { v, i };
}

// Three significant figures at most, trailing zeros dropped: 6.63 GB,
// 14.1 GB, 228 MB, and 6.6 GB for a size that rounds there.
const digits = (v) => (v >= 99.95 ? 0 : v >= 9.995 ? 1 : 2);
const figures = (v) => trimZeros(v.toFixed(digits(v)));

// bytes: 512 B, 1.5 KB, 228 MB, 6.9 GB, 1.24 TB, as Windows writes them.
export function bytes(n) {
  if (!valid(n)) return NONE;
  const { v, i } = unitOf(n);
  return i === 0 ? `${Math.round(v)} B` : `${figures(v)} ${UNITS[i]}`;
}

// part: done over total in the total's one unit, "4.6 / 6.9 GB".
export function part(done, total) {
  if (!valid(done) || !valid(total)) return NONE;
  const { i } = unitOf(total);
  if (i === 0) return `${Math.round(done)} / ${Math.round(total)} B`;
  const scale = 1024 ** i;
  return `${figures(done / scale)} / ${figures(total / scale)} ${UNITS[i]}`;
}

// The live figures, a speed and a download's Done, change as they are
// read: one decimal always, so their width holds. KB is the least
// unit, and the next one starts at 1000, so a figure is never wider than
// 999.9: 41.3 MB/s, 8.0 MB/s, 0.5 KB/s.
function liveUnit(n) {
  let v = n / 1024;
  let i = 1;
  while (Number(v.toFixed(1)) >= 1000 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return { v, i };
}

// liveBytes: a size that grows as it is shown, "228.4 MB".
export function liveBytes(n) {
  if (!valid(n)) return NONE;
  const { v, i } = liveUnit(n);
  return `${v.toFixed(1)} ${UNITS[i]}`;
}

// livePart: done over total in the total's unit, one decimal, "228.4 / 512.0 MB".
export function livePart(done, total) {
  if (!valid(done) || !valid(total)) return NONE;
  const { i } = liveUnit(total);
  const scale = 1024 ** i;
  return `${(done / scale).toFixed(1)} / ${(total / scale).toFixed(1)} ${UNITS[i]}`;
}

// speed: a size per second, a live figure wherever it is shown.
export function speed(n) {
  return valid(n) ? `${liveBytes(n)}/s` : NONE;
}

// left: a row's time left in words: seconds under a minute, else whole
// minutes, so it never reads as a time of day under the band's clock.
export function left(ms) {
  if (!valid(ms)) return NONE;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
}

// clock: a span as 0:58, 6:08, 1:02:03.
export function clock(ms) {
  if (!valid(ms)) return NONE;
  const s = Math.round(ms / 1000);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return h ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}

// about: the whole queue's time left in words, "about 4 minutes"
// (design.md, "Formats").
export function about(ms) {
  if (!valid(ms)) return NONE;
  const m = ms / 60000;
  if (m < 1) return 'less than a minute';
  if (m < 90) return `about ${counted(Math.round(m), 'minute')}`;
  const h = m / 60;
  if (h < 48) return `about ${Math.round(h)} hours`;
  return `about ${Math.round(h / 24)} days`;
}

// ago: how long ago, compact as in columns: now, 5 min, 3 h, 2d, 3w, 4mo, 2y.
export function ago(date, now = Date.now()) {
  const t = toDate(date).getTime();
  if (!Number.isFinite(t)) return NONE;
  const s = Math.max(0, (now - t) / 1000);
  if (s < 60) return 'now';
  if (s < 3600) return `${Math.floor(s / 60)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  const d = Math.floor(s / 86400);
  if (d < 14) return `${d}d`;
  if (d < 56) return `${Math.floor(d / 7)}w`;
  if (d < 365) return `${Math.floor(d / 30)}mo`;
  return `${Math.floor(d / 365)}y`;
}

export function count(n) {
  return Number.isFinite(n) ? counts.format(n) : NONE;
}

// counted: a count with its noun agreeing, "1 model", "12,480 models".
export function counted(n, noun, nouns = `${noun}s`) {
  return `${count(n)} ${n === 1 ? noun : nouns}`;
}

// day: a date in a table: Today, Yesterday, 2 Nov, and 28 Aug 2025 when the
// year isn't this one. Local time.
export function day(date, now = Date.now()) {
  const d = toDate(date);
  if (!Number.isFinite(d.getTime())) return NONE;
  const n = new Date(now);
  const midnight = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((midnight(n) - midnight(d)) / 86400000);
  if (days === 0) return 'Today';
  if (days === 1) return 'Yesterday';
  const dm = `${d.getDate()} ${MONTHS[d.getMonth()]}`;
  return d.getFullYear() === n.getFullYear() ? dm : `${dm} ${d.getFullYear()}`;
}

// dateTime: "4 Nov 2026, 14:02", local time.
export function dateTime(date) {
  const d = toDate(date);
  if (!Number.isFinite(d.getTime())) return NONE;
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}, ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// hourMinute: 14:02, local time, as Activity writes when a thing happened.
export function hourMinute(date) {
  const d = toDate(date);
  if (!Number.isFinite(d.getTime())) return NONE;
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// timeOfDay: 14:02:31, local time, for the log.
export function timeOfDay(date) {
  const d = toDate(date);
  if (!Number.isFinite(d.getTime())) return NONE;
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

// hash: the first 8 and the last 4, "9f3a1c07…e21b".
export function hash(h) {
  if (!h) return NONE;
  return h.length > 12 ? `${h.slice(0, 8)}…${h.slice(-4)}` : h;
}

// link: host and path without the query, which can sign a link.
export function link(url) {
  try {
    const u = new URL(url);
    return (u.host + u.pathname).replace(/\/$/, '');
  } catch {
    return url || NONE;
  }
}

// middle: a path cut in the middle to at most max characters, keeping its
// drive (or first folder) and its file name: D:\Models\…\paper_cutout.safetensors.
export function middle(path, max) {
  if (!path || path.length <= max) return path || NONE;
  const sep = path.includes('\\') ? '\\' : '/';
  const parts = path.split(sep);
  const head = parts[0];
  const tail = parts[parts.length - 1];
  let keep = [];
  for (let i = parts.length - 2; i > 0; i--) {
    const next = [parts[i], ...keep];
    if ([head, '…', ...next, tail].join(sep).length > max) break;
    keep = next;
  }
  const out = parts.length > 2 ? [head, '…', ...keep, tail].join(sep) : path;
  return out.length <= max ? out : `…${path.slice(-(max - 1))}`;
}
