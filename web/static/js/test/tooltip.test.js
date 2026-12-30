import { h } from '../core/dom.js';
import { markKeyless } from '../ui/focus.js';
import { createPeek, PEEK_REST } from '../ui/peek.js';
import { createTooltips, REST, WARM } from '../ui/tooltip.js';
import { deepEqual, equal, fakeClock, test } from './runner.js';
import { testStage } from './stage.helpers.js';

test('a tooltip says why where a control can’t act, and hidden is gone from the page', () => {
  testStage();
  const why = h('button', { type: 'button', 'data-tip': 'Move', 'data-tip-why': 'Nothing is selected' }, 'Move');
  const named = h('button', { type: 'button', 'aria-label': 'More', 'data-tip': 'More' }, '…');
  const root = h('div', null, why, named);
  document.body.append(root);
  const tips = createTooltips(root);
  try {
    tips.show(why);
    equal(tips.el.checkVisibility(), true, 'shown');
    equal(tips.el.textContent, 'Nothing is selected', 'the why, not the name');
    equal(why.getAttribute('aria-describedby'), tips.el.id, 'read with its control');
    tips.hide();
    equal(tips.el.checkVisibility(), false, 'hidden, not left there at no opacity');
    equal(why.hasAttribute('aria-describedby'), false, 'and no longer read with it');
    tips.show(named);
    equal(named.hasAttribute('aria-describedby'), false, 'an icon button’s name is said once');
  } finally {
    tips.stop();
    tips.el.remove();
    root.remove();
  }
});

test('a tooltip that says what its control’s own words say describes nothing', () => {
  testStage();
  const name = 'a_very_long_model_name_that_is_cut_short_in_its_row';
  // A row named by its content, which holds the name whole though it shows cut.
  const row = h('div', { class: 'row', tabindex: '0', role: 'option', 'data-tip': name }, h('span', { class: 'row-name' }, name), h('span', null, 'LoRA'));
  const other = h('button', { type: 'button', 'data-tip': 'Reveal it in Explorer' }, 'Reveal');
  const root = h('div', null, row, other);
  document.body.append(root);
  const tips = createTooltips(root);
  try {
    tips.show(row);
    equal(tips.el.textContent, name, 'shown whole');
    equal(row.hasAttribute('aria-describedby'), false, 'the name said once, by the row');
    tips.show(other);
    equal(other.getAttribute('aria-describedby'), tips.el.id, 'words the control doesn’t say describe it');
  } finally {
    tips.stop();
    tips.el.remove();
    root.remove();
  }
});

test('the first tooltip waits for the pointer to rest; the next along a row shows at once', async () => {
  testStage();
  const clock = fakeClock();
  const button = (name) => h('button', { type: 'button', 'aria-label': name, 'data-tip': name }, '…');
  const [add, more, star] = [button('Add'), button('More'), button('Star')];
  const plain = h('span', null, 'words');
  const root = h('div', null, add, more, star, plain);
  document.body.append(root);
  const tips = createTooltips(root);
  const over = (t) => t.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  const out = (t, to) => t.dispatchEvent(new PointerEvent('pointerout', { bubbles: true, relatedTarget: to }));
  const shown = () => (tips.el.checkVisibility() ? tips.el.textContent : '');
  try {
    over(add);
    await clock.advance(REST - 10);
    equal(shown(), '', 'not before the pointer rests');
    await clock.advance(20);
    equal(shown(), 'Add', 'after it rests');
    out(add, more);
    over(more);
    equal(shown(), 'More', 'the next control’s at once while one shows');
    out(more, plain);
    over(plain);
    equal(shown(), '', 'gone at once off a control');
    await clock.advance(WARM - 10);
    out(plain, star);
    over(star);
    equal(shown(), 'Star', 'and at once soon after');
    out(star, plain);
    over(plain);
    await clock.advance(WARM + 10);
    out(plain, add);
    over(add);
    equal(shown(), '', 'after a while off them the pointer waits again');
    await clock.advance(REST + 10);
    equal(shown(), 'Add', 'and then shows it');
  } finally {
    tips.stop();
    tips.el.remove();
    root.remove();
  }
});

test('a shown tooltip follows its control: a reason taken away goes with it', async () => {
  testStage();
  const download = h('button', { type: 'button', 'aria-disabled': 'true', 'data-tip-why': 'It is being looked up' }, 'Download');
  const more = h('button', { type: 'button', 'aria-label': 'More', 'data-tip': 'More', 'data-tip-why': 'Nothing to do yet' }, '…');
  const root = h('div', null, download, more);
  document.body.append(root);
  const tips = createTooltips(root);
  try {
    tips.show(download);
    equal(tips.el.textContent, 'It is being looked up');
    delete download.dataset.tipWhy;
    await Promise.resolve();
    equal(tips.el.checkVisibility(), false, 'no words left: it goes');
    equal(download.hasAttribute('aria-describedby'), false, 'and is no longer read with it');
    tips.show(more);
    delete more.dataset.tipWhy;
    await Promise.resolve();
    equal(tips.el.checkVisibility(), true, 'its name stays');
    equal(tips.el.textContent, 'More', 'says what it says now');
    equal(more.hasAttribute('aria-describedby'), false, 'an icon button’s name said once');
  } finally {
    tips.stop();
    tips.el.remove();
    root.remove();
  }
});

