// The Library's rows and tiles (docs/design.md, "Library": Rows, Pictures
// view, Display options): what a row shows of its model is Display options'
// "Show on each row", each part once in PARTS; its tags (an update, a file
// missing) are TAGS. A grouped list's heads sit among the rows: rowsOf maps the list's
// rows to the groups' heads and the models' places, known from the groups'
// counts before the models are read.

import { h } from '../../core/dom.js';
import { bytes, counted, precisionWord, serviceName, versionWords } from '../../core/format.js';
import { updateWords } from '../../frame/search.js';
import { iconButton } from '../../ui/button.js';
import { kindIcon } from '../../ui/icons.js';
import { burst } from '../../ui/motion.js';
import { thumb } from '../../ui/pictures.js';
import { drawRow, facts } from '../../ui/rows.js';
import { stateMark } from '../../ui/states.js';
import { tickBox } from '../../ui/switch.js';
import { baseTag, tag } from '../../ui/tag.js';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const MONTH_NAMES = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

// addedWords writes when a model was added (design.md, "Formats"): Today,
// Yesterday, the weekday within the week, then the day and month, with the
// year when it isn't this one.
export function addedWords(date, now = Date.now()) {
  const d = new Date(date);
  if (!Number.isFinite(d.getTime())) return '–';
  const n = new Date(now);
  const midnight = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((midnight(n) - midnight(d)) / 86400000);
  if (days === 0) return 'Today';
  if (days === 1) return 'Yesterday';
  if (days > 1 && days < 7) return WEEKDAYS[d.getDay()];
  const dm = `${d.getDate()} ${MONTHS[d.getMonth()]}`;
  return d.getFullYear() === n.getFullYear() ? dm : `${dm} ${d.getFullYear()}`;
}

// The parts a row can show, in the order Display options offers them: id
// (ui-state's show), label (its chip) and where a row draws it. None is
// joined to another: a part of the line (line(m, ctx)) is words of its own
// after the name; a column (col(m, ctx)) words in a fixed width before the
// size, the same in every row, so they line up, tip(m) what its tooltip says
// where the words are short for it.
// Author and Trigger words aren't in the list's shape, so they aren't
// offered (open-items).
// An update and a file missing aren't parts: each says something needs doing,
// so it always shows.
export const PARTS = [
  { id: 'version', label: 'Version', line: (m) => versionWords(m.version) },
  { id: 'kind', label: 'Kind', col: (m, ctx) => ctx.kindLabel(m.kind) },
  { id: 'base', label: 'Base model', col: (m) => m.base },
  // A mixed file's first type and a plus ("int8+"), the whole of it in its
  // tooltip (spec § 6, "Classification").
  { id: 'precision', label: 'Precision', col: (m) => (m.precision ? precisionWord(m.precision) : ''), tip: (m) => m.precision },
  { id: 'size', label: 'Size' },
  { id: 'added', label: 'Date added' },
  { id: 'dim', label: 'LoRA dim', col: (m) => (m.dim ? `dim ${m.dim}` : '') },
  { id: 'folder', label: 'Folder', line: (m, ctx) => ctx.folderWords(m.folder) },
  { id: 'source', label: 'Source', col: (m) => serviceName(m.source) ?? '' },
  { id: 'used', label: 'Times used', col: (m) => (m.used ? `used ${counted(m.used, 'time')}` : '') },
];

// The parts on at first: Display options' defaults.
export const SHOWN = ['version', 'kind', 'base', 'precision', 'size', 'added'];

// The parts a tile draws, the only ones Display options offers in the
// Pictures view.
export const TILE_PARTS = ['base', 'precision', 'size'];
const TILE_TAGS = ['base', 'precision'];

// lineOf is the line's parts shown that the model has, each {id, words}.
export function lineOf(m, show, ctx) {
  return PARTS.filter((p) => p.line && show.includes(p.id)).map((p) => ({ id: p.id, words: p.line(m, ctx) })).filter((x) => x.words);
}

