// Rows' and tiles' first pictures (docs/security.md, "The UI"):
// fetched as blobs (an <img> can't send the token), four at a time, the
// newest asked first; at most 40 wait, those waiting longest dropped (a row
// long scrolled past), to be asked again when it comes back; those the page
// shows are kept, and beside them the last 150 fetched, each at the size it
// is shown, not as the file it came as (docs/performance.md, "Events and the
// UI"). One that can't be fetched isn't asked for again. A first picture
// that is a sample not fetched yet has the server fetch the model's samples,
// once (spec § 6, Previews).

export const AT_ONCE = 4;
export const WAITING = 40;
export const KEPT = 150;

// The largest a first picture is shown, in CSS pixels: a tile's, 3:4 and
// under 230 wide with three or more to a line (rows.js, tileLayout), as the
// window's sizes give (design.md, "Narrow windows"), and 1.03 of that under
// the pointer (motion.css). A row's square is 28.
const SHOWN = { width: 240, height: 320 };
// What a small picture is kept as: WebP keeps a clear background, and at
// this quality shows no loss at the size it is drawn. A browser that can't
// write one answers a PNG.
const AS = { type: 'image/webp', quality: 0.9 };
const LONGEST = 16383; // the longest side a WebP holds: a longer copy would be written cut
// The types a still picture comes as. A GIF, an AVIF and a video are shown
// as they came.
const STILL = ['image/png', 'image/jpeg', 'image/webp'];
const CHUNKS = 64; // a PNG's chunks read at most, looking for its first IDAT

const bytes = async (blob, from, to) => new Uint8Array(await blob.slice(from, to).arrayBuffer());
const text = (b) => String.fromCharCode(...b);

// moves says whether a PNG or a WebP is animated, by its header: a PNG that
// names acTL before its first IDAT, a WebP whose VP8X flags have Animation.
// A PNG it can't tell of moves.
async function moves(blob) {
  if (blob.type === 'image/jpeg') return false;
  if (blob.type === 'image/webp') {
    // After RIFF, its size and WEBP: the first chunk's name, size and flags.
    const b = await bytes(blob, 12, 21);
    return text(b.subarray(0, 4)) === 'VP8X' && (b[8] & 2) !== 0;
  }
  for (let at = 8, n = 0; n < CHUNKS; n++) {
    // A chunk's length and name; its data and a CRC follow.
    const b = await bytes(blob, at, at + 8);
    const name = text(b.subarray(4));
    if (name === 'IDAT') return false;
    if (name === 'acTL' || b.length < 8) return true;
    at += 12 + new DataView(b.buffer).getUint32(0);
  }
  return true;
}

// small answers a still picture no larger than covers SHOWN on a screen of
// ratio device pixels to one of CSS's, its shape kept, so a tile's and a row's object-fit crop it as before:
// decoded off the main thread, drawn once on a canvas and read back as a
// Blob, the file it came as let go. One already that small, one that moves,
// one the browser won't draw on a canvas, one so long that its copy would
// pass LONGEST and one whose small copy would hold more bytes are answered
// as they came.
async function small(blob, ratio) {
  let full = null;
  try {
    if (!STILL.includes(blob.type) || (await moves(blob))) return blob;
    full = await createImageBitmap(blob);
    let width = Math.ceil(SHOWN.width * ratio);
    let height = Math.ceil(SHOWN.height * ratio);
    if (full.width <= width || full.height <= height) return blob;
    // The side that fills the box is the box's; the other runs past it.
    if (full.width * height > full.height * width) width = Math.round((full.width * height) / full.height);
    else height = Math.round((full.height * width) / full.width);
    if (width > LONGEST || height > LONGEST) return blob;
    const canvas = new OffscreenCanvas(width, height);
    const to = canvas.getContext('2d');
    to.imageSmoothingQuality = 'high';
    to.drawImage(full, 0, 0, width, height);
    const made = await canvas.convertToBlob(AS);
    return made.size < blob.size ? made : blob;
  } catch {
    return blob;
  } finally {
    full?.close();
  }
}

// firstPicture answers createPictures' fetch over the API: the model's first
// picture, made small for a screen of that ratio (made), its samples fetched
// first when it isn't there yet. The server fetches nothing with Fetch
// samples off, or for one that failed.
export function firstPicture(api, made = small) {
  const first = async (id, ratio) => made(await api.blob(`/api/models/${id}/pictures/0`), ratio);
  return async (id, ratio = devicePixelRatio) => {
    try {
      return await first(id, ratio);
    } catch (err) {
      if (err.status !== 404) throw err;
      const list = await api.send('POST', `/api/models/${id}/pictures/fetch`, {});
      if (!list?.items?.[0]?.ready) throw err;
      return first(id, ratio);
    }
  };
}

