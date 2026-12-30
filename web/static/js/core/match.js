// Matching typed text for Search (docs/spec.md § 12, "Search"):
// the text at the start of a word ranks first, then as the initials of words,
// then anywhere. Recent choices rank higher within each.

export const START = 0;
export const INITIALS = 1;
export const ANYWHERE = 2;

const WORDISH = /[\p{L}\p{N}]/u;

// wordStarts lists where each word of s begins: after anything that isn't a
// letter or digit ("Settings › Downloads", "loras/SDXL", "state:update").
function wordStarts(s) {
  const out = [];
  for (let i = 0; i < s.length; i++) {
    if (WORDISH.test(s[i]) && (i === 0 || !WORDISH.test(s[i - 1]))) out.push(i);
  }
  return out;
}

// find matches one piece of typed text, at a word's start or anywhere.
function find(q, t, starts) {
  for (const i of starts) if (t.startsWith(q, i)) return { rank: START, at: i, ranges: [[i, i + q.length]] };
  const i = t.indexOf(q);
  return i < 0 ? null : { rank: ANYWHERE, at: i, ranges: [[i, i + q.length]] };
}

// match says how query matches text: {rank, at, ranges}, where ranges are the
// [start, end) spans to highlight, or null when it doesn't match. Case is
// ignored. An empty query matches everything.
export function match(query, text) {
  const q = query.trim().toLowerCase();
  if (q === '') return { rank: START, at: 0, ranges: [] };
  const t = text.toLowerCase();
  const starts = wordStarts(t);
  const whole = find(q, t, starts);
  if (whole?.rank === START) return whole;

  // The initials of words, in order: "sp" is "Show or hide the panel".
  const letters = q.replace(/\s+/g, '');
  if (letters.length > 1) {
    const ranges = [];
    for (const i of starts) {
      if (ranges.length < letters.length && t[i] === letters[ranges.length]) ranges.push([i, i + 1]);
    }
    if (ranges.length === letters.length) return { rank: INITIALS, at: ranges[0][0], ranges };
  }
  if (whole) return whole;

  // Several words typed: each must be found, and the match ranks as its worst.
  const parts = q.split(/\s+/);
  if (parts.length < 2) return null;
  const found = parts.map((p) => find(p, t, starts));
  if (found.includes(null)) return null;
  const ranges = found.flatMap((f) => f.ranges).sort((a, b) => a[0] - b[0]);
  return { rank: Math.max(...found.map((f) => f.rank)), at: ranges[0][0], ranges };
}

// rank keeps the items that match query and orders them: by how they match,
// then the most recent choices, then where the match is, then by text. At most
// limit are returned, each as {item, match}.
export function rank(items, query, { text = (x) => x.title, key = (x) => x.id, recent = [], limit = 50, ordered = false } = {}) {
  const age = (item) => {
    const i = recent.indexOf(key(item));
    return i < 0 ? Infinity : i;
  };
  const out = [];
  for (const [i, item] of items.entries()) {
    const m = match(query, text(item));
    if (m) out.push({ item, match: m, age: age(item), i });
  }
  // ordered: the items came in an order of their own (the newest models),
  // which ties keep.
  const tie = ordered ? (a, b) => a.i - b.i : (a, b) => text(a.item).localeCompare(text(b.item));
  out.sort((a, b) => a.match.rank - b.match.rank || a.age - b.age || a.match.at - b.match.at || tie(a, b));
  return out.slice(0, limit).map(({ item, match }) => ({ item, match }));
}

// marked splits text into its parts, what query matches in it marked
// (design.md, "Search"): [{text, hit}], in order, the whole of text. The
// match is made on text lower-cased, which can be longer (İ is an i and a
// dot), so each range is taken back to the letters of text it came from.
export function marked(query, text) {
  const ranges = match(query, text)?.ranges ?? [];
  if (!ranges.length) return [{ text, hit: false }];
  const from = []; // for each unit of the lower-cased text, where its letter starts in text
  const to = []; // and where it ends
  let at = 0;
  for (const ch of text) {
    for (let k = 0; k < ch.toLowerCase().length; k++) {
      from.push(at);
      to.push(at + ch.length);
    }
    at += ch.length;
  }
  const parts = [];
  let done = 0; // how much of text is in parts
  for (const [a, b] of ranges) {
    const start = Math.max(from[a], done);
    const end = to[b - 1];
    if (end <= start) continue;
    if (start > done) parts.push({ text: text.slice(done, start), hit: false });
    // Ranges that touch are one mark.
    if (parts.at(-1)?.hit && start === done) parts.at(-1).text += text.slice(start, end);
    else parts.push({ text: text.slice(start, end), hit: true });
    done = end;
  }
  if (done < text.length) parts.push({ text: text.slice(done), hit: false });
  return parts;
}
