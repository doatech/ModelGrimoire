// Tidy up's words (docs/design.md, "Tidy up"; docs/ui-glossary.md): the
// lists, their reasons as tabs and group heads, the fixes, what a rule would
// do, what an empty list says. No elements here, so each is tested alone.

import { bytes, count, counted, day, hourMinute } from '../../core/format.js';

// The lists, in the sidebar's order, each with its 16 icon.
export const LISTS = [
  { id: 'space', label: 'Free up space', icon: 'bars' },
  { id: 'updates', label: 'Updates', icon: 'arrowDown' },
  { id: 'missing', label: 'Missing files', icon: 'file' },
  { id: 'unidentified', label: 'Unidentified', icon: 'search' },
  { id: 'leftovers', label: 'Leftovers', icon: 'file' },
];
export const STORAGE = { id: 'storage', label: 'Storage', icon: 'layers' };

export const listLabel = (kind) => (kind === 'storage' ? STORAGE.label : LISTS.find((l) => l.id === kind)?.label ?? '');

// Each reason: its tab's words, its group head's title and the line on what
// its items have in common. A reason's id is the server's (internal/tend);
// its tab id is the same.
export const REASONS = {
  duplicate: { tab: 'Duplicates', title: 'Exact duplicates', line: 'The original stays' },
  fp32: { tab: 'Full-precision copies', title: 'Full-precision copies', line: 'A half-size fp16 copy sits beside each' },
  older: { tab: 'Old versions', title: 'Old versions', line: 'A newer version is in your library' },
  marked: { tab: 'Marked to remove', title: 'Marked to remove', line: '' },
  unidentified: { tab: 'Large unidentified', title: 'Large unidentified files', line: 'Not counted in the total' },
  unused: { tab: 'Unused', title: 'Unused', line: 'No picture used them in 90 days' },
  linked: { tab: 'Hard links', title: 'Hard links', line: 'Separating takes the space again' },
  update: { tab: 'Newer version', title: 'A newer version is out', line: 'The version you have stays until you remove it' },
  gone: { tab: 'Can’t be checked', title: 'Can’t be checked', line: '' },
  found: { tab: 'Found again', title: 'Found again', line: '' },
  source: { tab: 'Can download again', title: 'Can download again', line: '' },
  lost: { tab: 'Source unknown', title: 'Source unknown', line: '' },
  pages: { tab: 'Found by name', title: 'Found by name', line: 'Nothing matched its contents, but its name did' },
  unknown: { tab: 'Nothing found', title: 'Nothing found', line: 'Probably your own, or taken down' },
  unchecked: { tab: 'Not looked up yet', title: 'Not looked up yet', line: '' },
  partial: { tab: 'Partial downloads', title: 'Partial downloads', line: 'No download is writing to them' },
  beside: { tab: 'Without a model', title: 'Files without their model', line: 'Named after a model that isn’t in their folder' },
  record: { tab: 'Records', title: 'Records of gone models', line: 'In the records folder, for a model no library folder holds' },
  moving: { tab: 'Move copies', title: 'Copies left by a move', line: 'No move is using them now' },
};
export const reasonTab = (r) => REASONS[r]?.tab ?? r;

// Free up space's reasons shown only on their own tab: not in All, nor in
// what it could free (spec § 7).
export const APART = new Set(['unidentified', 'unused', 'linked']);

// The lists whose items are models (a model event may change them), and
// those a pick and a plan act on; Updates and Unidentified act at once.
export const OF_MODELS = new Set(['space', 'updates', 'missing', 'unidentified']);
export const PLANNED = new Set(['space', 'missing', 'leftovers']);

// The fixes: a fix select's and a step's words, and how a step reads.
export const FIXES = {
  delete: 'Delete',
  link: 'Link',
  separate: 'Separate',
  keep: 'Ignore',
  identify: 'Identify',
  relink: 'Relink',
  download: 'Download again',
  'download-page': 'Page’s file',
  forget: 'Forget',
  update: 'Download',
  skip: 'Skip',
};
export const fixLabel = (fix) => FIXES[fix] ?? fix;