test('a control whose action a key does says the key after its name while it can act, and follows it', async () => {
  testStage();
  const search = h('button', { type: 'button', 'aria-label': 'Search', 'data-tip': 'Search', 'aria-keyshortcuts': 'Control+F' }, '⌕');
  const back = h('button', { type: 'button', 'aria-label': 'Back to Library', 'data-tip': 'Back to Library', 'aria-keyshortcuts': 'Alt+ArrowLeft' }, '←');
  const root = h('div', null, search, back);
  document.body.append(root);
  const tips = createTooltips(root);
  const parts = () => [tips.el.firstChild.textContent, tips.el.querySelector('.tooltip-key')?.textContent ?? ''];
  try {
    tips.show(search);
    deepEqual(parts(), ['Search', 'Ctrl+F']);
    equal(tips.el.querySelector('.tooltip-key').getAttribute('aria-hidden'), 'true', 'read from the control, not again');
    equal(search.hasAttribute('aria-describedby'), false, 'its name said once');
    search.dataset.tipWhy = 'Search is open';
    await Promise.resolve();
    deepEqual(parts(), ['Search is open', ''], 'one that can’t act says why, with no key');
    tips.show(back);
    deepEqual(parts(), ['Back to Library', 'Alt+←']);
    back.removeAttribute('aria-keyshortcuts');
    await Promise.resolve();
    deepEqual(parts(), ['Back to Library', ''], 'a key taken away goes');
  } finally {
    tips.stop();
    tips.el.remove();
    root.remove();
  }
});

test('before the first key, focus the app gives opens no tooltip, and the pointer’s still do; after it, focus does', async () => {
  testStage();
  const clock = fakeClock();
  const name = 'a_very_long_model_name_that_is_cut_short_in_its_row';
  // The row the Library focuses on opening, its name cut, so whole in its tooltip.
  const row = h('div', { class: 'row', tabindex: '0', 'data-tip': name }, h('span', { class: 'row-name' }, name));
  const more = h('button', { type: 'button', 'aria-label': 'More', 'data-tip': 'More' }, '…');
  const root = h('div', null, row, more);
  document.body.append(root);
  const tips = createTooltips(root);
  markKeyless(document);
  try {
    row.focus();
    equal(row.matches(':focus-visible'), true, 'Chrome counts a script’s focus before any input as seen');
    equal(tips.el.checkVisibility(), false, 'no tooltip over the row, as no ring');
    more.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
    await clock.advance(REST);
    equal(tips.el.textContent, 'More', 'the pointer’s tooltip, as ever');
    more.dispatchEvent(new PointerEvent('pointerout', { bubbles: true }));
    await clock.advance(WARM + 1);
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
    more.focus();
    equal(tips.el.textContent, 'More', 'after the first key, focus brings it at once');
    row.focus();
    equal(tips.el.textContent, name);
  } finally {
    document.documentElement.classList.remove('is-keyless');
    tips.stop();
    tips.el.remove();
    root.remove();
  }
});

test('a row’s picture peeks out beside its square once the pointer rests there, and goes as it leaves or a key is pressed', async () => {
  testStage();
  const clock = fakeClock();
  const square = (url) => h('span', { class: 'picture', 'data-url': url });
  const [withPicture, without] = [square('blob:one'), square('')];
  const root = h('div', null, withPicture, without, h('span', { class: 'name' }, 'name'));
  document.body.append(root);
  const peek = createPeek(root, { selector: '.picture', urlOf: (sq) => sq.dataset.url });
  const over = (t) => t.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
  const out = (t, to) => t.dispatchEvent(new PointerEvent('pointerout', { bubbles: true, relatedTarget: to }));
  const shown = () => peek.el.checkVisibility();
  try {
    over(withPicture);
    await clock.advance(PEEK_REST - 10);
    equal(shown(), false, 'not before the pointer rests');
    await clock.advance(20);
    equal(shown(), true, 'after it rests');
    equal(peek.el.querySelector('img').getAttribute('src'), 'blob:one', 'the square’s own picture');
    equal(peek.el.getBoundingClientRect().left >= withPicture.getBoundingClientRect().right, true, 'beside it, to its right');
    out(withPicture, without);
    equal(shown(), false, 'gone as the pointer leaves');
    over(without);
    await clock.advance(PEEK_REST + 10);
    equal(shown(), false, 'none for a square with no picture');
    over(withPicture);
    await clock.advance(PEEK_REST + 10);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    equal(shown(), false, 'gone at a key');
  } finally {
    peek.stop();
    root.remove();
  }
});
