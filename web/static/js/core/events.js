// The event stream (docs/api.md, "Events"), read with fetch so it can carry
// the token. Reconnects with back-off; a new run id means the app restarted.

// createParser parses server-sent events from text arriving in pieces.
export function createParser() {
  let buffer = '';
  let id = 0;
  let event = '';
  let data = [];

  function line(text, out) {
    if (text === '') {
      if (data.length) {
        out.push({ id, event: event || 'message', data: data.join('\n') });
      }
      event = '';
      data = [];
      return;
    }
    if (text.startsWith(':')) return; // a comment: the server's ping
    const colon = text.indexOf(':');
    const field = colon < 0 ? text : text.slice(0, colon);
    let value = colon < 0 ? '' : text.slice(colon + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'event') event = value;
    else if (field === 'data') data.push(value);
    else if (field === 'id') id = Number(value);
  }

  return {
    push(chunk) {
      buffer += chunk;
      const out = [];
      const parts = buffer.split(/\r\n|\r|\n/);
      buffer = parts.pop();
      for (const p of parts) line(p, out);
      return out;
    },
  };
}

const BACKOFF = [500, 1000, 2000, 5000];

// connectEvents keeps a stream open until close() is called.
//   onHello({run, seq}, {restarted}) after each (re)connection
//   onEvent({id, event, data}) for every other event
//   onState('connecting' | 'connected' | 'reconnecting' | 'unauthorized')
//   onError(err) when a handler threw: a bug in the page, not the stream's
// A resync (the server dropped a slow reader) reconnects at once: the hello
// that follows reloads what the page shows, and no connection was lost.
export function connectEvents({
  token,
  url = '/api/events',
  onHello,
  onEvent,
  onState,
  onError = (err) => console.error(err),
  fetch = globalThis.fetch.bind(globalThis),
  wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
}) {
  let stopped = false;
  let controller = null;
  let attempt = 0;
  let run = null;

  // deliver runs a handler. One that throws is said, and the stream goes on:
  // taken for a dropped connection, it left the stream open and reloaded
  // everything (issue #141).
  function deliver(fn, ...args) {
    try {
      fn?.(...args);
    } catch (err) {
      try {
        onError(err);
      } catch {
        // nothing more to say it with
      }
    }
  }

  async function once() {
    controller = new AbortController();
    const res = await fetch(url, {
      headers: { 'X-Grimoire-Token': token, Accept: 'text/event-stream' },
      signal: controller.signal,
    });
    if (res.status === 401) return 'unauthorized';
    if (!res.ok || !res.body) throw new Error(`event stream: ${res.status}`);
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    const parser = createParser();
    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) return 'ended';
        for (const ev of parser.push(value)) {
          if (ev.event === 'hello') {
            const hello = JSON.parse(ev.data);
            const restarted = run !== null && run !== hello.run;
            run = hello.run;
            attempt = 0;
            deliver(onState, 'connected');
            deliver(onHello, hello, { restarted });
          } else if (ev.event === 'resync') {
            return 'resync';
          } else {
            deliver(onEvent, ev);
          }
        }
      }
    } finally {
      // Whichever way it ends, this stream is let go of before the next.
      reader.cancel().catch(() => {});
      controller.abort();
    }
  }

  (async () => {
    deliver(onState, 'connecting');
    while (!stopped) {
      let ended;
      try {
        ended = await once();
        if (ended === 'unauthorized') {
          deliver(onState, 'unauthorized');
          return;
        }
      } catch {
        // A dropped connection; try again below.
      }
      if (stopped) return;
      if (ended === 'resync') continue;
      deliver(onState, 'reconnecting');
      await wait(BACKOFF[Math.min(attempt, BACKOFF.length - 1)]);
      attempt++;
    }
  })();

  return {
    close() {
      stopped = true;
      controller?.abort();
    },
  };
}
