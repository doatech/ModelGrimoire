// Choose a folder (docs/design.md, "Downloads", Choose a folder; the
// ChooseFolder board): where a file that needs a folder goes, for a download
// (Downloads) or a row (the add box): a library folder, a kind and a
// subfolder side by side (each list A to Z, other and none last, the
// subfolders' ending with New folder…, which turns it into a field); the path
// they make; and a box that sends this kind and base there from now on. Where
// its header and its page disagree, the line says so once and the kind starts
// on the header's reading, the page's next in its list. The foot says the
// drive's free space.

import { h, setText } from '../core/dom.js';
import { bytes } from '../core/format.js';
import { iconButton } from './button.js';
import { openDialog } from './dialog.js';
import { field } from './field.js';
import { icon } from './icons.js';
import { select } from './select.js';
import { tickBox } from './switch.js';

// The lists read in alphabetical order, ignoring case.
const { compare } = new Intl.Collator('en', { sensitivity: 'accent' });

// kindWords is a kind's label as a plural in a sentence: "LoRAs",
// "checkpoints".
export function kindWords(label) {
  const [first] = label.split(' ');
  const word = first.length > 1 && first.slice(1) === first.slice(1).toLowerCase() ? label[0].toLowerCase() + label.slice(1) : label;
  return word.endsWith('s') ? word : `${word}s`;
}

// kindsInOrder is the kinds by the name shown, A to Z, other last.
export const kindsInOrder = (kinds) => [...kinds].sort((a, b) => (a.kind === 'other') - (b.kind === 'other') || compare(a.label || a.folder, b.label || b.folder));

// subfolders lists the folders inside a library folder's kind folder (from
// GET /api/tree), with the base model's name among them, A to Z, then ''
// (none).
export function subfolders(tree, root, kindFolder, base) {
  let at = (tree ?? []).find((r) => r.id === root)?.folders ?? [];
  for (const part of kindFolder.split('/').filter(Boolean)) at = at.find((f) => f.name === part)?.folders ?? [];
  return [...[...new Set([base, ...at.map((f) => f.name)].filter(Boolean))].sort(compare), ''];
}

// typedFolder is a typed folder as it is sent: without the spaces around
// it, its folders parted by "/" whichever slash was typed.
export const typedFolder = (text) => text.trim().replaceAll('\\', '/');

const RESERVED = /^(con|prn|aux|nul|conin\$|conout\$|(com|lpt)[0-9¹²³])$/i;

