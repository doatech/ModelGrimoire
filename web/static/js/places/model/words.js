// A model's page in words (docs/design.md, "A model"; "Formats"): what its
// parts say of a model, kept apart from drawing so each rule is tested.

import { NONE, count, counted, dateTime, serviceName } from '../../core/format.js';

// aOrAn puts "a" or "an" before a kind's label, by its first letter.
export const aOrAn = (word) => (/^[aeiou]/i.test(word) ? `an ${word}` : `a ${word}`);

// Where a model came from, as Details' From says it: the service's name
// (one linked manually has a tag that says so after it), or "Direct link".
export function fromWords(m) {
  if (m.source === 'direct') return 'Direct link';
  return serviceName(m.source) || NONE;
}

// stemOf is a file's name without its extension.
export const stemOf = (file = '') => file.replace(/\.[^.]+$/, '');

// triggersLine is the trigger words as one line, as Copy all copies them.
export const triggersLine = (m) => (m.triggers ?? []).join(', ');

// strengthWord writes a LoRA's strength for a prompt tag: the service's
// suggestion, a number or a number written as text, to two places at most;
// 1 for none, zero or what isn't a number, as Forge and A1111 put 1 when
// they add a LoRA to a prompt themselves.
export function strengthWord(x) {
  const n = typeof x === 'string' && x.trim() ? Number(x) : x;
  const r = typeof n === 'number' && Number.isFinite(n) ? Math.round(n * 100) / 100 : 0;
  return r === 0 || Math.abs(r) >= 1000 ? '1' : String(r);
}

// promptTag is a LoRA as Forge and A1111 name it in a prompt,
// <lora:name:strength>: its file's name less its extension (both find a
// LoRA by that, whatever folder it is in) and the suggested strength. ''
// for another kind, or another folder layout: ComfyUI loads a LoRA with a
// node, not with words in its prompt.
export function promptTag(m, layout) {
  if (m.kind !== 'lora' || layout !== 'forge' || !stemOf(m.file)) return '';
  return `<lora:${stemOf(m.file)}:${strengthWord(m.strength)}>`;
}

// usedWords is Details' Used, and a fact in a version's row: how many of
// the person's pictures used it, "In 14 pictures"; '' for none.
export const usedWords = (m) => (m.used ? `In ${counted(m.used, 'picture')}` : '');

// versionWord is a version as the service writes it, without a leading v
// in a fact ("Version 1.2") and the Details' list.
export const versionWord = (v = '') => v.replace(/^v(?=\d)/i, '');

// The service's description: a short first paragraph is the line under the
// name, and the rest is About; a long one, or one paragraph alone that is
// long, is all About. ABOUT_LINE is how long the line may be.
export const ABOUT_LINE = 160;

