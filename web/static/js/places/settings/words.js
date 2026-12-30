// Settings' and first run's words (docs/design.md, "Settings" and "First
// run"; spec.md § 10–12): what each section says of itself, how a folder,
// a remembered folder, a token, the app's updates, a rule and a restore are
// said. Pure, so the tests read them as the page shows them.

import { bytes, count, counted, day, hourMinute } from '../../core/format.js';

// The sections in the sidebar's order, each its title and its icon:
// Settings opens on the first.
export const SECTIONS = [
  { id: 'library', label: 'Library', icon: 'layers' },
  { id: 'downloads', label: 'Downloads', icon: 'download' },
  { id: 'files', label: 'Files beside models', icon: 'file' },
  { id: 'pictures', label: 'Pictures', icon: 'tiles' },
  { id: 'accounts', label: 'Accounts', icon: 'key' },
  { id: 'automatic', label: 'Automatic', icon: 'bolt' },
  { id: 'advanced', label: 'Advanced', icon: 'sliders' },
  { id: 'about', label: 'About', icon: 'mark' },
];

export const sectionOf = (id) => SECTIONS.find((s) => s.id === id) ?? SECTIONS[0];

// holds is what a folder holds, as facts: ["198 models", "301 GB"].
export const holds = (models, size) => [counted(models ?? 0, 'model'), bytes(size ?? 0)];

// placeWords is a folder in a library folder as people read it: "ComfyUI ›
// loras / SDXL", the library folder alone for its own top.
export function placeWords(label, path) {
  const parts = String(path ?? '').split('/').filter(Boolean);
  return parts.length ? `${label} › ${parts.join(' / ')}` : label;
}

// plural is a kind's label in a sentence's plural: "LoRAs", "Checkpoints".
export const plural = (label) => (/s$/i.test(label) ? label : `${label}s`);

// rememberedName names a remembered folder by what goes there: "SDXL
// LoRAs", or "LoRAs" for every base.
export function rememberedName({ kind, base }, kinds = []) {
  const label = kinds.find((k) => k.kind === kind)?.label || kind;
  return base ? `${base} ${plural(label)}` : plural(label);
}

// The two services a token is kept for, in the order Accounts lists them.
export const ACCOUNTS = [
  { id: 'civitai', name: 'Civitai', word: 'API key', paste: 'Paste an API key…', where: (site) => `https://${site}/user/account`, whereWords: (site) => `${site} › Account settings` },
  { id: 'huggingface', name: 'Hugging Face', word: 'access token', paste: 'Paste a token…', where: () => 'https://huggingface.co/settings/tokens', whereWords: () => 'huggingface.co › Settings › Access tokens' },
];

// accountLine says where a service's token stands, never the token itself;
// one saved here is said after done's tick (accountSaved).
export function accountLine(st) {
  if (!st?.set) return 'Not set';
  if (st.source === 'env') return `From ${st.env}: change it there`;
  if (st.source === 'login') return 'From hf auth login. One pasted here wins.';
  return st.last4 ? `Ends in ${st.last4}` : 'Set';
}

export const accountSaved = (st) => Boolean(st?.set && st.source === 'saved');

// accountButtons are what a token's row offers in its state: Paste… while
// none is saved here, Replace… and Remove for one that is, nothing for one
// from the environment.
export function accountButtons(st) {
  if (st?.source === 'env') return [];
  if (st?.set && st.source === 'saved') return ['replace', 'remove'];
  return ['paste'];
}

// updateWords says where the app stands on updates, in a sentence.
export function updateWords(u) {
  if (!u) return '';
  if (u.why) return u.why;
  if (u.staged) return `${u.staged} is ready and starts the next time the app restarts.`;
  if (u.available) return `${u.available.version} is out. You have ${u.current}.`;
  if (u.error) return `The last check didn’t answer: ${u.error.replace(/\.$/, '')}.`;
  if (u.checked) return `Up to date. Last checked at ${hourMinute(u.checked)}.`;
  return 'Not checked yet.';
}

// The automatic rules, as Tidy up's sidebar has them: each its setting in
// background, its name, the rule's id in GET /api/tend/rules, and what it
// does and when, in a few words.
export const RULES = [
  { key: 'checkModelUpdates', rule: 'updates', label: 'Check models for new versions', hint: 'Once a day.' },
  { key: 'identifyNew', rule: '', label: 'Identify new files', hint: 'Looks up files not identified yet.' },
  { key: 'hardLinkDupes', rule: 'links', label: 'Link exact duplicates', hint: 'Duplicates on one drive share one copy.' },
  { key: 'leftoverDays', rule: 'leftovers', label: 'Remove old leftovers', hint: 'To the Recycle Bin, after each scan.' },
];

