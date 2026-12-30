// A model's page (docs/design.md, "A model"; docs/frontend.md, "A model's
// page"): its bar (where the person came from, the star, More, its page and
// its folder), the tabs Overview, Pictures, Versions, Files and Metadata
// with Add to collection, the tab shown, and Details in the right pane (a
// sheet under 1100). One model at a time, read at once; each read numbered,
// an answer for a model left dropped. A model event for it reads it again,
// keeping the tab, the scroll and the picture shown; a part that shows what
// it showed keeps its elements (#297). Its sidebar is the Library's.

import { ApiError } from '../../core/api.js';
import { h, setChildren, setText } from '../../core/dom.js';
import { kindsWord, serviceName } from '../../core/format.js';
import { createLatest } from '../../core/insync.js';
import { debounce } from '../../core/schedule.js';
import { panelParts } from '../../frame/panel.js';
import { MODEL_TABS, format, route } from '../../frame/routes.js';
import { folderWords } from '../../frame/search.js';
import { button, iconButton, setBusy, setKey } from '../../ui/button.js';
import { empty } from '../../ui/empty.js';
import { focusables } from '../../ui/focus.js';
import { identifyFromLink } from '../../ui/identifylink.js';
import { icon } from '../../ui/icons.js';
import { openMenu } from '../../ui/menu.js';
import { bringBack, deleteDialog, moveDialog, offloadable, openOffload } from '../../ui/modeldialogs.js';
import { openPage, pageSite } from '../../ui/openpage.js';
import { createPane } from '../../ui/pane.js';
import { burst, deal, flyTo } from '../../ui/motion.js';
import { openLarge, thumb } from '../../ui/pictures.js';
import { pillTabs } from '../../ui/pilltabs.js';
import { togglePopover } from '../../ui/popover.js';
import { stateMark } from '../../ui/states.js';
import { tickBox } from '../../ui/switch.js';
import { detailsParts } from './details.js';
import { filesList, metaFilter, metadataList, versionsList } from './lists.js';
import { noteSection, overviewParts } from './overview.js';
import { createPictureKeeper, fill, gridKey, picKey, picturesParts, rove } from './pictures.js';
import { stemOf } from './words.js';

export const NOTE_MS = 600; // a note is saved this long after typing stops
export const NOTE_MAX = 16 * 1024; // in UTF-8 bytes, as the server counts
export const SAMPLES_MS = 1000; // the pictures read again while samples come
export const READING_MS = 400; // --delay-progress: "being read" shows after it
export const COPIED_MS = 1500; // how long what was copied says "Copied"

const TAB_NAMES = { overview: 'Overview', pictures: 'Pictures', versions: 'Versions', files: 'Files', metadata: 'Metadata' };

// noteBytes measures a note as the server does: in UTF-8 bytes.
export const noteBytes = (s) => new TextEncoder().encode(s).length;

// keepParts makes parts ({key, el}) container's children in order, each
// one that shows the same as the one drawn before kept: an element kept
// keeps the pointer over it, a press, a focus and a selection in it (#297).
export function keepParts(container, parts) {
  const nodes = parts.map(({ key, el, inside }) => {
    const old = container.querySelector(`:scope > [data-part="${CSS.escape(key)}"]`);
    if (inside) {
      const kept = old ?? el;
      kept.dataset.part = key;
      keepParts(kept, inside);
      return kept;
    }
    if (old === el) return el;
    el.dataset.part = key;
    return old && old.isEqualNode(el) ? old : el;
  });
  setChildren(container, nodes);
}

// tabList is the tab row: counts where they are known; Versions has none
// for a model no service is known for.
export function tabList(m, pics) {
  const unknown = !m || (m.status === 'unidentified' && !m.linked);
  const versions = m ? m.versions + (m.update?.state === 'update' ? 1 : 0) : 0;
  return MODEL_TABS.map((id) => ({
    id,
    label: TAB_NAMES[id],
    count: id === 'pictures' && pics?.items.length ? pics.items.length
      : id === 'versions' && !unknown && versions > 1 ? versions
      : id === 'files' && m?.files ? m.files : null,
  }));
}

