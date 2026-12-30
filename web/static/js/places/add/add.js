// The add box (docs/design.md, "The add box"; spec.md § 3; the Add, AddMany
// and Workflow boards): any place opens it, from Add a model, Search's "Add
// a model from a link", a link pasted anywhere, a drop on the window or a
// link handed over. It floats over the panel's bottom right without a scrim
// and keeps what is in it while the page is open. Its tabs: Link (Links,
// with a count, when there are several), Workflow and Folder on this PC.
// Its actions: add.open, add.link, add.workflow.

import { ApiError } from '../../core/api.js';
import { h, setChildren, setText } from '../../core/dom.js';
import { serviceName } from '../../core/format.js';
import { perFrame } from '../../core/schedule.js';
import { route } from '../../frame/routes.js';
import { button, iconButton, setBusy, setDisabled } from '../../ui/button.js';
import { chooseFolder } from '../../ui/choosefolder.js';
import { icon } from '../../ui/icons.js';
import { openPage } from '../../ui/openpage.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { setFacts } from '../../ui/rows.js';
import { stateShape } from '../../ui/states.js';
import { MOST, createAddList, filesOf, firstFile, stateOf, totals } from './addlist.js';
import { folderTab } from './folder.js';
import { createRow, createSingle, rowControl } from './rows.js';
import { searchTab } from './search.js';
import { footWords, freeWords, mainOf, moreWords, titleOf } from './words.js';
import { workflowTab } from './workflow.js';

const QUEUE_AT_ONCE = 500; // files a request may queue (the API's 1 MiB)
const MAX_TXT = 512 << 10; // the .txt files dropped, together
const FULL = 160; // room above the box, in px, too little for the messages

// textOf reads dropped .txt files into one text; '' for none. One that
// doesn't fit in what is left takes none of it.
export async function textOf(files = []) {
  let room = MAX_TXT;
  const fit = files.filter((f) => f.size <= room && (room -= f.size) >= 0);
  return (await Promise.all(fit.map((f) => f.text()))).join('\n');
}

// handedIn says whether text holds a modelgrimoire:// link, launched or
// pasted: its links are handed, never typed (docs/security.md, "The
// network"). Any text naming the scheme is, the safe side.
export const handedIn = (text) => /modelgrimoire:/i.test(text);

