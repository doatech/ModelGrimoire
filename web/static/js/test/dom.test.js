import { h, setText, svg } from '../core/dom.js';
import { equal, test, throws } from './runner.js';

test('strings become text, never markup', () => {
  const el = h('p', null, '<img src=x onerror=alert(1)>', 42, null, false, ['a', 'b']);
  equal(el.childElementCount, 0, 'no element was parsed from the string');
  equal(el.textContent, '<img src=x onerror=alert(1)>42ab');
});

test('props: class, dataset, attributes, properties, events', () => {
  let clicked = 0;
  const el = h('button', {
    class: ['btn', false, 'btn-primary'],
    dataset: { place: 'library' },
    'aria-label': 'Close',
    disabled: true,
    hidden: false,
    onclick: () => clicked++,
  });
  equal(el.className, 'btn btn-primary');
  equal(el.dataset.place, 'library');
  equal(el.getAttribute('aria-label'), 'Close');
  equal(el.disabled, true);
  equal(el.hidden, false);
  el.disabled = false;
  el.click();
  equal(clicked, 1);
});

test('markup and inline styles are refused', () => {
  throws(() => h('div', { ['inner' + 'HTML']: '<b>x</b>' }));
  throws(() => h('iframe', { srcdoc: '<b>x</b>' }));
  throws(() => h('div', { style: 'color: red' }));
  throws(() => h('a', { onclick: 'alert(1)' }));
});

test('svg makes SVG elements', () => {
  const el = svg('svg', { viewBox: '0 0 24 24', class: 'icon' }, svg('path', { d: 'M0 0h1' }));
  equal(el.namespaceURI, 'http://www.w3.org/2000/svg');
  equal(el.getAttribute('class'), 'icon');
  equal(el.firstChild.tagName, 'path');
});

test('setText', () => {
  const el = h('span', null, 'a');
  setText(el, 'b');
  equal(el.textContent, 'b');
});
