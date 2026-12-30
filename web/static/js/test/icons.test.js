import { icon, iconNames, kindIcon } from '../ui/icons.js';
import { fillTo, sectorPath, stateNames, stateShape } from '../ui/states.js';
import { equal, test, throws } from './runner.js';

test('every icon is drawn in currentColor on its grid, hidden from screen readers', () => {
  for (const name of iconNames) {
    const el = icon(name);
    equal(el.getAttribute('aria-hidden'), 'true', name);
    equal(el.getAttribute('width'), el.viewBox.baseVal.width.toString(), `${name} is drawn at its grid's size`);
    equal(el.getAttribute('fill') === 'currentColor' || el.getAttribute('stroke') === 'currentColor', true, `${name} takes its colour from its words`);
    equal(el.childElementCount > 0, true, `${name} has parts`);
  }
  equal(icon('check', 12).getAttribute('width'), '12', 'a size given is kept');
  equal(icon('check', 12).getAttribute('viewBox'), '0 0 16 16', 'on its grid all the same');
  throws(() => icon('nothing'), 'an unknown name');
});

test('the six kinds have their shapes, any other kind the plain square', () => {
  for (const kind of ['checkpoint', 'lora', 'vae', 'controlnet', 'embedding', 'upscaler']) {
    equal(kindIcon(kind).classList.contains(`icon-${kind}`), true, kind);
  }
  equal(kindIcon('text_encoder').classList.contains('icon-kind'), true);
  equal(kindIcon('diffusion_model').classList.contains('icon-kind'), true);
});

test('each state has a shape of its own, so it reads without colour', () => {
  const drawn = new Map();
  for (const state of stateNames) {
    const el = stateShape(state, { fraction: 0.4 });
    equal(el.getAttribute('aria-hidden'), 'true', state);
    equal(el.classList.contains(`state-${state}`), true, state);
    // Shapes drawn in the same place by the same marks are told apart only by colour.
    const marks = [...el.children].map((c) => [c.tagName, ...[...c.attributes].filter((a) => a.name !== 'class').map((a) => `${a.name}=${a.value}`)].join(' ')).join('|');
    drawn.set(marks, [...(drawn.get(marks) ?? []), state]);
  }
  // A step not reached is waiting's ring, faint; a file to delete is new's
  // dot, in a plan, beside its words. No other two share a shape.
  const shared = [...drawn.values()].filter((s) => s.length > 1).map((s) => s.join(' ')).sort();
  equal(shared.join(', '), 'new deletes, waiting todo');
  throws(() => stateShape('nothing'), 'an unknown state');
});

test('the working circle fills as far as it has got', () => {
  equal(sectorPath(0), '', 'none');
  equal(sectorPath(-1), '', 'below none');
  equal(sectorPath(undefined), '', 'unknown is none');
  equal(sectorPath(0.25), 'M7 7V3.4A3.6 3.6 0 0 1 10.6 7Z', 'a quarter');
  equal(sectorPath(0.75), 'M7 7V3.4A3.6 3.6 0 1 1 3.4 7Z', 'three quarters, as the board draws checking');
  equal(sectorPath(1).startsWith('M7 3.4a3.6 3.6 0 1 1 0 7.2'), true, 'all of it is a whole disc');
  equal(sectorPath(2), sectorPath(1), 'past all');

  const turning = stateShape('working');
  equal(turning.classList.contains('is-turning'), true, 'no end known: it turns');
  fillTo(turning, 0.5);
  equal(turning.classList.contains('is-turning'), false, 'an end known: it stops turning');
  equal(turning.querySelector('.state-fill').getAttribute('d'), sectorPath(0.5));
  equal(stateShape('working', { fraction: 0 }).classList.contains('is-turning'), false, 'none yet is still known');
});
