// Move and Delete (docs/design.md, "Library", Move, Delete and Delete for
// good), which the Library and a model's page share: each lists exactly
// what will change first and runs only on a clear yes. A dialog answers
// what the person chose; the place sends it.

import { ApiError } from '../core/api.js';
import { h, setText } from '../core/dom.js';
import { bytes, count, counted, middle } from '../core/format.js';
import { dialogRow, openDialog } from './dialog.js';
import { icon } from './icons.js';
import { facts } from './rows.js';
import { radio } from './switch.js';

// What a file beside a model is, in a sentence's words, by what follows the
// model's stem (".preview.png") or its role.
const ROLE_WORDS = { record: 'record', picture: 'preview', triggers: 'trigger words', 'civitai-info': 'Civitai info', a1111: 'A1111 file', 'lora-manager': 'LoRA Manager file', 'stability-matrix': 'Stability Matrix file' };

export function besideWord(name, file = '') {
  const lower = name.toLowerCase();
  if (file && lower === `${file.toLowerCase()}.json`) return 'record';
  if (/\.civitai\.info$/.test(lower)) return 'Civitai info';
  if (/\.metadata\.json$/.test(lower)) return 'LoRA Manager file';
  if (/\.(png|jpe?g|webp|gif|mp4|webm)$/.test(lower)) return 'preview';
  if (/\.txt$/.test(lower)) return 'trigger words';
  if (/\.json$/.test(lower)) return 'record';
  return name;
}

// andList joins words as a sentence does: "a", "a and b", "a, b and c".
export const andList = (words) => (words.length < 2 ? words.join('') : `${words.slice(0, -1).join(', ')} and ${words.at(-1)}`);

// withWords says what goes with a model: "with its preview and record".
export function withWords(names, file) {
  const words = [...new Set(names.map((n) => besideWord(n, file)))];
  return words.length ? `with its ${andList(words)}` : '';
}

// filesWords writes a model's files as Delete lists them: its file, then
// what goes with it ("paper_cutout_v12.safetensors, its preview and
// record"); a sharded set's first shard and how many more. A file named as
// the model is (name, as the row's title says it) isn't named again: "With
// its preview", or nothing.
export function filesWords(files, name = '') {
  const own = files.filter((f) => f.role === 'model' || f.role === 'shard');
  const rest = files.filter((f) => f.role !== 'model' && f.role !== 'shard');
  const same = own.length === 1 && name !== '' && own[0].name.replace(/\.[^.]+$/, '').toLowerCase() === name.toLowerCase();
  const head = own.length > 1 ? `${own[0].name} and ${counted(own.length - 1, 'more shard')}` : same ? '' : own[0]?.name ?? '';
  const words = [...new Set(rest.map((f) => (f.elsewhere ? 'record in the records folder' : ROLE_WORDS[f.role] ?? f.name)))];
  if (!words.length) return head;
  if (same) return `With its ${andList(words)}`;
  if (!head) return `Its ${andList(words)}`;
  return words.length === 1 ? `${head} and its ${words[0]}` : `${head}, its ${andList(words)}`;
}

// pathWords writes a folder as a preview names it ("ComfyUI
// portable/loras/SDXL": its library folder's label first where there are
// several, labels naming them) as people read it: "ComfyUI portable ›
// loras / SDXL".
export function pathWords(text, labels = []) {
  if (!text) return '–';
  const label = [...labels].sort((a, b) => b.length - a.length).find((l) => text === l || text.startsWith(`${l}/`));
  const spaced = (label ? text.slice(label.length + 1) : text).split('/').map((p) => p.trim()).filter(Boolean).join(' / ');
  if (!label) return spaced;
  return spaced ? `${label} › ${spaced}` : label;
}

// moveLine is a model's line under Move's "What happens", as facts (rows.js's
// facts): from and to, and what goes with it; or why it stays.
export function moveLine(m, labels = []) {
  if (m.stays) return [`Stays where it is: ${m.stays}`];
  return [`${pathWords(m.from, labels)} → ${pathWords(m.to, labels)}`, capital(withWords(m.beside ?? [], m.file)), capital(m.left ?? '')].filter(Boolean);
}

const capital = (s) => s.charAt(0).toUpperCase() + s.slice(1);

// windowsPath writes a folder in a library folder as File Explorer does,
// from the library folder's own path (Delete for good's rows).
export function windowsPath(folder, roots) {
  const root = roots.find((r) => r.id === folder.root);
  if (!root?.path) return folder.path;
  const sep = root.path.includes('\\') ? '\\' : '/';
  return folder.path ? `${root.path.replace(/[\\/]$/, '')}${sep}${folder.path.split('/').join(sep)}` : root.path;
}