export function splitAbout(about = '') {
  const paras = about.split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean);
  if (paras.length > 1 && paras[0].length <= ABOUT_LINE && !/https:\/\//.test(paras[0])) return { line: paras[0], about: paras.slice(1) };
  if (paras.length === 1 && paras[0].length <= ABOUT_LINE && !/https:\/\//.test(paras[0])) return { line: paras[0], about: [] };
  return { line: '', about: paras };
}

// An address in a description: https:// up to a space, a quote or a
// bracket, its last full stop or comma left out.
const ADDRESS = /https:\/\/[^\s<>"'()[\]]+/g;

// linkParts cuts a paragraph into text and https:// addresses, in order:
// [{text}, {url}, …].
export function linkParts(text) {
  const out = [];
  let at = 0;
  for (const m of text.matchAll(ADDRESS)) {
    const url = m[0].replace(/[.,;:!?]+$/, '');
    if (m.index > at) out.push({ text: text.slice(at, m.index) });
    out.push({ url });
    at = m.index + url.length;
  }
  if (at < text.length) out.push({ text: text.slice(at) });
  return out;
}

// The one notice a model's Overview shows, the first that holds: its file
// gone, an update, its version gone from the service, no service known for
// it. Each says one thing, its buttons the rest; tip is the chosen
// button's tooltip. An unidentified one says whether it was looked up, as
// that decides which of its buttons is the likely one. null for none.
export function noticeOf(m, { queued = false, identifying = false } = {}) {
  const service = serviceName(m.source) ?? 'Its service';
  if (m.offloaded) return { kind: 'offloaded', state: '', lead: 'Offloaded', rest: `Its file went to the Recycle Bin. Bring back downloads it again from ${serviceName(m.source) ?? 'its source'}.` };
  if (m.state === 'missing') return { kind: 'missing', state: 'needs-you', lead: 'Its file is missing' };
  if (m.update?.state === 'update') {
    const name = versionWord(m.update.name);
    const mine = versionWord(m.version);
    if (queued) return { kind: 'queued', state: 'working', lead: `${name ? `Version ${name}` : 'The newer file'} is in the queue` };
    return { kind: 'update', state: 'new', lead: name ? `Version ${name} is out` : 'A newer file is out', name, tip: mine ? `Your ${mine} file stays until you remove it` : 'This file stays until you remove it' };
  }
  if (m.update?.state === 'gone') return { kind: 'gone', state: 'needs-you', lead: `${service} no longer lists this version.` };
  // Linked manually needs nothing: Details' From says so.
  if (m.status === 'unidentified' && !m.linked) {
    const lookedUp = !m.unchecked;
    if (identifying) return { kind: 'unidentified', state: 'working', lead: 'Looking it up on Civitai and Hugging Face…', lookedUp };
    return { kind: 'unidentified', state: 'needs-you', lead: lookedUp ? 'Not found on Civitai or Hugging Face' : 'Not looked up yet', lookedUp };
  }
  return null;
}

// What a file beside a model is, for the Files tab: a short noun, and who
// it is for in its tooltip.
const BESIDE = {
  record: ['Record', 'Its name, version, pictures and your note'],
  picture: ['Preview picture', 'For ComfyUI and Forge'],
  triggers: ['Trigger words', 'For A1111 and Forge'],
  'civitai-info': ['Civitai info', 'Its name, version and pictures from Civitai'],
  a1111: ['A1111 details', 'For A1111 and Forge'],
  'lora-manager': ['LoRA Manager details', 'For LoRA Manager'],
  'stability-matrix': ['Stability Matrix details', 'For Stability Matrix'],
};
export function besideWhat(f) {
  if (f.role === 'record' && f.elsewhere) return { what: 'Record, in the records folder', tip: BESIDE.record[1] };
  const [what = '', tip = ''] = BESIDE[f.role] ?? [];
  return { what, tip };
}

// checkedWords is the Files tab's tag on the model's file: how it is known
// to be the file its source lists, "Matches Civitai". '' for none.
export function checkedWords(m) {
  if (m.state === 'missing') return '';
  if (m.identity && serviceName(m.source)) return `Matches ${serviceName(m.source)}`;
  return '';
}

// versionName names another version in the library on Versions and Files:
// "Version 2.0", its own name before it only where that isn't this model's.
export function versionName(x, m) {
  const v = versionWord(x.version);
  if (!v) return x.name;
  return x.name === m.name ? `Version ${v}` : `${x.name} ${v}`;
}

// headerFacts sums a header up as label and value facts: Format
// safetensors, Tensors 1,104, Parameters 57 M, Precision fp16 (a mixed
// file's types whole, a GGUF's quantisation); one not known is left out.
export function headerFacts(hd) {
  const sum = hd.summary ?? {};
  const tensors = hd.tensors || sum.tensors;
  const p = sum.parameters;
  const params = !p ? '' : p >= 1e9 ? `${count(Math.round(p / 1e8) / 10)} B` : p >= 1e6 ? `${count(Math.round(p / 1e6))} M` : count(p);
  const precision = sum.quant || [sum.precision, ...(sum.mixed ?? [])].filter(Boolean).join(' + ');
  return [['Format', hd.format], ['Tensors', tensors ? count(tensors) : ''], ['Parameters', params], ['Precision', precision]]
    .filter(([, value]) => value).map(([label, value]) => ({ label, value }));
}

const KIND_FROM = { service: 'its service says so', folder: 'its folder says so', name: 'its file’s name says so', person: 'you chose it' };

// readWords says why the kind was read so: "Read as a LoRA for SDXL: its
// header has kohya LoRA metadata."
export function readWords(m, hd, kindLabel) {
  const what = `${aOrAn(kindLabel)}${m.base ? ` for ${m.base}` : ''}`;
  if (m.kindFrom === 'header' && hd?.reason) return `Read as ${what}: ${hd.reason.charAt(0).toLowerCase()}${hd.reason.slice(1)}`;
  return `Read as ${what}: ${KIND_FROM[m.kindFrom] ?? 'nothing else says otherwise'}.`;
}

// codeWords says a file can run code when it is loaded: a pickle, or a file
// only named as one, whose header reads as another format or couldn't be
// read (the name gives the mark; hd is then the mark alone). '' for a file
// with no mark.
export function codeWords(hd) {
  if (!hd?.canRunCode) return '';
  if (hd.format === 'pickle') return 'A pickle file: it can run code when it is loaded.';
  return 'It is named as a pickle file: a tool that goes by its name may load it as one, and a pickle file can run code when it is loaded.';
}

// The tags a LoRA was trained on (Metadata's Training tags), as kohya
// counts them in its header's ss_tag_frequency, {dataset: {tag: count}}:
// summed across the datasets, most used first, TRAINING_TAGS at most, as
// many as the scan's summary keeps (classify's maxTags), so a LoRA lists
// as many whichever is read. It is outside text: read only while it is
// small enough to be kept whole (the header's values are kept cut at 2 KB),
// each count a number or one written as text, the work capped. Cut short
// or unreadable, the scan's summary of it stands in, which was read from
// the whole header.
export const TRAINING_TAGS = 16;
const TAGS_TEXT = 256 * 1024; // longer isn't read
const TAGS_WORK = 10000; // the datasets and tags read at most
const TAG_LONG = 256; // a tag's characters kept, as the summary keeps them

export function trainingTags(hd) {
  const freq = hd?.meta?.ss_tag_frequency;
  return (typeof freq === 'string' && tagCounts(freq)) || (hd?.summary?.tags ?? []).slice(0, TRAINING_TAGS).map((t) => ({ tag: String(t.tag), count: t.count }));
}

// tagCounts reads ss_tag_frequency's text: [{tag, count}], most used first,
// or null when it isn't such an object.
export function tagCounts(text) {
  if (text.length > TAGS_TEXT) return null;
  let sets;
  try {
    sets = JSON.parse(text);
  } catch {
    return null;
  }
  const isObject = (x) => x !== null && typeof x === 'object' && !Array.isArray(x);
  if (!isObject(sets)) return null;
  const counts = new Map();
  let work = 0;
  for (const set of Object.values(sets)) {
    if (!isObject(set)) continue;
    for (const k in set) {
      if (++work > TAGS_WORK) break;
      const v = set[k];
      const n = typeof v === 'string' && v.trim() ? Number(v) : v;
      const tag = k.trim().slice(0, TAG_LONG);
      if (typeof n !== 'number' || !(n > 0 && n < 2 ** 53) || !tag) continue;
      counts.set(tag, (counts.get(tag) ?? 0) + Math.round(n));
    }
    if (work > TAGS_WORK) break;
  }
  return [...counts].map(([tag, n]) => ({ tag, count: n }))
    .sort((a, b) => b.count - a.count || (a.tag < b.tag ? -1 : a.tag > b.tag ? 1 : 0))
    .slice(0, TRAINING_TAGS);
}

// The header's keys in groups (Metadata): kohya's training keys in the
// order a person reads them, then the model spec's; every other key folded.
// When none of the groups has a key, the rest show open. The training tags
// (trainingTags) come first, their own key not said again. A query keeps
// the keys whose key or value holds it, and the tags that do, ignoring
// case: a group left with none goes, and the rest's that hold it show.
const TRAINING = ['ss_base_model_version', 'ss_sd_model_name', 'ss_network_module', 'ss_network_dim', 'ss_network_alpha', 'ss_network_args',
  'ss_resolution', 'ss_num_train_images', 'ss_num_epochs', 'ss_max_train_steps', 'ss_learning_rate', 'ss_unet_lr', 'ss_text_encoder_lr',
  'ss_optimizer', 'ss_lr_scheduler', 'ss_mixed_precision', 'ss_clip_skip', 'ss_noise_offset', 'ss_seed', 'ss_output_name', 'ss_training_comment'];
const SPEC = ['modelspec.architecture', 'modelspec.title', 'modelspec.author', 'modelspec.description', 'modelspec.date', 'modelspec.resolution'];

export function metaGroups(hd, query = '') {
  const meta = hd?.meta ?? {};
  const keys = Object.keys(meta);
  const used = new Set();
  const take = (list) => list.filter((k) => k in meta).map((k) => (used.add(k), { key: k, value: meta[k] }));
  const training = take(TRAINING);
  const spec = take([...SPEC, ...keys.filter((k) => k.startsWith('modelspec.') && !SPEC.includes(k)).sort()]);
  // Each tag keeps its place in the list, which names it while a query
  // shows some.
  const tags = trainingTags(hd).map((t, at) => ({ ...t, at }));
  if (tags.length) used.add('ss_tag_frequency');
  const all = [
    { id: 'training', title: 'Training', items: training },
    { id: 'spec', title: 'Model spec', items: spec },
  ].filter((g) => g.items.length);
  const rest = keys.filter((k) => !used.has(k)).sort().map((k) => ({ key: k, value: meta[k] }));
  const q = query.trim().toLowerCase();
  const has = (...words) => !q || words.some((w) => String(w).toLowerCase().includes(q));
  const holds = (k) => has(k.key, k.value);
  return {
    tags: tags.filter((t) => has(t.tag)),
    groups: all.map((g) => ({ ...g, items: g.items.filter(holds) })).filter((g) => g.items.length),
    rest: rest.filter(holds),
    open: all.length === 0,
    any: tags.length + all.length + rest.length > 0,
    query: q,
  };
}

// copyText is what Copy all copies: the summary's facts, then every key
// and its value, one a line.
export function copyText(hd) {
  return [...headerFacts(hd).map((f) => `${f.label}: ${f.value}`), ...Object.keys(hd?.meta ?? {}).sort().map((k) => `${k}: ${hd.meta[k]}`)].join('\n');
}

// The Versions of a model, for the Details' list and the Versions tab: the
// newer version an update check found (not in the library), then the ones
// in the library, newest first, the one shown among them; those after it
// are older. Each {name, id, here, state: new|library|older}.
export function versionRows(m, versions) {
  const out = [];
  if (versions?.newer?.state === 'update' || m.update?.state === 'update') {
    const name = versionWord(versions?.newer?.name ?? m.update?.name ?? '');
    out.push({ name: name || 'Newer file', id: 0, here: false, state: 'new' });
  }
  const items = versions?.items ?? [];
  const at = items.findIndex((v) => v.id === m.id);
  items.forEach((v, i) => out.push({ name: versionWord(v.version) || v.name, id: v.id, here: v.id === m.id, state: at >= 0 && i > at ? 'older' : 'library', model: v }));
  // Only itself, with nothing newer: no versions to tell apart.
  if (out.length === 1 && out[0].here) return [];
  return out;
}

// addedWords is Details' Added: day, month and year, "2 Nov 2026".
export const addedWords = (date) => dateTime(date).split(',')[0];
