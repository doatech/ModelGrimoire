// Messages at their three levels, Empty with each of its marks, and a list
// with no match.

import { h } from '../../core/dom.js';
import { createMessages } from '../../frame/messages.js';
import { emptyWords } from '../../places/tidy/words.js';
import { button } from '../../ui/button.js';
import { empty, noneLine } from '../../ui/empty.js';
import { icon } from '../../ui/icons.js';
import { notice } from '../../ui/notice.js';
import { free } from './gallery.js';

// The messages host, filled through the real messages with nothing to time
// them: the stage stands open, so the gallery holds them still.
const messages = () => {
  const host = h('div', { class: 'gallery-messages' });
  let open = false;
  const hear = new Set();
  const m = createMessages({ host, stageOpen: () => open, onStage: (fn) => (hear.add(fn), () => {}) });
  m.problem({ text: 'Neon Noir couldn’t be moved. Another app has the file open.', actions: [{ label: 'Try again', run: () => {} }, { label: 'Show the model', run: () => {} }] });
  m.done({ text: 'Moved 2 models to loras / SDXL / styles.', action: { label: 'Undo', run: () => {} } });
  m.done({ text: '12 downloads finished.', action: { label: 'Show', run: () => {} } });
  // Held: as under the stage, but not inert.
  open = true;
  for (const fn of hear) fn(true);
  host.inert = false;
  return host;
};

const answers = () => h('div', { class: 'gallery-row-of' },
  button('Add to Favourites', { icon: 'star' }), icon('arrowRight'), button('In Favourites', { icon: 'starOn' }));

export const feedbackBoard = {
  id: 'feedback',
  title: 'Messages and empty places',
  intro: 'A problem stays until it is closed; something finished leaves by itself; a small thing gets no message, the control answers.',
  groups: () => [
    free('Messages', 'At most three, newest at the foot. They rise 4 px and fade in over 160 ms; with less motion they only fade.', messages()),
    free('A small thing you did', 'No message: the control answers.', answers()),
    free('Notice', 'Inside a page, never across a place: one at most, gone when it is answered.', h('div', { class: 'gallery-notice' },
      notice({ state: 'new', lead: 'Version 1.3 is out', rest: 'your 1.2 file stays until you remove it', actions: [{ label: 'Skip', run: () => {} }, { label: 'Download 1.3', kind: 'chosen', run: () => {} }] }))),
    free('Empty', 'In the middle of the panel: what would be there, what to do, one main button and a ghost. The dashed tile holds a + only where adding is the answer, a tick where there is nothing to do, the update arrow where a check would find something, and nothing where none is.',
      ...[
        empty({ title: 'Nothing in Product shots yet', words: 'Drag models here from the library, or select some and choose Add to collection.', mark: 'plus', main: { label: 'Open the library', run: () => {} }, ghost: { label: 'Remove this collection', run: () => {} } }),
        empty(emptyWords('space', { scan: new Date(2026, 11, 12, 14, 9).toISOString() })),
        empty({ ...emptyWords('updates', { checkable: 19, never: true }), main: { label: 'Check 19 models', run: () => {} } }),
        empty({ title: 'The list couldn’t be read', words: 'The app’s database is busy.', main: { label: 'Try again', run: () => {} } }),
      ].map((el) => h('div', { class: 'panel gallery-panel-short' }, el))),
    free('Nothing matches', 'Where the rows would be, with what to do about it.', noneLine('No models match “moon” in LoRAs.', { label: 'Clear the filter', run: () => {} })),
  ],
};