// fixTone is a fix's colour as a word for its class: deletes red, Ignore
// plain, the rest the accent's text.
export const fixTone = (fix) => (fix === 'delete' || fix === 'forget' ? 'danger' : fix === 'keep' ? 'plain' : 'accent');

// menuOrder puts Ignore before Delete, so the destructive choice is never
// first of the two.
export function menuOrder(fixes) {
  const out = fixes.filter((f) => f !== 'keep');
  if (out.length < fixes.length) {
    const at = out.indexOf('delete');
    out.splice(at < 0 ? out.length : at, 0, 'keep');
  }
  return out;
}

// sideCount is what a list's sidebar item says: Free up space the bytes it
// could free, the others how many items; nothing for none.
export function sideCount(c) {
  if (!c || !c.count) return null;
  return c.kind === 'space' ? bytes(c.size) : count(c.count);
}

// countOf is a list's count ({kind, count, size, reasons}) from GET
// /api/tend's, or a reason's of it.
export function countOf(counts, kind, reason = '') {
  const c = counts.find((x) => x.kind === kind) ?? { kind, count: 0, size: 0, reasons: [] };
  if (!reason) return c;
  const r = c.reasons.find((x) => x.reason === reason);
  return { kind, count: r?.count ?? 0, size: r?.size ?? 0, reasons: r ? [r] : [] };
}

// groupsOf are the groups a list's tab shows, each a reason with its
// count, in the list's order: a reason's tab its own, All every reason
// that holds any but those shown apart.
export function groupsOf(c, tab) {
  if (tab) return [{ reason: tab, count: c.reasons.find((r) => r.reason === tab)?.count ?? 0 }];
  return ordered(c.reasons, GROUP_ORDER[c.kind]).filter((r) => r.count > 0 && !(c.kind === 'space' && APART.has(r.reason))).map((r) => ({ reason: r.reason, count: r.count }));
}

// Unidentified's groups put what has most to look at first (TidyUnidentified:
// Found by name, Nothing found, Not looked up yet), and its tabs what most
// files are (Not looked up yet first); the other lists keep the server's.
const GROUP_ORDER = { unidentified: ['pages', 'unknown', 'unchecked'] };
const TAB_ORDER = { unidentified: ['unchecked', 'unknown', 'pages'] };
const ordered = (reasons, order) => (order ? [...reasons].sort((a, b) => order.indexOf(a.reason) - order.indexOf(b.reason)) : reasons);

// tabsOf are a list's pill tabs: All with its count, then each reason
// that holds any, or is the one shown. On All with one reason or none,
// none: its tab would be All again.
export function tabsOf(c, tab) {
  const reasons = ordered(c.reasons, TAB_ORDER[c.kind]).filter((r) => r.count > 0 || r.reason === tab);
  if (!tab && reasons.length < 2) return [];
  // The reason shown keeps its tab though the list no longer counts it.
  if (tab && !reasons.some((r) => r.reason === tab)) reasons.push({ reason: tab, count: 0 });
  return [{ id: '', label: 'All', count: count(c.count) }, ...reasons.map((r) => ({ id: r.reason, label: reasonTab(r.reason), count: count(r.count) }))];
}

// barWords is what the bar says at its right of the list shown: when the
// last scan was, which nothing else says. Updates when it last
// checked; never checked, its Empty says so.
export function barWords(kind, { scan = null, lastCheck = null, now = Date.now() } = {}) {
  if (kind === 'updates') return lastCheck ? `Checked ${atWords(lastCheck, now)}` : '';
  return scan ? `Last scan ${atWords(scan, now)}` : '';
}

// summaryWords is a list's summary: what Free up space or Leftovers, or the
// reason shown, could free, and in how many items; nothing for the others,
// and where it frees nothing (what is linked already).
export function summaryWords(c, tab = '') {
  if (!['space', 'leftovers'].includes(c.kind) || !(c.size > 0) || tab === 'linked') return {};
  return { figure: bytes(c.size), words: `could be freed, in ${counted(c.count, 'item')}` };
}

// atWords says when, in a line: "today at 09:10", "yesterday at 14:02",
// "on 2 Nov at 14:09".
export function atWords(time, now = Date.now()) {
  const d = day(time, now);
  return `${d === 'Today' || d === 'Yesterday' ? d.toLowerCase() : `on ${d}`} at ${hourMinute(time)}`;
}