// folderRefusal is why a typed folder can't be made, '' when it can: the
// rules the server checks it by (internal/safepath), said while it is typed,
// and that a field left empty names no new folder. The server's answer is
// the one that counts; a rule added there is added here.
export function folderRefusal(path) {
  if (path === '') return 'Type the folder’s name, or choose one from the list.';
  if (path.startsWith('/') || /^.:/.test(path)) return 'Type a folder inside the library folder, not a full path.';
  for (const name of path.split('/')) {
    if (name === '') return 'A folder can’t start or end with “/”, or hold “//”.';
    if (name === '.' || name === '..') return 'A folder can’t be named “.” or “..”.';
    if (name.length > 255) return 'A name can be 255 characters at most.';
    if (/[<>:"\\|?*\u0000-\u001f]/.test(name)) return 'A name can’t hold < > : " \\ | ? * or a control character.';
    if (/[. ]$/.test(name)) return 'A name can’t end with a dot or a space.';
    if (RESERVED.test(name.split('.')[0].trimEnd())) return `“${name}” is a name Windows keeps for itself.`;
  }
  return '';
}

// destOf is the folder the choices make, with forward slashes.
export const destOf = (root, kindFolder, sub) => ({ root, path: [kindFolder, sub].filter(Boolean).join('/') });

// pathOf is where the folder is, as File Explorer writes it.
export function pathOf(root, dest) {
  if (!root?.path) return [root?.label, ...dest.path.split('/')].filter(Boolean).join(' / ');
  const sep = root.path.includes('\\') ? '\\' : '/';
  return [root.path.replace(/[\\/]$/, ''), ...dest.path.split('/').filter(Boolean)].join(sep);
}

// readingOf is d's two readings where its header and its page disagree on
// its kind, else null.
const readingOf = (d) => (d.reading?.disagrees && d.reading.header && d.reading.service && d.reading.header !== d.reading.service ? d.reading : null);

// waitWords is the dialog's line: why it waits, its size and its site.
// Where the header and the page disagree it says how, once: "Its file says
// LoRA; its Civitai page says Checkpoint." label(kind) names a kind.
export function waitWords(d, { label = (k) => k, siteName = '' } = {}) {
  const r = readingOf(d);
  const why = r ? `Its file says ${label(r.header)}; its ${siteName || 'site’s'} page says ${label(r.service)}.`
    : d.reading?.disagrees ? 'Its file and its page disagree about what it is, so it is waiting.' : 'It has no folder to go to yet, so it is waiting.';
  const what = [d.size > 0 ? bytes(d.size) : '', d.host ? `from ${d.host}` : ''].filter(Boolean).join(' ');
  return what ? `${why} ${what}.` : why;
}

// chooseFolder asks where d goes (d: {title, file, size, host, kind, base,
// reading}); ctx is {roots, tree, kinds, space, siteName, returnTo}. It
// answers {dest, kind, remember: {kind, base, folder} | null}, or null when
// the person cancels.
export function chooseFolder(d, { roots = [], tree = [], kinds = [], space = [], siteName = '', returnTo } = {}) {
  return new Promise((resolve) => {
    const kindOf = (k) => kinds.find((x) => x.kind === k);
    const label = (k) => kindOf(k)?.label || k;
    const r = readingOf(d);
    // The header's reading first, the page's next, then the rest A to Z.
    const ordered = r ? [r.header, r.service].map((k) => kindOf(k) ?? { kind: k, label: k, folder: '' }).concat(kindsInOrder(kinds).filter((k) => k.kind !== r.header && k.kind !== r.service))
      : kindsInOrder(kinds);
    let kind = r?.header || d.kind || ordered[0]?.kind || '';
    let root = (roots.find((x) => x.main) ?? roots[0])?.id ?? '';
    let sub = d.base ?? '';
    let typing = false;

    const parts = [];
    const driveOf = (id) => space.find((x) => x.root === id)?.drive ?? '';
    const rootSel = select({ label: 'Library folder', value: root, options: [...roots].sort((a, b) => compare(a.label, b.label)).map((x) => ({ value: x.id, label: x.label, end: driveOf(x.id) })),
      onchange: (v) => {
        root = v;
        draw();
      } });
    const kindSel = select({ label: 'Kind', value: kind, options: ordered.map((k) => ({ value: k.kind, label: k.label || k.folder, end: k.folder })),
      onchange: (v) => {
        kind = v;
        sub = d.base ?? '';
        draw();
      } });
    // The subfolder's list follows the library folder and the kind: it is
    // made again as they change, in its place.
    const subSlot = h('div', { class: 'choose-sub' });
    const typed = field({ label: 'New folder', placeholder: 'New folder', mono: true, check: (t) => folderRefusal(typedFolder(t)) });
    typed.input.maxLength = 1024;
    // A refused name is said under the field as it is typed (docs/spec.md,
    // "Choose a folder"), not only once the field is left; Enter, the
    // dialog's action, says it too, an empty field's included.
    typed.input.addEventListener('input', () => {
      typed.say(typed.value.trim() ? folderRefusal(typedFolder(typed.value)) : '');
      draw();
    });
    typed.input.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && !ev.isComposing) typed.validate();
    });
    function toList() {
      typing = false;
      delete subSlot.dataset.key;
      draw();
      subSlot.querySelector('.select')?.focus();
    }
    // Esc in the field goes back to the list, not out of the dialog.
    typed.input.addEventListener('keydown', (ev) => {
      if (ev.key !== 'Escape' || ev.defaultPrevented) return;
      ev.preventDefault();
      ev.stopPropagation();
      toList();
    });
    const back = iconButton('arrowLeft', 'Choose from the list', { small: true, class: 'choose-back', onclick: toList });
    const typedRow = h('div', { class: 'choose-typed' }, typed.el, back);
    const subNow = () => (typing ? typedFolder(typed.value) : sub);
    function drawSub() {
      if (typing) {
        if (!subSlot.contains(typedRow)) subSlot.replaceChildren(typedRow);
        delete subSlot.dataset.key;
        return;
      }
      const names = subfolders(tree, root, kindOf(kind)?.folder ?? '', d.base);
      if (!names.includes(sub)) sub = '';
      const key = JSON.stringify([names, sub]);
      if (subSlot.dataset.key === key && subSlot.querySelector('.select')) return;
      subSlot.dataset.key = key;
      const had = subSlot.contains(document.activeElement);
      const NEW = '\u0000new';
      const sel = select({ label: 'Subfolder', value: sub, options: [...names.map((n) => ({ value: n, label: n || 'none' })), { value: NEW, label: 'New folder…' }],
        onchange: (v) => {
          if (v === NEW) {
            typing = true;
            draw();
            typed.input.focus();
            return;
          }
          sub = v;
          draw();
        } });
      subSlot.replaceChildren(sel.el);
      if (had) sel.el.focus();
    }

    const labelled = (words, el) => h('div', { class: 'choose-field' }, h('span', { class: 'field-label', 'aria-hidden': 'true' }, words), el);
    const pathEl = h('span', { class: 'choose-path-words selectable' });
    const remember = tickBox({ words: 'Remember this folder', checked: true });
    const rememberWords = h('span', { class: 'choose-remember-words' });
    remember.el.querySelector('.choice-words')?.replaceChildren(rememberWords);
    parts.push(
      h('div', { class: 'choose-selects' }, labelled('Library folder', rootSel.el), labelled('Kind', kindSel.el), labelled('Subfolder', subSlot)),
      h('div', { class: 'choose-path' }, icon('folder'), pathEl),
      h('div', { class: 'choose-remember' }, remember.el));

    let dlg = null;
    function draw() {
      drawSub();
      const dest = destOf(root, kindOf(kind)?.folder ?? '', subNow());
      setText(pathEl, pathOf(roots.find((x) => x.id === root), dest));
      setText(rememberWords, `Remember this folder for ${[d.base, kindWords(kindOf(kind)?.label ?? kind)].filter(Boolean).join(' ')}`);
      const free = space.find((x) => x.root === root);
      dlg?.setSummary(free && typeof free.free === 'number' ? `${bytes(free.free)} free${free.drive ? ` on ${free.drive}` : ''}` : '');
      const refusal = typing ? folderRefusal(subNow()) : '';
      dlg?.setAction('Use this folder', refusal !== '' || !root, refusal);
    }

    let chose = null;
    dlg = openDialog({
      title: `Where should ${d.title || d.file} go?`,
      line: waitWords(d, { label, siteName }),
      width: 'form',
      body: [h('div', { class: 'choose' }, parts)],
      action: { label: 'Use this folder', run: () => {
        if (typing && !typed.validate()) return false;
        const dest = destOf(root, kindOf(kind)?.folder ?? '', subNow());
        chose = { dest, kind, remember: remember.input.checked ? { kind, base: d.base ?? '', folder: dest } : null };
      } },
      returnTo,
      onClose: () => resolve(chose),
    });
    draw();
  });
}