export function modelPlace(app) {
  // Where the person came from: the last Library route shown, which Back
  // goes to where the history has nothing of the app's (the list keeps its
  // scroll and selection).
  let cameFrom = route('library', { item: 'all' });
  app.stores.route.subscribe((r) => {
    if (r.place === 'library') cameFrom = r;
  });
  const names = new Map(); // the models read here: id → name, for Back's words
  let collections = [];
  let views = null; // read once a breadcrumb names a view
  const queued = new Set(); // the updates queued from a model's page: `${id}:${name}`
  const updateKey = (m) => `${m.id}:${m.update?.name ?? ''}`;
  // An answer read before a collections.changed heard doesn't undo it: a
  // collection added meanwhile would be missing from Add to collection.
  const newer = createLatest();
  const readCollections = () => app.api.read('/api/collections').then(({ data, seq }) => {
    if (!newer('collections', seq)) return;
    collections = data.items;
    app.emit('model.collections');
  }, () => {});
  app.on('loaded', readCollections);
  app.on('collections.changed', (d, ev) => {
    if (!newer('collections', ev.id)) return;
    collections = d.items;
    app.emit('model.collections');
  });


  const kindLabel = (id) => app.stores.kinds.get().find((k) => k.kind === id)?.label ?? (id ? id.charAt(0).toUpperCase() + id.slice(1) : '');
  const roots = () => app.stores.roots.get() ?? [];
  const place = (folder) => (folder ? folderWords(folder, roots()) || roots().find((r) => r.id === folder.root)?.label || '' : '');
  const driveOf = (root) => app.stores.space.get().find((x) => x.root === root)?.drive ?? '';

  // crumbOf names the Library route the person came from, for Back's words.
  function crumbOf(r) {
    const c = { route: r };
    switch (r.item) {
      case 'favourites':
        return { ...c, label: 'Favourites', icon: 'star' };
      case 'recent':
        return { ...c, label: 'Recently added', icon: 'clock' };
      case 'kind':
        return { ...c, label: kindsWord(kindLabel(r.tab)), kind: r.tab };
      case 'view':
        if (!views) {
          views = [];
          app.api.get('/api/views').then((v) => {
            views = v.items;
            app.emit('model.collections');
          }, () => {});
        }
        return { ...c, label: views.find((v) => v.id === r.id)?.name ?? 'A view', icon: 'filter' };
      case 'collection':
        return { ...c, label: collections.find((x) => x.id === r.id)?.name ?? 'A collection', icon: 'collection' };
      case 'folder':
        return { ...c, label: place({ root: r.root, path: r.path }), icon: 'folder' };
    }
    return { ...c, label: 'All models', icon: 'layers' };
  }

  // backTo names where Back goes, for its tooltip and the words of a model
  // that is gone.
  function backTo(r) {
    switch (r.place) {
      case 'library':
        return crumbOf(r).label;
      case 'model':
        return names.get(r.id) ?? 'the model before';
      case 'downloads':
        return { history: 'History', log: 'the Log' }[r.item] ?? 'Downloads';
      case 'tidy':
        return 'Tidy up';
      case 'activity':
        return 'Activity';
      case 'settings':
        return 'Settings';
    }
    return 'the Library';
  }

  // A route made in code ("open this model") names no tab: that is the
  // Overview, as its address is.
  const tabOf = (r) => r.tab || 'overview';

  function mount(panel, r) {
    const fresh = (id, tab) => ({ id, tab, model: null, error: '', pics: null, versions: null, files: undefined, header: undefined,
      uncovered: new Set(), lastLooked: '', renaming: false, restOpen: false, metaQuery: '', copied: '', queued: false, deleting: false, reading: false, identifying: false, bringing: false });
    let s = fresh(r.id, tabOf(r));
    let asked = 0;
    let picsAsked = 0; // each read of the pictures, and the samples' answer, numbered
    let large = null; // the picture large while it shows
    let samples = { id: 0, timer: null }; // the model whose samples were asked for
    let readingTimer = null;
    let drawnTab = '';
    const offs = [];
    let note = null; // while the note is edited: {section, area, reason, saved, saving, again, composing}
    let left = false; // unmounted: what was on its way reads and draws nothing

    const keeper = createPictureKeeper(app.api, { arrived: (key, url, type) => fill(page, key, url, type) });
    keeper.show(s.id);
    const others = new Map(); // another model's first picture: id → url, '' on its way
    const otherThumb = (x) => {
      if (!x.preview) return thumb({ kind: x.kind });
      if (x.adult) return thumb({ kind: x.kind, covered: true });
      if (!others.has(x.id)) {
        others.set(x.id, '');
        app.api.blob(`/api/models/${x.id}/pictures/0`).then((b) => {
          if (!others.has(x.id) || others.get(x.id)) return;
          others.set(x.id, URL.createObjectURL(b));
          draw();
        }, () => {});
      }
      return thumb({ kind: x.kind, src: others.get(x.id) });
    };
    const freeOthers = () => {
      for (const u of others.values()) if (u) URL.revokeObjectURL(u);
      others.clear();
    };

    // Back goes where the page was opened from: the route shown before this
    // model's, stepped back to in the history, so the list or the place left
    // is as it was and Forward comes here again; opened by a link or after a
    // reload, the Library route shown last. A tab chosen takes the place of
    // the one before in the history, so the browser's Back, the mouse's and
    // Alt+← leave the page as this Back does, rather than step through tabs.
    const from = () => app.before((x) => x.place !== 'model' || x.id !== s.id);
    const goBack = () => {
      const b = from();
      if (!b || !app.back(b.steps)) app.go(cameFrom);
    };
    const backButton = iconButton('arrowLeft', 'Back', { class: 'model-back', onclick: () => goBack() });

    // The bar, the tabs and the pane: made once, changed in place.
    const star = iconButton('star', 'Add to Favourites', { 'aria-pressed': 'false', onclick: () => toggleFavourite() });
    const more = iconButton('more', 'More', { 'aria-haspopup': 'menu', action: 'model.menu', class: 'model-more', onclick: () => openMore() });
    const pane = createPane({ label: 'Details' });
    pane.el.classList.add('model-pane');
    const detailsPill = button('Details', { kind: 'pill', class: 'model-details-pill', onclick: () => pane.sheet.toggle() });
    // Its page on its service, in words, so it is seen: "Open on Civitai".
    const pageButton = button('Open its page', { kind: 'pill', icon: 'external', class: 'model-page-link', onclick: () => openLink() });
    const revealButton = iconButton('folder', 'Show in folder', { onclick: () => reveal() });
    const tabs = pillTabs({ label: 'Model', tabs: tabList(null, null), chosen: s.tab, onchange: (tab) => app.go(route('model', { id: s.id, tab }), { replace: true }) });
    const collect = button('Add to collection', { kind: 'pill', icon: 'plus', 'aria-haspopup': 'dialog', onclick: () => openCollect() });
    // The bar's breadcrumb is the model's name alone: Back, before it, goes
    // where the page was opened from and names it.
    const parts = panelParts({ crumbs: [{ label: '' }], buttons: [star, more], switches: [detailsPill, pageButton, revealButton], tabs: tabs.el, tools: [collect], pane: pane.el }, app.go);
    const page = h('div', { class: 'model-page scrolls' });
    parts.list.append(page);
    parts.bar.classList.add('model-bar');
    parts.bar.prepend(backButton);
    panel.replaceChildren(...parts.parts);

    // The Metadata tab's filter: one field while the page shows, drawn in
    // each time, so typing keeps its focus and caret as the keys narrow.
    // Esc clears it, then leaves it.
    const { el: metaFilterRow, input: metaFind } = metaFilter();
    const filterKeys = (q) => {
      metaFind.value = q;
      s.metaQuery = q;
      draw();
    };
    metaFind.addEventListener('input', () => filterKeys(metaFind.value));
    metaFind.addEventListener('keydown', (ev) => {
      if (ev.key !== 'Escape' || !metaFind.value) return;
      ev.preventDefault();
      ev.stopPropagation();
      filterKeys('');
    });

    const covered = (p) => p.cover && !s.uncovered.has(picKey(p));
    const act = {
      covered,
      collections: () => collections,
      kindLabel,
      kindRoute: (k) => route('library', { item: 'kind', tab: k }),
      // Settings › Library's Folder layout: Forge's names a LoRA in a prompt.
      layout: () => app.stores.settings.get()?.settings?.library?.layout ?? '',
      collectionHref: (c) => format(c.favourites ? route('library', { item: 'favourites' }) : route('library', { item: 'collection', id: c.id })),
      place,
      drive: driveOf,
      serviceName,
      thumbOf: otherThumb,
      renameField: () => renaming.el,
      metaFilter: () => metaFilterRow,
      clearMetaFilter: () => {
        filterKeys('');
        metaFind.focus();
      },
      noticeActions: (n) => ({
        update: [{ label: 'Skip', kind: 'ghost', run: () => skipUpdate() }, { label: n.name ? `Download ${n.name}` : 'Download it', kind: 'chosen', tip: n.tip, run: () => downloadUpdate() }],
        queued: [{ label: 'Show in Downloads', kind: 'ghost', run: () => app.go('#/downloads') }],
        // The likely next step is the pill, after the ghost: Identify
        // until it has been looked up, then a link, as a second look-up
        // finds nothing new until the service has the file. A press keeps
        // the order, so Identify doesn't move while it runs.
        unidentified: n.lookedUp
          ? [{ label: 'Identify', kind: 'ghost', busy: s.identifying, run: () => identify() }, { label: 'From a link…', kind: 'chosen', run: () => fromLink() }]
          : [{ label: 'From a link…', kind: 'ghost', run: () => fromLink() }, { label: 'Identify', kind: 'chosen', busy: s.identifying, run: () => identify() }],
        missing: [{ label: 'Open Tidy up', kind: 'ghost', run: () => app.go('#/tidy/missing') }],
        offloaded: [{ label: 'Bring back', kind: 'chosen', busy: s.bringing, run: () => bringBackOne() }],
      }[n.kind] ?? []),
    };

    // ── Drawing ─────────────────────────────────────────────────────────
    function drawBar() {
      const m = s.model || null;
      const name = m?.name ?? (s.model === false ? 'A model that isn’t there' : '');
      const crumbs = panelParts({ crumbs: [{ label: name }] }, app.go).bar.querySelector('.crumbs');
      const old = parts.bar.querySelector('.crumbs');
      if (!old.isEqualNode(crumbs)) old.replaceWith(crumbs);
      const was = from();
      const back = `Back to ${backTo(was?.route ?? cameFrom)}`;
      if (backButton.getAttribute('aria-label') !== back) {
        backButton.setAttribute('aria-label', back);
        backButton.dataset.tip = back;
      }
      // Alt+← is Back's key only while Back is one step back: past a step
      // of this model's own (its address with another tab, followed by
      // hand), it steps through that first.
      setKey(backButton, was?.steps === 1 ? 'app.back' : '');
      const fav = Boolean(m?.favourite);
      star.setAttribute('aria-pressed', String(fav));
      star.setAttribute('aria-label', fav ? 'Remove from Favourites' : 'Add to Favourites');
      star.dataset.tip = star.getAttribute('aria-label');
      star.classList.toggle('is-favourite', fav);
      if (!star.firstChild.classList.contains(fav ? 'icon-starOn' : 'icon-star')) {
        // Put in Favourites while its page shows, the star pops (motion.css).
        const shape = icon(fav ? 'starOn' : 'star');
        if (fav && star.dataset.was === `${m.id}:false`) {
          shape.classList.add('is-popping');
          burst(shape, { colour: '--working' });
        }
        star.firstChild.replaceWith(shape);
      }
      star.dataset.was = `${m?.id}:${fav}`;
      const service = serviceName(m?.source);
      pageButton.hidden = !m?.service?.page;
      setText(pageButton.lastChild, service ? `Open on ${service}` : 'Open its page');
      pageButton.dataset.tip = service ? `Open its page on ${service}` : 'Open its page';
      for (const b of [star, more, revealButton, collect]) b.hidden = !m;
      detailsPill.hidden = !m || s.tab !== 'overview';
      pageButton.hidden ||= !m;
    }

    // draw draws the page as the state has it. A focused control the
    // redraw takes away or hides hands focus to the one in its place
    // (docs/frontend.md, "Accessibility"): the one drawn for the same act or
    // with the same words in the same part; where another tab or state took
    // the page, the tab chosen (else the page's first control); else the
    // one at its index. Focus moved on purpose while drawing stays.
    function draw() {
      const had = panel.contains(document.activeElement) ? document.activeElement : null;
      const root = had && [page, pane.body].find((r) => r.contains(had));
      const at = root ? focusables(root).indexOf(had) : -1;
      const part = had?.closest('[data-part]')?.dataset.part;
      const words = had?.textContent;
      const was = drawnTab;
      drawNow();
      const now = document.activeElement;
      if (!had || (now !== had && now && now !== document.body)) return;
      if (now === had && had.isConnected && shows(had)) return;
      const live = root && shows(root) ? focusables(root) : [];
      const next = (had.dataset.act && live.find((el) => el.dataset.act === had.dataset.act))
        || (part && live.find((el) => el.closest('[data-part]')?.dataset.part === part && el.textContent === words))
        || (drawnTab === was && at >= 0 && live[Math.min(at, live.length - 1)])
        || [tabs.el.querySelector('[aria-selected="true"]')].find((el) => el && shows(el))
        || focusables(page)[0];
      next?.focus({ preventScroll: true });
    }
    const shows = (el) => !el.closest('[hidden], [inert]') && el.checkVisibility?.() !== false;

    function drawNow() {
      drawBar();
      const m = s.model;
      tabs.update(tabList(m || null, s.pics), s.tab);
      // Gone, or not read: no tabs to choose.
      parts.tabRow.hidden = m === false || Boolean(s.error);
      if (m === null) {
        pane.el.hidden = true;
        panel.closest('.frame')?.classList.remove('has-pane');
        if (s.error) return show('error', () => empty({ title: 'This model couldn’t be read', words: s.error, main: { label: 'Try again', run: () => read() } }));
        return show('reading', () => h('p', { class: 'model-reading-line', 'aria-live': 'polite' }, s.reading ? stateMark('working', 'Reading its details…') : ''));
      }
      if (m === false) {
        pane.el.hidden = true;
        panel.closest('.frame')?.classList.remove('has-pane');
        return show('gone', () => empty({ title: 'This model isn’t in the library any more', words: 'It was deleted, or its file left the library.', main: { label: backButton.getAttribute('aria-label'), run: () => goBack() } }));
      }
      // Details is the Overview's (the boards draw no pane on the others).
      const withPane = s.tab === 'overview';
      if (!withPane) pane.sheet.putAway();
      pane.el.hidden = !withPane;
      detailsPill.hidden = !withPane;
      if (withPane) keepParts(pane.body, detailsParts(s, act));
      // Messages sit left of Details while it shows beside the page.
      panel.closest('.frame')?.classList.toggle('has-pane', withPane);
      if (s.tab === 'overview') drawOverview();
      else if (s.tab === 'pictures') drawInto('pictures', picturesParts(s, act, keeper));
      else if (s.tab === 'versions') drawInto('versions', keyed(versionsList(s, act)));
      else if (s.tab === 'files') {
        // While the file is renamed its field stays as it is; drawn, it
        // takes focus, its stem chosen.
        if (!renaming.el?.isConnected) {
          drawInto('files', keyed(filesList(s, act)));
          if (renaming.el?.isConnected) {
            renaming.input.focus();
            renaming.input.select();
          }
        }
      } else drawInto('metadata', keyed(metadataList(s, act)));
      for (const g of page.querySelectorAll('.model-strip, .model-grid')) rove(g, s.lastLooked);
      large?.update(s.pics?.items ?? []);
    }
    // show puts a state of the whole page (being read, gone, can't be read)
    // in the page once.
    function show(kind, make) {
      if (drawnTab !== kind || kind === 'reading') {
        drawnTab = kind;
        page.replaceChildren(make());
      }
    }
    const keyed = (els) => els.map((el, i) => ({ key: String(i), el }));
    // drawInto draws a tab's parts into its own container; another tab
    // starts at the top.
    function drawInto(tab, list) {
      let box = page.firstElementChild;
      if (drawnTab !== tab || !box) {
        drawnTab = tab;
        box = h('div', { class: `model-tab model-${tab}` });
        page.replaceChildren(box);
        page.scrollTop = 0;
        keepParts(box, list);
        return dealt(box);
      }
      keepParts(box, list);
    }
    // dealt deals a tab's parts as it is first drawn: what is beside the
    // first picture, a list's rows, else each part.
    function dealt(box) {
      deal([...box.children].flatMap((el) => (el.matches('.model-top') ? [...el.querySelector('.model-top-words').children] : el.matches('.model-strip, .model-grid') ? [...el.children] : [el])));
    }
    function drawOverview() {
      let box = page.firstElementChild?.firstElementChild;
      const first = drawnTab !== 'overview' || !box;
      if (first) {
        drawnTab = 'overview';
        box = h('div', { class: 'model-reading' });
        page.replaceChildren(h('div', { class: 'model-tab model-overview' }, box));
        page.scrollTop = 0;
      }
      const list = overviewParts(s, act, keeper);
      const kept = note?.section;
      list.push({ key: 'note', el: kept ?? noteSection(s.model.note, { editing: false }) });
      keepParts(box, list);
      if (first) dealt(box);
    }
    const drawSoon = debounce(draw, 0);

    // ── Reading ─────────────────────────────────────────────────────────
    async function read() {
      const n = ++asked;
      const id = s.id;
      clearTimeout(readingTimer);
      if (!s.model) readingTimer = setTimeout(() => {
        s.reading = true;
        if (!s.model) draw();
      }, READING_MS);
      const p = ++picsAsked;
      try {
        const [m, pics, versions] = await Promise.all([
          app.api.get(`/api/models/${id}`),
          app.api.get(`/api/models/${id}/pictures`).catch(() => null),
          app.api.get(`/api/models/${id}/versions`).catch(() => null),
        ]);
        if (n !== asked) return;
        clearTimeout(readingTimer);
        s.model = m;
        names.set(m.id, m.name);
        s.error = '';
        s.queued = queued.has(updateKey(m));
        takePictures(pics, p);
        s.versions = versions;
        // The tab shown's own list read again with it; the others' when
        // next shown.
        if (s.tab !== 'files') s.files = undefined;
        if (s.tab !== 'metadata') s.header = undefined;
        app.stores.driveRoot.set(m.folder?.root ?? '');
        draw();
        readTab();
        fetchSamples();
      } catch (err) {
        if (n !== asked) return;
        clearTimeout(readingTimer);
        if (err.status === 404) s.model = false;
        else if (!s.model) s.error = err.message;
        else app.problem(err.message);
        draw();
      }
    }
    // takePictures takes the pictures read or fetched as the nth ask, unless
    // a later one has answered: the samples' answer is newer than a read sent
    // before it.
    function takePictures(pics, n) {
      if (!pics || n !== picsAsked) return false;
      s.pics = pics;
      keeper.keep(pics.items);
      return true;
    }
    async function readTab() {
      const what = { files: 'files', metadata: 'header' }[s.tab];
      if (!what || !s.model) return;
      const n = asked;
      const id = s.id;
      const into = what === 'files' ? 'files' : 'header';
      try {
        const got = await app.api.get(`/api/models/${id}/${what}`);
        if (n !== asked) return;
        s[into] = what === 'files' ? got : got.header;
      } catch (err) {
        if (n !== asked) return;
        s[into] = { error: err.message };
      }
      draw();
    }
    async function readPictures() {
      const n = asked;
      const p = ++picsAsked;
      const pics = await app.api.get(`/api/models/${s.id}/pictures`).catch(() => null);
      if (n === asked && takePictures(pics, p)) draw();
    }
    // fetchSamples asks for the model's samples once while it shows: the
    // route answers once all have come or failed, so its pictures are read
    // again each second until then.
    async function fetchSamples() {
      const pics = s.pics;
      if (!pics?.fetch || samples.id === s.id || !pics.items.some((p) => p.from === 'sample' && !p.ready)) return;
      const mine = { id: s.id, timer: setInterval(readPictures, SAMPLES_MS) };
      samples = mine;
      const got = await app.api.send('POST', `/api/models/${mine.id}/pictures/fetch`, {}).catch(() => null);
      clearInterval(mine.timer);
      if (samples !== mine || s.id !== mine.id || !got) return;
      takePictures(got, ++picsAsked);
      draw();
    }

    // ── The note ────────────────────────────────────────────────────────
    // Edited in place: saved NOTE_MS after typing stops, one save at a time,
    // never mid-word in an IME; it closes when focus leaves it, once saved.
    function editNote() {
      if (!s.model || note) return;
      const area = h('textarea', { class: 'model-note-field', 'aria-labelledby': 'model-note-head', rows: '4', spellcheck: 'true' });
      area.value = s.model.note ?? '';
      const reason = h('p', { class: 'field-reason selectable', hidden: true });
      const section = noteSection('', { editing: true, field: h('div', { class: 'model-note-edit' }, area, reason) });
      const n = { section, area, reason, saved: area.value, saving: null, composing: false, id: s.id };
      note = n;
      const save = debounce(() => saveNote(n), NOTE_MS);
      note.save = save;
      area.addEventListener('compositionstart', () => (note.composing = true));
      area.addEventListener('compositionend', () => {
        note.composing = false;
        save();
      });
      area.addEventListener('input', () => {
        if (!note.composing) save();
      });
      area.addEventListener('keydown', (ev) => {
        if (ev.key === 'Escape') {
          ev.preventDefault();
          ev.stopPropagation();
          note.back = true;
          area.blur();
        }
      });
      area.addEventListener('blur', () => {
        save.flush();
        closeNote();
      });
      draw();
      area.focus();
      // The draw may have handed focus to the field already, without a scroll,
      // and focusing it again scrolls nothing: the taller field is brought
      // into view here.
      area.scrollIntoView({ block: 'nearest' });
      area.setSelectionRange(area.value.length, area.value.length);
    }
    // saveNote saves the note n, which its field was made for: a save that
    // waited for one on its way is sent after the page has gone on to
    // another model, for the model it was typed on.
    async function saveNote(n) {
      if (n.composing) return;
      const text = n.area.value;
      if (noteBytes(text) > NOTE_MAX) {
        sayNote(n, 'Your note is too long: keep it under 16 KB.');
        return;
      }
      if (text === n.saved) return closeNote(n);
      if (n.saving) {
        n.again = true;
        return;
      }
      n.saving = app.api.send('PATCH', `/api/models/${n.id}`, { note: text });
      try {
        const m = await n.saving;
        n.saved = text;
        sayNote(n, '');
        if (m && s.id === n.id) s.model = { ...m, collections: m.collections ?? s.model?.collections };
      } catch (err) {
        sayNote(n, err instanceof ApiError ? err.message : 'Your note couldn’t be saved.');
      } finally {
        n.saving = null;
      }
      if (n.again) {
        n.again = false;
        return saveNote(n);
      }
      closeNote(n);
    }
    function sayNote(n, why) {
      n.reason.textContent = why;
      n.reason.hidden = !why;
      if (why) n.area.setAttribute('aria-invalid', 'true');
      else n.area.removeAttribute('aria-invalid');
    }
    // closeNote shows the note's words again once it is saved and focus has
    // left it; left by Esc, the words take focus where the field had it. A
    // note the page has gone on from has nothing to close.
    function closeNote(n = note) {
      if (!n || n !== note || n.saving || document.activeElement === n.area || n.area.value !== n.saved || !n.reason.hidden) return;
      note = null;
      if (s.model && s.id === n.id) {
        s.model = { ...s.model, note: n.saved };
        draw();
        const fell = !document.activeElement || document.activeElement === document.body;
        if (n.back && fell) page.querySelector('[data-act="note"]')?.focus({ preventScroll: true });
      }
    }

    // ── Rename ──────────────────────────────────────────────────────────
    // The file's name becomes a mono field where its words are, the stem
    // chosen and the extension after it; Enter renames, Esc puts it back,
    // and it closes when focus leaves it.
    const renaming = { el: null, input: null, reason: null, busy: false };
    function startRename() {
      const m = s.model;
      if (!m || m.shards > 1 || m.state === 'missing') return false;
      if (s.tab !== 'files') app.go(route('model', { id: s.id, tab: 'files' }), { replace: true });
      const ext = /\.[^.]+$/.exec(m.file)?.[0] ?? '';
      const input = h('input', { class: 'field-input is-mono model-rename-input', 'aria-label': 'The file’s new name', 'data-tip': 'Renames the file on disk', spellcheck: 'false', autocomplete: 'off' });
      input.value = stemOf(m.file);
      const reason = h('span', { class: 'model-rename-reason', role: 'alert', hidden: true });
      renaming.el = h('span', { class: 'model-rename' }, input, h('span', { class: 'model-rename-ext' }, ext), reason);
      renaming.input = input;
      renaming.reason = reason;
      input.addEventListener('keydown', (ev) => {
        if (ev.key === 'Escape') {
          ev.preventDefault();
          ev.stopPropagation();
          endRename();
        } else if (ev.key === 'Enter' && !ev.isComposing) {
          ev.preventDefault();
          sendRename(ext);
        }
      });
      input.addEventListener('input', () => {
        reason.hidden = true;
        input.removeAttribute('aria-invalid');
        input.dataset.tip = 'Renames the file on disk';
      });
      input.addEventListener('blur', () => setTimeout(() => !renaming.busy && document.activeElement !== input && endRename({ refocus: false })));
      s.renaming = true;
      drawnTab = '';
      draw();
      return true;
    }
    // renameWhy says why the model's file can't be renamed.
    const renameWhy = (m) => (m.shards > 1 ? 'A set of files isn’t renamed.' : 'Its file is missing.');
    async function sendRename(ext) {
      if (renaming.busy) return;
      const name = renaming.input.value.trim();
      if (!name || name === stemOf(s.model.file)) return endRename();
      renaming.busy = true;
      try {
        await app.api.send('POST', `/api/models/${s.id}/rename`, { name: name + ext });
        endRename();
      } catch (err) {
        renaming.reason.textContent = err.message;
        renaming.reason.hidden = false;
        renaming.input.setAttribute('aria-invalid', 'true');
        // The reason takes the tooltip's place under the field, which would
        // cover it.
        delete renaming.input.dataset.tip;
      } finally {
        renaming.busy = false;
      }
    }
    function endRename({ refocus = true } = {}) {
      if (!s.renaming) return;
      const had = renaming.el?.contains(document.activeElement);
      s.renaming = false;
      renaming.el = null;
      draw();
      if (refocus && had) page.querySelector('[data-act="rename"]')?.focus();
    }

    // ── Acting ──────────────────────────────────────────────────────────
    async function toggleFavourite() {
      const m = s.model;
      const fav = collections.find((c) => c.favourites);
      if (!m || !fav) return;
      // The one change shown before the server answers.
      const on = !m.favourite;
      const with_ = (yes) => ({ ...s.model, favourite: yes, collections: yes ? [...new Set([...(s.model.collections ?? []), fav.id])] : (s.model.collections ?? []).filter((c) => c !== fav.id) });
      s.model = with_(on);
      draw();
      try {
        await app.api.send('POST', `/api/collections/${fav.id}/${on ? 'add' : 'remove'}`, { ids: [m.id] });
      } catch (err) {
        if (s.model?.id === m.id) {
          s.model = with_(!on);
          draw();
        }
        app.problem(err.message);
      }
    }
    async function setCollection(c, on) {
      const m = s.model;
      if (!m) return;
      s.model = { ...m, favourite: c.favourites ? on : m.favourite, collections: on ? [...new Set([...(m.collections ?? []), c.id])] : (m.collections ?? []).filter((x) => x !== c.id) };
      draw();
      try {
        await app.api.send('POST', `/api/collections/${c.id}/${on ? 'add' : 'remove'}`, { ids: [m.id] });
      } catch (err) {
        app.problem(err.message);
        read();
      }
    }
    // Add to collection: the collections, each ticked where the model is in
    // it, then a field that makes one by the name typed (Enter).
    function openCollect() {
      const m = s.model;
      if (!m) return;
      const reason = h('p', { class: 'field-reason selectable', hidden: true });
      const name = h('input', { class: 'field-input', placeholder: 'New collection', 'aria-label': 'New collection', autocomplete: 'off' });
      name.addEventListener('keydown', async (ev) => {
        if (ev.key !== 'Enter' || ev.isComposing) return;
        ev.preventDefault();
        const typed = name.value.trim();
        if (!typed) return;
        try {
          const c = await app.api.send('POST', '/api/collections', { name: typed });
          await setCollection(c, true);
          name.value = '';
          reason.hidden = true;
          box.querySelector('.model-collect-list').append(rowOf(c, true));
        } catch (err) {
          reason.textContent = err.message;
          reason.hidden = false;
        }
      });
      const rowOf = (c, on) => {
        const t = tickBox({ words: c.name, checked: on, onchange: (yes) => setCollection(c, yes) });
        t.el.classList.add('model-collect-row');
        return t.el;
      };
      const box = h('div', { class: 'model-collect' },
        h('div', { class: 'popover-head' }, 'Add to collection'),
        h('div', { class: 'model-collect-list scrolls' }, collections.map((c) => rowOf(c, (m.collections ?? []).includes(c.id)))),
        h('div', { class: 'popover-sep' }),
        h('div', { class: 'model-collect-new' }, name, reason));
      togglePopover(collect, () => box, { label: 'Add to collection', width: 320 });
    }
    // More: the model's menu, as a row's in the Library (design.md, "A
    // model"). Identify is for a file no service or hand link describes;
    // Unlink and Restore both put back what it was, so share an icon and
    // never show together. Mark as adult stands on its own, where it is
    // seen, beside the list of keep and remove marks.
    function openMore() {
      const m = s.model;
      if (!m) return;
      const one = m.shards <= 1 && m.state !== 'missing';
      const why = renameWhy(m);
      const unknown = !m.identity && !m.linked && one;
      openMenu([
        [{ label: 'Move…', icon: 'folder', run: () => move() }, { label: 'Rename the file', icon: 'pencil', action: 'model.rename', disabled: !one, why, run: () => startRename() }],
        [
          unknown ? { label: 'Identify', icon: 'search', run: () => identify() } : null,
          unknown ? { label: 'Identify from a link…', icon: 'link', run: () => fromLink() } : null,
          m.linked ? { label: 'Unlink', icon: 'retry', run: () => restore() } : null,
          m.identified && !m.linked ? { label: 'Restore the previous details', icon: 'retry', run: () => restore() } : null,
        ].filter(Boolean),
        [
          { label: m.adult ? 'Unmark as adult' : 'Mark as adult', icon: 'eyeOff', run: () => markAdult() },
          { label: 'Mark', icon: 'flag', items: [
            [['Keep', 'keep'], ['Remove', 'remove'], ['Clear the mark', '']].map(([label, mark]) => ({ label, run: () => setMark(mark) })),
          ] },
        ],
        [
          m.offloaded ? { label: 'Bring back', icon: 'download', disabled: s.bringing, run: () => bringBackOne() } : null,
          offloadable(m) ? { label: 'Offload…', icon: 'tray', run: () => openOffload(app, { body: { ids: [m.id] }, place, nameOf: () => m.name }) } : null,
          { label: 'Delete…', icon: 'trash', action: 'model.delete', danger: true, run: () => remove() },
        ].filter(Boolean),
      ], { anchor: more, label: `${m.name} menu`, returnTo: more });
    }
    // setMark sets the keep or remove mark ('' clears it); the page shows
    // none, so nothing is drawn again.
    function setMark(mark) {
      if (s.model) app.api.send('POST', '/api/models/mark', { ids: [s.model.id], mark }).catch((err) => app.problem(err.message));
    }
    async function move() {
      const m = s.model;
      if (!m) return;
      const ids = [m.id];
      const ranked = await app.api.send('POST', '/api/models/places', { ids }).then((p) => p.folders ?? [], () => []);
      const dest = await moveDialog({
        title: `Move ${m.name}`,
        ranked,
        place,
        labels: roots().length > 1 ? roots().map((x) => x.label) : [],
        preview: (d) => app.api.send('POST', '/api/models/move/preview', { ids, dest: d }),
        thumbOf: () => squareThumb(),
      });
      if (!dest) return;
      try {
        await app.api.send('POST', '/api/models/move', { ids, dest });
      } catch (err) {
        app.problem(err.message);
      }
    }
    async function remove() {
      const m = s.model;
      if (!m) return;
      let pv;
      try {
        pv = await app.api.send('POST', '/api/models/delete/preview', { ids: [m.id] });
      } catch (err) {
        return app.problem(err.message);
      }
      const yes = await deleteDialog(pv, { name: m.name, nameOf: () => m.name, drive: driveOf(m.folder.root), place, roots: roots(), thumbOf: () => squareThumb() });
      if (!yes) return;
      try {
        s.deleting = true;
        await app.api.send('POST', '/api/models/delete', { ids: [m.id], confirm: pv.confirm, forGood: yes.forGood });
      } catch (err) {
        s.deleting = false;
        app.problem(err.message);
      }
    }
    const squareThumb = () => {
      const p = s.pics?.items[0];
      return thumb({ kind: s.model?.kind, src: p && !covered(p) ? keeper.urlOf(p) : '', covered: Boolean(p && covered(p)) });
    };
    async function markAdult() {
      const m = s.model;
      if (!m) return;
      try {
        s.model = { ...(await app.api.send('PATCH', `/api/models/${m.id}`, { adult: !m.adult })) };
        draw();
        readPictures();
      } catch (err) {
        app.problem(err.message);
      }
    }
    // Identify shows it is running on the page, its button busy and the
    // notice saying so, until its job ends; the model is read again then,
    // as a look-up that finds nothing changes only whether it was looked up.
    async function identify() {
      const m = s.model;
      if (!m || s.identifying) return;
      const mine = s;
      s.identifying = true;
      draw();
      try {
        const { job } = await app.api.send('POST', '/api/models/identify', { ids: [m.id] });
        await app.jobEnded(job);
      } catch (err) {
        app.problem(err.message);
      }
      if (left || mine !== s) return;
      s.identifying = false;
      draw();
      read();
    }
    // Bring back, once while its job runs: the job's message says whether
    // the file is in the queue.
    async function bringBackOne() {
      const m = s.model;
      if (!m || s.bringing) return;
      const mine = s;
      s.bringing = true;
      draw();
      const job = await bringBack(app, { ids: [m.id] });
      if (job) await app.jobEnded(job);
      if (left || mine !== s) return;
      s.bringing = false;
      draw();
      read();
    }
    // Identify from a link: the job's message says what was found; where no
    // file at the link is this file, it stays and offers Link anyway….
    function fromLink() {
      const m = s.model;
      if (m) identifyFromLink(app, { id: m.id, name: m.file });
    }
    async function restore() {
      const m = s.model;
      if (!m) return;
      try {
        const got = await app.api.send('POST', `/api/models/${m.id}/restore`, {});
        if (s.model?.id === m.id && got) s.model = got;
        draw();
      } catch (err) {
        app.problem(err.message);
      }
    }
    async function downloadUpdate() {
      const m = s.model;
      if (!m || s.sending) return;
      s.sending = true;
      const b = page.querySelector('.notice .button-chosen');
      if (b) setBusy(b, true);
      try {
        await app.api.send('POST', `/api/models/${m.id}/update`, {});
        queued.add(updateKey(m));
        if (s.model?.id === m.id) s.queued = true;
      } catch (err) {
        app.problem(err.message);
      } finally {
        s.sending = false;
        if (b) setBusy(b, false);
      }
      draw();
      page.querySelector('.notice .button')?.focus({ preventScroll: true });
    }
    async function skipUpdate() {
      const m = s.model;
      if (!m) return;
      try {
        await app.api.send('POST', `/api/models/${m.id}/skip-update`, {});
        read();
      } catch (err) {
        app.problem(err.message);
      }
    }
    // Its own service's page opens at once; any other address after the ask.
    function openLink(url = s.model?.service?.page) {
      if (url) openPage(app, url, { ask: url !== s.model?.service?.page || !pageSite(s.model) });
    }
    function reveal(file) {
      if (!s.model) return;
      app.api.send('POST', `/api/models/${s.id}/reveal`, file ? { file } : {}).catch((err) => app.problem(err.message));
    }
    async function copy(b) {
      // A drag that selected some of a tag's words is a selection, not a
      // press: Ctrl C copies what it chose.
      const chosen = getSelection();
      if (b.matches('.model-copy-tag') && !chosen.isCollapsed && b.contains(chosen.anchorNode)) return;
      try {
        await navigator.clipboard.writeText(b.dataset.copy ?? '');
      } catch {
        return app.problem('It couldn’t be copied.');
      }
      // An icon button answers with a tick in place; the rest say "Copied",
      // drawn from the state, so a read meanwhile keeps it, until the next
      // copy or COPIED_MS.
      if (b.matches('.icon-button')) {
        b.firstChild.replaceWith(icon('check'));
        setTimeout(() => b.isConnected && b.firstChild.replaceWith(icon('copy')), COPIED_MS);
      } else {
        const mine = b.dataset.act;
        s.copied = mine;
        draw();
        setTimeout(() => {
          if (left || s.copied !== mine) return;
          s.copied = '';
          draw();
        }, COPIED_MS);
      }
    }

    // The picture large: a click on a tile opens it, a covered one is
    // uncovered first; closed, focus goes to the tile of the one last
    // looked at, which shows a ring.
    function openPicture(tileEl) {
      const items = s.pics?.items ?? [];
      const at = items.findIndex((p) => picKey(p) === tileEl.dataset.pic);
      if (at < 0) return;
      if (covered(items[at])) {
        s.uncovered.add(picKey(items[at]));
        draw();
        page.querySelector(`.model-tile[data-pic="${CSS.escape(picKey(items[at]))}"]`)?.focus();
        return;
      }
      const id = s.id;
      large = openLarge({
        items,
        at,
        fetch: (p) => app.api.blob(`/api/models/${id}/pictures/${p.index}`),
        keyOf: picKey,
        covered,
        uncover: (p) => s.uncovered.add(picKey(p)),
        lead: { on: (p) => Boolean(p.lead), set: (p, on) => chooseLead(id, p, on) },
        // Said once the picture large closes, as messages wait for the stage.
        problem: (words) => app.problem(words),
        returnTo: tileEl,
        from: tileEl,
        onClose: (last, left) => {
          large = null;
          const p = (s.pics?.items ?? [])[last];
          if (!p || s.id !== id) return;
          s.lastLooked = picKey(p);
          draw();
          (page.querySelector(`.model-tile[data-pic="${CSS.escape(s.lastLooked)}"]`) ?? tileEl).focus({ preventScroll: false });
          flyTo(left, page.querySelector(`.model-tile[data-pic="${CSS.escape(s.lastLooked)}"]`));
        },
      });
    }

    // chooseLead makes p the picture the model is shown by, or none; the
    // pictures come back in their new order (draw keeps the picture large
    // on p), unless a read sent since answers for them.
    async function chooseLead(id, p, on) {
      const path = `/api/models/${id}/lead`;
      const n = ++picsAsked;
      let pics;
      try {
        pics = on ? await app.api.send('PUT', path, { id: p.id }) : await app.api.send('DELETE', path);
      } catch (err) {
        app.problem(err.message);
        // A read sent before this was dropped as it came: read them again.
        if (s.id === id && n === picsAsked) readPictures();
        return;
      }
      if (s.id === id && takePictures(pics, n)) draw();
    }

    // One click handler for the page and the pane, by data-act.
    const onClick = (ev) => {
      const tileEl = ev.target.closest('.model-tile');
      if (tileEl) {
        if (tileEl.querySelector('.model-tile-more')) return app.go(route('model', { id: s.id, tab: 'pictures' }), { replace: true });
        return openPicture(tileEl);
      }
      const el = ev.target.closest('[data-act]');
      if (!el || el.getAttribute('aria-disabled') === 'true') return;
      const [what, arg] = el.dataset.act.split(/:(.*)/s);
      switch (what) {
        case 'fact':
          return app.go(act.kindRoute(s.model.kind));
        case 'collection':
          ev.preventDefault();
          return app.go(el.getAttribute('href'));
        case 'link':
          ev.preventDefault();
          return openLink(el.dataset.url);
        case 'note':
          return editNote();
        case 'adult':
          return markAdult();
        case 'open':
          return app.go(route('model', { id: Number(arg) }));
        case 'tab':
          pane.sheet.putAway();
          return app.go(route('model', { id: s.id, tab: arg }), { replace: true });
        case 'identify':
          return identify();
        case 'update':
          return downloadUpdate();
        case 'downloads':
          return app.go('#/downloads');
        case 'rename':
          return startRename();
        case 'move':
          return move();
        case 'reveal':
          return reveal(arg);
        case 'copy':
          return copy(el);
        case 'rest':
          s.restOpen = !s.restOpen;
          return draw();
        case 'reread':
          return read();
        case 'pictures-setting':
          return app.go('#/settings/pictures');
      }
    };
    page.addEventListener('click', onClick);
    pane.body.addEventListener('click', onClick);
    // A description's link pressed with the wheel asks first too: left to
    // the browser, it would open the address in a tab without the ask.
    const onAuxClick = (ev) => {
      if (ev.button !== 1) return;
      const el = ev.target.closest('[data-act="link"]');
      if (!el) return;
      ev.preventDefault();
      openLink(el.dataset.url);
    };
    page.addEventListener('auxclick', onAuxClick);
    pane.body.addEventListener('auxclick', onAuxClick);
    // Words that act on a press (the note's, a tag that copies) are
    // buttons for the keys too: Enter and Space press them.
    page.addEventListener('keydown', (ev) => {
      if (gridKey(ev)) return ev.preventDefault();
      if ((ev.key === 'Enter' || ev.key === ' ') && ev.target.matches('[role="button"][data-act]:not(button)')) {
        ev.preventDefault();
        ev.target.click();
      }
    });

    // ── Events ──────────────────────────────────────────────────────────
    offs.push(app.on('models.changed', (d) => {
      if (d.ids.includes(s.id) || s.versions?.items.some((v) => d.ids.includes(v.id))) read();
    }));
    offs.push(app.on('models.removed', (d) => {
      if (!d.ids.includes(s.id)) return;
      asked++;
      large?.close();
      if (s.deleting) return app.go(from()?.route ?? cameFrom, { replace: true });
      s.model = false;
      draw();
    }));
    // A look-up that finds nothing for a model sends no model event, as only
    // whether it was looked up changes: an unidentified model shown is read
    // again when any look-up ends (its own Identify reads it as it ends).
    offs.push(app.on('job.done', (j) => {
      if (/^identify/.test(j.kind ?? '') && s.model?.status === 'unidentified' && !s.identifying) read();
    }));
    offs.push(app.on('model.collections', () => drawSoon()));
    offs.push(app.on('collections.changed', () => s.model && read()));
    offs.push(app.on('outputs.read', () => s.model && readPictures()));
    offs.push(app.on('settings.changed', () => s.model && readPictures()));
    offs.push(app.on('loaded', () => read()));
    offs.push(app.stores.ui.subscribe(() => s.model && drawSoon()));
    offs.push(app.stores.settings.subscribe(() => s.model && drawSoon()));
    if (!collections.length) readCollections();

    draw();
    read();

    return {
      update(next) {
        if (next.id !== s.id) {
          note?.save.flush();
          note = null;
          large?.close();
          clearInterval(samples.timer);
          samples = { id: 0, timer: null };
          s = fresh(next.id, tabOf(next));
          metaFind.value = '';
          keeper.show(s.id);
          freeOthers();
          drawnTab = '';
          draw();
          read();
          return;
        }
        if (tabOf(next) === s.tab) return;
        if (s.renaming && tabOf(next) !== 'files') endRename({ refocus: false });
        s.tab = tabOf(next);
        draw();
        if ((s.tab === 'files' && s.files === undefined) || (s.tab === 'metadata' && s.header === undefined)) readTab();
      },
      unmount() {
        left = true;
        panel.closest('.frame')?.classList.remove('has-pane');
        asked++;
        note?.save.flush();
        large?.close();
        clearInterval(samples.timer);
        clearTimeout(readingTimer);
        drawSoon.cancel();
        for (const off of offs) off();
        keeper.freeAll();
        freeOthers();
      },
      context: () => ({ place: 'model', model: s.model || null }),
      home: () => tabs.el.querySelector('[aria-selected="true"]'),
      sheet: () => (pane.el.hidden ? null : pane.sheet),
      keys: {
        delete: () => (s.model ? (remove(), true) : false),
        // F2 answers: the rename, or why there can't be one.
        rename: () => {
          if (!s.model) return false;
          if (!startRename()) app.problem(`${s.model.name} can’t be renamed. ${renameWhy(s.model)}`);
          return true;
        },
        menu: () => (s.model ? (openMore(), true) : false),
      },
    };
  }

  return { sidebar: () => null, mount };
}
