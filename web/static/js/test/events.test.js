import { connectEvents, createParser } from '../core/events.js';
import { deepEqual, equal, test } from './runner.js';

test('the parser handles pieces, comments and multi-line data', () => {
  const p = createParser();
  deepEqual(p.push('retry: 2000\n\nid: 7\nevent: hel'), []);
  deepEqual(p.push('lo\ndata: {"run":"r","seq":7}\n\n: ping\n\n'), [{ id: 7, event: 'hello', data: '{"run":"r","seq":7}' }]);
  deepEqual(p.push('id: 8\r\nevent: x\r\ndata: a\r\ndata: b\r\n\r\n'), [{ id: 8, event: 'x', data: 'a\nb' }]);
  deepEqual(p.push('data: no event name\n\n'), [{ id: 8, event: 'message', data: 'no event name' }]);
});

// A fetch that answers with a stream we control.
function fakeFetch(responses) {
  const calls = [];
  const fetch = async (url, init) => {
    calls.push(init.headers['X-Grimoire-Token']);
    const next = responses.shift();
    if (!next) return new Promise(() => {}); // hang: the test is over
    if (next.status) return new Response(null, { status: next.status });
    return new Response(new ReadableStream({
      start(c) {
        for (const chunk of next.chunks) c.enqueue(new TextEncoder().encode(chunk));
        c.close();
      },
    }), { status: 200 });
  };
  return { fetch, calls };
}

const tick = () => new Promise((r) => setTimeout(r, 0));

test('connectEvents delivers, reconnects and spots a restart', async () => {
  const { fetch, calls } = fakeFetch([
    { chunks: ['id: 1\nevent: hello\ndata: {"run":"a","seq":1}\n\n', 'id: 2\nevent: log.line\ndata: {}\n\n'] },
    { chunks: ['id: 1\nevent: hello\ndata: {"run":"b","seq":1}\n\n'] },
  ]);
  const seen = [];
  const states = [];
  const conn = connectEvents({
    token: 'tok',
    fetch,
    wait: () => Promise.resolve(),
    onState: (s) => states.push(s),
    onHello: (hello, { restarted }) => seen.push(`hello ${hello.run} ${restarted}`),
    onEvent: (ev) => seen.push(`${ev.id} ${ev.event}`),
  });
  for (let i = 0; i < 20 && seen.length < 3; i++) await tick();
  conn.close();
  deepEqual(seen, ['hello a false', '2 log.line', 'hello b true']);
  equal(calls[0], 'tok', 'the token is sent');
  equal(states[0], 'connecting');
  equal(states.includes('reconnecting'), true);
});

test('a resync reconnects at once and reloads once, with no connection lost', async () => {
  // The server says resync and closes; the next stream stays open.
  const streams = [
    () => fakeFetch([{ chunks: ['id: 1\nevent: hello\ndata: {"run":"a","seq":1}\n\n', 'event: resync\ndata: {}\n\n'] }]).fetch('', { headers: {} }),
    () => new Response(openStream(['id: 9\nevent: hello\ndata: {"run":"a","seq":9}\n\n']), { status: 200 }),
  ];
  const calls = [];
  const fetch = async () => (calls.push(1), (streams.shift() ?? (() => new Promise(() => {})))());
  let loads = 0;
  let waited = 0;
  const states = [];
  const conn = connectEvents({
    token: 'tok',
    fetch,
    wait: () => (waited++, Promise.resolve()),
    onState: (s) => states.push(s),
    onHello: () => loads++,
    onResync: () => loads++, // what the page reloaded on before
  });
  for (let i = 0; i < 20 && loads < 2; i++) await tick();
  for (let i = 0; i < 5; i++) await tick();
  conn.close();
  equal(calls.length, 2, 'one stream after the resync');
  equal(loads, 2, 'a load for each hello, none for the resync itself');
  equal(waited, 0, 'no back-off');
  deepEqual(states.slice(0, 3), ['connecting', 'connected', 'connected']);
  equal(states.includes('reconnecting'), false, 'nothing says the connection was lost');
});

test('connectEvents stops on 401', async () => {
  const { fetch } = fakeFetch([{ status: 401 }]);
  const states = [];
  connectEvents({ token: 'old', fetch, wait: () => Promise.resolve(), onState: (s) => states.push(s) });
  for (let i = 0; i < 10 && !states.includes('unauthorized'); i++) await tick();
  equal(states.at(-1), 'unauthorized');
});

// A stream that stays open after the chunks given.
function openStream(chunks) {
  return new ReadableStream({
    start(c) {
      for (const chunk of chunks) c.enqueue(new TextEncoder().encode(chunk));
    },
  });
}

test('a handler that throws is said, and the stream goes on without a reconnect', async () => {
  let fetched = 0;
  const fetch = async () => {
    fetched++;
    if (fetched > 1) return new Promise(() => {});
    return new Response(openStream([
      'id: 1\nevent: hello\ndata: {"run":"a","seq":1}\n\n',
      'id: 2\nevent: model.bad\ndata: {}\n\n',
      'id: 3\nevent: model.good\ndata: {}\n\n',
    ]), { status: 200 });
  };
  const seen = [];
  const errors = [];
  const states = [];
  const conn = connectEvents({
    token: 'tok',
    fetch,
    wait: () => Promise.resolve(),
    onState: (s) => states.push(s),
    onHello: () => seen.push('hello'),
    onEvent: (ev) => {
      seen.push(ev.event);
      if (ev.event === 'model.bad') throw new Error('a bug in a handler');
    },
    onError: (err) => errors.push(err.message),
  });
  for (let i = 0; i < 20 && seen.length < 3; i++) await tick();
  deepEqual(seen, ['hello', 'model.bad', 'model.good'], 'the events after it still come');
  deepEqual(errors, ['a bug in a handler'], 'said once');
  equal(fetched, 1, 'no second stream');
  equal(states.includes('reconnecting'), false);
  conn.close();
});

test('a stream that drops is let go of before the next one opens', async () => {
  let fetched = 0;
  const fetch = async () => {
    fetched++;
    if (fetched > 2) return new Promise(() => {});
    return new Response(new ReadableStream({
      start(c) {
        c.enqueue(new TextEncoder().encode('id: 1\nevent: hello\ndata: {"run":"a","seq":1}\n\n'));
        c.error(new Error('connection reset'));
      },
    }), { status: 200 });
  };
  const signals = [];
  const conn = connectEvents({
    token: 'tok',
    fetch: (url, init) => (signals.push(init.signal), fetch()),
    wait: () => Promise.resolve(),
  });
  for (let i = 0; i < 20 && fetched < 3; i++) await tick();
  equal(fetched >= 2, true, 'it reconnects');
  equal(signals[0].aborted, true, 'the first stream’s request is aborted');
  conn.close();
});