// twinNames is the names more than one of models has, ignoring case: a
// row of one of them shows its folder, whatever Display options say, so
// two copies of a model can be told apart.
export function twinNames(models) {
  const seen = new Set();
  const twins = new Set();
  for (const m of models) {
    const k = m.name.toLowerCase();
    if (seen.has(k)) twins.add(k);
    else seen.add(k);
  }
  return twins;
}

// showFor is the parts a model's row shows: Display options', with the
// folder where its name is a twin's.
export const showFor = (m, show, twins) => (show.includes('folder') || !twins.has(m.name.toLowerCase()) ? show : [...show, 'folder']);

// colsOf is the columns shown, each {id, words, tip}; a model without the
// part keeps its column empty.
export const colsOf = (m, show, ctx) => PARTS.filter((p) => p.col && show.includes(p.id)).map((p) => {
  const words = p.col(m, ctx) ?? '';
  const whole = p.tip?.(m) ?? '';
  return { id: p.id, words, tip: whole === words ? '' : whole };
});

// The tags: each says when it shows and how it is drawn. An update and a
// file missing always show, whatever Display options choose.
export const TAGS = [
  { id: 'update', when: (m) => m.status === 'update', draw: (m) => tag(updateWords(m), { state: 'new' }) },
  { id: 'missing', when: (m) => m.state === 'missing' && !m.offloaded, draw: () => tag('File missing', { state: 'needs-you' }) },
  { id: 'offloaded', when: (m) => m.offloaded, draw: () => tag('Offloaded') },
];

export const tagsOf = (m) => TAGS.filter((t) => t.when(m)).map((t) => t.draw(m));

// rowKey is what a row shows beyond its model: a part turned on, the box,
// the picture come, draw it again.
export function rowKey({ show, selected, box, picture, menu, compact, renaming, identifying = '' }) {
  return [show.join(), selected ? 1 : 0, box ? 1 : 0, picture, menu ? 1 : 0, compact ? 1 : 0, renaming ? 1 : 0, identifying].join('|');
}

// identifyingMark says where a model stands in the identifying running
// (core/work.js's identifying), in the place of its line: the file in hand with
// the working circle turning, one whose turn comes with the waiting ring.
export function identifyingMark(state) {
  if (state === 'now') return stateMark('working', 'Identifying…');
  if (state === 'waiting') return stateMark('waiting', 'Waiting');
  return null;
}

// buttonsOf are a row's or a tile's three buttons: Add to Favourites (In
// Favourites, filled, on one that is), Add to collection, More.
function buttonsOf(m) {
  return [
    { icon: m.favourite ? 'starOn' : 'star', label: m.favourite ? 'In Favourites' : 'Add to Favourites', pressed: m.favourite },
    { icon: 'plus', label: 'Add to collection' },
    { icon: 'more', label: 'More' },
  ];
}

// pictureBox is a row's picture square holding its box (design.md, "Library",
// Selecting): the box takes the picture's place under the pointer, and on
// every row while models are selected (box), so nothing moves as selecting
// starts or ends. A click on the square selects (library.js): the box only
// shows it, and the row says it (aria-selected).
export function pictureBox(m, { pic = '', covered = false, selected = false } = {}) {
  const square = thumb({ src: pic, kind: m.kind, covered });
  // Its picture flies to the model's page, and back (motion.js).
  if (pic && !covered) square.dataset.flight = `model:${m.id}`;
  const b = tickBox({ checked: selected, label: m.name, class: 'row-box' });
  b.input.tabIndex = -1;
  square.append(b.el);
  return square;
}

// A star pressed on a row or a tile pops as its row or tile is next drawn
// in Favourites, once, within STAR_POP ms (motion.css): drawn again for
// anything else (its menu, a selection, its picture), it stays still.
const STAR_POP = 2000;
let pressed = { id: 0, until: 0 };
export const starPressed = (id) => (pressed = { id, until: performance.now() + STAR_POP });