// emptyWords is what an empty list says: its title, and when the last
// scan was, the one fact it can add; and its drawing's mark (ui/empty.js):
// a tick, as there is nothing to do, the update arrow while a check could
// find something. Updates never checked says what checking does, counting
// the models as its button does.
export function emptyWords(kind, { tab = '', scan = null, checkable = 0, never = false, now = Date.now() } = {}) {
  const looked = scan ? `The last scan was ${atWords(scan, now)}.` : '';
  if (tab) return { title: `Nothing listed as ${reasonTab(tab).toLowerCase()}`, words: looked, mark: 'check' };
  switch (kind) {
    case 'space':
      return { title: 'Nothing to free up', words: looked, mark: 'check' };
    case 'updates':
      if (!checkable) return { title: 'No model can be checked', words: 'Only models from Civitai or Hugging Face can be checked for updates.', mark: '' };
      if (never) {
        const which = checkable === 1 ? '1 model has a newer version' : `${count(checkable)} models have newer versions`;
        return { title: 'Not checked yet', words: `Asks Civitai and Hugging Face whether ${which}.`, mark: 'arrowDown' };
      }
      return { title: `All ${counted(checkable, 'model is', 'models are')} up to date`.replace(/^All 1 model is/, 'The one model that can be checked is'), words: '', mark: 'check' };
    case 'missing':
      return { title: 'Nothing is missing', words: looked, mark: 'check' };
    case 'unidentified':
      return { title: 'Every model is identified', words: looked, mark: 'check' };
    case 'leftovers':
      return { title: 'No leftovers', words: looked, mark: 'check' };
  }
  return { title: 'Nothing here', words: '', mark: '' };
}

// The automatic rules, in the sidebar's order: each its id in GET
// /api/tend/rules ('' for one it doesn't count), its setting's key, its name,
// and what it does and when, in a sentence: the row's tooltip, as the
// sidebar has no room to say it (Settings › Automatic does).
export const RULES = [
  { rule: 'updates', key: 'checkModelUpdates', label: 'Check models for new versions', does: () => 'Asks Civitai and Hugging Face for newer versions, once a day.' },
  { rule: '', key: 'identifyNew', label: 'Identify new files', does: () => 'Looks new files up on Civitai and Hugging Face.' },
  { rule: 'links', key: 'hardLinkDupes', label: 'Link exact duplicates', does: () => 'After each scan, duplicates on one drive share one copy.' },
  { rule: 'leftovers', key: 'leftoverDays', label: 'Remove old leftovers', does: (days) => `Sends leftovers older than ${counted(days, 'day')} to the Recycle Bin after each scan.` },
];

// LEFTOVER_DAYS is what switching Remove old leftovers on sets, and what its
// words count while it is off.
export const LEFTOVER_DAYS = 30;

// ruleOn says whether a rule's setting is on: the leftovers' is a number
// of days.
export function ruleOn(background, key) {
  const v = background?.[key];
  return typeof v === 'number' ? v > 0 : Boolean(v);
}

// ruleDays is the age Remove old leftovers acts on: the days set, or what
// switching it on would set.
export const ruleDays = (background) => (background?.leftoverDays > 0 ? background.leftoverDays : LEFTOVER_DAYS);

// ruleLine is the line under a rule that is on: when it last ran, or when
// it first will; Identify new files how many files wait to be looked up.
// Off, a rule says nothing: what it would find shows in the lists. '' too
// while what it counts isn't read yet.
export function ruleLine(r, { on, ran = null, unchecked = null, now = Date.now() }) {
  if (!on) return '';
  if (r.key === 'identifyNew') {
    if (unchecked === null || unchecked === undefined) return '';
    return unchecked ? `${counted(unchecked, 'file')} left to look up` : 'Every file is looked up';
  }
  if (r.rule === 'updates') return ran ? `Last checked ${atWords(ran, now)}` : 'First checks a minute after the app starts';
  return ran ? `Last ran ${atWords(ran, now)}` : 'Runs after the next scan';
}

