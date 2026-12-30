// What the add box says (docs/design.md, "The add box"; docs/conventions.md,
// "Text people read"): a looked-up link in a line or three, a row's state,
// the foot, and the Workflow tab's rows, all from the answers, with no
// elements.

import { bytes, count, counted, link, precisionWord, serviceName } from '../../core/format.js';
import { filesOf, firstFile, isWeights, refusalOf, sizeOf, stateOf } from './addlist.js';

// svcOf is a row's service: its answer's, the link's, else its host's, for
// a link of a service's own host it can't read.
export function svcOf(e) {
  const s = (e.res?.source ?? e.service ?? '').toLowerCase();
  if (s) return s;
  const host = hostOf(e.url);
  if (/(^|\.)civitai\.(com|red)$/.test(host)) return 'civitai';
  if (/(^|\.)(huggingface\.co|hf\.co)$/.test(host)) return 'huggingface';
  if (/(^|\.)modelscope\.(cn|ai)$/.test(host)) return 'modelscope';
  return '';
}

// hostOf is a link's host without www., "civitai.com".
export function hostOf(url) {
  try {
    return new URL(url).host.replace(/^www\./, '').toLowerCase();
  } catch {
    return String(url).replace(/^[a-z]+:\/\//i, '').split(/[/?#]/)[0].replace(/^www\./, '').toLowerCase();
  }
}

// whereFrom is where a link leads, as its line says it: "civitai.com/models/139562".
export const whereFrom = (url) => link(url).replace(/^www\./, '');

// kindLabel is a kind as people read it ("LoRA"), from the layout's labels.
export const kindLabel = (kinds, k) => kinds.find((x) => x.kind === k)?.label ?? (k ? k[0].toUpperCase() + k.slice(1) : '');

// titleOf is a row's name: the model's, once looked up; the file's, when a
// link to a file was refused; else its link.
export function titleOf(e) {
  if (e.res && e.state === 'done') return e.res.title || firstFile(e)?.name || whereFrom(e.url);
  const file = e.state === 'failed' && !serviceName(svcOf(e)) ? e.url.match(/\/([^/?#]+\.[a-z0-9]{2,12})(?:[?#].*)?$/i)?.[1] : null;
  return file ?? whereFrom(e.url);
}

// whatItIs says what a looked-up link is, in the Link tab's first line:
// "Checkpoint for SDXL, by SG_161222". A repo of several models with none
// ticked yet is only its author's: its first file says nothing of the rest.
export function whatItIs(e, kinds = []) {
  const f = firstFile(e);
  if (!f) return '';
  if (e.choices.mode === 'pick' && !e.ticked.size) return e.res.about?.author ? `By ${e.res.about.author}` : '';
  const kind = kindLabel(kinds, e.kind || f.kind);
  const base = f.base || e.res.about?.base || '';
  const author = e.res.about?.author || '';
  return `${kind || 'A model'}${base ? ` for ${base}` : ''}${author ? `, by ${author}` : ''}`;
}

// rowLine is a ready row's line, as facts (ui/rows.js's facts):
// "Checkpoint for SDXL", and the host only for a link to a file, where it
// says where the file comes from: a service's name says it already.
export function rowLine(e, kinds = []) {
  const f = firstFile(e);
  const kind = kindLabel(kinds, e.kind || f?.kind);
  const base = f?.base || e.res?.about?.base || '';
  return [kind && base ? `${kind} for ${base}` : kind || base, serviceName(svcOf(e)) ? '' : hostOf(e.url)].filter(Boolean);
}

// pathWords is a folder as the add box says it, "checkpoints / SDXL", its
// library folder first when there are several ("ComfyUI › loras / SDXL").
export function pathWords(folder, roots = []) {
  if (!folder) return '';
  const root = roots.find((r) => r.id === folder.root);
  const path = folder.path.split('/').filter(Boolean).join(' / ');
  if (!path) return root?.label ?? '';
  return roots.length > 1 && root ? `${root.label} › ${path}` : path;
}

// freeWords is the drive's free space where a folder is: "412 GB free on D:".
export function freeWords(space = [], root = '') {
  const s = space.find((x) => x.root === root);
  if (!s || typeof s.free !== 'number') return '';
  return s.drive ? `${bytes(s.free)} free on ${s.drive}` : `${bytes(s.free)} free`;
}

// variantWords is a variant as the file select shows it: "fp16 pruned". The
// variant is the server's key, its parts joined by a middle dot; its format
// is the file's to say, and "full", Civitai's default size, says nothing.
const variantWords = (v) => v.split(' \u00b7 ').filter((p) => !['safetensors', 'pickle', 'gguf', 'diffusers', 'onnx', 'full'].includes(p)).join(' ');

// precisionOf is an option's model file's precision ("bf16", "int8+"), as
// its header said: '' when it wasn't read, never a guess.
function precisionOf(e, o) {
  const f = e.res.files[o.files.find((i) => isWeights(e.res.files[i])) ?? o.files[0]];
  return f?.precision ? precisionWord([f.precision, ...(f.mixed ?? [])].join(' + ')) : '';
}

const sizeWords = (e, idx) => {
  let n = 0;
  for (const i of idx) {
    if (e.res.files[i].size < 0) return '';
    n += e.res.files[i].size;
  }
  return bytes(n);
};

// optionWords is an option of the file select: its variant ("fp16 pruned"),
// else its precision, else its file's name, and its size apart. The
// version is the title's to say.
function optionWords(e, o) {
  const files = e.res.files;
  const f = files[o.files.find((i) => isWeights(files[i])) ?? o.files[0]];
  const name = (o.variant && variantWords(o.variant)) || precisionOf(e, o) || (f.dir ? `${f.dir}/` : '') + f.name;
  return { name, size: sizeWords(e, o.files) };
}

// pickWords is what a repo of several models' pill says: "Choose models"
// until one is ticked, then how many of them are ("2 of 6").
export function pickWords(e) {
  const n = e.ticked.size;
  return n ? `${count(n)} of ${count(e.choices.options.length)}` : 'Choose models';
}

// rowSize is the size of a row's files, in its own column: '' until it
// has files, or when one won't say.
export function rowSize(e) {
  if (!e.res || !filesOf(e).length) return '';
  const n = sizeOf(e);
  return n < 0 ? '' : bytes(n);
}

// fileOptions are the file select's choices: each variant with its size at
// the right, and a tag for the one remembered ("Last used") or a pickle
// beside a safetensors file ("Pickle", the needs-you shape: it can run code).
export function fileOptions(e) {
  return e.choices.options.map((o) => {
    const w = optionWords(e, o);
    const files = e.res.files;
    const f = files[o.files.find((i) => isWeights(files[i])) ?? o.files[0]];
    const tag = o.variant && o.variant === e.res.variant ? { words: 'Last used' }
      : f.pickle && e.choices.options.some((x) => x !== o && !files[x.files[0]].pickle) ? { words: 'Pickle', state: 'needs-you' } : undefined;
    return { value: o.id, label: w.name, end: w.size, tag };
  });
}

// pickOptions are a repo's model files to tick, and its config files and
// readme as one more, their names in its tooltip (tip).
export function pickOptions(e) {
  const files = e.res.files;
  const named = (f) => (f.dir ? `${f.dir}/${f.name}` : f.name);
  const out = e.choices.options.map((o) => ({ id: o.id, label: named(files[o.files[0]]) + (o.files.length > 1 ? ` and ${counted(o.files.length - 1, 'part')}` : ''), end: sizeWords(e, o.files), on: e.ticked.has(o.id) }));
  const x = e.choices.extras;
  if (x.length) out.push({ id: 'extras', label: `Config files and readme (${count(x.length)})`, tip: x.map((i) => named(files[i])).join(', '), end: sizeWords(e, x), on: e.extras });
  return out;
}

// folderOptions are the folder select's choices: the ranked folders, each
// with its first reason at the right.
export function folderOptions(e, roots = []) {
  const f = firstFile(e);
  const out = (f?.folders ?? []).map((p) => ({ value: folderKey(p.folder), label: pathWords(p.folder, roots), end: p.reasons?.[0] ?? '', folder: p.folder }));
  // A folder chosen elsewhere (Another…) is listed too, so it shows.
  if (e.dest && !out.some((o) => o.value === folderKey(e.dest))) out.unshift({ value: folderKey(e.dest), label: pathWords(e.dest, roots), end: '', folder: e.dest });
  return out;
}

export const folderKey = (f) => (f ? `${f.root}/${f.path}` : '');

// readingsOf are the two readings of a file whose header and page disagree,
// each with the folder it would go to: its first ranked folder for that
// kind, else the kind's folder in the main library folder.
export function readingsOf(e, kinds = [], roots = []) {
  const f = firstFile(e);
  const r = f?.reading;
  if (!r?.disagrees || !r.header || !r.service || r.header === r.service) return [];
  const main = roots.find((x) => x.main);
  return [r.header, r.service].map((k) => {
    const at = kinds.find((x) => x.kind === k)?.folder ?? '';
    const ranked = (f.folders ?? []).find((p) => at && (p.folder.path === at || p.folder.path.startsWith(`${at}/`)));
    const folder = ranked?.folder ?? (main ? { root: main.id, path: at } : null);
    return { kind: k, folder };
  }).filter((x) => x.folder);
}

// questionOf is what a row that needs the person asks.
export function questionOf(e, kinds = []) {
  const f = firstFile(e);
  const r = f?.reading ?? {};
  if (r.disagrees && r.header && r.service && r.header !== r.service) {
    return `Its file says ${kindLabel(kinds, r.header)}, its page says ${kindLabel(kinds, r.service)}. Where should it go?`;
  }
  return `${r.reason ? `${r.reason.replace(/\.$/, '')}. ` : ''}Where should it go?`;
}

// The services' waits and refusals as a row says them.
const serviceWords = (e) => serviceName(svcOf(e)) ?? hostOf(e.url);

// waitOf is how long the row's service asked it to wait, "0:42", while it
// is looked up; '' when it didn't.
export function waitOf(e, hosts = [], now = Date.now()) {
  if (e.state !== 'looking') return '';
  const svc = svcOf(e);
  for (const x of hosts) {
    if (!svc || x.host !== svc) continue;
    const s = Math.ceil((new Date(x.waitUntil ?? 0).getTime() - now) / 1000);
    if (s > 0) return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  }
  return '';
}

// Refusals that may pass by themselves offer Try again; those a key or a
// token in Settings › Accounts lets through, Open Accounts; the rest, where
// the service's page helps, Open its page.
const MAY_PASS = new Set(['busy', 'unreachable', 'service_error', 'service_timeout', 'internal', 'expired']);
const ACCOUNTS = /Settings › Accounts/;

// refusal is a row's refusal: its link's, queueing it's, or a file's.
export const refusal = (e) => (e.state === 'failed' ? e.error : e.failed ?? refusalOf(e));

// lookingWords says what a look-up does now: the service's file list, its
// page, or the file itself.
function lookingWords(e) {
  const svc = svcOf(e);
  const step = svc === 'huggingface' || svc === 'modelscope' ? 'Reading its file list' : svc === 'civitai' ? 'Reading its page' : 'Checking the file';
  return [`Looking up ${whereFrom(e.url)}`, step];
}

// stateWords is what a row shows of where it is: {shape, line, action
// (again, accounts, page, show, downloads)}. A ready row has no shape: it is
// the calm default, and the others stand out. A line is a sentence, or facts
// where it says more than one thing (ui/rows.js's facts).
export function stateWords(e, { kinds = [], roots = [], hosts = [], now = Date.now() } = {}) {
  const s = stateOf(e);
  switch (s) {
    case 'ready':
      return { shape: '', line: rowLine(e, kinds) };
    case 'needs':
      return { shape: 'needs-you', line: questionOf(e, kinds), ask: true };
    case 'pick':
      return { shape: 'needs-you', line: 'Choose the models to download' };
    case 'here': {
      const here = firstFile(e)?.here;
      const where = here?.folder ? { words: pathWords(here.folder, roots), icon: 'folder' } : '';
      return { shape: 'todo', line: ['In your library', where], dim: true, action: here?.folder ? 'show' : '' };
    }
    case 'queued': {
      const st = firstFile(e)?.queued?.state;
      const line = { downloading: 'Downloading now', paused: 'Paused in the queue', needs_you: 'Needs you in the queue' }[st] ?? 'In the queue';
      return { shape: 'todo', line, dim: true, action: 'downloads' };
    }
    case 'same':
      return { shape: 'todo', line: 'Listed above', dim: true };
    case 'failed':
    case 'refused': {
      const r = refusal(e);
      const action = MAY_PASS.has(r?.code) ? 'again' : ACCOUNTS.test(r?.message ?? '') ? 'accounts' : r?.link ? 'page' : '';
      // The server's sentence is said in other places too; in the add box
      // it is "here".
      return { shape: 'needs-you', line: r?.message?.replace(' in the add box', ' here') || 'It can’t be added.', action };
    }
    case 'looking': {
      const wait = waitOf(e, hosts, now);
      return wait ? { shape: 'waiting', line: [`${serviceWords(e)} asked us to wait`, `Trying again in ${wait}`], one: true }
        : { shape: 'working', line: lookingWords(e), one: true };
    }
    case 'queueing':
      return { shape: 'working', line: ['Adding it to the queue'], one: true };
    case 'waiting':
      return { shape: 'waiting', line: [whereFrom(e.url), 'Waiting'], one: true };
    default:
      // Held: the foot says once that they wait to be looked up.
      return { shape: 'waiting', line: [whereFrom(e.url)], one: true };
  }
}

// standsWords is the Link tab's third line, as facts: where a ready one
// stands, its size and what the drive has free. Not being in the library
// goes unsaid: a link that is says so in its state.
export function standsWords(e, { roots = [], space = [] } = {}) {
  const free = freeWords(space, e.dest?.root ?? roots.find((r) => r.main)?.id);
  const others = firstFile(e)?.folders?.[0]?.reasons?.find((x) => /is in this folder|version of this model/i.test(x));
  return [others ? 'Another version is in your library' : '', rowSize(e), free].filter(Boolean);
}

// footWords is what the Links foot says that Download N and the rows don't:
// {needs, facts}, how many rows need the person ("2 need you", said with
// the shape), then the space Download takes and what the drive has free
// ("6.8 GB", "412 GB free on D:"); while links wait to be looked up, only
// how many ("7 links to look up").
export function footWords(t, free = '') {
  if (t.held) return { needs: '', facts: [`${counted(t.held, 'link')} to look up`] };
  const n = t.needs + t.pick;
  const needs = n ? `${count(n)} ${n === 1 ? 'needs' : 'need'} you` : '';
  if (!t.ready) return { needs, facts: [] };
  return { needs, facts: [t.unknown ? `${bytes(t.bytes)} and ${count(t.unknown)} of unknown size` : bytes(t.bytes), free].filter(Boolean) };
}

// mainOf is the Links foot's main button, from the rows' totals: {words,
// act (look, download or leave), why}. Look them up while links wait to be;
// Download and how many it takes, never 0 (the same words while it takes
// them); with none to take but some that may come, Download held back,
// why in its tooltip; and with only rows nothing more can come of
// (failed, in your library, in the queue, listed above), as Download leaves
// them once it has taken what it could, Leave out …, which takes them out
// and puts the box away.
export function mainOf(t) {
  if (t.held) return { words: 'Look them up', act: 'look' };
  const n = t.ready + t.queueing;
  if (n) return { words: `Download ${count(n)}`, act: 'download' };
  if (t.needs + t.pick) return { words: 'Download', act: 'download', why: 'Answer the rows that need you first' };
  const left = t.failed + t.here + t.queued + t.same;
  if (t.looking + t.waiting || !left) return { words: 'Download', act: 'download', why: 'Nothing is ready to download yet' };
  if (left === t.failed) return { words: left === 1 ? 'Leave out the one that failed' : `Leave out the ${count(left)} that failed`, act: 'leave' };
  return { words: left === 1 ? 'Leave it out' : 'Leave them out', act: 'leave' };
}

// moreWords is the line under the field past the first 1,000 links.
export const moreWords = (n) => `Only the first ${count(n)} links are read. Add the rest once these are downloaded.`;

// ── The Workflow tab ──────────────────────────────────────────────────

const FROM = { workflow: 'ComfyUI workflow', prompt: 'ComfyUI prompt', parameters: 'A1111 parameters' };

// readWords is what was read, in a tag at the well's head: "ComfyUI
// workflow". The rows say how many models it needs.
export const readWords = (from) => FROM[from] ?? 'Workflow';

// needWhere is a model's place in its row, as facts, its state said by its
// dot: here, its folder after the folder's icon ("checkpoints / SDXL");
// missing, the host its link leads to after the link's icon
// ("civitai.com"), or "No link".
export function needWhere(x, { roots = [] } = {}) {
  if (x.here?.length) {
    const m = x.here[0];
    const folder = m.path.split('/').slice(0, -1).join('/');
    return [{ words: pathWords({ root: m.root, path: folder }, roots) || roots.find((r) => r.id === m.root)?.label || '', icon: 'folder' }];
  }
  if (x.state === 'link') {
    const host = { words: x.host || hostOf(x.url), icon: 'link' };
    // A file found online says how: its hash proves its bytes, its name doesn't.
    if (x.found?.by === 'hash') return [host, 'Found by its hash'];
    if (x.found?.by === 'name') return [host, 'Found by its name'];
    return [host];
  }
  return ['No link'];
}

// needsCounts is the Workflow tab's foot, of the nodes that are on: only
// what needs the person, "1 has no link" (said with the shape), or that the
// file names no models; the rows say the rest.
export function needsCounts(items) {
  const on = items.filter((x) => !x.off);
  if (!on.length) return { needs: '', words: 'No models in the file' };
  const n = on.filter((x) => x.state === 'missing').length;
  return { needs: n ? `${count(n)} ${n === 1 ? 'has' : 'have'} no link` : '', words: '' };
}

// cutMiddle cuts a name to n characters, whole ones (a code point each), an
// ellipsis in the middle; one that fits is whole.
export function cutMiddle(name, n) {
  const cs = [...name];
  if (!n || cs.length <= n) return name;
  const keep = Math.max(2, n - 1);
  const head = Math.ceil(keep / 2);
  return `${cs.slice(0, head).join('')}…${cs.slice(cs.length - (keep - head)).join('')}`;
}

// refusedFile says why a file was refused in the well: what it is, then the
// server's sentence.
export function refusedFile(err, name) {
  const msg = err?.message ?? 'The file couldn’t be read.';
  const large = err?.code === 'too_large' || /\b(nodes|subgraphs|deeper|MiB|MB)\b/.test(msg);
  return { title: large ? 'This file is too large' : 'No workflow in this file', words: msg.replace(/^The file/, name) };
}


// findWord is what a row says of what Find online found for it, when it
// found no file: pages are a button of their own.
export const findWord = (f) => (f.state === 'failed' ? 'Couldn’t be looked up' : 'Not found online');