function popStar(el, m) {
  if (pressed.id !== m.id || !m.favourite || performance.now() > pressed.until) return;
  const star = el.querySelector(':is(.row-buttons, .tile-buttons) .icon-starOn');
  if (!star) return;
  star.classList.add('is-popping');
  burst(star, { colour: '--working' });
  pressed = { id: 0, until: 0 };
}

// drawModelRow fills a row's element with its model. pic is the picture's
// object URL ('' for none yet); rename, while the model is renamed, is the
// field that takes the name's place.
export function drawModelRow(el, m, { show, selected, box, pic, covered, menu, compact, rename, identifying = '', ctx }) {
  drawRow(el, {
    selecting: box,
    selected,
    picture: pictureBox(m, { pic, covered, selected }),
    name: m.name,
    fav: m.favourite,
    line: facts(lineOf(m, show, ctx).map((x) => ({ words: x.words, icon: x.id === 'folder' ? 'folder' : '', cls: `row-fact-${x.id}` }))),
    buttons: buttonsOf(m),
    tags: [...tagsOf(m), ...colsOf(m, show, ctx).map((c) => h('span', { class: `row-col row-col-${c.id}`, 'data-tip': c.tip || null }, c.words))],
    size: show.includes('size') ? bytes(m.size) : null,
    date: show.includes('added') ? addedWords(m.added) : null,
    compact,
    menu,
    cls: 'library-row',
  });
  el.dataset.id = String(m.id);
  if (rename) el.querySelector('.row-name').replaceWith(rename);
  const mark = identifyingMark(identifying);
  if (mark) el.querySelector('.row-line').replaceChildren(mark);
  popStar(el, m);
}

// drawBlank is a row not read yet: being read, its place kept.
export function drawBlank(el, { compact }) {
  drawRow(el, { picture: thumb({ reading: true }), name: '', reading: true, compact, cls: 'library-row' });
  delete el.dataset.id;
}

// groupTitle is a group head's words: "This week", the month ("November",
// with its year when it isn't this one), "Earlier"; a kind's name; a base
// model ("No base model" for none); a folder.
export function groupTitle(g, by, { kindLabel = (k) => k, folderWords = (f) => f.path, now = Date.now() } = {}) {
  switch (by) {
    case 'added': {
      if (g.key === 'week') return 'This week';
      if (g.key === 'earlier') return 'Earlier';
      const [y, mo] = g.key.split('-').map(Number);
      const name = MONTH_NAMES[mo - 1] ?? g.key;
      return y === new Date(now).getFullYear() ? name : `${name} ${y}`;
    }
    case 'kind':
      return kindLabel(g.key);
    case 'base':
      return g.key || 'No base model';
    case 'folder':
      return folderWords({ root: g.root, path: g.path }) || 'The library folder';
  }
  return g.key;
}

// rowsOf maps a grouped list's rows (each group's head, then its models) to
// the heads and the models' places among the query's models. groups are the
// list window's (null with no grouping), total its models.
export function rowsOf(groups, total) {
  const gs = groups ?? [];
  const heads = gs.map((g, i) => g.offset + i); // the row each head is
  const count = total + gs.length;
  // groupAt is the last group whose head is at or above row i.
  const groupAt = (i) => {
    let lo = 0;
    let hi = heads.length - 1;
    let at = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (heads[mid] <= i) {
        at = mid;
        lo = mid + 1;
      } else hi = mid - 1;
    }
    return at;
  };
  return {
    count,
    // head is the group whose head row i is, or null.
    head(i) {
      const g = groupAt(i);
      return g >= 0 && heads[g] === i ? gs[g] : null;
    },
    // model is the place among the models of row i, or -1 for a head.
    model(i) {
      const g = groupAt(i);
      if (g >= 0 && heads[g] === i) return -1;
      return i - (g + 1);
    },
    // row is the row of the model at place j.
    row(j) {
      let g = -1;
      for (let k = 0; k < gs.length && gs[k].offset <= j; k++) g = k;
      return j + g + 1;
    },
  };
}

