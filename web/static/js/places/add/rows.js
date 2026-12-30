// The add box's rows (docs/design.md, "The add box"; the Add and AddMany
// boards): one looked-up link shown whole in the Link tab, and a row for
// each of several. Each keeps its element and its controls (the file and
// folder selects, its answers, its buttons) while its link is listed, so a
// control that opened a menu or a dialog is still there when it closes; it
// is drawn again only when what it shows changed (docs/frontend.md, "A list
// drawn again keeps what didn't change").

import { h, setChildren, setText } from '../../core/dom.js';
import { button, iconButton, setDisabled } from '../../ui/button.js';
import { icon, kindIcon } from '../../ui/icons.js';
import { openPopover } from '../../ui/popover.js';
import { facts, setFacts } from '../../ui/rows.js';
import { select } from '../../ui/select.js';
import { stateShape } from '../../ui/states.js';
import { tickBox } from '../../ui/switch.js';
import { firstFile, pickOption, stateOf, tick } from './addlist.js';
import { fileOptions, folderKey, folderOptions, hostOf, pathWords, pickOptions, pickWords, questionOf, readingsOf, rowSize, stateWords, titleOf, whereFrom, whatItIs, standsWords } from './words.js';

// The buttons a row's state offers, by the action stateWords names.
const ACTIONS = { again: 'Try again', accounts: 'Open Accounts', page: 'Open its page', show: 'Show it', downloads: 'Show it' };

// parts builds what a row and the Link tab share: the selects, the answers
// and the buttons, made once for an entry. ctx is the box's:
// {kinds(), roots(), space(), hosts(), touch(), leave(e), act(e, action),
// another(e, anchor), choose(e, folder, kind)}.
function parts(e, ctx) {
  const file = select({ label: 'File', small: true, width: 400, options: [], onchange: (id) => {
    pickOption(e, id);
    ctx.touch();
  } });
  // A repo of several models ticks its files in a popover, which stays open
  // while they are ticked.
  // Its chevron says it opens, as a select's does.
  const pickValue = h('span', { class: 'select-value' });
  const pick = button('', { kind: 'pill', small: true, class: 'select-small add-pick', 'aria-haspopup': 'dialog', 'aria-expanded': 'false', onclick: () => openPick(e, pick, ctx) });
  pick.replaceChildren(pickValue, icon('chevronDown'));
  const folder = select({ label: 'Folder', small: true, icon: 'folder', width: 480, options: [], onchange: (key) => {
    const o = folderOptions(e, ctx.roots()).find((x) => x.value === key);
    if (o) ctx.choose(e, o.folder);
  } });
  folder.setOptions([], '', [{ label: 'Another…', run: () => ctx.another(e, folder.el) }]);
  // One file is said as plain words, as there is nothing to choose; its
  // size has a column of its own.
  const variant = h('span', { class: 'add-variant' });
  const size = h('span', { class: 'add-size' });
  const answers = h('span', { class: 'add-answers' });
  const act = button('', { kind: 'pill', small: true, class: 'add-act', onclick: () => ctx.act(e, act.dataset.action) });
  // Its name is said to a screen reader; the tooltip, at the box's edge,
  // stays short.
  const leave = iconButton('close', `Leave ${titleOf(e)} out`, { class: 'add-leave', 'data-tip': 'Leave out', onclick: () => ctx.leave(e) });
  return { file, pick, pickValue, variant, size, folder, answers, act, leave, drawn: '' };
}

// rowControl is the control focus stays on in a row, or the Link tab's one
// link, when the one it was on goes: its button (Try again, Open its page,
// Download), else its last select or answer, else its ×; none while it is
// being looked up.
export function rowControl(el) {
  return [...el.querySelectorAll('button')].filter((b) => !b.classList.contains('add-leave')).pop() ?? el.querySelector('.add-leave');
}

// openPick ticks a repo's model files, and its config files and readme as
// one more.
function openPick(e, anchor, ctx) {
  const boxes = pickOptions(e).map((o) => {
    const b = tickBox({ checked: o.on, onchange: () => {
      tick(e, o.id);
      ctx.touch();
    } });
    return h('div', { class: 'add-pick-row' }, b.el, h('span', { class: 'add-pick-name mono', 'data-tip': o.tip ?? null }, o.label), h('span', { class: 'add-pick-size' }, o.end));
  });
  // Each box names its file: its label holds the words.
  boxes.forEach((row) => row.querySelector('input').setAttribute('aria-label', row.querySelector('.add-pick-name').textContent));
  // A pill gone while its popover was open (the row read again) hands focus
  // to its row's control.
  const row = anchor.closest('.add-row, .add-single');
  const onClose = () => {
    if (!anchor.isConnected && document.activeElement === document.body && row?.isConnected) rowControl(row)?.focus({ preventScroll: true });
  };
  openPopover(h('div', { class: 'add-pick-list scrolls' }, h('p', { class: 'popover-head' }, 'Models to download'), boxes), { anchor, label: 'Models to download', width: 420, onClose });
}

