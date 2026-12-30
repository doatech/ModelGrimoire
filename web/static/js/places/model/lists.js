// The lists on a model's page (docs/design.md, "A model": Versions, Files,
// Metadata): grouped rows in the one row style, drawn whole, as they are
// short. Their buttons carry data-act for the page's one click handler.

import { h } from '../../core/dom.js';
import { bytes, count, counted, serviceName } from '../../core/format.js';
import { button, iconButton, swapButton } from '../../ui/button.js';
import { noneLine } from '../../ui/empty.js';
import { icon } from '../../ui/icons.js';
import { drawHead, facts } from '../../ui/rows.js';
import { stateMark, stateShape } from '../../ui/states.js';
import { tag } from '../../ui/tag.js';
import { besideWhat, checkedWords, codeWords, copyText, headerFacts, metaGroups, readWords, usedWords, versionName, versionWord } from './words.js';

// head is a group head: its title, its count, and its line at the right.
export function head(title, { count: n = null, line = '' } = {}) {
  const el = h('div', { role: 'heading', 'aria-level': '3' });
  drawHead(el, { title, count: n === null ? null : count(n), line });
  return el;
}

// copyTag is a word a click copies (a trigger word, a training tag): a 24
// tag whose words stay selectable text, a button for the keys, with its
// count after it where it has one. Copied, it says so in place for a
// moment; "Copied" and its words share one cell, so it keeps its width.
//   act: its data-act, copy:…; copied: it was copied just now; count: the
//   count shown, said as said ("143 pictures")
export function copyTag(words, { act, copied = false, count = '', said = '' }) {
  const name = copied ? 'Copied' : [`Copy ${words}`, said].filter(Boolean).join(', ');
  return h('span', { class: ['model-copy-tag', 'selectable', copied && 'is-copied'], role: 'button', tabindex: '0', 'data-act': act, 'data-copy': words, 'aria-label': name, 'data-tip': 'Copy' },
    h('span', { class: 'model-copy-tag-words' }, words, count ? h('span', { class: 'model-copy-tag-count' }, count) : null),
    h('span', { class: 'model-copy-tag-copied', 'aria-hidden': 'true' }, 'Copied'));
}

// row is a row of a model's page: lead (an icon or a picture), the name
// (mono for a file's), a line in --muted, tags, a size, then buttons.
// A file's name (mono, a string) is cut in the middle, its end and extension
// kept, and is whole in its tooltip.
export function row({ lead = null, name, mono = false, line = '', tags = [], size = null, buttons = [], quiet = [], cls = '', dimmed = false }) {
  const file = mono && typeof name === 'string';
  return h('div', { class: ['row', 'model-row', cls, dimmed && 'is-dimmed'] },
    lead,
    h('span', { class: ['row-name', mono && 'is-mono', file && 'model-file-name', 'selectable'], 'data-tip': file ? name : null }, file ? fileParts(name) : name),
    h('span', { class: 'row-line selectable' }, line),
    ...tags,
    size === null ? null : h('span', { class: 'row-size' }, size),
    ...buttons,
    quiet.length ? h('span', { class: 'row-buttons model-row-buttons' }, quiet) : null);
}

// FILE_END is how many characters of a file's name its middle cut keeps at
// its end: the extension and the words before it.
export const FILE_END = 24;

// fileParts splits a file's name for its middle cut: the start, which an
// ellipsis cuts where the name doesn't fit, then its end, always whole.
// Whole code points each; the two together are the name.
export function fileParts(name) {
  const cs = [...name];
  const at = Math.max(0, cs.length - FILE_END);
  return [h('span', { class: 'model-file-start' }, cs.slice(0, at).join('')), h('span', { class: 'model-file-end' }, cs.slice(at).join(''))];
}