// Move's foot says only what the rows don't: that files cross to another
// drive. A move on the same drive needs no word, and the rows count the
// models and say why one stays.
const HOW = { two: 'Each file is copied to the other drive, then removed.', both: 'Some files are copied to another drive.' };

// moveSummary is Move's foot: how the files go, or that none of several can.
export function moveSummary(pv) {
  if (!pv) return '';
  if (!pv.moves) return pv.stays > 1 ? 'None of them can move there.' : '';
  return HOW[pv.drives] ?? '';
}

// moveLabel is Move's button: "Move" for one model, "Move 3 models".
const moveLabel = (n) => (n === 1 ? 'Move' : `Move ${counted(n, 'model')}`);

// moveDialog asks where to move count models and shows what would happen
// there before anything moves (Move): the ranked folders, three at most,
// each with its reason, then Another folder… (Windows' folder dialog); under
// "What happens", a row for each model from the server's preview of the
// folder chosen. dest, when given, is chosen first (a drop on a folder), and
// listed first where it isn't ranked. preview(dest) answers the preview for
// {root, path} or {dialog: true}, or null when the folder dialog was
// cancelled; place(folder) words a folder; labels are the library folders'
// labels, which the preview's folders start with where there are several;
// thumbOf(id) is a model's 28 picture. It answers the dest to send (the
// preview's), or null; signal, aborted, closes it as Cancel does.
export function moveDialog({ title, count: n = 1, ranked = [], dest = null, preview, place, labels = [], thumbOf = () => null, returnTo, signal = null }) {
  return new Promise((resolve) => {
    let chosen = null; // the dest the preview shown is of: {root, path} or 'other'
    let pv = null;
    let asked = 0;
    let answer = null;
    const name = `move-${Math.random().toString(36).slice(2)}`;
    const key = (f) => `${f.root}/${f.path}`;
    const folders = ranked.slice(0, 3);
    if (dest && !folders.some((f) => key(f.folder) === key(dest))) folders.unshift({ folder: dest, reasons: ['Where you dropped them'] });
    const first = dest ? folders.find((f) => key(f.folder) === key(dest)) : folders[0];
    const label = moveLabel(n);
    // Another folder… reads as a choice still to make, not a folder's name
    // (the Move board), until the folder dialog names one.
    // Two elements, each with its own weight: a state never changes one.
    const otherWords = h('span', { class: 'move-choice-name move-choice-other' }, 'Another folder…');
    const pickedWords = h('span', { class: 'move-choice-name', hidden: true });
    const choices = [
      ...folders.map((f, i) => radio({ name, value: String(i), words: [icon('folder'), h('span', { class: 'move-choice-name' }, place(f.folder)), h('span', { class: 'move-choice-reason' }, (f.reasons ?? []).slice(0, 1).join(''))], onchange: () => choose(f.folder) })),
      radio({ name, value: 'other', words: [icon('folder'), otherWords, pickedWords, h('span', { class: 'move-choice-reason' })], onchange: () => choose('other') }),
    ];
    for (const c of choices) c.el.classList.add('move-choice');
    const what = h('div', { class: 'move-what', 'aria-live': 'polite' });
    const d = openDialog({
      title,
      width: 'list',
      body: [
        h('div', { class: 'dialog-label', id: `${name}-to` }, 'To'),
        h('div', { class: 'move-choices', role: 'radiogroup', 'aria-labelledby': `${name}-to` }, choices.map((c) => c.el)),
        h('div', { class: 'dialog-label' }, 'What happens'),
        what,
      ],
      summary: '',
      action: { label, disabled: true, why: 'Choose where they go first.', run: () => {
        if (!pv?.moves) return false;
        answer = pv.dest;
      } },
      onClose: () => resolve(answer),
      returnTo,
    });
    signal?.addEventListener('abort', () => d.close(), { once: true });
    const mark = () => {
      for (const c of choices) c.el.classList.toggle('is-chosen', c.input.checked);
    };
    const drawPreview = () => {
      mark();
      if (!pv) return;
      what.replaceChildren(...pv.models.map((m) => dialogRow({
        lead: thumbOf(m.id),
        name: m.name,
        line: facts(moveLine(m, labels)),
        end: bytes(m.size),
      })), ...(pv.more ? [h('p', { class: 'dialog-text' }, `And ${counted(pv.more, 'more model', 'more models')}.`)] : []));
      for (const [i, m] of pv.models.entries()) if (m.stays) what.children[i].classList.add('is-dimmed');
      d.setSummary(moveSummary(pv));
      d.setAction(pv.moves && n > 1 ? `Move ${counted(pv.moves, 'model')}` : label, !pv.moves, pv.moves ? '' : 'Nothing can move there.');
    };
    async function choose(dest) {
      const mine = ++asked;
      const was = chosen;
      const wasPv = pv;
      pv = null;
      d.setAction(label, true, 'Working out what moves…');
      d.setSummary('');
      what.replaceChildren(h('p', { class: 'dialog-text move-reading' }, dest === 'other' ? 'Choose the folder in the window that opened.' : 'Working out what moves…'));
      mark();
      let got;
      try {
        got = await preview(dest === 'other' ? { dialog: true } : dest);
      } catch (err) {
        if (mine !== asked) return;
        what.replaceChildren(h('p', { class: 'dialog-text selectable' }, err instanceof ApiError ? err.message : 'What would move couldn’t be worked out.'));
        d.setAction(label, true, 'Choose another folder.');
        return;
      }
      if (mine !== asked) return;
      if (!got) {
        // The folder dialog cancelled: back to what was chosen before.
        chosen = was;
        pv = wasPv;
        const back = was === null ? null : was === 'other' ? choices.at(-1) : choices[folders.findIndex((f) => f.folder === was)];
        for (const c of choices) c.input.checked = c === back;
        if (pv) drawPreview();
        else {
          mark();
          what.replaceChildren(h('p', { class: 'dialog-text move-reading' }, 'Choose where they go.'));
          d.setAction(label, true, 'Choose where they go first.');
        }
        return;
      }
      chosen = dest;
      pv = got;
      if (dest === 'other') {
        setText(pickedWords, got.place || '');
        pickedWords.hidden = !got.place;
        otherWords.hidden = Boolean(got.place);
      }
      drawPreview();
    }
    if (first) {
      choices[folders.indexOf(first)].input.checked = true;
      choose(first.folder);
    } else what.replaceChildren(h('p', { class: 'dialog-text move-reading' }, 'Choose where they go.'));
  });
}