// tileLayout works a Pictures line out from the width the rows have: as
// many tiles of 168 at least as fit 16 apart, each as wide as fills the
// line, its picture 3:4, and the line's height (the picture, 8, the name,
// 4, its tags' line, and 24 to the next line).
export const TILE_MIN = 168;
export const TILE_GAP = 16;
export const LINE_GAP = 24;
const TILE_WORDS = 8 + 16 + 4 + 22;

export function tileLayout(width) {
  const perLine = Math.max(1, Math.floor((width + TILE_GAP) / (TILE_MIN + TILE_GAP)));
  const tileW = Math.floor((width - TILE_GAP * (perLine - 1)) / perLine);
  const pictureH = Math.round((tileW * 4) / 3);
  return { perLine, tileW, pictureH, lineH: pictureH + TILE_WORDS + LINE_GAP };
}

// tileKey is what a tile shows beyond its model.
export function tileKey({ show, selected, pic, menu, renaming, favourite = false, identifying = '' }) {
  return [show.filter((id) => TILE_PARTS.includes(id)).join(), selected ? 1 : 0, pic, menu ? 1 : 0, renaming ? 1 : 0, favourite ? 1 : 0, identifying].join('|');
}

// drawTile makes a tile of a model: its first picture at 3:4, its update tag
// over the top left corner, its box at the top right and a row's three
// buttons at the bottom right, its name, and under it the base model's and
// the precision's words with its size at the right, as Display options
// choose, or where it stands while it is being identified. The box and the
// buttons keep their place and show as a row's do: under the pointer, with
// focus in the tile or its menu open; the box too while models are being
// selected (box). A model with no picture shows its kind's shape and name
// (kind, its label). A gridcell, one focus a list.
export function drawTile(el, m, { show, selected, pic, covered, menu, box, rename, identifying = '', kind = '' }) {
  el.className = ['tile', selected && 'is-selected', menu && 'is-menu', box && 'is-selecting'].filter(Boolean).join(' ');
  el.setAttribute('role', 'gridcell');
  el.setAttribute('aria-selected', String(Boolean(selected)));
  el.dataset.id = String(m.id);
  const update = m.status === 'update' ? tag(updateWords(m), { state: 'new' }) : null;
  const picture = h('span', { class: ['tile-picture', covered && 'is-covered'], 'data-lean': covered ? null : '', 'data-flight': pic && !covered ? `model:${m.id}` : null },
    pic ? h('img', { src: pic, alt: '', decoding: 'async', draggable: 'false' }) : h('span', { class: 'tile-shape' }, kindIcon(m.kind, 32), kind ? h('span', null, kind) : null),
    update ? h('span', { class: 'tile-tag' }, update) : null,
    h('span', { class: 'tile-box' }, tickBox({ checked: selected, label: m.name, class: 'row-box' }).el),
    h('span', { class: 'tile-buttons' }, buttonsOf(m).map((b) =>
      iconButton(b.icon, b.label, { 'data-act': b.icon, 'aria-pressed': b.pressed === undefined ? null : String(b.pressed) }))));
  const name = rename ?? h('span', { class: 'tile-name' }, m.name);
  const pills = colsOf(m, show.filter((id) => TILE_TAGS.includes(id))).filter((c) => c.words).map((c) => {
    const el = baseTag(c.words);
    if (c.tip) el.dataset.tip = c.tip;
    return el;
  });
  el.replaceChildren(picture, h('span', { class: 'tile-words' }, name,
    h('span', { class: 'tile-line' }, identifyingMark(identifying) ?? [h('span', { class: 'tile-tags' }, pills),
      show.includes('size') ? h('span', { class: 'tile-size' }, bytes(m.size)) : null])));
  for (const input of el.querySelectorAll('input')) input.tabIndex = -1;
  popStar(el, m);
}

// rowButtons are a row's own buttons by their data-act.
export const BUTTONS = { star: 'favourite', starOn: 'favourite', plus: 'collect', more: 'menu' };
