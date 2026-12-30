// A model's Details (docs/design.md, "A model", Details): the right pane,
// on the Overview. Label and value rows about its file and where it lives
// (Size, Added, Used, From, Folder, File), from the pane's top; then its
// Versions under their head, each with a ring for how it stands. What the
// model is (its kind, base, precision) is the Overview's facts.

import { h } from '../../core/dom.js';
import { NONE, bytes } from '../../core/format.js';
import { tag } from '../../ui/tag.js';
import { breakable } from './overview.js';
import { addedWords, fromWords, stemOf, usedWords, versionRows } from './words.js';

// The note at a version's right: the one shown is this page, as the
// Versions tab tags it; the newer one is new until it is queued. The
// others have none: their ring says older.
const note = (r, queued) => (r.here ? tag('This model') : r.state === 'new' ? h('span', { class: 'model-version-note' }, queued ? 'In the queue' : 'New') : null);

// detailsParts answers the pane's parts, {key, el} each.
export function detailsParts(s, act) {
  const m = s.model;
  const parts = [];
  const rows = [
    ['Size', bytes(m.size)],
    ['Added', addedWords(m.added)],
    ['Used', usedWords(m) || NONE],
    ['From', m.linked ? [fromWords(m), tag('Linked manually')] : fromWords(m)],
    ['Folder', act.place(m.folder)],
    // The whole name, wrapped before its extension where it is long (and
    // after its joints where that isn't enough): the pane is too narrow for
    // a cut in the middle to leave enough of it.
    ['File', m.file ? [...breakable(stemOf(m.file)), h('wbr'), m.file.slice(stemOf(m.file).length)] : NONE],
  ];
  parts.push({ key: 'details', el: h('dl', { class: 'model-props selectable' }, rows.map(([k, v]) => h('div', { class: 'model-prop' }, h('dt', null, k), h('dd', null, v)))) });

  const versions = versionRows(m, s.versions);
  if (versions.length) {
    parts.push({ key: 'versions', el: h('div', { class: 'model-details-group' },
      h('h3', { class: 'model-details-head' }, 'Versions'),
      h('div', { class: 'model-version-list' }, versions.map((r) => {
        const kids = [h('span', { class: `model-ring is-${r.state}`, 'aria-hidden': 'true' }), h('span', { class: 'model-version-name' }, r.name), note(r, s.queued)];
        // The one shown is this page; another in the library opens it; the
        // new one shows the Versions tab.
        if (r.here) return h('div', { class: 'model-version is-here', 'aria-current': 'page' }, kids);
        return h('button', { type: 'button', class: 'model-version', 'data-act': r.id ? `open:${r.id}` : 'tab:versions' }, kids);
      }))) });
  }
  return parts;
}
