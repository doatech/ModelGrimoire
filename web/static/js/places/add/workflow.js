// The add box's Workflow tab (docs/design.md, "The add box", Workflow;
// spec.md § 8 "The Workflow tab"; the Workflow board): a picture or a .json
// read for the models its workflow uses, here or missing. Show opens one
// here, Look up puts a missing one's link in the Link tab's rows, which
// queue only when the person says; Find online asks the services for the
// missing ones with no link (spec.md § 8 "Finding what is missing"); Copy
// with your file paths writes its local names. The page sends the file's
// bytes, never its path.

import { ApiError } from '../../core/api.js';
import { h, setChildren, setText } from '../../core/dom.js';
import { bytes } from '../../core/format.js';
import { debounce } from '../../core/schedule.js';
import { button, setBusy, setDisabled } from '../../ui/button.js';
import { dialogRow, openDialog } from '../../ui/dialog.js';
import { icon } from '../../ui/icons.js';
import { openPage } from '../../ui/openpage.js';
import { setFacts } from '../../ui/rows.js';
import { showSnippet } from '../../ui/snippet.js';
import { stageOpen } from '../../ui/stage.js';
import { stateShape } from '../../ui/states.js';
import { tag as tagOf } from '../../ui/tag.js';
import { cutMiddle, findWord, hostOf, kindLabel, needWhere, needsCounts, readWords, refusedFile } from './words.js';

export const MOST = 8 << 20; // a picture or .json is read up to 8 MiB
export const MOST_FOUND = 20; // missing models one Find online looks up

const keyOf = (x) => `${x.node}/${x.input}/${x.name}`;

// withFound is a missing model as what Find online found makes it: one with a
// file found has its link, as one its workflow declares.
export function withFound(x, found) {
  const f = found.get(keyOf(x));
  if (!f || x.state !== 'missing') return x;
  if (f.state === 'found') return { ...x, state: 'link', url: f.url, host: hostOf(f.url), found: f };
  return { ...x, found: f };
}

// unasked is the missing models of nodes that are on that Find online
// hasn't looked up.
export const unasked = (items, found) => items.filter((x) => !x.off && x.state === 'missing' && !found.has(keyOf(x)));
const NAME_W = 250; // the name's column

// base64 is a file's bytes as the route takes them.
export async function base64(file) {
  const buf = new Uint8Array(await file.arrayBuffer());
  let s = '';
  for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
  return btoa(s);
}

// Base is a name's file name, after its last separator of either kind.
const Base = (name) => name.split(/[\\/]/).pop();

// ordered lists the rows: the models of nodes that are on, then a head and
// those of nodes that are off.
export function ordered(items) {
  const on = items.filter((x) => !x.off);
  const off = items.filter((x) => x.off);
  return off.length ? [...on, { head: true }, ...off] : on;
}