// A step's own checks, which say something of it alone: the copy that
// stays, the other file, what is merged, the file it is a link to. The
// checks every step of its kind relies on (the file unchanged, open in no
// other app, identical before a link) the plan's head says once, and Copy
// the plan as text says them all.
const OWN_CHECKS = new Set(['kept', 'other-file', 'merge', 'linked']);

// stepSaid is what a plan's step does, in a sentence: its operation's
// words, then the checks of its own.
export function stepSaid(s) {
  const others = (s.files ?? []).length - 1;
  const lead = {
    delete: `Goes to the Recycle Bin${others > 0 ? ` with ${others === 1 ? 'the file' : `the ${others} files`} beside it` : ''}.`,
    link: `Becomes another name for the copy kept${s.to ? ` in ${s.to.replace(/\/[^/]*$/, '')}` : ''}.`,
    separate: 'Gets its own copy again.',
    keep: 'Stays as it is and is no longer listed.',
    identify: 'Is looked up by its contents.',
    relink: 'The file found becomes the model.',
    download: 'Is downloaded again from its source.',
    'download-page': 'The page’s own file is downloaded beside it.',
    forget: 'Leaves the library; its record stays.',
    update: 'The newer version is queued.',
    skip: 'This version and older ones are skipped.',
  }[s.op] ?? '';
  return [lead, ...(s.checks ?? []).filter((c) => OWN_CHECKS.has(c.check)).map((c) => c.text)].filter(Boolean).join(' ');
}

// costFacts say what a plan costs, under what it frees, a line each after
// its icon: how many files go to the Recycle Bin, how many become hard
// links; else how many steps.
export function costFacts(plan) {
  const files = plan.steps.flatMap((s) => s.files ?? []);
  const trash = files.filter((f) => f.does === 'trash').length;
  const link = files.filter((f) => f.does === 'link').length;
  const out = [];
  if (trash) out.push({ icon: 'trash', words: `${count(trash)} to the Recycle Bin` });
  if (link) out.push({ icon: 'link', words: counted(link, 'hard link') });
  return out.length ? out : [{ icon: '', words: counted(plan.steps.length, 'step') }];
}

// freesWords says what bytes do: "Frees 11.4 GB", or "Takes 2 GB" for a
// plan that separates hard links; "" for none.
export function freesWords(n) {
  if (!n) return '';
  return n < 0 ? `Takes ${bytes(-n)}` : `Frees ${bytes(n)}`;
}

// NO_STEPS is what a plan made with no step says.
export const NO_STEPS = 'None of the picked items can be a step now.';

// planWhy is why the plan made can't be applied, as the plan's pane says
// it: why it couldn't be made, or that none of the picks can be a step; ''
// where it can be, or is still being made.
export function planWhy(state, plan, error) {
  if (state === 'failed') return error;
  if (state === 'ready' && plan && !plan.steps.length) return NO_STEPS;
  return '';
}

// planBarWords is the plan bar's line under 1100, as facts: how many are
// picked, then what the plan made of them frees, or why it can't be
// applied (planWhy).
export function planBarWords(picked, plan, why = '') {
  return [`${count(picked)} picked`, why || (plan ? freesWords(plan.frees) : '')].filter(Boolean);
}

// whyWords makes a server's reason a sentence: "it is gone" → "It is gone.".
export const whyWords = (why) => (why ? `${why[0].toUpperCase()}${why.slice(1)}${/[.!?]$/.test(why) ? '' : '.'}` : '');

// lostWords says what a plan made again lost against the one shown: the
// picks it no longer lists, or can no longer take, and why.
export function lostWords(before, after) {
  if (!before || !after) return '';
  const now = new Set(after.steps.map((s) => `${s.kind}/${s.id}`));
  const out = [];
  for (const s of before.steps) {
    if (now.has(`${s.kind}/${s.id}`)) continue;
    const r = after.refused?.find((x) => x.kind === s.kind && x.id === s.id);
    out.push(r && r.name ? `${s.name} can’t be in it now: ${r.why}` : `${s.name} is no longer on the list`);
  }
  if (!out.length) return '';
  return out.length > 3 ? `${out.slice(0, 2).join('; ')}; and ${count(out.length - 2)} more` : out.join('; ');
}

