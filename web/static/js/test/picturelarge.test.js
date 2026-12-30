import { h } from '../core/dom.js';
import { createReader, INFO_SETTINGS, INFO_TEXT, infoText, KEEP, openLarge, pictureInfo } from '../ui/pictures.js';
import { stageOpen } from '../ui/stage.js';
import { atEnd, deepEqual, equal, settled, test, until } from './runner.js';
import { testStage } from './stage.helpers.js';

// Object URLs counted: made, and freed.
function countURLs() {
  const made = new Set();
  const create = URL.createObjectURL;
  const revoke = URL.revokeObjectURL;
  URL.createObjectURL = (b) => {
    const u = create.call(URL, b);
    made.add(u);
    return u;
  };
  URL.revokeObjectURL = (u) => {
    made.delete(u);
    revoke.call(URL, u);
  };
  atEnd(() => {
    URL.createObjectURL = create;
    URL.revokeObjectURL = revoke;
  });
  return made;
}

const blob = () => new Blob(['x'], { type: 'text/plain' });

test('the large view keeps a few pictures read, frees them as it closes, and makes none after', async () => {
  const live = countURLs();
  const held = [];
  const reader = createReader((p) => (p.hold ? new Promise((r) => held.push(() => r(blob()))) : Promise.resolve(blob())), { keyOf: (p) => p.i, wanted: (k) => k === 0 });
  for (let i = 0; i < KEEP + 4; i++) await reader.read({ i });
  equal(reader.size, KEEP, `${KEEP} kept`);
  equal(live.size, KEEP, 'the rest freed');
  const late = reader.read({ i: 99, hold: true });
  reader.freeAll();
  equal(live.size, 0, 'all freed as it closes');
  held[0]();
  equal(await late, '', 'an answer after makes no URL');
  equal(live.size, 0);
});

test('the picture large steps with the arrows, uncovers a covered one, and says where it closed', async () => {
  testStage();
  countURLs();
  const tileEl = h('button', null, 'tile');
  document.body.append(tileEl);
  atEnd(() => tileEl.remove());
  tileEl.focus();
  const uncovered = new Set();
  const items = [{ i: 0, ready: true }, { i: 1, ready: true, cover: true }, { i: 2, ready: true }];
  let closedAt = -1;
  const large = openLarge({
    items,
    at: 0,
    fetch: () => Promise.resolve(blob()),
    keyOf: (p) => String(p.i),
    covered: (p) => p.cover && !uncovered.has(p.i),
    uncover: (p) => uncovered.add(p.i),
    onClose: (at) => (closedAt = at),
    returnTo: tileEl,
  });
  await settled();
  equal(large.el.getAttribute('aria-label'), 'Picture 1 of 3');
  equal(large.el.querySelector('.picture-large-step.is-back').hidden, true, 'no step back from the first');
  const key = (k) => large.el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  key('ArrowRight');
  equal(large.el.getAttribute('aria-label'), 'Picture 2 of 3');
  const cover = large.el.querySelector('.picture-large-cover');
  equal(Boolean(cover), true, 'a covered one shows covered');
  cover.click();
  equal(uncovered.has(1), true);
  await until(() => large.el.querySelector('.picture-large-picture'), 'it shows once uncovered');
  key('ArrowRight');
  key('ArrowRight');
  equal(large.el.getAttribute('aria-label'), 'Picture 3 of 3', 'no step past the last');
  key('Escape');
  await until(() => !stageOpen(), 'Esc closes it');
  equal(closedAt, 2);
});

test('a step button that hides as it reaches the end hands focus on, so the arrows still step', async () => {
  testStage();
  countURLs();
  const tileEl = h('button', null, 'tile');
  document.body.append(tileEl);
  atEnd(() => tileEl.remove());
  tileEl.focus();
  const large = openLarge({ items: [{ i: 0 }, { i: 1 }, { i: 2 }], at: 1, fetch: () => Promise.resolve(blob()), keyOf: (p) => String(p.i), returnTo: tileEl });
  await settled();
  const next = large.el.querySelector('.picture-large-step.is-on');
  next.focus();
  next.click();
  equal(large.el.getAttribute('aria-label'), 'Picture 3 of 3');
  equal(next.hidden, true);
  equal(large.el.contains(document.activeElement), true, 'focus stays in the picture large, not on the page');
  document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true, cancelable: true }));
  equal(large.el.getAttribute('aria-label'), 'Picture 2 of 3', '← steps back');
  large.close();
  await until(() => !stageOpen(), 'closed');
});

