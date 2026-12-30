// A model's Overview (docs/design.md, "A model", Overview; the Model board):
// a reading column at most 880 wide. Its first picture large, and beside it
// what the model is and what it is used with: its name and the line under
// it, its facts in one box, Trigger words, each a tag that copies it, with
// Copy all (and a LoRA's prompt tag, where the folder layout is Forge's),
// and the collections it is in, where it is in any. Under them one notice at
// most, the rest of the pictures eight to a line, About with its https://
// addresses as links, and Your note. Each part is drawn fresh and kept where
// it shows the same (model.js, keepParts); one with parts inside is kept,
// and they are.

import { h } from '../../core/dom.js';
import { kindsWord } from '../../core/format.js';
import { button, setBusy, swapButton } from '../../ui/button.js';
import { icon, kindIcon } from '../../ui/icons.js';
import { notice } from '../../ui/notice.js';
import { copyTag } from './lists.js';
import { linkParts, noticeOf, promptTag, splitAbout, triggersLine, versionWord } from './words.js';
import { picKey, pictureLight, tile } from './pictures.js';

export const STRIP = 8;

// breakable lets a name of words joined by _ or - wrap after a joint
// rather than inside a word.
export const breakable = (name) => name.split(/(?<=[_-])/).flatMap((w, i) => (i ? [h('wbr'), w] : [w]));

// facts lists the facts the box shows, each its own: the
// kind with its shape, Base, Precision, Version, Strength, By; to is where a
// click goes, or none.
export function facts(m, { kindLabel, kindRoute }) {
  const by = m.service?.repo ? m.service.repo.split('/')[0] : '';
  return [
    { key: 'kind', label: 'Kind', value: kindLabel, kind: m.kind, to: kindRoute },
    m.base ? { key: 'base', label: 'Base', value: m.base } : null,
    m.precision ? { key: 'precision', label: 'Precision', value: m.precision } : null,
    m.version ? { key: 'version', label: 'Version', value: versionWord(m.version) } : null,
    m.strength ? { key: 'strength', label: 'Strength', value: String(m.strength) } : null,
    by ? { key: 'by', label: 'By', value: by } : null,
  ].filter(Boolean);
}

