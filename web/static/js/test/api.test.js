import { ApiError, createApi, takeToken } from '../core/api.js';
import { equal, test } from './runner.js';

test('takeToken takes it from the address and forgets the address', () => {
  const store = new Map();
  const storage = { setItem: (k, v) => store.set(k, v), getItem: (k) => store.get(k) ?? null };
  let replaced = null;
  const history = { replaceState: (_s, _t, url) => (replaced = url) };
  const location = { hash: '#token=ABC%2F123', pathname: '/', search: '' };
  equal(takeToken({ location, storage, history }), 'ABC/123');
  equal(replaced, '/', 'the token is removed from the address');
  equal(takeToken({ location: { hash: '', pathname: '/', search: '' }, storage, history }), 'ABC/123', 'kept for a reload');
  equal(takeToken({ location: { hash: '#library', pathname: '/', search: '' }, storage: { getItem: () => null }, history }), null);
  // A route beside the token stays in the address; the token goes.
  equal(takeToken({ location: { hash: '#/model/12&token=XYZ', pathname: '/', search: '' }, storage, history }), 'XYZ');
  equal(replaced, '/#/model/12', 'the route stays');
  equal(takeToken({ location: { hash: '#token=XYZ&/settings', pathname: '/', search: '' }, storage, history }), 'XYZ');
  equal(replaced, '/#/settings', 'after it too');
});

function fakeFetch(status, body, headers = {}) {
  const seen = [];
  const fetch = async (path, init) => {
    seen.push({ path, init });
    return new Response(body === undefined ? null : JSON.stringify(body), {
      status,
      headers: { 'X-Grimoire-Seq': '41', ...headers },
    });
  };
  return { fetch, seen };
}

test('requests carry the token and JSON, and say their seq', async () => {
  const { fetch, seen } = fakeFetch(200, { ok: true });
  const api = createApi('tok', { fetch });
  const { data, seq } = await api.read('/api/app');
  equal(data.ok, true);
  equal(seq, 41);
  await api.send('PUT', '/api/settings', { a: 1 });
  equal(seen[1].init.headers['X-Grimoire-Token'], 'tok');
  equal(seen[1].init.headers['Content-Type'], 'application/json');
  equal(seen[1].init.body, '{"a":1}');
});

test('a raw body, a JSON text already, is sent as it is', async () => {
  const { fetch, seen } = fakeFetch(200, { ok: true });
  const api = createApi('tok', { fetch });
  await api.send('POST', '/api/restore/preview', '{"format":"x"}', { raw: true });
  equal(seen[0].init.body, '{"format":"x"}');
  equal(seen[0].init.headers['Content-Type'], 'application/json');
});

test('errors become ApiError with the server’s code and sentence', async () => {
  const { fetch } = fakeFetch(400, { error: { code: 'invalid', message: 'Connections must be between 1 and 64.', field: 'downloads.connections' } });
  const api = createApi('tok', { fetch });
  try {
    await api.get('/api/settings');
    throw new Error('no error');
  } catch (err) {
    equal(err instanceof ApiError, true);
    equal(err.status, 400);
    equal(err.code, 'invalid');
    equal(err.field, 'downloads.connections');
    equal(err.message, 'Connections must be between 1 and 64.');
    equal(err.link, '');
  }
});

test('a refusal keeps the page that helps', async () => {
  const { fetch } = fakeFetch(409, { error: { code: 'gated', message: 'Accept its terms first.', link: 'https://huggingface.co/org/name' } });
  const api = createApi('tok', { fetch });
  try {
    await api.send('POST', '/api/resolve', { url: 'org/name' });
    throw new Error('no error');
  } catch (err) {
    equal(err.code, 'gated');
    equal(err.link, 'https://huggingface.co/org/name');
  }
});

test('a server that is gone says so in words', async () => {
  const api = createApi('tok', { fetch: async () => { throw new TypeError('Failed to fetch'); } });
  try {
    await api.get('/api/app');
  } catch (err) {
    equal(err.code, 'unreachable');
    equal(err.message.startsWith('Model Grimoire isn’t responding'), true);
  }
});

test('204 has no body', async () => {
  const api = createApi('tok', { fetch: async () => new Response(null, { status: 204 }) });
  equal(await api.send('POST', '/api/app/open', { link: '' }), null);
});

test('a query that can’t be read says where', async () => {
  const { fetch } = fakeFetch(400, { error: { code: 'invalid', message: '“x” isn’t a kind of model.', field: 'q', at: { start: 5, length: 1 } } });
  const api = createApi('tok', { fetch });
  try {
    await api.read('/api/models?q=kind%3Ax');
    throw new Error('no error');
  } catch (err) {
    equal(err.field, 'q');
    equal(JSON.stringify(err.at), '{"start":5,"length":1}');
  }
});

test('blob reads a picture with the token', async () => {
  const seen = [];
  const api = createApi('tok', { fetch: async (path, init) => (seen.push({ path, init }), new Response('PNG', { status: 200 })) });
  equal(await (await api.blob('/api/models/1/pictures/0')).text(), 'PNG');
  equal(seen[0].init.headers['X-Grimoire-Token'], 'tok');
  const gone = createApi('tok', { fetch: async () => new Response(null, { status: 404 }) });
  try {
    await gone.blob('/api/models/1/pictures/9');
    throw new Error('no error');
  } catch (err) {
    equal(err.status, 404);
  }
});