export const ruleOn = (background, key) => {
  const v = background?.[key];
  return typeof v === 'number' ? v > 0 : Boolean(v);
};

// ruleFigure is a rule's state in a few words, beside its switch, as Tidy
// up's sidebar counts are: while on, when it last ran; while off, what it
// would find to do now, from GET /api/tend/rules' would (an update check's
// the models it can ask about), and Identify new files the files not
// looked up yet, on or off. '' while that isn't read yet, or for a rule on
// that hasn't run.
export function ruleFigure(r, { on, ran = null, would = null, now = Date.now() }) {
  if (r.key === 'identifyNew') {
    if (would === null || would === undefined) return '';
    return would ? `${count(would)} to look up` : 'None to look up';
  }
  if (on) return ran ? `${r.rule === 'updates' ? 'Checked' : 'Ran'} ${whenWords(ran, now)}` : '';
  if (would === null || would === undefined) return '';
  const verb = { updates: 'check', links: 'link', leftovers: 'remove' }[r.rule];
  return would ? `${count(would)} to ${verb}` : `None to ${verb}`;
}

// whenWords is when something happened, short: "today 10:42", "yesterday",
// "8 Dec".
function whenWords(at, now) {
  const d = day(at, now);
  if (d === 'Today') return `today ${hourMinute(at)}`;
  return d === 'Yesterday' ? 'yesterday' : d;
}

const MB = 1024 ** 2;
// The most a speed field takes: far past any connection, well inside the
// whole number of bytes a second the server keeps.
const MOST_MB = 100000;
const MOST_KB = 1000000;
const CLOCK = /^([01]\d|2[0-3]):[0-5]\d$/;

// The number fields of Settings › Downloads: what each saves and how its
// value reads in it, and why typed words can't be used (the States board's
// Fields: "Use 1 or more, or leave it empty for no limit.").
export const NUMBERS = {
  filesAtOnce: { read: (v) => String(v ?? ''), write: (t) => Number(t), check: (t) => wholeIn(t, 1, 8) },
  connections: { read: (v) => String(v ?? ''), write: (t) => Number(t), check: (t) => wholeIn(t, 1, 64) },
  speedLimit: {
    read: (v) => (v > 0 ? String(Number((v / MB).toFixed(2))) : ''),
    write: (t) => Math.round(Number(t.trim() || 0) * MB),
    check: (t) => speedCheck(t, true),
    words: (v) => (v > 0 ? `${Number((v / MB).toFixed(2))} MB/s` : 'no limit'),
  },
  slowFloor: {
    read: (v) => String(Math.round((v ?? 0) / 1024)),
    write: (t) => Math.round(Number(t.trim()) * 1024),
    check: (t) => {
      if (!/^\d+$/.test(t.trim())) return 'Type a whole number of KB/s, like 64. 0 never restarts one.';
      return Number(t) > MOST_KB ? `Use a whole number from 0 to ${count(MOST_KB)} KB/s.` : '';
    },
    words: (v) => `${Math.round(v / 1024)} KB/s`,
  },
};

function wholeIn(t, lo, hi) {
  const s = t.trim();
  if (!/^\d+$/.test(s) || Number(s) < lo || Number(s) > hi) return `Use a whole number from ${lo} to ${hi}.`;
  return '';
}

// speedCheck: empty is no limit where none is allowed; else a speed above 0
// (one that saves as at least a byte a second) and at most MOST_MB, so it
// fits the whole number of bytes the server keeps.
export function speedCheck(t, emptyIsNone) {
  const s = t.trim();
  if (s === '' && emptyIsNone) return '';
  if (!/^\d+(\.\d+)?$/.test(s)) return emptyIsNone ? 'Type a speed in MB/s, like 5, or leave it empty for no limit.' : 'Type a speed in MB/s, like 5.';
  if (Math.round(Number(s) * MB) < 1) return emptyIsNone ? 'Use 1 or more, or leave it empty for no limit.' : 'Use more than 0.';
  if (Number(s) > MOST_MB) return emptyIsNone ? `Use at most ${count(MOST_MB)} MB/s, or leave it empty for no limit.` : `Use at most ${count(MOST_MB)} MB/s.`;
  return '';
}

export const clockCheck = (t) => (CLOCK.test(t.trim()) ? '' : 'Type a time like 09:00.');

