// Finished recently (docs/design.md, "Downloads", Tab row): under an empty
// queue's Empty, the last few downloads that finished, newest first, read
// from History, each a row that opens its model, so the place a batch is
// checked from shows what came of it. None finished, and nothing shows. The
// rows are one Tab stop, as every list is: the arrows, Home and End move
// along them, and a letter typed goes to the next whose name starts with it.

import { h } from '../../core/dom.js';
import { typeAhead, typed } from '../../ui/listfocus.js';
import { thumb } from '../../ui/pictures.js';
import { drawRow } from '../../ui/rows.js';
import { dayHead, nameOf, startOfDay } from './words.js';

// RECENT is how many it lists at most, from the newest READ in History.
export const RECENT = 5;
const READ = 100;

// recentDone is the newest finished of downloads, at most n, each once.
export function recentDone(downloads, n = RECENT) {
  const at = (d) => new Date(d.finished).getTime() || 0;
  const seen = new Set();
  return downloads.filter((d) => d.state === 'done' && !seen.has(d.id) && seen.add(d.id))
    .sort((a, b) => at(b) - at(a) || b.id - a.id).slice(0, n);
}

// recentDay is when one finished, at a row's right: Today, else as
// History's heads say it ("Yesterday", "Tue 8 Dec").
export function recentDay(t, now = Date.now()) {
  const when = new Date(t).getTime();
  if (!Number.isFinite(when)) return '';
  return when >= startOfDay(now) ? 'Today' : dayHead(when, now);
}

// recentRow is one's row: its kind's shape, its name, when it finished.
export function recentRow(d, { stop = false } = {}) {
  const row = h('button', { type: 'button', tabindex: stop ? '0' : '-1' });
  drawRow(row, { picture: thumb({ kind: d.kind }), name: nameOf(d), date: recentDay(d.finished), cls: 'download-recent-row' });
  row.dataset.tip = d.file || nameOf(d);
  return row;
}

// createRecent(app) answers {el, load()}: load reads History and draws the
// rows; el stays empty until one has finished.
export function createRecent(app) {
  const el = h('section', { class: 'download-recent', 'aria-label': 'Finished recently', hidden: true });
  let n = 0;
  let rows = [];
  let shown = []; // the downloads the rows are, in order
  const find = typeAhead();
  const go = (i) => {
    for (const [j, r] of rows.entries()) r.tabIndex = j === i ? 0 : -1;
    rows[i]?.focus();
  };
  // One listener on the section, not one on each row (docs/frontend.md,
  // "Rendering").
  el.addEventListener('click', (ev) => {
    const at = rows.indexOf(ev.target.closest('.download-recent-row'));
    if (at >= 0) open(shown[at]);
  });
  el.addEventListener('keydown', (ev) => {
    const at = rows.indexOf(ev.target);
    if (at < 0 || ev.altKey || ev.ctrlKey || ev.metaKey) return;
    const to = { ArrowDown: Math.min(at + 1, rows.length - 1), ArrowUp: Math.max(at - 1, 0), Home: 0, End: rows.length - 1 }[ev.key]
      ?? (typed(ev) ? find(ev.key, at, rows.length, (i) => rows[i].querySelector('.row-name')?.textContent ?? '') : undefined);
    if (to === undefined) return;
    ev.preventDefault();
    if (to >= 0) go(to);
  });

  async function open(d) {
    try {
      const det = await app.api.get(`/api/downloads/${d.id}`);
      if (det.model) return app.go(`#/model/${det.model}`);
      app.problem(`${nameOf(d)} isn’t in the library any more, or was moved since: look for it in the library.`);
    } catch (err) {
      app.problem(`${nameOf(d)} couldn’t be shown. ${err.message ?? ''}`.trim());
    }
  }

  function draw(list) {
    el.hidden = !list.length;
    const had = rows.indexOf(document.activeElement);
    shown = list;
    rows = list.map((d, i) => recentRow(d, { stop: i === 0 }));
    el.replaceChildren(h('h3', { class: 'download-recent-head', id: 'download-recent-head' }, 'Finished recently'),
      h('div', { class: 'download-recent-rows', role: 'group', 'aria-labelledby': 'download-recent-head' }, rows));
    if (had >= 0) go(Math.min(had, rows.length - 1));
  }

  return {
    el,
    async load() {
      const mine = ++n;
      try {
        const got = await app.api.get(`/api/downloads?list=history&limit=${READ}`);
        if (mine === n) draw(recentDone(got.items ?? []));
      } catch {
        // Nothing to add to an empty queue: it says what to do already.
      }
    },
  };
}