// deleteWords are Delete's title, line, button and foot for a preview
// (Delete, Delete for good): only the models that go are counted; one the
// delete will leave says why in place of its files. name is the one
// model's, drive where its files are ("D:"), as the page knows them. A
// selection on both kinds of drive says which files go for good.
export function deleteWords(pv, { name = '', drive = '' } = {}) {
  const goes = pv.models.filter((m) => !m.stays).length;
  const forGood = pv.forGood > 0;
  const what = goes === 1 && pv.models.length === 1 && name ? name : counted(goes, 'model');
  const one = goes === 1;
  let line;
  if (forGood) {
    line = pv.forGood === pv.files
      ? `${drive ? `Drive ${drive}` : 'Their drive'} has no Recycle Bin, so ${one ? 'its' : 'these'} files can’t be brought back.`
      : `${counted(pv.forGood, 'file')} ${pv.forGood === 1 ? 'is' : 'are'} on a drive with no Recycle Bin and can’t be brought back; the rest go to the Recycle Bin.`;
  } else {
    line = `${one ? 'Its' : 'Their'} files go to the Recycle Bin${drive ? ` on ${drive}` : ''}, so you can get them back.`;
  }
  return {
    goes,
    forGood,
    title: goes === 0 ? 'None of these can be deleted now' : forGood ? `Delete ${what} for good?` : `Delete ${what}?`,
    line: goes ? line : '',
    action: forGood ? 'Delete for good' : one && what === name ? 'Delete' : `Delete ${counted(goes, 'model')}`,
    // One model's row has its size; several are summed.
    summary: goes > 1 ? `${bytes(pv.size)} in ${counted(pv.files, 'file')}` : '',
    tick: forGood ? `I understand ${pv.forGood === 1 ? 'this file is' : `these ${count(pv.forGood)} files are`} deleted for good` : '',
  };
}