// placeWords names where an item is for a row as Formats has it: a folder
// by its path ("loras / SDXL"), after its library folder's label where
// there are several ("Forge › Lora").
export function placeWords(folder, place, roots = []) {
  // A path's parts spaced; a server's place is spaced already.
  const spaced = (p) => p.split('/').map((x) => x.trim()).join(' / ');
  if (!folder) return place || '';
  const r = roots.find((x) => x.id === folder.root);
  if (!r) return spaced(place || folder.path || '');
  if (roots.length === 1) return folder.path ? spaced(folder.path) : r.label;
  return folder.path ? `${r.label} › ${spaced(folder.path)}` : r.label;
}

// usedWords says how much a model is used: "Used in 14 of your pictures",
// nothing when none used it.
export function usedWords(used) {
  if (!used) return '';
  return `Used in ${count(used)} of your pictures`;
}

// placeFact is where an item is, as a row's fact (ui/rows.js's facts):
// its words after the folder's icon.
export function placeFact(folder, place, roots = []) {
  return { words: placeWords(folder, place, roots), icon: 'folder' };
}

// Facts with no words are left out.
const known = (parts) => parts.filter((p) => (typeof p === 'string' ? p : p.words));

// itemLine is what a row says after the name, as facts: why it is listed,
// where.
export function itemLine(it, roots = []) {
  const why = (it.why ?? '').replace(/\.$/, '');
  return known([why, placeFact(it.folder, it.place, roots)]);
}

// updateLine is an update row's line, as facts: how much the model is used,
// where it is.
export function updateLine(it, roots = []) {
  const m = it.model;
  return known([m?.used ? usedWords(m.used) : '', placeFact(it.folder, it.place, roots)]);
}

// goneWords is a gone model's sentence: what its service no longer lists.
export function goneWords(it) {
  const name = it.model?.name || it.name;
  const why = (it.why ?? '').replace(/\.$/, '');
  return why ? `${why}: ${name}, so there is nothing to compare it with.` : `${name} can’t be checked.`;
}

// unidentifiedLine is an Unidentified row's line, as facts: the pages
// found, or what a look-up found, then where it is. Its kind is its tile's
// shape.
export function unidentifiedLine(it, roots = []) {
  const first = it.reason === 'pages' && it.pages?.length
    ? `${counted(it.pages.length, 'page has', 'pages have')} a model with this name`
    : it.reason === 'unchecked' ? '' : (it.why ?? '').replace(/\.$/, '');
  return known([first, placeFact(it.folder, it.place, roots)]);
}

// storageShares says a share bar in words, for a screen reader:
// "Checkpoints take 71 percent of the library, LoRAs 12, the rest 10".
export function storageShares(parts, total) {
  if (!total || !parts.length) return 'Nothing in the library yet';
  const pct = (n) => Math.round((n / total) * 100);
  const [first, ...rest] = parts;
  const shown = rest.slice(0, 2);
  const others = rest.slice(2).reduce((n, p) => n + p.size, 0);
  const words = [`${first.label} take ${pct(first.size)} percent of the library`, ...shown.map((p) => `${p.label} ${pct(p.size)}`)];
  if (others) words.push(`the rest ${pct(others)}`);
  return words.join(', ');
}

// driveFacts are what a drive's bar holds, as facts in its parts' order:
// "312 GB library", "1.1 TB other", "412 GB free".
export const driveFacts = (d) => [`${bytes(d.library)} library`, `${bytes(d.other)} other`, `${bytes(d.free)} free`];

// driveSentence says a drive's bar for a screen reader: "D: holds 312 GB of
// the library and 1.1 TB of other files, with 412 GB free of 1.8 TB".
export const driveSentence = (d) => `${d.name} holds ${bytes(d.library)} of the library and ${bytes(d.other)} of other files, with ${bytes(d.free)} free of ${bytes(d.total)}`;

// share is a part's share of the whole as a whole percent, at least 1 for a
// part that holds anything.
export const share = (n, total) => (!total || !n ? 0 : Math.max(1, Math.round((n / total) * 100)));

// plural names many of a kind: "LoRAs", "Checkpoints"; a label that ends in
// s or is "Other" stays.
export const plural = (label) => (!label || /s$/i.test(label) || label === 'Other' ? label : `${label}s`);
