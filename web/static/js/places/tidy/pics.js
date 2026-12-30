// The rows' first pictures (docs/security.md, "The UI": fetched as
// blobs, as an <img> can't send the token): four at a time, the newest
// asked first, each model's once, freed when the place goes. A model whose
// picture can't be read shows its kind's shape.

const AT_ONCE = 4;
const WAITING = 40; // older asks are dropped: their rows scrolled away

// createPics({api, drawn, cover}) answers {url(model), cover, free()}:
// url is the model's picture's object URL once fetched, '' until then (and
// for none); drawn() hears a picture come; cover() says whether adult
// pictures are covered.
export function createPics({ api, drawn = () => {}, cover = () => true }) {
  const urls = new Map(); // model id → object URL, or '' for none
  const waiting = []; // ids, newest last
  const asked = new Set(); // ids waiting or on their way
  let running = 0;
  let dead = false;

  async function next() {
    while (!dead && running < AT_ONCE && waiting.length) {
      const id = waiting.pop();
      running++;
      api.blob(`/api/models/${id}/pictures/0`)
        .then((b) => {
          if (dead) return;
          urls.set(id, URL.createObjectURL(b));
          drawn();
        })
        .catch(() => {
          if (!dead) urls.set(id, '');
        })
        .finally(() => {
          asked.delete(id);
          running--;
          next();
        });
    }
  }

  return {
    url(m) {
      if (!m?.preview) return '';
      if (urls.has(m.id)) return urls.get(m.id);
      if (!asked.has(m.id)) {
        asked.add(m.id);
        waiting.push(m.id);
        if (waiting.length > WAITING) asked.delete(waiting.shift());
        queueMicrotask(next);
      }
      return '';
    },
    get cover() {
      return cover();
    },
    free() {
      dead = true;
      for (const u of urls.values()) if (u) URL.revokeObjectURL(u);
      urls.clear();
      waiting.length = 0;
    },
  };
}