// workflowTab(app, {download(links), shown(), changed()}) answers {el,
// read(file), choose(), wide()}: changed() hears a file given, after which
// it is wide, its rows needing the box's wider width.
export function workflowTab(app, { download, shown, changed = () => {} }) {
  let asks = 0; // each read numbered: an earlier answer is dropped
  let files = 0; // each file given numbered: Find online's answer is its file's
  let finding = 0; // the file Find online is asking for: once at a time
  let file = null;
  let body = null; // {name, data}, read again as the library changes
  let got = null;
  let failed = null;
  let reading = false;
  const given = new Set(); // links put in the Link tab
  const found = new Map(); // a missing model's key → what Find online found
  const items = () => (got?.items ?? []).map((x) => withFound(x, found));

  const tag = h('span', { class: 'add-file-tag' }, icon('file'), h('span', { class: 'add-file-name' }));
  const what = h('span', { class: 'add-wf-what' });
  const another = button('Choose another file', { kind: 'ghost', small: true, onclick: () => choose() });
  const head = h('div', { class: 'add-wf-head' }, tag, what, another);
  const rowsEl = h('ul', { class: 'add-wf-rows', 'aria-label': 'The models it needs' });
  // The foot says only what needs the person, with the shape its rows have.
  const countsWords = h('span');
  const countsShape = stateShape('needs-you');
  const counts = h('span', { class: 'add-summary' }, h('span', { class: 'add-needs' }, countsShape, countsWords));
  const copyWords = h('span', null, 'Copy with your file paths');
  const copy = button('', { kind: 'pill', class: 'add-copy', onclick: () => fixedCopy(false) });
  copy.replaceChildren(icon('copy', 14), copyWords);
  const save = button('Save to Workflows', { kind: 'pill', class: 'add-save', onclick: () => fixedCopy(true) });
  const findWordsEl = h('span');
  const findBtn = button('', { kind: 'pill', class: 'add-find', onclick: () => findOnline() });
  findBtn.replaceChildren(icon('search', 14), findWordsEl);
  // Look up, not Download: the links go to the Link tab, whose Download
  // queues them.
  const mainWords = h('span', null, 'Look up');
  const main = button('', { kind: 'main', class: 'add-download', onclick: () => download(links()) });
  main.replaceChildren(mainWords);
  const foot = h('div', { class: 'add-foot' }, counts, findBtn, copy, save, main);
  const startWords = h('p', { class: 'add-hint' }, 'Drop a picture or a workflow .json to see the models it needs.');
  const startBtn = button('Choose a file…', { kind: 'main', onclick: () => choose() });
  const start = h('div', { class: 'add-wf-start' }, startWords, startBtn);
  const refusedTitle = h('p', { class: 'add-wf-refused-title' });
  const refusedWords = h('p', { class: 'add-hint selectable' });
  const refused = h('div', { class: 'add-wf-refused' }, refusedTitle, refusedWords);
  const readingEl = h('p', { class: 'add-hint add-wf-reading' });
  const el = h('div', { class: 'add-pane add-wf-pane scrolls' }, start);

  const links = () => items().filter((x) => !x.off && x.state === 'link' && x.url).map((x) => x.url);

  // choose asks for a file with the browser's own dialog.
  function choose() {
    const input = h('input', { type: 'file', accept: '.png,.jpg,.jpeg,.webp,.json', hidden: true });
    input.addEventListener('change', () => {
      const f = input.files?.[0];
      input.remove();
      if (f) read(f);
    });
    document.body.append(input);
    input.click();
  }

  // read reads a file for what it needs.
  async function read(f) {
    const ask = ++asks;
    files++;
    file = f;
    got = null;
    failed = null;
    given.clear();
    found.clear();
    changed();
    if (f.size > MOST) {
      body = null;
      failed = new ApiError(413, 'too_large', `${f.name} is ${bytes(f.size)}. A picture or a workflow can be 8 MB at most.`);
      return draw();
    }
    reading = true;
    // Being read says so only past the moment a press answers in.
    setTimeout(() => ask === asks && reading && draw(), 400);
    draw(false);
    try {
      body = { name: f.name, data: await base64(f) };
      const answer = await app.api.send('POST', '/api/workflows/needs', body);
      if (ask !== asks) return;
      got = answer;
    } catch (err) {
      if (ask !== asks) return;
      failed = err instanceof ApiError ? err : new ApiError(0, 'internal', 'The file couldn’t be read.');
    }
    reading = false;
    draw();
  }

  // again reads the same file again: a model added, moved or gone since
  // changes where its rows say it is.
  const again = debounce(async () => {
    if (!body || !got || !shown() || stageOpen()) return;
    const ask = ++asks;
    try {
      const answer = await app.api.send('POST', '/api/workflows/needs', body);
      if (ask === asks) {
        got = answer;
        draw();
      }
    } catch {
      // The rows stay as they were read.
    }
  }, 500);
  for (const ev of ['models.changed', 'models.removed', 'roots.changed']) app.on(ev, () => again());

  // ── Drawing ───────────────────────────────────────────────────────────
  let charW = 0;
  const rowEls = new Map(); // a row's name and node → its element, kept

  function draw(showReading = true) {
    const had = el.contains(document.activeElement) ? document.activeElement : null;
    // Focus on what went (Choose a file…, a row's button) goes to a row's
    // button, else Choose another file: never to the page.
    // A button hidden as it is drawn (Find online, nothing left to ask) has
    // gone too.
    const put = (parts) => {
      setChildren(el, parts);
      if (had && (!had.isConnected || had.closest('[hidden]'))) ((rowsEl.isConnected && rowsEl.querySelector('button:not([hidden])')) || another).focus({ preventScroll: true });
    };
    if (!file) return setChildren(el, [start]);
    setText(tag.lastChild, file.name);
    if (reading) {
      setText(what, '');
      setText(readingEl, showReading ? `Reading ${file.name} for the models it needs…` : '');
      return put([head, readingEl]);
    }
    if (failed) {
      const w = refusedFile(failed, file.name);
      setText(what, '');
      setText(refusedTitle, w.title);
      setText(refusedWords, w.words);
      return put([head, refused]);
    }
    what.replaceChildren(tagOf(readWords(got.from)));
    if (!charW) charW = measure();
    const chars = charW ? Math.floor(NAME_W / charW) : 0;
    const keep = new Set();
    const all = items();
    const els = ordered(all).map((x) => {
      const key = x.head ? 'head' : keyOf(x);
      keep.add(key);
      let r = rowEls.get(key);
      if (!r) rowEls.set(key, (r = x.head ? { el: h('li', { class: 'add-wf-head' }, 'In muted or bypassed nodes') } : makeRow()));
      if (!x.head) drawRow(r, x, chars);
      return r.el;
    });
    for (const k of rowEls.keys()) if (!keep.has(k)) rowEls.delete(k);
    setChildren(rowsEl, els);
    const said = needsCounts(all);
    setText(countsWords, said.needs || said.words);
    countsShape.toggleAttribute('hidden', !said.needs);
    const n = links().filter((u) => !given.has(u)).length;
    copy.hidden = !got.fixed;
    save.hidden = !got.fixed || !app.stores.settings.get()?.settings?.pictures?.workflowsFolder;
    const ask = Math.min(MOST_FOUND, unasked(got.items, found).length);
    findBtn.hidden = ask === 0;
    setText(findWordsEl, `Find ${ask} online`);
    findBtn.setAttribute('aria-label', `Find ${ask} online: ask Civitai and Hugging Face for ${ask === 1 ? 'the model' : 'the models'} with no link`);
    main.hidden = links().length === 0;
    setText(mainWords, `Look up ${n}`);
    setDisabled(main, n === 0, 'Their links are in the Links tab');
    put([head, rowsEl, foot]);
  }

  // measure is the mono face's character width, once the tab is in the page.
  function measure() {
    if (!el.isConnected) return 0;
    const probe = h('span', { class: 'add-wf-name mono' });
    el.append(probe);
    const pen = document.createElement('canvas').getContext('2d');
    // From its parts: the font shorthand reads empty while figures are
    // tabular, as they are everywhere, and a pen given nothing measures in
    // its own 10px sans-serif.
    const style = getComputedStyle(probe);
    pen.font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
    probe.remove();
    return pen.measureText('0000000000').width / 10;
  }

  function makeRow() {
    const r = {
      dot: h('span', { class: 'add-wf-dot', 'aria-hidden': 'true' }),
      name: h('span', { class: 'add-wf-name mono' }),
      kind: h('span', { class: 'add-wf-kind' }),
      where: h('span', { class: 'add-wf-where' }),
      act: button('', { kind: 'pill', small: true, class: 'add-wf-act', onclick: () => rowAct(r) }),
      snippet: button('Show the snippet', { kind: 'ghost', small: true, class: 'add-wf-snippet', onclick: () => snippet(r) }),
      word: h('span', { class: 'add-wf-word' }),
    };
    r.el = h('li', { class: 'add-wf-row' });
    return r;
  }

  function drawRow(r, x, chars) {
    r.x = x;
    const roots = app.stores.roots.get() ?? [];
    const state = x.off ? 'off' : x.state;
    r.el.dataset.state = state;
    r.el.dataset.name = x.name;
    r.dot.className = `add-wf-dot is-${state}`;
    setText(r.name, cutMiddle(x.name, chars));
    r.name.title = x.name;
    setText(r.kind, x.kind ? kindLabel(app.stores.kinds.get() ?? [], x.kind) : 'Unknown');
    const unread = x.here?.length && !x.here[0].reads;
    const where = [...needWhere(x, { roots }), ...(unread ? ['ComfyUI doesn’t read this folder'] : [])];
    setFacts(r.where, where);
    r.where.title = where.map((w) => (typeof w === 'string' ? w : w.words)).join(', ');
    const parts = [r.dot, r.name, r.kind, r.where];
    if (unread && !x.off) parts.push(r.snippet);
    if (x.off) {
      setText(r.word, 'Not needed');
      parts.push(r.word);
    } else if (x.state === 'here') {
      setText(r.act.lastChild, 'Show');
      r.act.setAttribute('aria-label', `Show ${x.name}`);
      parts.push(r.act);
    } else if (x.state === 'link' && given.has(x.url)) {
      setText(r.word, 'In the Links tab');
      parts.push(r.word);
    } else if (x.state === 'link') {
      setText(r.act.lastChild, 'Look up');
      r.act.setAttribute('aria-label', `Look up ${x.name}`);
      parts.push(r.act);
    } else if (x.found?.state === 'pages') {
      setText(r.act.lastChild, `See ${x.found.pages.length === 1 ? 'the page' : `${x.found.pages.length} pages`}`);
      r.act.setAttribute('aria-label', `See the pages with a model named like ${x.name}`);
      parts.push(r.act);
    } else if (x.found) {
      setText(r.word, findWord(x.found));
      r.word.title = x.found.message ?? '';
      parts.push(r.word);
    }
    r.el.setAttribute('aria-label', [x.name, x.off ? 'not needed' : '', r.where.textContent].filter(Boolean).join(', '));
    setChildren(r.el, parts);
  }

  async function rowAct(r) {
    const x = r.x;
    if (x.state === 'here') return app.go(`#/model/${x.here[0].id}`);
    if (x.state === 'link' && x.url) {
      given.add(x.url);
      draw();
      await download([x.url]);
    } else if (x.found?.state === 'pages') pagesOf(x, r.act);
  }

  // findOnline asks the services for the missing models with no link: a file
  // found becomes a link to look up, else the pages with a model of its name.
  // What it found is kept with its file: a read of the same file again
  // while it asked (a model added meanwhile) keeps it, and draws its own rows.
  async function findOnline() {
    if (!body || finding === files) return;
    const of = (finding = files);
    const ask = asks;
    setBusy(findBtn, true);
    try {
      const answer = await app.api.send('POST', '/api/workflows/find', body);
      if (of !== files) return;
      for (const x of answer.items) if (x.found) found.set(keyOf(x), x.found);
      if (ask === asks) got = answer;
      draw();
    } catch (err) {
      if (of === files) app.problem(err instanceof ApiError ? err.message : 'The models couldn’t be looked up.');
    } finally {
      if (finding === of) {
        finding = 0;
        setBusy(findBtn, false);
      }
    }
  }

  // pagesOf lists the pages found by a model's name: never taken as the
  // file, each to open in the browser or to look up in the Link tab.
  function pagesOf(x, returnTo) {
    let close = () => {};
    const rows = x.found.pages.map((p) => {
      const open = button('Open this page', { kind: 'ghost', small: true, onclick: (ev) => openPage(app, p.url, { returnTo: ev.currentTarget }) });
      const look = button('Look up', { kind: 'pill', small: true, onclick: async () => {
        close();
        await download([p.url]);
      } });
      const row = dialogRow({ name: p.title || p.url, line: p.url });
      row.append(h('span', { class: 'add-wf-page-acts' }, open, look));
      return row;
    });
    const d = openDialog({
      title: `${rows.length === 1 ? 'A page has' : `${rows.length} pages have`} a model named like ${Base(x.name)}`,
      line: 'No file with its hash was found. Look up shows the page’s files in the Link tab, to check before anything downloads.',
      body: [h('div', { class: 'add-wf-pages' }, ...rows)],
      cancel: 'Close',
      width: 'list',
      returnTo,
    });
    close = d.close;
  }

  function snippet(r) {
    showSnippet(app, r.x.here[0].root, { returnTo: r.snippet });
  }

  // fixedCopy copies the workflow with the local names, or saves it in the
  // Workflows folder (a save dialog there).
  async function fixedCopy(toFolder) {
    const b = toFolder ? save : copy;
    if (!body) return;
    setBusy(b, true);
    try {
      const answer = await app.api.send('POST', '/api/workflows/fixed-copy', { ...body, save: toFolder });
      if (!answer) return; // the save dialog was cancelled
      if (toFolder) app.done(`Saved to ${answer.saved}.`);
      else {
        await navigator.clipboard.writeText(answer.json);
        // The control answers: a small action gets no message.
        setText(copyWords, 'Copied');
        setTimeout(() => setText(copyWords, 'Copy with your file paths'), 2000);
      }
    } catch (err) {
      app.problem(err instanceof ApiError ? err.message : 'The workflow couldn’t be copied.');
    } finally {
      setBusy(b, false);
    }
  }

  return { el, read, choose, wide: () => file !== null };
}