// hoursWords is Download hours in a few words, for a crossed save's line.
export function hoursWords(t) {
  if (!t || t.mode === 'off') return 'Any time';
  const span = `${t.start} to ${t.end}`;
  return t.mode === 'limit' ? `${span} at most ${Number((t.limit / MB).toFixed(2))} MB/s` : `only ${span}`;
}

// ── Restore (spec.md § 10) ───────────────────────────────────────────

// restoreSentence sums a preview up: "1,204 models in the file: 1,180 in
// your library, 24 not." Both sides count the file's entries (here counts
// library models, which two of the file's may share).
export function restoreSentence(p) {
  const missing = p.missing?.length ?? 0;
  if (!(p.changes?.length || p.collections?.length || missing)) {
    return `${counted(p.models, 'model')} in the file, all in your library with the same notes, marks and collections. There’s nothing to restore.`;
  }
  return `${counted(p.models, 'model')} in the file: ${count(Math.max(0, p.models - missing))} in your library, ${count(missing)} not.`;
}

const MARKS = { keep: 'Keep', remove: 'Remove' };

// changeTags says what Restore changes on a model here, a tag each: "Note",
// "Keep", "Adult", "+ Portraits"; replaces marks one that takes the place
// of a note or mark the person set here.
export function changeTags(c) {
  const out = [];
  if (c.note) out.push({ words: 'Note', replaces: Boolean(c.note.from) });
  if (c.mark) out.push({ words: MARKS[c.mark.to] ?? 'No mark', replaces: Boolean(c.mark.from) });
  if (c.adult) out.push({ words: c.adult.to ? 'Adult' : 'Not adult', replaces: false });
  for (const name of c.collections ?? []) out.push({ words: `+ ${name}`, replaces: false });
  return out;
}

// restoreLabel names what applying does: "Restore 312 models and download
// 3"; "Nothing to restore".
export function restoreLabel(p, ticked) {
  const changed = p.changes?.length ?? 0;
  const made = p.collections?.length ?? 0;
  if (changed && ticked) return `Restore ${counted(changed, 'model')} and download ${count(ticked)}`;
  if (changed) return `Restore ${counted(changed, 'model')}`;
  if (ticked) return `Download ${counted(ticked, 'model')}`;
  if (made) return `Make ${counted(made, 'collection')}`;
  return 'Nothing to restore';
}

// missingWords is the line under a model not here: its folder and size,
// why it can't be fetched, or that it was linked manually.
export function missingWords(m) {
  if (!m.to) return m.why || 'There’s nothing to download it from.';
  if (m.linked) return 'Linked manually: the file on its page is different';
  return m.place.replace('/', ' › ').replaceAll('/', ' / ');
}

// pageFileWords names both files of a model linked manually.
export const pageFileWords = (m) => `${m.pageFile || 'The file on its page'} is a different file from ${m.file}, the one this export lists.`;

// ── First run (design.md, "First run") ──────────────────────────────

const norm = (p) => String(p).replace(/[\\/]+$/, '').toLowerCase();
// within says whether path is inside dir, whichever separator it uses.
export function within(path, dir) {
  const p = norm(path);
  const d = norm(dir);
  return p.length > d.length && p.startsWith(d) && (p[d.length] === '\\' || p[d.length] === '/');
}

// clashWords says why a folder can't be one beside another ticked before
// it, in --needs-you's words; '' when it can.
export function clashWords(path, before) {
  for (const b of before) {
    if (within(path, b)) return `It is inside ${b}, which is ticked already, so its models would be listed twice.`;
    if (within(b, path)) return `It holds ${b}, which is ticked already, so its models would be listed twice.`;
    if (norm(path) === norm(b)) return `It is ${b}, which is ticked already.`;
  }
  return '';
}

// foundWhat names what was found at a folder, for its tag: the install's
// name ("ComfyUI", "Forge (Stability Matrix)"), or the extra paths file
// that names the folder; '' for a folder added here.
export const foundWhat = (x) => (x.install ? x.install.file || x.install.name : '');

// scanFootWords is Folders' foot, as facts: what Next would scan.
export const scanFootWords = (rows) => {
  const on = rows.filter((x) => x.ticked && !x.why);
  if (!on.length) return ['Nothing to scan yet'];
  const [models, size] = holds(on.reduce((n, x) => n + (x.models ?? 0), 0), on.reduce((n, x) => n + (x.size ?? 0), 0));
  return [`${models} to scan`, size];
};