// addBox(app, host, {opened}) puts the box in host; opened(on) hears it
// open and close, so the frame can make room for it. It answers {shown(),
// putAway()}, for the frame's Esc.
export function addBox(app, host, { opened = () => {} } = {}) {
  const kinds = () => app.stores.kinds.get() ?? [];
  const roots = () => app.stores.roots.get() ?? [];
  const space = () => app.stores.space.get() ?? [];
  let hosts = []; // each service's API and the end of a wait it asked for
  let hostsRead = false;
  // Given links the person didn't give (a workflow's, a handed-over one)
  // since the box was last put away: until then only what the person pastes
  // or drops is typed (docs/security.md, "What counts as typed").
  let given = false;
  let note = ''; // under the field: links past the first 1,000, or why none were read

  // ── The list and its rows ─────────────────────────────────────────────
  const list = createAddList({
    resolve: (e) => app.api.send('POST', '/api/resolve', { url: e.url, typed: e.typed }),
    changed: () => draw(),
  });
  const ctx = {
    kinds,
    roots,
    space,
    hosts: () => hosts,
    touch: () => list.touch(),
    leave: (e) => leave(e),
    act: (e, action) => act(e, action),
    another: (e, anchor) => another(e, anchor),
    choose: (e, folder, kind = '') => choose(e, folder, kind),
    download: (e) => (stateOf(e) === 'held' ? list.lookAll() : download([e])),
  };
  const rowsByKey = new Map();
  let single = null;

  // ── The head ──────────────────────────────────────────────────────────
  const tabs = pillTabs({ label: 'Add from', tabs: tabList(0), chosen: 'link', onchange: (id) => showTab(id) });
  tabs.list.classList.add('add-tabs');
  const close = iconButton('close', 'Close', { class: 'add-close', onclick: () => putAway() });
  const well = h('div', { class: 'add-well' });
  const box = h('section', { class: 'add-box', 'aria-label': 'Add a model', hidden: true },
    h('div', { class: 'add-head' }, tabs.el, h('span', { class: 'add-gap' }), close), well);
  host.append(box);

  function tabList(n) {
    return [
      { id: 'link', label: n > 1 ? 'Links' : 'Link', count: n > 1 ? n : null, icon: 'link' },
      { id: 'search', label: 'Search', icon: 'search' },
      { id: 'workflow', label: 'Workflow', icon: 'file' },
      { id: 'folder', label: 'Folder on this PC', icon: 'folder' },
    ];
  }

  // ── The Link tab ──────────────────────────────────────────────────────
  // The field says what it takes in its placeholder: no line under it.
  const FIRST = 'Paste links from Civitai, Hugging Face or ModelScope, or a file link';
  const field = h('input', { class: 'add-field', type: 'text', 'aria-label': 'A link to a model', placeholder: FIRST, spellcheck: 'false', autocomplete: 'off' });
  const noteEl = h('p', { class: 'add-note', hidden: true });
  const fieldRow = h('label', { class: 'add-field-row' }, field);
  const rowsEl = h('ul', { class: 'add-rows', 'aria-label': 'Links' });
  // The foot's words: how many rows need the person, with the shape their
  // rows have, then the facts Download can't say.
  const needsWords = h('span');
  const needs = h('span', { class: 'add-needs', hidden: true }, stateShape('needs-you'), needsWords);
  const summaryFacts = h('span');
  const summary = h('span', { class: 'add-summary' }, needs, summaryFacts);
  const mainWords = h('span', null, 'Download');
  const arrow = icon('arrowDown', 14);
  const main = button('', { kind: 'main', class: 'add-download', onclick: () => {
    const { act } = mainOf(totals(list.rows()));
    if (act === 'look') list.lookAll();
    else if (act === 'leave') leaveTheRest();
    else download(list.rows());
  } });
  main.replaceChildren(mainWords, arrow);
  const foot = h('div', { class: 'add-foot' }, summary, main);
  const linkPane = h('div', { class: 'add-pane add-link-pane scrolls' });

  // The well's other tabs.
  const workflow = workflowTab(app, {
    download: (links) => giveLinks(links),
    shown: () => tabs.chosen === 'workflow' && shown(),
    changed: () => draw(),
  });
  // A model's page Search found is the service's, never typed; but the box
  // isn't given links by it, so what is typed after stays the person's.
  const search = searchTab(app, { download: (links) => giveLinks(links, { give: false }), changed: () => draw() });
  const folder = folderTab(app, { done: () => putAway() });
  const panes = { link: linkPane, search: search.el, workflow: workflow.el, folder: folder.el };

  // showTab shows a tab's pane. The pane shown already stays in the page,
  // keeping its scroll and focus; focus in a pane that goes goes to the new
  // one's (the Link tab's once it is drawn).
  let regainIn = false;
  function showTab(id) {
    tabs.update(tabList(list.rows().length), id);
    if (well.firstElementChild !== panes[id]) {
      const had = well.contains(document.activeElement);
      well.replaceChildren(panes[id]);
      if (had && id === 'link') regainIn = true;
      else if (had && id === 'search') search.focus();
      else if (had) panes[id].querySelector('button, input')?.focus({ preventScroll: true });
    }
    box.dataset.tab = id;
    draw();
  }

  // ── Drawing, once a frame ─────────────────────────────────────────────
  // The box is wide once it holds several links or a workflow's models,
  // whichever tab shows, and stays so until it is put away: its tabs and
  // Close never move as the tab changes or a row is left out.
  let wide = false;
  // Several links are a list, and stay one down to the last row left, so
  // what Download leaves keeps its place, and the foot that says what to do
  // with it.
  let listed = false;
  const draw = perFrame(() => {
    const rows = list.rows();
    if (rows.length > 1) listed = true;
    else if (!rows.length) listed = false;
    tabs.update(tabList(rows.length), tabs.chosen);
    wide ||= shown() && (listed || workflow.wide() || search.wide());
    box.classList.toggle('is-wide', wide);
    if (tabs.chosen !== 'link') return;
    const had = linkPane.contains(document.activeElement) ? document.activeElement : null;
    // The row focus was in, and where it stood.
    const hadRow = had?.closest('.add-row') ?? null;
    const hadAt = hadRow ? [...rowsEl.children].indexOf(hadRow) : -1;
    const keys = new Set(rows.map((e) => e.key));
    for (const k of rowsByKey.keys()) if (!keys.has(k)) rowsByKey.delete(k);
    setText(noteEl, note);
    noteEl.hidden = !note;
    field.placeholder = rows.length ? 'Paste another link, or drop a text file of links' : FIRST;
    if (rows.length === 0) {
      single = null;
      setChildren(linkPane, [fieldRow, noteEl]);
    } else if (!listed) {
      const e = rows[0];
      if (single?.e !== e) single = createSingle(e, ctx);
      single.draw();
      setChildren(linkPane, [single.el, noteEl]);
    } else {
      single = null;
      const els = rows.map((e) => {
        let r = rowsByKey.get(e.key);
        if (!r || r.e !== e) rowsByKey.set(e.key, (r = createRow(e, ctx)));
        r.draw();
        return r.el;
      });
      setChildren(rowsEl, els);
      const t = totals(rows);
      const firstReady = rows.find((e) => stateOf(e) === 'ready');
      const said = footWords(t, freeWords(space(), firstReady?.dest?.root ?? roots().find((r) => r.main)?.id));
      setText(needsWords, said.needs);
      needs.hidden = !said.needs;
      setFacts(summaryFacts, said.facts);
      const m = mainOf(t);
      setText(mainWords, m.words);
      arrow.classList.toggle('is-hidden', m.act !== 'download');
      setDisabled(main, Boolean(m.why), m.why);
      setChildren(linkPane, [rowsEl, fieldRow, noteEl, foot]);
    }
    // Focus that was on what went stays in the pane, never the page's.
    const moved = regainIn && !box.contains(document.activeElement);
    regainIn = false;
    if ((had && !had.isConnected) || moved) regain(hadRow, hadAt);
    // A row held while it had no control gives focus to the one it has again.
    else if (had?.matches('.add-row')) rowControl(had)?.focus({ preventScroll: true });
  });

  // regain puts focus back in the Link tab: on the row it was in, else the
  // × of the row in its place, else Download, one link's own control or the
  // field. A row with no control yet (being looked up) holds it itself.
  function regain(hadRow, hadAt) {
    let to = null;
    if (hadRow && rowsEl.isConnected) {
      const row = hadRow.isConnected ? hadRow : rowsEl.children[Math.min(hadAt, rowsEl.children.length - 1)];
      if (row) {
        to = row === hadRow ? rowControl(row) : row.querySelector('.add-leave') ?? rowControl(row);
        if (!to) {
          row.tabIndex = -1;
          row.addEventListener('blur', () => row.removeAttribute('tabindex'), { once: true });
          to = row;
        }
      }
    }
    to ??= rowsEl.isConnected ? main : (single?.el.isConnected && rowControl(single.el)) || field;
    to.focus();
  }

  // A service's wait counts down on its rows.
  let ticking = null;
  const tick = () => {
    const waiting = list.rows().some((e) => e.state === 'looking');
    if (!waiting || !hosts.some((x) => x.waitUntil && new Date(x.waitUntil) > Date.now())) {
      clearInterval(ticking);
      ticking = null;
    }
    draw();
  };
  app.on('host.changed', (d) => {
    hosts = [...hosts.filter((x) => x.host !== d.host), d];
    if (d.waitUntil && !ticking) ticking = setInterval(tick, 1000);
    draw();
  });
  for (const s of [app.stores.roots, app.stores.space, app.stores.kinds]) s.subscribe(() => draw());

  // ── Giving it links ───────────────────────────────────────────────────
  // take lists the links text holds. typed says they are the person's own
  // (a paste, a drop, what they typed while nothing was given); a text
  // naming modelgrimoire: is handed, held until the person asks. It answers
  // whether any link was found.
  async function take(text, { typed = false, held: hold = false } = {}) {
    if (!text?.trim()) return false;
    const held = hold || handedIn(text);
    let found;
    try {
      found = await app.api.send('POST', '/api/links', { text });
    } catch (err) {
      note = err instanceof ApiError ? err.message : 'The links couldn’t be read.';
      draw();
      return false;
    }
    if (held) given = true;
    note = found.more ? moreWords(MOST) : '';
    if (!found.items?.length) {
      note = 'No links to models in that. Paste links from Civitai, Hugging Face or ModelScope, or a link to a file.';
      draw();
      return false;
    }
    list.add(found.items, { typed: typed && !held, held });
    return true;
  }

  // giveLinks takes a workflow's links: never typed, and from now until the
  // box is put away only what the person pastes or drops is. Search's aren't
  // given (give false): what is typed after them is the person's.
  async function giveLinks(links, { give = true } = {}) {
    if (give) given = true;
    const ok = await take(links.join('\n'), { typed: false });
    if (ok) {
      showTab('link');
      open({ focus: false });
    }
    return ok;
  }

  // What the person does in the field: a paste is theirs; a link typed is
  // theirs while nothing has been given to the box.
  field.addEventListener('paste', (ev) => {
    const text = ev.clipboardData?.getData('text/plain') ?? '';
    if (!text.trim()) return;
    ev.preventDefault();
    take(text, { typed: true }).then((ok) => ok && (field.value = ''));
  });
  field.addEventListener('drop', (ev) => {
    if (ev.dataTransfer?.types?.includes('Files')) return; // the window's drop
    const text = ev.dataTransfer?.getData('text/plain') ?? '';
    if (!text.trim()) return;
    ev.preventDefault();
    take(text, { typed: true });
  });
  const typedIn = () => {
    const text = field.value;
    if (!text.trim()) return;
    take(text, { typed: !given }).then((ok) => ok && field.value === text && (field.value = ''));
  };
  // Not for a key held down: the Enter that opened the box, still down,
  // would take what was left in its field.
  field.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Enter' || ev.isComposing) return;
    ev.preventDefault();
    if (!ev.repeat) typedIn();
  });
  field.addEventListener('change', typedIn);

  // ── What a row does ───────────────────────────────────────────────────
  // leave takes a link out; focus on its × goes to the row in its place
  // (regain, as the list is drawn).
  function leave(e) {
    list.remove(e);
  }

  // kindOfFolder is the reading a folder is for: a kind whose layout folder
  // holds it.
  const kindOfFolder = (e, dest) => {
    const r = firstFile(e)?.reading ?? {};
    return [r.header, r.service].filter(Boolean).find((k) => {
      const f = kinds().find((x) => x.kind === k)?.folder;
      return f && (dest.path === f || dest.path.startsWith(`${f}/`));
    }) ?? '';
  };
  function choose(e, dest, kind = '') {
    e.dest = dest;
    e.placed = true; // ticking a repo's files keeps it
    e.failed = null;
    e.take = true;
    e.kind = kind || kindOfFolder(e, dest) || e.kind;
    list.touch();
  }

  async function another(e, anchor) {
    const f = firstFile(e);
    let tree = [];
    try {
      tree = (await app.api.get('/api/tree')).items;
    } catch {
      // The subfolders offered are only those typed.
    }
    const got = await chooseFolder({ title: titleOf(e), file: f.name, size: Math.max(0, f.size), host: f.host, kind: e.kind || f.kind, base: f.base, reading: f.reading },
      { roots: roots(), tree, kinds: kinds(), space: space(), siteName: serviceName(e.res.source) ?? '' });
    if (anchor?.isConnected) anchor.focus({ preventScroll: true });
    if (!got) return;
    if (got.remember) {
      try {
        const { items } = await app.api.get('/api/destinations');
        await app.api.send('PUT', '/api/destinations', { items: [...(items ?? []), got.remember] });
      } catch (err) {
        app.problem(err instanceof ApiError ? err.message : 'The folder couldn’t be remembered.');
      }
    }
    choose(e, got.dest, got.kind);
  }

  async function act(e, action) {
    if (action === 'again') return list.again((x) => x === e);
    if (action === 'downloads') return app.go('#/downloads');
    if (action === 'accounts') return app.go('#/settings/accounts');
    if (action === 'show') {
      const f = firstFile(e)?.here?.folder;
      if (f) app.go(route('library', { item: 'folder', root: f.root, path: f.path }));
      return;
    }
    if (action === 'page') {
      const r = e.state === 'failed' ? e.error : e.failed ?? filesOf(e).map((i) => e.res.files[i].refused).find(Boolean);
      if (!r?.link) return;
      await openPage(app, r.link);
    }
  }

  // leaveTheRest takes out the rows left once none can be downloaded (what
  // Download leaves behind, failures and all) and puts the box away: the
  // rows said why each was left, so nothing more is said.
  function leaveTheRest() {
    for (const e of list.rows()) list.remove(e);
    putAway();
  }

  // ── Download ──────────────────────────────────────────────────────────
  // download queues the rows that are ready, each with every file it names;
  // a row queued leaves the list. Whether they start at once is Settings ›
  // Downloads' (the API's start left out). With nothing left, the box
  // closes: the queue's own rows say the rest.
  async function download(rows) {
    const ready = rows.filter((e) => stateOf(e) === 'ready');
    if (!ready.length) return;
    setBusy(main, true);
    try {
      for (let i = 0; i < ready.length;) {
        const part = [];
        let n = 0;
        while (i < ready.length && (n === 0 || n + filesOf(ready[i]).length <= QUEUE_AT_ONCE)) {
          n += filesOf(ready[i]).length;
          part.push(ready[i++]);
        }
        for (const e of part) e.queueing = true;
        list.touch();
        const sent = part.flatMap((e) => filesOf(e).map((file) => ({ e, item: { resolved: e.res.id, file, dest: e.dest, kind: e.kind || undefined } })));
        // The answer's sequence: an event about a download heard before it
        // arrives is newer, and the answer gives way to it.
        let answer;
        let seq;
        try {
          ({ data: answer, seq } = await app.api.write('POST', '/api/downloads', { items: sent.map((x) => x.item) }));
        } catch (err) {
          for (const e of part) e.queueing = false;
          list.touch();
          app.problem(err instanceof ApiError ? err.message : 'The links couldn’t be added to the queue.');
          return;
        }
        const failed = new Map();
        answer.results.forEach((r, j) => {
          const { e } = sent[j];
          if (r.error && r.error.code !== 'already_queued') {
            if (!failed.has(e)) failed.set(e, r.error);
          } else if (r.download) app.putDownload(r.download, seq);
        });
        for (const e of part) {
          e.queueing = false;
          const err = failed.get(e);
          if (!err) list.queued(e);
          else if (err.code === 'expired') list.again((x) => x === e);
          else e.failed = err;
        }
        list.touch();
      }
    } finally {
      setBusy(main, false);
    }
    if (list.rows().length === 0) putAway();
  }

  // ── Opening and putting away ──────────────────────────────────────────
  let returnTo = null;
  const shown = () => !box.hidden;

  function open({ focus = true } = {}) {
    if (!shown()) returnTo = document.activeElement;
    box.hidden = false;
    opened(true);
    if (!hostsRead) {
      hostsRead = true;
      app.api.get('/api/hosts').then((d) => {
        hosts = d.items ?? [];
        draw();
      }).catch(() => {});
    }
    draw();
    if (focus === true) (tabs.chosen === 'link' && field.isConnected ? field : well.querySelector('button, input') ?? tabs.el.querySelector('[aria-selected="true"]'))?.focus();
    else if (focus === 'box' && !box.contains(document.activeElement)) (well.querySelector('.add-download, button, input') ?? field).focus({ preventScroll: true });
  }

  function putAway() {
    if (!shown()) return;
    const had = box.contains(document.activeElement);
    box.hidden = true;
    opened(false);
    given = false;
    wide = false;
    if (had && returnTo?.isConnected) returnTo.focus({ preventScroll: true });
    returnTo = null;
  }
  box.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !ev.defaultPrevented) {
      ev.preventDefault();
      putAway();
    }
  });

  // The frame's messages sit above the box: it says how tall it is. Grown
  // with its rows to the panel's height less 32 it is full, and they sit
  // beside it. What it sits in is watched too: a window made shorter or
  // taller changes the room above a box whose own size stays. It is watched
  // from the next frame, as an ancestor observed in the observer's own turn
  // can't be told of its size in that turn, which the browser reports as a
  // loop; the writes stay in the turn, before the paint, and move only the
  // messages.
  let watched = null;
  let watching = false;
  const watch = () => {
    watching = false;
    if (!box.offsetParent || box.offsetParent === watched) return;
    if (watched) sized.unobserve(watched);
    watched = box.offsetParent;
    sized.observe(watched);
  };
  const sized = new ResizeObserver(() => {
    // Put away, it has no room to measure: never full, so it opens as not.
    document.body.style.setProperty('--add-h', `${box.offsetHeight}px`);
    box.classList.toggle('is-full', Boolean(box.offsetParent) && box.offsetParent.clientHeight - box.offsetHeight < FULL);
    if (!watching && box.offsetParent !== watched) {
      watching = true;
      requestAnimationFrame(watch);
    }
  });
  sized.observe(box);

  showTab('link');

  // add.open takes {text, files, held} from a paste, a drop or a handover;
  // with none it opens the box on the Link tab, its field focused.
  // On first run, with no library folder yet, what is pasted or handed over
  // waits for the first one: the box opens with it in the frame, which shows
  // once the Library does.
  let waiting = [];
  app.stores.roots.subscribe((rs) => {
    if (!rs?.length || !waiting.length) return;
    const now = waiting;
    waiting = [];
    for (const w of now) app.run('add.open', w);
  });
  app.actions.add({ id: 'add.open', title: 'Add a model', icon: 'plus', run: async ({ text = '', files = [], held = false } = {}) => {
    if (!roots().length) {
      if (app.stores.route.get()?.place === 'first-run' && (text || files.length)) {
        waiting.push({ text, files, held });
        return;
      }
      app.problem('Add a library folder first. Downloads are saved into a library folder.', [{ label: 'Show', run: () => app.go('#/settings/library') }]);
      return;
    }
    const all = text || (files.length ? await textOf(files) : '');
    if (!all.trim()) {
      showTab('link');
      return open();
    }
    // A handover's link is handed; the rest is the person's own.
    if (await take(all, { typed: !held, held })) {
      showTab('link');
      open({ focus: 'box' });
    } else if (!shown()) {
      app.problem(note || 'No links to models in that.');
    }
  } });
  app.actions.add({ id: 'add.link', title: 'Add a model from a link', icon: 'plus', search: true, run: () => {
    showTab('link');
    open();
  } });
  // add.workflow opens the Workflow tab, on a file dropped ({file}) or with
  // the browser's file dialog.
  app.actions.add({ id: 'add.workflow', title: 'Find the models a workflow needs', icon: 'file', search: true, run: ({ file = null } = {}) => {
    showTab('workflow');
    open({ focus: false });
    if (file) workflow.read(file);
    else workflow.choose();
  } });
  app.actions.add({ id: 'add.folder', title: 'Add a folder on this PC to the library', icon: 'folder', search: true, run: () => {
    showTab('folder');
    open();
  } });
  return { shown, putAway };
}
