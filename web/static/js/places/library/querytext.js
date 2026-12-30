// The query language as text (docs/spec.md, § 6 "Searching"): its parts,
// the Library's query made from the sidebar's item, the filters, the base
// model's tab and Display options' order, and the edits the page makes to the
// filters (a pill removed, a choice made in Filter) without touching the
// rest. It reads as the server does but never refuses: what a query means,
// and whether it can be read, is the server's to say.

const SPACE = /\s/;
const LETTERS = /^[A-Za-z]{2,}$/;

// lex splits a query into parts that cover it: space, neg (a leading "-"),
// key (with its colon), value, bar (between values), word and phrase.
export function lex(text) {
  const out = [];
  const add = (type, from, to) => to > from && out.push({ type, from, to });
  const n = text.length;
  let i = 0;
  while (i < n) {
    const start = i;
    while (i < n && SPACE.test(text[i])) i++;
    add('space', start, i);
    if (i >= n) break;
    if (text[i] === '-' && i + 1 < n && !SPACE.test(text[i + 1])) {
      add('neg', i, i + 1);
      i++;
    }
    if (text[i] === '"') {
      const end = text.indexOf('"', i + 1);
      const to = end < 0 ? n : end + 1;
      add('phrase', i, to);
      i = to;
      continue;
    }
    const from = i;
    while (i < n && !SPACE.test(text[i]) && text[i] !== ':' && text[i] !== '"') i++;
    if (text[i] === ':' && LETTERS.test(text.slice(from, i))) {
      add('key', from, i + 1);
      i++;
      for (;;) {
        const v = i;
        if (text[i] === '"') {
          const end = text.indexOf('"', i + 1);
          i = end < 0 ? n : end + 1;
        } else {
          while (i < n && !SPACE.test(text[i]) && text[i] !== '|') i++;
        }
        add('value', v, i);
        if (text[i] !== '|') break;
        add('bar', i, i + 1);
        i++;
      }
      // Anything stuck to a value's end is the server's to refuse.
      const rest = i;
      while (i < n && !SPACE.test(text[i])) i++;
      add('value', rest, i);
      continue;
    }
    while (i < n && !SPACE.test(text[i])) i++;
    add('word', from, i);
  }
  return out;
}

// terms are a query's words, phrases and filters: {key, neg, from, to,
// values}; key is "" for a word or phrase, values are unquoted.
export function terms(text) {
  const out = [];
  let t = null;
  const unquote = (s) => (s.startsWith('"') ? s.slice(1, s.endsWith('"') && s.length > 1 ? -1 : undefined) : s);
  for (const p of lex(text)) {
    const s = text.slice(p.from, p.to);
    switch (p.type) {
      case 'space':
        t = null;
        break;
      case 'neg':
        t = { key: '', neg: true, from: p.from, to: p.to, values: [] };
        out.push(t);
        break;
      case 'key':
        if (!t) out.push((t = { key: '', neg: false, from: p.from, to: p.to, values: [] }));
        t.key = s.slice(0, -1).toLowerCase();
        t.to = p.to;
        break;
      case 'value':
      case 'word':
      case 'phrase':
        if (!t) out.push((t = { key: '', neg: false, from: p.from, to: p.to, values: [] }));
        t.values.push(unquote(s));
        t.to = p.to;
        break;
      case 'bar':
        t.to = p.to;
        break;
    }
  }
  return out;
}