// deleteDialog lists every file that goes, by model, its folder on a line
// of its own, with the total (the preview's), focus on Cancel; where some
// can't go to the Recycle Bin, the red edge, each folder as File Explorer
// writes it (from roots), cut in its middle, and a box to tick. nameOf(id)
// is a model's name where the page knows it (the preview names it by its
// file). It answers {forGood} or null.
export function deleteDialog(pv, { name = '', drive = '', place = () => '', roots = [], nameOf = () => '', thumbOf = () => null, returnTo } = {}) {
  const w = deleteWords(pv, { name, drive });
  return new Promise((resolve) => {
    let answer = null;
    const rows = pv.models.map((m) => {
      const size = m.files.reduce((s, f) => s + (f.size ?? 0), 0);
      const kept = m.files.filter((f) => f.keptBy);
      const named = nameOf(m.id) || m.name;
      const where = middle(w.forGood && roots.length ? windowsPath(m.folder, roots) : place(m.folder), 72);
      const row = dialogRow({ lead: thumbOf(m.id), name: named, line: m.stays ? `Stays: ${m.stays.replace(/\.$/, '')}.` : filesWords(m.files, named), end: m.stays ? '' : bytes(size) });
      const words = row.querySelector('.dialog-row-words');
      if (m.stays) row.classList.add('is-dimmed');
      else words.append(h('span', { class: 'dialog-row-line' }, facts([{ words: where, icon: 'folder' }])));
      if (kept.length) {
        words.append(h('span', { class: 'dialog-row-line' },
          `${bytes(kept.reduce((s, f) => s + f.size, 0))} won’t be freed: ${kept[0].keptBy} is a hard link to the same file.`));
      }
      return row;
    });
    openDialog({
      title: w.title,
      line: w.line,
      width: 'list',
      body: [h('div', { class: 'delete-rows' }, rows)],
      summary: w.summary,
      action: { label: w.action, kind: 'danger', disabled: w.goes === 0, why: 'None of them can be deleted now.', run: () => (answer = { forGood: w.forGood }) },
      forGood: w.tick,
      deletes: true,
      alert: true,
      onClose: () => resolve(answer),
      returnTo,
    });
  });
}

// offloadable says whether a model may be offloaded, as far as the page
// knows: present, one file, from a service that has it (not a direct link,
// not linked manually). The preview says the rest.
export const offloadable = (m) => m.state === 'present' && !m.offloaded && m.shards <= 1 && !m.linked && ['civitai', 'huggingface', 'modelscope'].includes(m.source);

// openOffload shows Offload for the models body names (POST
// /api/models/offload/preview): what it frees, the models that go, and those
// that stay with why; then sends the yes. A selection none of which can go
// says why in a message, with no dialog.
export async function openOffload(app, { body, place, nameOf = () => null }) {
  let p;
  try {
    p = await app.api.send('POST', '/api/models/offload/preview', body);
  } catch (err) {
    return app.problem(err.message);
  }
  const going = p.models.filter((m) => !m.stays);
  const staying = p.models.filter((m) => m.stays);
  if (!going.length) {
    if (!staying.length) return app.problem('None of these models can be offloaded.');
    const first = `${nameOf(staying[0].id) ?? staying[0].name} can’t be offloaded: ${staying[0].stays}.`;
    return app.problem(staying.length === 1 ? first : `None of these ${staying.length} models can be offloaded. ${first} ${staying.length > 2 ? `The other ${staying.length - 1} can’t either.` : 'The other can’t either.'}`);
  }
  const one = going.length === 1;
  const rows = [
    ...going.map((m) => dialogRow({ name: nameOf(m.id) ?? m.name, line: place(m.folder), end: bytes(m.size) })),
    ...staying.map((m) => {
      const row = dialogRow({ name: nameOf(m.id) ?? m.name, line: `Stays: ${m.stays}.` });
      row.classList.add('is-dimmed');
      return row;
    }),
  ];
  openDialog({
    title: one ? `Offload ${nameOf(going[0].id) ?? going[0].name}` : `Offload ${counted(going.length, 'model')}`,
    line: `${one ? 'Its file goes' : 'Their files go'} to the Recycle Bin. ${one ? 'Its' : 'Their'} note, marks, collections, pictures and the files beside ${one ? 'it' : 'them'} stay, and Bring back downloads ${one ? 'it' : 'them'} again from ${one ? 'its' : 'their'} source.`,
    body: [h('div', { class: 'delete-rows' }, rows)],
    width: 'list',
    // Its files go to the Recycle Bin, as a delete's do: Enter presses
    // Cancel until the person moves to Offload.
    deletes: true,
    summary: `Frees ${bytes(p.frees)}`,
    action: { label: 'Offload', run: async () => {
      try {
        await app.api.send('POST', '/api/models/offload', { ...body, confirm: p.confirm });
      } catch (err) {
        app.problem(err.message);
      }
    } },
  });
}

// bringBack asks for the files of the offloaded models body names, as a
// job whose Activity entry says what was queued; it answers the job's id,
// null when it was refused.
export async function bringBack(app, body) {
  try {
    return (await app.api.send('POST', '/api/models/bring-back', body)).job;
  } catch (err) {
    app.problem(err.message);
    return null;
  }
}