// drawControls sets the selects and the answers to what entry e shows now.
function drawControls(p, e, ctx, w, { row = false } = {}) {
  const s = stateOf(e);
  const roots = ctx.roots();
  const shown = [];
  if (e.res && !['failed', 'refused', 'here', 'queued', 'same'].includes(s)) {
    // A row that asks shows only its answers, as the board does; the Link
    // tab keeps its file too.
    if (row && s === 'needs') {
      // nothing before the answers
    } else if (e.choices.mode === 'pick') {
      setText(p.pickValue, pickWords(e));
      p.pick.setAttribute('aria-label', `Models: ${pickWords(e)}`);
      shown.push(p.pick);
    } else if (e.choices.options.length > 1) {
      p.file.setOptions(fileOptions(e), e.choice);
      shown.push(p.file.el);
    } else {
      setText(p.variant, fileOptions(e)[0].label);
      shown.push(p.variant);
    }
    // A row's size, before its folder; the Link tab says it in its lines.
    if (row && s !== 'needs') {
      setText(p.size, rowSize(e));
      shown.push(p.size);
    }
    if (s === 'needs') {
      // The question's answers: each reading's folder, else the first ranked
      // ones, then Another….
      const kinds = ctx.kinds();
      const readings = readingsOf(e, kinds, roots);
      const offers = readings.length
        ? readings.map((r) => ({ folder: r.folder, kind: r.kind }))
        : (firstFile(e)?.folders ?? []).slice(0, 2).map((x) => ({ folder: x.folder, kind: '' }));
      const key = JSON.stringify(offers);
      if (p.answers.dataset.key !== key) {
        p.answers.dataset.key = key;
        p.answers.replaceChildren(...offers.map((o, i) => button(pathWords(o.folder, roots), { kind: i === 0 ? 'chosen' : 'pill', small: true, onclick: () => ctx.choose(e, o.folder, o.kind) })),
          button('Another…', { kind: 'ghost', small: true, onclick: (ev) => ctx.another(e, ev.currentTarget) }));
      }
      shown.push(p.answers);
    } else if (s !== 'pick') {
      // A repo of several models has a folder once a model is ticked: it is
      // the first ticked one's.
      p.folder.setOptions(folderOptions(e, roots), folderKey(e.dest), [{ label: 'Another…', run: () => ctx.another(e, p.folder.el) }]);
      shown.push(p.folder.el);
    }
  }
  if (w.action) {
    p.act.dataset.action = w.action;
    setText(p.act.lastChild, ACTIONS[w.action]);
    shown.push(p.act);
  }
  return shown;
}

// setLine puts a row's line in el: its facts, or its sentence as one.
const setLine = (el, line) => setFacts(el, Array.isArray(line) ? line : [line]);

// createRow is a row of the Links list for entry e: its state's shape, a
// 28 tile, its name over a line, its controls and Leave … out.
export function createRow(e, ctx) {
  const p = parts(e, ctx);
  const shape = h('span', { class: 'add-shape' });
  const tile = h('span', { class: 'add-tile', 'aria-hidden': 'true' });
  const name = h('span', { class: 'add-row-name' });
  const line = h('span', { class: 'add-row-line' });
  const words = h('div', { class: 'add-row-words' }, name, line);
  const lineOnly = h('span', { class: 'add-row-line add-row-one' });
  const el = h('li', { class: 'add-row', 'data-key': e.key });

  function draw() {
    const w = stateWords(e, { kinds: ctx.kinds(), roots: ctx.roots(), hosts: ctx.hosts() });
    const s = stateOf(e);
    const now = JSON.stringify([s, w, e.choice, [...e.ticked], e.extras, e.dest, e.kind, e.tries, ctx.roots().length, ctx.kinds().length]);
    if (now === p.drawn) return;
    p.drawn = now;
    el.dataset.state = s;
    el.classList.toggle('is-dim', Boolean(w.dim));
    el.classList.toggle('is-ask', Boolean(w.ask));
    shape.replaceChildren(...(w.shape ? [stateShape(w.shape)] : []));
    if (w.one) {
      // Being looked up, or waiting: one line, the link and the step.
      setLine(lineOnly, w.line);
      setChildren(el, [shape, lineOnly, ...(s === 'looking' || s === 'queueing' ? [] : [p.leave])]);
      return;
    }
    const f = firstFile(e);
    tile.replaceChildren(kindIcon(e.kind || f?.kind || '', 16));
    setText(name, titleOf(e));
    // The name's tooltip has the whole link: the line names only the host,
    // or nothing for a service's.
    name.dataset.tip = whereFrom(e.url);
    setLine(line, w.line);
    const controls = drawControls(p, e, ctx, w, { row: true });
    const leave = s === 'here' || s === 'queued' ? [] : [p.leave];
    // A link that couldn't be read has no tile: there is no model to show.
    setChildren(el, [shape, ...(e.res ? [tile] : []), words, ...controls, ...leave]);
  }
  draw();
  return { el, draw, e };
}