// versionsList is the Versions tab: the versions in the library (the one
// shown tagged "This model", the others with Open), then what the service
// lists that the library doesn't hold (the newer one its last update check
// found, with Download).
export function versionsList(s, act) {
  const m = s.model;
  const v = s.versions;
  if (m.status === 'unidentified' && !m.linked) {
    return [h('div', { class: 'model-none' }, h('p', null, 'Identify this model to see its other versions.'), button('Identify', { kind: 'pill', 'data-act': 'identify', 'aria-busy': s.identifying ? 'true' : null }))];
  }
  if (!v) return [h('p', { class: 'model-none' }, 'Its versions are being read…')];
  const out = [head('In your library', { count: v.items.length })];
  for (const x of v.items) {
    const here = x.id === m.id;
    out.push(row({
      lead: act.thumbOf(x),
      name: versionName(x, m),
      line: facts([{ words: act.place(x.folder), icon: 'folder' }, usedWords(x)]),
      tags: here ? [tag('This model')] : [],
      size: bytes(x.size),
      buttons: here ? [] : [button('Open', { kind: 'pill', small: true, 'data-act': `open:${x.id}` })],
    }));
  }
  const newer = v.newer ?? (m.update?.state === 'update' ? m.update : null);
  const service = serviceName(m.source);
  if (newer && service) {
    const name = versionWord(newer.name);
    out.push(head(`On ${service}`, { count: 1 }));
    out.push(row({
      lead: h('span', { class: 'model-row-lead' }, stateShape('new')),
      name: name ? `Version ${name}` : 'A newer file',
      line: s.queued ? 'In the queue' : '',
      buttons: s.queued ? [button('Show in Downloads', { kind: 'pill', small: true, 'data-act': 'downloads' })] : [button(name ? `Download ${name}` : 'Download', { kind: 'pill', small: true, icon: 'download', 'data-act': 'update' })],
    }));
  }
  if (!v.by && !newer) out.push(h('p', { class: 'model-none' }, 'No other versions are known.'));
  return out;
}

// filesList is the Files tab: the model's file (or each shard), what is
// beside it, the other versions in the library, and its hashes.
export function filesList(s, act) {
  const m = s.model;
  const files = s.files;
  if (!files) return [h('p', { class: 'model-none' }, 'Its files are being read…')];
  if (files.error) return [h('div', { class: 'model-none' }, h('p', null, files.error), button('Try again', { kind: 'chosen', 'data-act': 'reread' }))];
  const own = files.items.filter((f) => f.role === 'model' || f.role === 'shard');
  const beside = files.items.filter((f) => f.role !== 'model' && f.role !== 'shard');
  const where = [act.place(m.folder), act.drive(m.folder.root)].filter(Boolean).join(' on ');
  // A count only for a set of files: one file needs none.
  const out = [head('The model', { count: own.length > 1 ? own.length : null })];
  const checked = checkedWords(m);
  for (const f of own) {
    const first = f === own[0];
    out.push(row({
      lead: icon('file'),
      name: first && s.renaming ? act.renameField() : f.name,
      mono: true,
      line: where,
      // An offloaded file is gone by the person's choice: nothing needs them.
      tags: f.missing && m.offloaded ? [tag('Offloaded')] : f.missing ? [h('span', { class: 'tag' }, stateMark('needs-you', 'File missing'))] : checked && first ? [tag(checked, { state: 'done' })] : [],
      size: f.missing ? null : bytes(f.size),
      buttons: first && !f.missing ? [
        button('Rename', { kind: 'pill', small: true, 'data-act': 'rename', disabled: own.length > 1, why: 'A set of files isn’t renamed.' }),
        button('Move', { kind: 'pill', small: true, 'data-act': 'move' }),
      ] : [],
      quiet: [iconButton('folder', 'Show in folder', { small: true, 'data-act': `reveal:${f.name}` })],
      cls: 'model-file-row',
    }));
  }
  if (beside.length) {
    out.push(head('Beside it', { count: beside.length }));
    for (const f of beside) {
      const { what, tip } = besideWhat(f);
      out.push(row({
        lead: icon(f.role === 'picture' ? 'tiles' : 'file'),
        name: f.name,
        mono: true,
        line: h('span', { 'data-tip': tip || null }, what),
        size: bytes(f.size),
        quiet: [iconButton('folder', 'Show in folder', { small: true, 'data-act': `reveal:${f.name}` })],
        cls: 'model-file-row',
      }));
    }
  }
  const others = (s.versions?.items ?? []).filter((x) => x.id !== m.id);
  if (others.length) {
    out.push(head('Other versions in your library', { count: others.length }));
    for (const x of others) {
      out.push(h('button', { type: 'button', class: 'model-row-button', 'data-act': `open:${x.id}`, 'aria-label': `Open ${versionName(x, m)}` },
        row({ lead: act.thumbOf(x), name: versionName(x, m), line: facts([{ words: act.place(x.folder), icon: 'folder' }, usedWords(x)]), size: bytes(x.size) })));
    }
  }
  if (m.sha256 || m.autov2) {
    out.push(head('Hashes'));
    for (const [label, value] of [['SHA256', m.sha256], ['AutoV2', (m.autov2 ?? '').toUpperCase()]]) {
      if (!value) continue;
      out.push(h('div', { class: 'row model-row model-hash' },
        h('span', { class: 'model-hash-label' }, label),
        h('span', { class: 'model-hash-value selectable' }, value),
        iconButton('copy', `Copy the ${label}`, { 'data-act': `copy:${label}`, 'data-copy': value })));
    }
  }
  return out;
}

