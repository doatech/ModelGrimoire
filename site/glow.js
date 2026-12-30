// Glyphs behind the page light up one at a time, at random, around the pointer or a touch.
// img/glyphs.svg has at most one glyph in each cell, so a lit glyph is its cell drawn once more.
const CELL = 96, REACH = 120;
const layer = document.querySelector('.glyphs');
const still = matchMedia('(prefers-reduced-motion: reduce)');
const lit = new Set();
const between = (a, b) => a + Math.random() * (b - a);
let at = null, last = 0;

function light() {
  if (!at) return;
  // Most picks land close by, a few further out, so the lit area has no edge.
  const away = REACH * Math.sqrt(-2 * Math.log(1 - Math.random())), angle = between(0, 2 * Math.PI);
  const x = Math.floor((at.x + away * Math.cos(angle)) / CELL) * CELL;
  const y = Math.floor((at.y + away * Math.sin(angle)) / CELL) * CELL;
  const cell = `${x},${y}`;
  if (x < 0 || y < 0 || lit.has(cell)) return;
  lit.add(cell);
  const glyph = document.createElement('i');
  Object.assign(glyph.style, { left: `${x}px`, top: `${y}px`, backgroundPosition: `${-x}px ${-y}px` });
  layer.append(glyph);
  const peak = between(.12, .5);
  glyph.animate(
    { opacity: [0, peak, peak * between(.35, .9), peak * between(.5, 1), 0], offset: [0, between(.1, .25), between(.35, .5), between(.55, .7), 1] },
    { duration: between(1400, 4200), delay: between(0, 350), easing: 'ease-in-out' },
  ).onfinish = () => { glyph.remove(); lit.delete(cell); };
}

function follow(e) {
  at = { x: e.pageX, y: e.pageY };
  if (e.timeStamp - last < 60) return;
  last = e.timeStamp;
  light();
}
addEventListener('pointermove', follow, { passive: true });
addEventListener('pointerdown', e => { follow(e); for (let i = 0; i < 4; i++) light(); }, { passive: true });
document.documentElement.addEventListener('pointerleave', () => { at = null; });
// A resting pointer keeps a slow flicker going.
setInterval(() => { if (!document.hidden && !still.matches) light(); }, 260);
