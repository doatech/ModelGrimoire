// The add box's Search tab (docs/design.md, "The add box", Search; spec.md
// § 3 "Search"): words asked of Civitai or Hugging Face, the most downloaded
// models first, each to open in the browser or to look up in the Link tab,
// which shows its files before anything downloads.

import { h, setChildren, setText } from '../../core/dom.js';
import { count, serviceName } from '../../core/format.js';
import { button, setBusy } from '../../ui/button.js';
import { openPage } from '../../ui/openpage.js';
import { facts } from '../../ui/rows.js';
import { segmented } from '../../ui/segmented.js';
import { stateShape } from '../../ui/states.js';
import { tag } from '../../ui/tag.js';

// hitFacts are what a found model's row says under its name: who made it,
// its kind and base, how often it was downloaded.
export function hitFacts(x, kindLabel = (k) => k) {
  return [
    x.by ? `by ${x.by}` : '',
    x.kind ? kindLabel(x.kind) : '',
    x.base,
    x.downloads > 0 ? `${count(x.downloads)} ${x.downloads === 1 ? 'download' : 'downloads'}` : '',
  ].filter(Boolean);
}

// searchTab(app, {download, changed}) answers {el, wide}: download(links)
// puts links in the Link tab; changed() hears the results change, wide()
// whether there are any.
export function searchTab(app, { download, changed = () => {} }) {
  let service = 'civitai';
  let hits = null; // the last search's answer; null before one
  let said = ''; // why the last search failed
  let asked = 0; // the search under way: a later one wins
  const kindLabel = (k) => app.stores.kinds.get()?.find((x) => x.kind === k)?.label ?? k;
  const field = h('input', { class: 'add-field add-search-field', type: 'search', 'aria-label': 'Words to search for', spellcheck: 'false', autocomplete: 'off' });
  const which = segmented({ label: 'Search on', value: service, options: [{ value: 'civitai', label: 'Civitai' }, { value: 'huggingface', label: 'Hugging Face' }],
    onchange: (v) => {
      service = v;
      placeholder();
      if (field.value.trim()) search();
    } });
  const go = button('Search', { kind: 'pill', class: 'add-search-go', onclick: () => search() });
  const head = h('div', { class: 'add-search-head' }, which.el, h('label', { class: 'add-field-row add-search-row' }, field), go);
  const hint = h('p', { class: 'add-hint add-search-hint selectable' });
  const rows = h('ul', { class: 'add-search-rows', 'aria-label': 'Models found' });
  const el = h('div', { class: 'add-pane add-search-pane scrolls' });
  const placeholder = () => (field.placeholder = `Search ${serviceName(service)} by name`);
  placeholder();

  field.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.isComposing) {
      ev.preventDefault();
      search();
    }
  });

  async function search() {
    const text = field.value.trim();
    if (!text) return field.focus();
    const n = ++asked;
    setBusy(go, true);
    try {
      const answer = await app.api.send('POST', '/api/search', { service, text });
      if (n !== asked) return;
      hits = { service, text, items: answer.items ?? [] };
      said = '';
    } catch (err) {
      if (n !== asked) return;
      hits = null;
      said = err.message;
    } finally {
      if (n === asked) setBusy(go, false);
    }
    draw();
    changed();
  }

  // A row is kept by what it shows: a new answer that lists it again keeps
  // its element, and focus on its buttons.
  let kept = new Map(); // what a row shows → its element
  function row(x, was) {
    const key = JSON.stringify(x);
    if (was.has(key)) {
      kept.set(key, was.get(key));
      return was.get(key);
    }
    const open = button('Open its page', { kind: 'ghost', small: true, onclick: (ev) => openPage(app, x.url, { returnTo: ev.currentTarget }) });
    const look = button('Look up', { kind: 'pill', small: true, 'aria-label': `Look up ${x.title}`, onclick: () => download([x.url]) });
    const li = h('li', { class: 'add-search-hit' },
      h('div', { class: 'add-search-words' },
        h('span', { class: 'add-search-name' }, h('span', { class: 'add-search-title' }, x.title), x.adult ? tag('Adult') : null),
        facts(hitFacts(x, kindLabel))),
      h('span', { class: 'add-search-acts' }, open, look));
    kept.set(key, li);
    return li;
  }

  function draw() {
    if (said) {
      setChildren(hint, [stateShape('needs-you'), h('span', null, said)]);
    } else if (!hits) {
      setText(hint, 'Type a name, then Enter. The most downloaded models come first; Look up shows a model’s files before anything downloads.');
    } else if (!hits.items.length) {
      setText(hint, `Nothing on ${serviceName(hits.service)} matches “${hits.text}”.`);
    } else {
      setText(hint, hits.items.length === 20 ? `The 20 most downloaded on ${serviceName(hits.service)}. More words narrow it.` : `${count(hits.items.length)} on ${serviceName(hits.service)}, the most downloaded first.`);
    }
    hint.classList.toggle('is-problem', Boolean(said));
    const had = el.contains(document.activeElement) ? document.activeElement : null;
    const was = kept;
    kept = new Map();
    setChildren(rows, hits?.items.map((x) => row(x, was)) ?? []);
    setChildren(el, [head, hint, hits?.items.length ? rows : null].filter(Boolean));
    // A row moved keeps focus on its button (a move blurs it); one that went
    // with its row gives it to the field, never to the page.
    if (had && had !== document.activeElement) (had.isConnected ? had : field).focus({ preventScroll: true });
  }
  draw();

  return { el, wide: () => Boolean(hits?.items.length), focus: () => field.focus({ preventScroll: true }) };
}