test('what a picture came with: its prompt and settings, read with care, named as A1111 names them and in its order', () => {
  const info = pictureInfo({
    seed: 1234567890, prompt: '  a lighthouse, dusk\n<lora:detail:0.8>  ', negativePrompt: 'blurry', cfgScale: '7', steps: 30, sampler: 'DPM++ 2M Karras', Size: '832x1216',
    Model: 'sd_xl_base_1.0', 'Clip skip': '2', clipSkip: 3, hashes: { model: 'x' }, resources: [{ name: 'a' }], comfy: `{"nodes": "${'n'.repeat(300)}"}`, 'Hires upscale': 1.5,
    empty: '  ', nothing: null, yes: true, 'odd: key': 'x', 'a, b': 'y', '': 'z', denoising_strength: 0.4, VAE: 'sdxl_vae', 'Created Date': '2024-05-01', 'Lora hashes': 'detail: 7c6b, glow: 1a2b',
  });
  equal(info.prompt, 'a lighthouse, dusk\n<lora:detail:0.8>', 'the prompt whole, its lines kept');
  equal(info.negative, 'blurry');
  deepEqual(info.settings.map((x) => `${x.label}=${x.value}`), ['Steps=30', 'Sampler=DPM++ 2M Karras', 'CFG scale=7', 'Seed=1234567890', 'Size=832x1216', 'Model=sd_xl_base_1.0',
    'Clip skip=2', 'Hires upscale=1.5', 'Denoising strength=0.4', 'VAE=sdxl_vae', 'Created Date=2024-05-01', 'Lora hashes=detail: 7c6b, glow: 1a2b'],
    'the known first, numbers as text read, a key as words; a list, a workflow, nothing, a label that would part the line and one said twice passed over');
  equal(infoText(info), 'a lighthouse, dusk\n<lora:detail:0.8>\nNegative prompt: blurry\nSteps: 30, Sampler: DPM++ 2M Karras, CFG scale: 7, Seed: 1234567890, Size: 832x1216, '
    + 'Model: sd_xl_base_1.0, Clip skip: 2, Hires upscale: 1.5, Denoising strength: 0.4, VAE: sdxl_vae, Created Date: 2024-05-01, Lora hashes: "detail: 7c6b, glow: 1a2b"',
  'Copy all: as A1111 writes it, a value with a comma or a colon quoted');
  deepEqual(pictureInfo({ prompt: 'a cat', width: 512, height: '768', SEED: '5', Sampler_Name: 'Euler a' }).settings.map((x) => `${x.label}=${x.value}`), ['Sampler=Euler a', 'Seed=5', 'Size=512x768'],
    'a size from its width and height; names ignoring case');
  deepEqual(pictureInfo({ width: 512 }).settings, [{ label: 'Width', value: '512' }], 'a width alone is itself');
  deepEqual(pictureInfo({ seed: 7 }), { prompt: '', negative: '', settings: [{ label: 'Seed', value: '7' }] }, 'settings alone');
  equal(infoText(pictureInfo({ negativePrompt: 'blurry' })), 'Negative prompt: blurry');
  for (const none of [null, undefined, 'a prompt', 7, [{ prompt: 'x' }], {}, { resources: [], hashes: {} }, { prompt: '   ', seed: '' }]) {
    equal(pictureInfo(none), null, `nothing to tell: ${JSON.stringify(none)}`);
  }
  const long = 'x'.repeat(50000);
  equal(pictureInfo({ prompt: long }).prompt, long, 'a long prompt kept whole, for Copy');
  const many = pictureInfo(Object.fromEntries(Array.from({ length: 5000 }, (_, i) => [`key ${i}`, i])));
  equal(many.settings.length, INFO_SETTINGS, 'so many at most');
});

// said is what a button that says one of two things says: the words
// drawn, the other hidden.
const said = (b) => [...b.querySelectorAll('.button-swap-words > *')].find((w) => getComputedStyle(w).visibility === 'visible')?.textContent;

// stubClipboard keeps what is copied: the page can't write to the clipboard
// without the window's focus.
function stubClipboard() {
  const copied = [];
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (t) => void copied.push(t) } });
  atEnd(() => delete navigator.clipboard);
  return copied;
}

