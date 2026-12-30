// The API client: the token on every request, JSON both ways, errors as
// ApiError, and the event sequence each read was taken at (docs/api.md).

const TOKEN_KEY = 'grimoire.token';

export class ApiError extends Error {
  constructor(status, code, message, field = '', link = '', at = null) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.field = field;
    this.link = link; // a service's page that helps: accept its terms, buy, wait
    this.at = at; // where a query goes wrong: {start, length} in the text's UTF-16 units
  }
}

// takeToken reads the token from the address (#token=…), keeps it for this tab
// and removes it from the address bar and this tab's entry (a browser's own
// history may keep the address it was opened at); a route beside it
// (#/model/12&token=…) stays, so a link can open a place. Without one in the
// address, it returns the one kept earlier, or null.
export function takeToken({
  location = globalThis.location,
  storage = globalThis.sessionStorage,
  history = globalThis.history,
} = {}) {
  const match = /(?:^#|&)token=([^&]+)/.exec(location.hash);
  if (match) {
    const token = decodeURIComponent(match[1]);
    try {
      storage.setItem(TOKEN_KEY, token);
    } catch {
      // Storage is off: the token lives only as long as this page.
    }
    const rest = location.hash.replace(/([#&])token=[^&]*/, '$1').replace(/&+$/, '').replace(/^#&/, '#');
    history.replaceState(null, '', location.pathname + location.search + (rest === '#' ? '' : rest));
    return token;
  }
  try {
    return storage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function createApi(token, { fetch = globalThis.fetch.bind(globalThis) } = {}) {
  // raw sends body, a JSON text already (a file the person chose), as it is.
  async function request(method, path, body, { keepalive = false, raw = false } = {}) {
    const headers = { 'X-Grimoire-Token': token, Accept: 'application/json' };
    // keepalive lets a save finish while the page goes away.
    const init = keepalive ? { method, headers, keepalive } : { method, headers };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = raw ? body : JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(path, init);
    } catch {
      throw new ApiError(0, 'unreachable', 'Model Grimoire isn’t responding. Check that it’s still running.');
    }
    const seq = Number(res.headers.get('X-Grimoire-Seq') ?? 0);
    const text = res.status === 204 ? '' : await res.text();
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = null;
      }
    }
    if (!res.ok) {
      const e = data?.error;
      throw new ApiError(res.status, e?.code ?? `http_${res.status}`, e?.message ?? (text || res.statusText), e?.field ?? '', e?.link ?? '', e?.at ?? null);
    }
    return { data, seq };
  }

  // blob reads a picture; an <img> can't send the token itself.
  async function blob(path) {
    let res;
    try {
      res = await fetch(path, { headers: { 'X-Grimoire-Token': token } });
    } catch {
      throw new ApiError(0, 'unreachable', 'Model Grimoire isn’t responding. Check that it’s still running.');
    }
    if (!res.ok) throw new ApiError(res.status, `http_${res.status}`, res.statusText);
    return res.blob();
  }

  return {
    // read returns {data, seq}: the answer and the event sequence it was taken at.
    read: (path) => request('GET', path),
    get: async (path) => (await request('GET', path)).data,
    send: async (method, path, body, opts) => (await request(method, path, body, opts)).data,
    // write is send that also says the event sequence the answer was taken at.
    write: (method, path, body, opts) => request(method, path, body, opts),
    blob,
  };
}
