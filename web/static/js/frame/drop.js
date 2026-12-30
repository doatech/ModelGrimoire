// Paste and drop on the window (docs/design.md, "The add box" and
// "Interaction", Paste and drop; docs/frontend.md, "Paste and drop on the
// window"): a paste anywhere but in a field, with no dialog open, is the add
// box's. Files or links dragged over the window give the panel the drop
// look, and a chip at the pointer says what the drop opens or why it can't;
// the drop opens the add box with links or a .txt of them, its Workflow tab
// with a picture or a workflow's .json, or Restore with an export. The
// drag's types are all the page reads before the drop; the browser gives no
// more.

import { h, setText } from '../core/dom.js';
import { inField } from './keys.js';

// watchPaste(open, {stageOpen}) calls open(text) for a paste outside a field;
// it answers a function that stops.
export function watchPaste(open, { stageOpen = () => false, doc = document } = {}) {
  const onPaste = (ev) => {
    if (ev.defaultPrevented || inField(ev.target) || inField(doc.activeElement) || stageOpen()) return;
    const text = ev.clipboardData?.getData('text/plain') ?? '';
    if (!text.trim()) return;
    ev.preventDefault();
    open(text);
  };
  doc.addEventListener('paste', onPaste);
  return () => doc.removeEventListener('paste', onPaste);
}

const OURS = 'application/x-modelgrimoire-models'; // rows dragged in the page
const PICTURE = /\.(png|jpe?g|webp)$/i;
const JSON_FILE = /\.json$/i;
const TEXT = /\.txt$/i;
const EXPORT = /^\s*\{\s*"format"\s*:\s*"model-grimoire-library"/;

// isExport tells an export from a workflow by its first bytes.
export const isExport = (text) => EXPORT.test(String(text).slice(0, 200));

// dropKind says what a drag carries, from its types, and once dropped from
// its files' names: 'links', 'workflow' (a picture or a .json, which may be
// an export), 'refused', 'unknown' (files of no type yet: a .json or .txt
// from Explorer may come so) or null (not from outside: the page's own).
export function dropKind(dt, files = null, { fromPage = false } = {}) {
  const types = [...(dt?.types ?? [])];
  if (types.includes(OURS) || fromPage) return null;
  if (files) {
    if (files.some((f) => TEXT.test(f.name) || f.type === 'text/plain')) return 'links';
    if (files.some((f) => PICTURE.test(f.name) || JSON_FILE.test(f.name) || f.type.startsWith('image/') || f.type === 'application/json')) return 'workflow';
    if (files.length) return 'refused';
    return types.includes('text/uri-list') || types.includes('text/plain') ? 'links' : null;
  }
  if (types.includes('Files')) {
    const kinds = [...(dt.items ?? [])].map((i) => i.type);
    if (kinds.some((t) => t === 'text/plain')) return 'links';
    if (kinds.some((t) => t.startsWith('image/') || t === 'application/json')) return 'workflow';
    return kinds.some((t) => t === '') ? 'unknown' : 'refused';
  }
  if (types.includes('text/uri-list') || types.includes('text/plain')) return 'links';
  return null;
}

// What the chip says a drop opens.
export const DROP_WORDS = {
  links: 'Open the links',
  workflow: 'Read the workflow',
  unknown: 'Drop it to open it',
  refused: 'Not a picture, a workflow or links',
};

// watchDrops(target, {open, refuse}) makes the window a drop target, target
// (the panel) taking the look. open(kind, {text, files, file}) takes a drop:
// 'links' with text or .txt files, 'workflow' or 'export' with the file.
// refuse(words) says why one can't be taken. It answers a function that
// stops.
export function watchDrops(target, { open, refuse, doc = document, win = window }) {
  const chip = h('div', { class: 'drop-chip', 'aria-hidden': 'true', hidden: true });
  doc.body.append(chip);
  // A drag that started in the page (words selected on a model's page) is
  // the page's: its types alone can't say so.
  let fromPage = false;
  const started = () => (fromPage = true);
  const ended = () => {
    fromPage = false;
    leave();
  };
  let over = false;
  function leave() {
    over = false;
    target.classList.remove('is-drop-target');
    chip.hidden = true;
  }
  const onOver = (ev) => {
    const kind = dropKind(ev.dataTransfer, null, { fromPage });
    if (!kind) return;
    // Text dragged over a field is the field's.
    if (kind === 'links' && !ev.dataTransfer.types.includes('Files') && inField(ev.target)) return leave();
    ev.preventDefault();
    over = true;
    const refused = kind === 'refused';
    ev.dataTransfer.dropEffect = refused ? 'none' : 'copy';
    target.classList.toggle('is-drop-target', !refused);
    setText(chip, DROP_WORDS[kind]);
    chip.classList.toggle('is-refused', refused);
    chip.hidden = false;
    chip.style.transform = `translate(${Math.round(ev.clientX + 14)}px, ${Math.round(ev.clientY + 18)}px)`;
  };
  const onLeave = (ev) => {
    if (over && (!ev.relatedTarget || !doc.documentElement.contains(ev.relatedTarget))) leave();
  };
  const onDrop = async (ev) => {
    const files = [...(ev.dataTransfer?.files ?? [])];
    const kind = dropKind(ev.dataTransfer, files, { fromPage });
    fromPage = false; // a drop ends a drag, wherever it started
    leave();
    if (!kind) return;
    // Text dropped on a field is the field's: the drop isn't cancelled, or
    // the field never takes it.
    if (!files.length && inField(ev.target)) return;
    ev.preventDefault();
    if (kind === 'refused') return refuse('Model Grimoire can’t open this file. Drop links, a text file of links, a picture or a workflow.');
    if (kind === 'links') {
      const txt = files.filter((f) => TEXT.test(f.name) || f.type === 'text/plain');
      return open('links', { files: txt, text: files.length ? '' : ev.dataTransfer.getData('text/uri-list') || ev.dataTransfer.getData('text/plain') });
    }
    const file = files.find((f) => PICTURE.test(f.name) || JSON_FILE.test(f.name) || f.type.startsWith('image/') || f.type === 'application/json');
    if (JSON_FILE.test(file.name) || file.type === 'application/json') {
      if (isExport(await file.slice(0, 200).text())) return open('export', { file });
    }
    return open('workflow', { file });
  };
  doc.addEventListener('dragstart', started, true);
  doc.addEventListener('dragend', ended, true);
  win.addEventListener('dragover', onOver);
  win.addEventListener('dragleave', onLeave);
  win.addEventListener('drop', onDrop);
  return () => {
    doc.removeEventListener('dragstart', started, true);
    doc.removeEventListener('dragend', ended, true);
    win.removeEventListener('dragover', onOver);
    win.removeEventListener('dragleave', onLeave);
    win.removeEventListener('drop', onDrop);
    chip.remove();
  };
}