// createPictures: fetch(id, ratio) answers the first picture's Blob, made
// for a screen of ratio() device pixels to one of CSS's; changed() hears
// that one came, or that one can't. url(id, lead) answers its object URL, or
// asks for it and answers null, lead being the picture the model is shown by
// (its model's lead): another than the one fetched for has it fetched again.
// One made for a less dense screen than this (the page zoomed in since, or
// its window moved) is asked for again, once, and answered until the sharper
// one comes; failed(id) says it can't be had. shown() answers the URLs the page's
// pictures are drawn from (a row's, a tile's, a dialog's, one that flies):
// none of those is let go, as each would be asked for again, without end
// where the page holds more than are kept.
const inPage = () => new Set(Array.from(document.images, (img) => img.src));

export function createPictures({ fetch, changed, makeURL = (b) => URL.createObjectURL(b), dropURL = (u) => URL.revokeObjectURL(u), shown = inPage, ratio = () => devicePixelRatio }) {
  const urls = new Map(); // id → url, the oldest first
  const asked = []; // ids waiting, the newest last
  const fetching = new Set(); // ids on their way: asked again meanwhile, they aren't fetched twice
  const failed = new Set();
  const stale = new Set(); // ids forgotten on their way: what comes is dropped and asked for again
  const leads = new Map(); // id → the lead its picture was asked for
  const madeFor = new Map(); // id → the ratio its picture was asked for
  // again says whether id was forgotten while on its way, and asks for it.
  const again = (id) => {
    if (!stale.delete(id)) return false;
    asked.push(id);
    return true;
  };

  // trim lets go of the oldest the page doesn't show, past KEPT of them:
  // one that just came isn't drawn yet, and is among the last kept.
  function trim() {
    if (urls.size <= KEPT) return;
    const page = shown();
    let spare = 0;
    for (const u of urls.values()) if (!page.has(u)) spare++;
    for (const [id, u] of urls) {
      if (spare <= KEPT) return;
      if (page.has(u)) continue;
      dropURL(u);
      urls.delete(id);
      spare--;
    }
  }

  function pump() {
    while (fetching.size < AT_ONCE && asked.length) {
      const id = asked.pop();
      fetching.add(id);
      madeFor.set(id, ratio());
      fetch(id, madeFor.get(id))
        .then((b) => {
          if (again(id)) return;
          // A sharper one takes the place of the one shown meanwhile.
          if (urls.has(id)) dropURL(urls.get(id));
          urls.delete(id);
          urls.set(id, makeURL(b));
          trim();
          changed();
        })
        .catch(() => {
          if (again(id)) return;
          failed.add(id);
          changed();
        })
        .finally(() => {
          fetching.delete(id);
          pump();
        });
    }
  }

  // forget drops what was had for id, to be asked for again.
  function forget(id) {
    const u = urls.get(id);
    if (u) dropURL(u);
    urls.delete(id);
    failed.delete(id);
    if (fetching.has(id)) stale.add(id);
  }

  return {
    url(id, lead = '') {
      if (leads.has(id) && leads.get(id) !== lead) forget(id);
      leads.set(id, lead);
      const u = urls.get(id);
      if (u && !(madeFor.get(id) < ratio())) return u;
      if (!failed.has(id) && !asked.includes(id) && !fetching.has(id)) {
        asked.push(id);
        if (asked.length > WAITING) asked.splice(0, asked.length - WAITING);
        pump();
      }
      return u ?? null;
    },
    failed: (id) => failed.has(id),
    // retry lets a picture that couldn't be fetched be asked for again: its
    // model changed (a scan found a picture beside it).
    retry: (id) => failed.delete(id),
    forget,
    // state says where a picture is without asking for it: a card is drawn
    // again when it changes.
    state: (id) => (urls.has(id) ? 'here' : failed.has(id) ? 'failed' : ''),
    // waiting is the ids asked for and not fetched yet, the next first.
    waiting: () => [...asked].reverse(),
    clear() {
      for (const u of urls.values()) dropURL(u);
      urls.clear();
      leads.clear();
      madeFor.clear();
      asked.length = 0;
    },
  };
}
