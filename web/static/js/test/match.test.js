import { ANYWHERE, INITIALS, START, match, rank } from '../core/match.js';
import { deepEqual, equal, test } from './runner.js';

test('the start of a word ranks first', () => {
  const m = match('lan', 'Collect into Landscapes');
  equal(m.rank, START);
  deepEqual(m.ranges, [[13, 16]], 'the letters typed');
  equal(match('SET', 'Go to Settings').rank, START, 'case is ignored');
  equal(match('sdxl', 'loras/SDXL').rank, START, 'a slash starts a word');
  equal(match('', 'Anything').rank, START, 'nothing typed matches all');
});

test('then the initials of words, in order', () => {
  const m = match('shp', 'Show or hide the panel');
  equal(m.rank, INITIALS);
  deepEqual(m.ranges, [[0, 1], [8, 9], [17, 18]]);
  equal(match('ph', 'Show or hide the panel'), null, 'initials keep their order');
});

test('then anywhere', () => {
  const m = match('ide', 'Show or hide the panel');
  equal(m.rank, ANYWHERE);
  deepEqual(m.ranges, [[9, 12]]);
  equal(match('xyz', 'Show or hide the panel'), null);
});

test('several words each match, ranked by the worst', () => {
  const m = match('hide pan', 'Show or hide the panel');
  equal(m.rank, START);
  deepEqual(m.ranges, [[8, 12], [17, 20]]);
  equal(match('ow pan', 'Show or hide the panel').rank, ANYWHERE);
  equal(match('hide xyz', 'Show or hide the panel'), null);
});

test('rank orders by rule, then recent choices, then place, then name', () => {
  const items = [
    { id: 'a.anywhere', title: 'Allow it' },
    { id: 'a.initials', title: 'Leave on gone' },
    { id: 'a.later', title: 'Show the log' },
    { id: 'a.start', title: 'Log out' },
    { id: 'a.recent', title: 'Long view' },
  ];
  const ids = (q, recent = []) => rank(items, q, { recent }).map((r) => r.item.id).join(' ');
  equal(ids('lo'), 'a.start a.recent a.later a.initials a.anywhere', 'starts, earliest first; initials; anywhere');
  equal(ids('lo', ['a.later']), 'a.later a.start a.recent a.initials a.anywhere', 'a recent choice first within its rule');
  equal(ids('lo', ['a.anywhere']), 'a.start a.recent a.later a.initials a.anywhere', 'but not ahead of a better match');
  equal(ids('', ['a.recent']).split(' ')[0], 'a.recent', 'with nothing typed, recent first');
  const many = Array.from({ length: 80 }, (_, i) => ({ id: `n.${i}`, title: `Item ${i}` }));
  equal(rank(many, 'item').length, 50, 'at most 50');
});

// The server ranks models, collections and folders as this ranks commands:
// both pass the same cases (internal/query/match_test.go).
test('the cases the server passes too', async () => {
  const cases = await (await fetch('js/test/match-cases.json')).json();
  for (const c of cases) {
    const m = match(c.query, c.text);
    equal(m?.rank ?? null, c.rank, `${c.query} in ${c.text}`);
    if (m) equal(m.at, c.at, `${c.query} in ${c.text}: where`);
  }
});