// metaFilter is the field that filters the Metadata's keys, in its row:
// made once by the page, which hears it, and drawn in each time.
export function metaFilter() {
  const input = h('input', { class: 'field-input model-meta-find', placeholder: 'Filter the keys', 'aria-label': 'Filter the keys', autocomplete: 'off', spellcheck: 'false' });
  return { el: h('div', { class: 'model-meta-filter' }, input), input };
}

// metadataList is the Metadata tab: the header summed up and why the kind
// was read so, with Copy all; the field that filters the keys (one element,
// kept, so typing in it keeps its focus); a LoRA's training tags, each a
// tag that copies it; the keys in groups, the rest folded.
export function metadataList(s, act) {
  const hd = s.header;
  if (hd === undefined) return [h('p', { class: 'model-none' }, 'Its header is being read…')];
  if (hd?.error) return [h('div', { class: 'model-none' }, h('p', null, hd.error), button('Try again', { kind: 'chosen', 'data-act': 'reread' }))];
  // A header that wasn't read has no format: of a file named as a pickle
  // it is its mark alone, which is said under the words.
  if (!hd?.format) {
    const unread = 'Its header couldn’t be read: the file may be damaged or cut short.';
    const code = codeWords(hd);
    return [code ? h('div', { class: 'model-none' }, h('p', null, unread), h('p', null, code)) : h('p', { class: 'model-none' }, unread)];
  }
  const m = s.model;
  const lines = [readWords(m, hd, act.kindLabel(m.kind))];
  if (m.readings) lines.push(`Its header reads it as ${act.kindLabel(m.readings.header)}; ${serviceName(m.source) ?? 'its service'} calls it ${act.kindLabel(m.readings.service)}.`);
  if (hd.canRunCode) lines.push(codeWords(hd));
  // The summary as facts, each a label and its value, as the Overview's.
  const sum = h('p', { class: 'model-meta-sum' }, headerFacts(hd).map((f) => h('span', { class: 'model-meta-fact' }, h('span', { class: 'model-fact-label' }, f.label), ' ', h('span', { class: 'model-fact-value' }, f.value))));
  const out = [h('div', { class: 'model-meta-head' },
    h('div', { class: 'model-meta-words selectable' }, sum, lines.map((l) => h('p', { class: 'model-meta-why' }, l))),
    swapButton(['Copy all', 'Copied'], { icons: ['copy', 'check'], swapped: s.copied === 'copy:all', kind: 'pill', 'data-act': 'copy:all', 'data-copy': copyText(hd) }))];
  const { tags, groups, rest, open, any, query } = metaGroups(hd, s.metaQuery);
  if (!any) {
    out.push(h('p', { class: 'model-none' }, 'Its header holds no keys beyond its tensors.'));
    return out;
  }
  out.push(act.metaFilter());
  if (tags.length) {
    out.push(head('Training tags', { count: tags.length, line: 'How many of its training pictures had each' }));
    out.push(h('div', { class: 'model-tags', role: 'group', 'aria-label': 'Training tags' }, tags.map((t) => copyTag(t.tag,
      { act: `copy:tag:${t.at}`, copied: s.copied === `copy:tag:${t.at}`, count: count(t.count), said: counted(t.count, 'picture') }))));
  }
  for (const g of groups) {
    out.push(head(g.title, { count: g.items.length }));
    out.push(...g.items.map(keyRow));
  }
  if (rest.length) {
    // Filtered, the rest's keys that hold the query show, as there are few.
    if (open || query) out.push(head(open ? 'Keys' : 'Other keys', { count: rest.length }));
    const shown = open || query || s.restOpen;
    if (!open && !query) {
      out.push(h('button', { type: 'button', class: 'model-more-keys', 'data-act': 'rest', 'aria-expanded': String(shown) },
        shown ? `Hide the other ${counted(rest.length, 'key')}` : `Show the other ${counted(rest.length, 'key')}`, icon('chevronDown')));
    }
    if (shown) out.push(...rest.map(keyRow));
  }
  if (!tags.length && !groups.length && !rest.length) {
    out.push(noneLine(`No key or value has “${s.metaQuery.trim()}”.`, { label: 'Clear the filter', run: act.clearMetaFilter }));
  }
  return out;
}

const keyRow = (k) => h('div', { class: 'model-key selectable' }, h('span', { class: 'model-key-name' }, k.key), h('span', { class: 'model-key-value' }, k.value));