// quote writes a value so the query reads it back whole.
export function quote(v) {
  return v !== '' && !/[\s|"]/.test(v) ? v : `"${v}"`;
}

// setFilter gives a query one key:value filter in place of any it had for
// that key, where the first one was, else after the first filter of the key
// after, else first; a null value takes them out. The rest of the query stays
// as it was.
export function setFilter(text, key, value, { after = '' } = {}) {
  const all = terms(text);
  const term = `${key}:${quote(value ?? '')}`;
  let at = all.findIndex((t) => t.key === key);
  const parts = [];
  all.forEach((t, i) => {
    if (i === at && value !== null) parts.push(term);
    if (t.key !== key) parts.push(text.slice(t.from, t.to));
  });
  if (at < 0 && value !== null) {
    const kept = all.filter((t) => t.key !== key);
    at = after ? kept.findIndex((t) => t.key === after) + 1 : 0;
    parts.splice(at, 0, term);
  }
  return parts.join(' ');
}

// filterOf is the value of a query's key:value filter, or null without one;
// an excluded filter or one with alternatives isn't a single value.
export function filterOf(text, key) {
  const t = terms(text).find((x) => x.key === key);
  return t && !t.neg && t.values.length === 1 ? t.values[0] : null;
}


// wordsOf is a query's words and phrases, as written, without its filters:
// what Filter by name shows.
export function wordsOf(text) {
  return terms(text).filter((t) => !t.key).map((t) => text.slice(t.from, t.to)).join(' ');
}

// withWords gives a query's filters, as they were, the words in place of
// the ones it had, after them.
export function withWords(text, words) {
  return [...terms(text).filter((t) => t.key).map((t) => text.slice(t.from, t.to)), words].filter(Boolean).join(' ');
}

// nameWords turns what is typed in Filter by name into the query's words:
// each word as typed, "a phrase" in quotes (one left open closed at the
// end), a "-" before either excluding it. What would read as a filter
// (kind:lora) is typed as a name, so it is quoted, and a quote inside a
// word starts a phrase: nothing typed there makes a filter or a query that
// can't be read.
export function nameWords(typed) {
  const out = [];
  const n = typed.length;
  let i = 0;
  while (i < n) {
    while (i < n && SPACE.test(typed[i])) i++;
    if (i >= n) break;
    let neg = '';
    if (typed[i] === '-' && i + 1 < n && !SPACE.test(typed[i + 1])) {
      neg = '-';
      i++;
    }
    if (typed[i] === '"') {
      const end = typed.indexOf('"', i + 1);
      const phrase = typed.slice(i + 1, end < 0 ? n : end).trim();
      i = end < 0 ? n : end + 1;
      if (phrase) out.push(`${neg}"${phrase}"`);
      continue;
    }
    const from = i;
    while (i < n && !SPACE.test(typed[i]) && typed[i] !== '"') i++;
    const word = typed.slice(from, i);
    out.push(`${neg}${terms(word)[0]?.key ? `"${word}"` : word}`);
  }
  return out.join(' ');
}

// removeTerm takes the i-th of a query's terms out, the rest as they were.
export function removeTerm(text, i) {
  return terms(text).filter((_, j) => j !== i).map((t) => text.slice(t.from, t.to)).join(' ');
}

// hasTerm says whether a query holds the filter key:value as a term of its
// own (not excluded, one value).
export function hasTerm(text, key, value) {
  return terms(text).some((t) => t.key === key && !t.neg && t.values.length === 1 && t.values[0].toLowerCase() === value.toLowerCase());
}

// toggleTerm adds key:value after the rest, or takes it out where it is.
export function toggleTerm(text, key, value) {
  const all = terms(text);
  const i = all.findIndex((t) => t.key === key && !t.neg && t.values.length === 1 && t.values[0].toLowerCase() === value.toLowerCase());
  if (i >= 0) return removeTerm(text, i);
  return [...all.map((t) => text.slice(t.from, t.to)), `${key}:${quote(value)}`].join(' ');
}

// Display options' Order by, as the query's sort (spec § 6, "Its order").
export const ORDERS = {
  newest: '-added',
  oldest: 'added',
  name: 'name',
  size: '-size',
  used: '-lastused',
};

// What Recently added holds: what came in the last 30 days.
export const RECENT = 'added:<30d';

// scopeOf is the query of the sidebar's item a route shows: names gives a
// view's query and a collection's name by id, and roots the library folders
// (a folder names its library folder when there are several).
export function scopeOf(r, { views = [], collections = [], roots = [] } = {}) {
  switch (r.item) {
    case 'favourites':
      return 'is:favourite';
    case 'recent':
      return RECENT;
    case 'kind':
      return `kind:${r.tab}`;
    case 'collection': {
      const c = collections.find((x) => x.id === r.id);
      return c ? `collection:${quote(c.name)}` : '';
    }
    case 'folder': {
      const root = roots.find((x) => x.id === r.root);
      const parts = [];
      if (root && (roots.length > 1 || !r.path)) parts.push(`root:${quote(root.label)}`);
      if (r.path) parts.push(`path:${quote(r.path)}`);
      return parts.join(' ');
    }
  }
  return '';
}

// compose is the query the list asks for: the scope, the filters, the base
// model's tab and the order. A sort typed in the filters wins over Order by.
export function compose({ scope = '', filters = '', base = '', order = 'newest' }) {
  const parts = [scope.trim(), filters.trim()];
  if (base) parts.push(`base:${quote(base)}`);
  const sort = ORDERS[order] ?? ORDERS.newest;
  if (!terms(filters).some((t) => t.key === 'sort') && sort !== '-added') parts.push(`sort:${sort}`);
  return parts.filter(Boolean).join(' ');
}

const UNITS = { h: ['hour', 'hours'], d: ['day', 'days'], w: ['week', 'weeks'], mo: ['month', 'months'], y: ['year', 'years'] };

// timeWords writes a span ("90d") in words ("90 days"), or null for what
// isn't one.
export function timeWords(v) {
  const m = /^(\d+(?:\.\d+)?)(h|d|w|mo|y)$/i.exec(v.trim());
  if (!m) return null;
  const n = Number(m[1]);
  const [one, many] = UNITS[m[2].toLowerCase()];
  return n === 1 ? `a ${one}` : `${m[1]} ${many}`;
}

// The filters' keys as the pills and Filter name them.
const KEYS = {
  kind: 'Kind', base: 'Base model', path: 'Folder', root: 'Library folder', collection: 'Collection', added: 'Added',
  unused: 'Last used', state: 'State', source: 'Source', format: 'Format', prec: 'Precision', size: 'Size', dim: 'LoRA dim',
  used: 'Times used', is: 'Is', has: 'Has', hash: 'Hash', sort: 'Order',
};

// fold is a value as a label is matched: lower case, letters and digits
// alone, so "sd15" is "SD 1.5" and "loras" is "LoRAs".
export const fold = (s) => s.toLowerCase().replace(/[^\p{L}\p{N}]/gu, '');

// valueWords writes a filter's value as a pill shows it: as the app labels
// it elsewhere where labels knows it (labels.kind, base, collection, root,
// path: value → its label, or null), else as typed.
function valueWords(key, v, labels) {
  switch (key) {
    case 'unused': {
      const w = timeWords(v);
      return w ? `over ${w} ago` : v;
    }
    case 'added': {
      const m = /^([<>]=?)?(.*)$/.exec(v);
      const w = timeWords(m[2]);
      if (!w) return v;
      return m[1]?.startsWith('>') ? `over ${w} ago` : `in the last ${w}`;
    }
    case 'kind':
    case 'base':
    case 'collection':
    case 'root':
      return labels[key]?.(v) ?? v;
    case 'path': {
      const p = v.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
      return (labels.path?.(p) ?? p).split('/').join(' / ');
    }
  }
  return v;
}

// pills are a query's filters as the tab row shows them: each with its
// place among the terms (to take it out), its key's words in --muted and its
// value's (labels: valueWords). Has an update and Not identified are a
// state, said whole; a word or a phrase is marked word.
export function pills(text, labels = {}) {
  return terms(text).map((t, i) => {
    const value = t.values.join(' or ');
    if (t.key === 'state' && !t.neg && t.values.length === 1) {
      const whole = { update: 'Has an update', unidentified: 'Not identified', missing: 'File missing', offloaded: 'Offloaded' }[t.values[0].toLowerCase()];
      if (whole) return { i, key: '', value: whole };
    }
    if (!t.key) return { i, key: t.neg ? 'Not' : '', value: text.slice(t.from, t.to).replace(/^-/, ''), word: true };
    const key = KEYS[t.key] ?? t.key;
    return { i, key: t.neg ? `Not ${key.toLowerCase()}` : key, value: t.values.map((v) => valueWords(t.key, v, labels)).join(' or ') || value };
  });
}