test('the picture large says where it is, has a close, and shows what a picture came with beside it until the person hides it, which is kept', async () => {
  testStage();
  countURLs();
  const copied = stubClipboard();
  const tileEl = h('button', null, 'tile');
  document.body.append(tileEl);
  atEnd(() => tileEl.remove());
  tileEl.focus();
  const long = 'y'.repeat(INFO_TEXT + 10);
  const items = [{ i: 0, meta: { prompt: long, seed: 5 } }, { i: 1 }, { i: 2, cover: true, meta: { prompt: 'covered' } }];
  const problems = [];
  const open = () => openLarge({ items, at: 0, fetch: () => Promise.resolve(blob()), keyOf: (p) => String(p.i), covered: (p) => Boolean(p.cover), problem: (w) => problems.push(w), returnTo: tileEl });
  let large = open();
  await settled();
  const q = (sel) => large.el.querySelector(sel);
  equal(q('.picture-large-count').textContent, '1 of 3', 'where it is, shown');
  deepEqual([q('.picture-large-info').hidden, large.el.classList.contains('has-info')], [false, true]);
  equal(q('.picture-large-info-words').textContent, `${long.slice(0, INFO_TEXT)}…`, 'a long prompt shown cut');
  equal(q('.picture-large-info-body').classList.contains('selectable'), true);
  const copyPrompt = q('.picture-large-info-foot .button');
  const copyAll = () => q('.picture-large-info-foot .button:last-child');
  const before = [copyPrompt.getBoundingClientRect().width, copyAll().getBoundingClientRect().left];
  copyPrompt.click();
  await until(() => copied.length);
  equal(copied[0], long, 'Copy prompt copies it whole');
  equal(said(copyPrompt), 'Copied', 'and says so in place');
  deepEqual([copyPrompt.getBoundingClientRect().width, copyAll().getBoundingClientRect().left], before, 'keeping its size: the next stays where it was');
  navigator.clipboard.writeText = async () => {
    throw new Error('refused');
  };
  copyAll().click();
  await until(() => problems.length);
  deepEqual([problems, said(copyAll())], [['It couldn’t be copied.'], 'Copy all'], 'a refusal is a problem, said as the page says it');
  const toggle = q('.picture-large-toggle');
  equal(toggle.getAttribute('aria-expanded'), 'true');
  toggle.focus();
  toggle.click();
  deepEqual([q('.picture-large-info').hidden, said(toggle), toggle.getAttribute('aria-expanded'), large.el.classList.contains('has-info')], [true, 'Show the prompt', 'false', false], 'hidden');
  const key = (k) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  key('ArrowRight');
  equal(toggle.hidden, true, 'a picture with nothing to tell has no switch');
  equal(large.el.contains(document.activeElement), true, 'focus on it stays in the picture large');
  key('ArrowRight');
  deepEqual([toggle.hidden, q('.picture-large-info').hidden], [true, true], 'nor a covered one');
  q('.picture-large-close').click();
  await until(() => !stageOpen(), 'the close closes it');
  large = open();
  await settled();
  deepEqual([q('.picture-large-info').hidden, said(q('.picture-large-toggle'))], [true, 'Show the prompt'], 'hidden, it stays hidden the next time');
  q('.picture-large-toggle').click();
  equal(q('.picture-large-info').hidden, false, 'and shows again');
  large.close();
  await until(() => !stageOpen());
});

test('Show first chooses the picture shown, or none, follows it as the order changes, and shows only for one that shows', async () => {
  testStage();
  countURLs();
  const tileEl = h('button', null, 'tile');
  document.body.append(tileEl);
  atEnd(() => tileEl.remove());
  let items = [{ i: 0, ready: true }, { i: 1, ready: true }, { i: 2, ready: true, cover: true }];
  const asked = [];
  let large = null;
  large = openLarge({
    items,
    at: 1,
    fetch: () => Promise.resolve(blob()),
    keyOf: (p) => String(p.i),
    covered: (p) => Boolean(p.cover),
    lead: {
      on: (p) => Boolean(p.lead),
      set: async (p, on) => {
        asked.push([p.i, on]);
        const rest = items.filter((x) => x.i !== p.i).map((x) => ({ ...x, lead: false }));
        items = on ? [{ ...p, lead: true }, ...rest] : [...rest, { ...p, lead: false }];
        large.update(items);
      },
    },
    returnTo: tileEl,
  });
  const lead = large.el.querySelector('.picture-large-lead');
  equal(lead.hidden, false);
  equal(lead.getAttribute('aria-pressed'), 'false');
  lead.click();
  await until(() => lead.getAttribute('aria-pressed') === 'true', 'chosen, it says Shown first');
  deepEqual(asked, [[1, true]]);
  equal(lead.classList.contains('is-swapped'), true);
  equal(large.at, 0, 'the picture large stays on it, now first');
  lead.click();
  await until(() => lead.getAttribute('aria-pressed') === 'false', 'pressed again, none is');
  deepEqual(asked, [[1, true], [1, false]]);
  large.update(items, items.findIndex((x) => x.cover));
  equal(lead.hidden, true, 'a covered picture can’t be chosen');
  large.close();
  await until(() => !stageOpen());
});

test('the picture large reads its pictures again when they are numbered again, staying on the one shown', async () => {
  testStage();
  countURLs();
  const tileEl = h('button', null, 'tile');
  document.body.append(tileEl);
  atEnd(() => tileEl.remove());
  const asked = [];
  const items = [{ index: 0, id: 'a', ready: true }, { index: 1, id: 'b', ready: true }];
  const large = openLarge({ items, at: 1, fetch: (p) => (asked.push(`${p.id}${p.index}`), Promise.resolve(blob())), keyOf: (p) => p.id, returnTo: tileEl });
  await until(() => large.el.querySelector('.picture-large-picture'));
  large.update([{ index: 0, id: 'a', ready: true }, { index: 1, id: 'b', ready: true }]);
  await settled();
  const once = asked.length;
  large.update([{ index: 0, id: 'b', ready: true }, { index: 1, id: 'a', ready: true }]);
  equal(large.at, 0, 'still on b, now first');
  await until(() => asked.includes('b0'), 'b read again by its new number');
  equal(asked.length > once, true);
  large.close();
  await until(() => !stageOpen());
});