// createSingle is the Link tab with one link: its name in a tag (the
// kind's shape before it) and the host it is from; under it what it is, its
// description and where it stands; then its file and folder, and Download.
export function createSingle(e, ctx) {
  const p = parts(e, ctx);
  const tagIcon = h('span', { class: 'add-tag-icon' });
  const tagName = h('span', { class: 'add-tag-name' });
  const tag = h('span', { class: 'add-tag' }, tagIcon, tagName);
  const from = h('span', { class: 'add-from' });
  const title = h('div', { class: 'add-title-line' }, tag, from, p.leave);
  const lines = [h('span', { class: 'add-what' }), h('span', { class: 'add-about' }), h('span', { class: 'add-stands' })];
  const shape = h('span', { class: 'add-shape' });
  const body = h('div', { class: 'add-about-lines' }, ...lines);
  const mainWords = h('span', null, 'Download');
  const arrow = icon('arrowDown', 14);
  const main = button('', { kind: 'main', class: 'add-download', onclick: () => ctx.download(e) });
  main.replaceChildren(mainWords, arrow);
  const gap = h('span', { class: 'add-gap' });
  const foot = h('div', { class: 'add-single-foot' });
  const el = h('div', { class: 'add-single', 'data-key': e.key }, title, body, foot);

  function draw() {
    const w = stateWords(e, { kinds: ctx.kinds(), roots: ctx.roots(), hosts: ctx.hosts() });
    const s = stateOf(e);
    const now = JSON.stringify([s, w, e.choice, [...e.ticked], e.extras, e.dest, e.kind, e.tries, ctx.roots().length, ctx.kinds().length, ctx.space()]);
    if (now === p.drawn) return;
    p.drawn = now;
    el.dataset.state = s;
    const f = firstFile(e);
    // A link not read yet is named by its link.
    tagIcon.replaceChildren(e.res ? kindIcon(e.kind || f?.kind || '', 16) : icon('link', 16));
    setText(tagName, e.res ? titleOf(e) : whereFrom(e.url));
    // A name cut short is whole in its tooltip.
    tagName.dataset.tip = tagName.textContent;
    // Where it is from is its host; the whole link is in its tooltip.
    const page = e.res?.about?.page || e.url;
    setText(from, e.res ? `from ${hostOf(page)}` : '');
    from.dataset.tip = whereFrom(page);
    if (s === 'ready') {
      setText(lines[0], whatItIs(e, ctx.kinds()));
      setText(lines[1], e.res.about?.text ?? '');
      lines[2].replaceChildren(facts(standsWords(e, { roots: ctx.roots(), space: ctx.space() })));
    } else {
      // Every other state says it in the third line, by its shape.
      setText(lines[0], e.res ? whatItIs(e, ctx.kinds()) : '');
      setText(lines[1], e.res ? e.res.about?.text ?? '' : '');
      shape.replaceChildren(stateShape(w.shape));
      // The link is in the tag already: a line doesn't say it again
      // (looking up says its step, a held link nothing, Look it up does).
      const line = Array.isArray(w.line) ? w.line.filter((x) => typeof x !== 'string' || !x.includes(whereFrom(e.url))) : w.line;
      lines[2].replaceChildren(...(Array.isArray(line) && !line.length ? [] : [shape, s === 'needs' ? questionOf(e, ctx.kinds()) : Array.isArray(line) ? facts(line) : line]));
    }
    lines.forEach((l) => (l.hidden = !l.textContent));
    const controls = drawControls(p, e, ctx, w);
    const ready = s === 'ready';
    const held = s === 'held';
    setText(mainWords, held ? 'Look it up' : 'Download');
    arrow.classList.toggle('is-hidden', held);
    setDisabled(main, !ready && !held, { needs: 'Choose where it goes first', pick: 'Choose the models to download first', looking: 'It is being looked up', waiting: 'It is being looked up' }[s] ?? 'It can’t be downloaded');
    const showMain = !['here', 'queued', 'same', 'failed', 'refused'].includes(s);
    setChildren(foot, [...controls, gap, ...(showMain ? [main] : [])]);
  }
  draw();
  return { el, draw, e, main };
}