// overviewParts answers the parts of the Overview, in order, each {key, el},
// el empty with the parts inside it where it holds parts of its own.
//   s: the page's state (model, pics, collections, queued, …)
//   act: what a press does (go, open, notice actions, …)
//   keeper: the pictures' URLs
export function overviewParts(s, act, keeper) {
  const m = s.model;
  const pics = s.pics?.items ?? [];
  const parts = [];
  const { line, about } = splitAbout(m.service?.about ?? '');
  const label = (i) => `Picture ${i + 1} of ${pics.length}`;
  const tileOf = (p, i, more = '') => {
    const covered = act.covered(p);
    return tile(p, { url: covered ? '' : keeper.urlOf(p), covered: covered && !more, more, last: s.lastLooked === picKey(p), kind: m.kind, label: more ? `All ${pics.length} pictures` : label(i) });
  };
  // The first picture, the one the model is shown by, large at the left
  // of what names it; with none, the kind's fact shows its shape.
  const top = [];
  top.push({ key: 'head', el: h('div', { class: 'model-head' },
    h('h2', { class: 'model-name selectable' }, breakable(m.name)),
    line ? h('p', { class: 'model-line selectable' }, line) : null) });

  top.push({ key: 'facts', el: h('div', { class: 'model-facts' }, facts(m, { kindLabel: act.kindLabel(m.kind), kindRoute: act.kindRoute(m.kind) }).map((f) => {
    const kids = [h('span', { class: 'model-fact-label' }, f.label), h('span', { class: 'model-fact-value' }, f.kind ? kindIcon(f.kind, 14) : null, f.value)];
    return f.to
      ? h('button', { type: 'button', class: 'model-fact', 'data-act': `fact:${f.key}`, 'data-tip': `Show all ${kindsWord(f.value)}` }, kids)
      : h('span', { class: 'model-fact selectable' }, kids);
  }),
  // Adult, said where it is seen: a press takes the mark off, as the
  // menu's Unmark as adult does.
  m.adult ? h('button', { type: 'button', class: 'model-fact', 'data-act': 'adult', 'data-tip': 'Unmark as adult' }, h('span', { class: 'model-fact-label' }, 'Marked'), h('span', { class: 'model-fact-value' }, icon('eyeOff', 14), 'Adult')) : null) });

  if (m.triggers?.length) {
    // What a person pasting into a prompt comes for: each word copies on a
    // click, all of them as the one line they make, and a LoRA as a prompt
    // names it, for Forge and A1111. Each answers in its own words, keeping
    // its size.
    const copyButton = (id, label, text, tip = null) => swapButton([label, 'Copied'],
      { icons: ['copy', 'check'], swapped: s.copied === id, kind: 'pill', small: true, 'data-act': id, 'data-copy': text, 'data-tip': tip });
    const tag = promptTag(m, act.layout());
    top.push({ key: 'triggers', el: h('section', { class: 'model-section' },
      h('div', { class: 'model-section-top' },
        h('h3', { class: 'model-section-head' }, 'Trigger words'),
        h('span', { class: 'model-section-buttons' },
          tag ? copyButton('copy:prompt-tag', 'Copy as a prompt tag', tag, tag) : null,
          copyButton('copy:triggers', 'Copy all', triggersLine(m)))),
      h('div', { class: 'model-triggers', role: 'group', 'aria-label': 'Trigger words' },
        m.triggers.map((w, i) => copyTag(w, { act: `copy:trigger:${i}`, copied: s.copied === `copy:trigger:${i}` })))) });
  }
  // The collections it is in, each a tag that shows it; none, nothing:
  // Add to collection and the star are the way in.
  const mine = act.collections().filter((c) => m.collections?.includes(c.id));
  if (mine.length) {
    top.push({ key: 'collections', el: h('div', { class: 'model-collections', role: 'group', 'aria-label': 'Collections' },
      mine.map((c) => h('a', { class: 'model-collection', href: act.collectionHref(c), 'data-act': `collection:${c.id}` }, icon(c.favourites ? 'starOn' : 'collection', 14), c.name))) });
  }

  if (pics.length) {
    // The first picture is the one its row and tile show: it flies from
    // them, and back (motion.js).
    const lead = tileOf(pics[0], 0);
    const shown = !act.covered(pics[0]);
    if (shown) {
      lead.dataset.flight = `model:${m.id}`;
      lead.dataset.lean = '';
    }
    // Its own colours light the page round it, blurred (model.css).
    parts.push({ key: 'top', el: h('div', { class: 'model-top' }), inside: [
      ...(shown && pics[0].type !== 'video' ? [{ key: 'light', el: pictureLight(pics[0], keeper.urlOf(pics[0])) }] : []),
      { key: 'lead', el: lead },
      { key: 'words', el: h('div', { class: 'model-top-words' }), inside: top },
    ] });
  } else parts.push(...top);

  const n = noticeOf(m, { queued: s.queued, identifying: s.identifying });
  if (n) {
    const actions = act.noticeActions(n);
    const el = notice({ state: n.state, lead: n.lead, rest: n.rest, actions });
    el.querySelectorAll(':scope > .button').forEach((b, i) => setBusy(b, Boolean(actions[i]?.busy)));
    parts.push({ key: `notice:${n.kind}`, el });
  }

  // The rest after the first, eight to a line; the eighth, when there are
  // more, opens Pictures.
  const rest = pics.slice(1);
  if (rest.length) {
    parts.push({ key: 'strip', el: h('div', { class: 'model-strip', role: 'group', 'aria-label': 'Pictures' }, rest.slice(0, STRIP).map((p, i) =>
      tileOf(p, i + 1, i === STRIP - 1 && rest.length > STRIP ? `+${rest.length - STRIP + 1}` : ''))) });
  }

  if (about.length) {
    parts.push({ key: 'about', el: h('section', { class: 'model-section' },
      h('h3', { class: 'model-section-head' }, 'About'),
      about.map((para) => h('p', { class: 'model-reading-text selectable' }, linkParts(para).map((x) => (x.url
        ? h('a', { class: 'model-link', href: x.url, 'data-act': 'link', 'data-url': x.url }, x.url)
        : x.text))))) });
  }
  return parts;
}

// noteSection is Your note: its words under their head, a button that a
// click, Enter or Space edits in place, or a field while it is edited. With
// no note, Add a note… alone.
export function noteSection(note, { editing, field }) {
  if (!editing && !note) return h('section', { class: 'model-section model-note', 'data-part': 'note' }, button('Add a note…', { kind: 'ghost', class: 'model-note-add', 'data-act': 'note' }));
  return h('section', { class: 'model-section model-note', 'data-part': 'note' },
    h('h3', { class: 'model-section-head', id: 'model-note-head' }, 'Your note'),
    editing ? field : h('p', { class: 'model-reading-text model-note-words selectable', role: 'button', tabindex: '0', id: 'model-note-words', 'data-act': 'note', 'aria-labelledby': 'model-note-head model-note-words' }, note));
}
