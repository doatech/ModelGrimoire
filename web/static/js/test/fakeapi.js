// A stand-in for the API client: handle(method, path, body) answers with data,
// or throws an ApiError. Every call is kept, newest last.

import { ApiError } from '../core/api.js';

export function fakeApi(handle) {
  const calls = [];
  const call = async (method, path, body) => {
    calls.push({ method, path, body: body === undefined ? undefined : structuredClone(body) });
    await Promise.resolve();
    return handle(method, path, body);
  };
  return {
    calls,
    get: (path) => call('GET', path),
    blob: (path) => call('GET', path),
    read: async (path) => ({ data: await call('GET', path), seq: 0 }),
    send: (method, path, body) => call(method, path, body),
    write: async (method, path, body) => ({ data: await call(method, path, body), seq: 0 }),
  };
}

export const refuse = (status, code, message, field = '', link = '') => new ApiError(status, code, message, field, link);

// settled waits for promises already running to finish, on the browser's
// clock: a test's fake clock doesn't hold it.
export { settled } from './runner.js';

// fakeHistory is the browser's history as the app uses it, and the address
// it writes: its entries, the one shown, and a step (go, back, forward)
// told to stepped after the call, as the browser's popstate is.
export function fakeHistory() {
  const location = { hash: '' };
  const nav = { entries: [{ state: null, url: '' }], i: 0, stepped: () => {} };
  const history = {
    pushState(state, _title, url) {
      nav.entries.length = nav.i + 1;
      nav.entries.push({ state, url });
      nav.i++;
      location.hash = url;
    },
    replaceState(state, _title, url) {
      nav.entries[nav.i] = { state, url };
      location.hash = url;
    },
    get state() {
      return nav.entries[nav.i].state;
    },
    go(n) {
      const to = nav.i + n;
      if (to < 0 || to >= nav.entries.length) return;
      nav.i = to;
      location.hash = nav.entries[to].url;
      queueMicrotask(() => nav.stepped(nav.entries[to].state, location.hash));
    },
    back() {
      this.go(-1);
    },
    forward() {
      this.go(1);
    },
  };
  return { location, history, nav };
}
