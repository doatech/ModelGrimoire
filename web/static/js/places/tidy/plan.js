// The plan (docs/design.md, "Tidy up", The plan and Applying): the right
// pane beside a list that is picked and planned. "Plan" with Copy the plan
// as text; once something is picked, that nothing changes until it is
// applied; the steps down a road, each its operation in its colour with
// what it frees, the file, and what the step does in a sentence; the picks
// that can't be a step, each with why; at its foot what it frees and costs,
// and Apply the plan. While it applies: each step done a tick, the one in
// hand the working circle, and the foot a bar, the step it is on, what it
// freed and Stop after this step. It shows what the server planned; nothing
// changes before Apply.

import { h, setText } from '../../core/dom.js';
import { bytes, count, counted } from '../../core/format.js';
import { button, iconButton, setBusy, setDisabled } from '../../ui/button.js';
import { icon } from '../../ui/icons.js';
import { createPane } from '../../ui/pane.js';
import { progress } from '../../ui/progress.js';
import { stateShape } from '../../ui/states.js';
import { NO_STEPS, costFacts, fixLabel, fixTone, freesWords, planWhy, stepSaid, whyWords } from './words.js';

export const STEPS_SHOWN = 100; // Copy the plan as text gives them all

export const IDLE_LINE = 'Nothing changes until you apply it.';
export const NOW_SAID = 'Checking…';
export const NOTHING_PICKED = 'Pick items to see what would change.';

// stepState is how a step shows while a plan applies: done before the one
// in hand, now for it, plain after; plain when nothing applies.
export const stepState = (i, applying) => (!applying ? 'plain' : i < applying.done ? 'done' : i === applying.done ? 'now' : 'plain');

// stepElement is one stop on the road.
export function stepElement(s, { last = false, state = 'plain' } = {}) {
  const tone = fixTone(s.op);
  const mark = state === 'done' ? stateShape('done') : state === 'now' ? stateShape('working') : h('span', { class: `plan-dot is-${tone}` });
  const said = state === 'done' ? 'Done.' : state === 'now' ? NOW_SAID : stepSaid(s);
  const file = s.files?.[0]?.name ?? s.name;
  return h('li', { class: ['plan-step', `is-${state}`] },
    h('span', { class: 'plan-mark', 'aria-hidden': 'true' }, mark, last ? null : h('span', { class: 'plan-rail' })),
    h('span', { class: 'plan-what' },
      h('span', { class: 'visually-hidden' }, `${s.title}.${state === 'done' ? ' Done.' : state === 'now' ? ' In progress.' : ''}`),
      h('span', { class: 'plan-head', 'aria-hidden': 'true' },
        h('span', { class: `plan-op is-${tone}` }, fixLabel(s.op)),
        h('span', { class: 'plan-frees' }, s.frees > 0 ? bytes(s.frees) : s.frees < 0 ? `takes ${bytes(-s.frees)}` : '')),
      h('span', { class: 'plan-file' }, file),
      said ? h('span', { class: 'plan-said' }, said) : null));
}

// createPlanPane({onApply, onCopy, onStop}) answers {pane, update(view)}:
// pane is ui/pane.js's, its sheet the place's sheet().
export function createPlanPane({ onApply = () => {}, onCopy = () => {}, onStop = () => {} } = {}) {
  const pane = createPane({ label: 'Plan', title: 'Plan' });
  const copy = iconButton('copy', 'Copy the plan as text', { onclick: () => onCopy() });
  pane.el.querySelector('.pane-head').insertBefore(copy, pane.el.querySelector('.pane-close'));
  pane.el.classList.add('plan-pane');
  const line = h('p', { class: 'plan-line' }, IDLE_LINE);
  const head = h('p', { class: 'plan-updated', hidden: true });
  const stepsLabel = h('div', { class: 'plan-label' });
  // A label is a group head's title and count, as a list's are.
  const label = (el, title, n) => el.replaceChildren(h('span', { class: 'group-title' }, title), h('span', { class: 'group-count' }, count(n)));
  const steps = h('ol', { class: 'plan-steps selectable', 'aria-label': 'Steps' });
  const more = h('p', { class: 'plan-more', hidden: true });
  const cantLabel = h('div', { class: 'plan-label', hidden: true });
  const cant = h('ul', { class: 'plan-cant selectable', hidden: true });
  const note = h('p', { class: 'plan-note', hidden: true });

  const frees = h('span', { class: 'plan-frees-all' });
  const cost = h('span', { class: 'plan-costs' });
  const apply = button('Apply the plan', { kind: 'main', class: 'plan-apply', onclick: () => onApply() });
  const idleFoot = h('div', { class: 'plan-foot' }, h('div', { class: 'plan-foot-words' }, frees, cost), apply);
  const bar = progress({ label: 'Applying the plan' });
  const stepOf = h('span', { class: 'plan-frees-all' });
  const sofar = h('span', { class: 'plan-cost' });
  const stop = button('Stop after this step', { kind: 'pill', class: 'plan-stop', onclick: () => onStop() });
  const busyFoot = h('div', { class: 'plan-foot plan-foot-busy', hidden: true }, bar.el, h('div', { class: 'plan-foot-row' }, h('div', { class: 'plan-foot-words' }, stepOf, sofar), stop));
  // The steps scroll between the head and the foot, which stay in view: what
  // the plan frees and Apply, or Stop while it applies, are never below the
  // fold, nor is Apply when focus goes to it as the sheet opens.
  pane.el.classList.remove('scrolls');
  pane.body.append(h('div', { class: 'plan-scroll scrolls' }, line, head, note, stepsLabel, steps, more, cantLabel, cant), idleFoot, busyFoot);

  let drawn = '';

  // update shows the plan as it is: state idle (nothing picked), making
  // (the last plan stays), ready, failed (error); updated says what a plan
  // made again lost; applying {done, total, freed, stopping}.
  function update({ state, plan = null, error = '', updated = '', applying = null }) {
    const ready = Boolean(plan) && state !== 'idle';
    // Said once something is picked; while it applies, the locked list and
    // the road say what happens.
    line.hidden = state === 'idle' || Boolean(applying);
    setText(head, updated);
    head.hidden = !updated || Boolean(applying);
    const words = state === 'idle' ? NOTHING_PICKED : state === 'failed' ? error : state === 'making' && !plan ? 'Making the plan…' : ready && !plan.steps.length ? NO_STEPS : '';
    setText(note, words);
    note.hidden = !words;
    setDisabled(copy, !ready || !plan.steps.length, 'Pick items first');
    const can = state === 'ready' && ready && plan.steps.length > 0 && !applying;
    setDisabled(apply, !can, state === 'making' ? 'The plan is being made again' : planWhy(state, plan, error) || 'Pick items first');
    idleFoot.hidden = Boolean(applying) || !ready;
    busyFoot.hidden = !applying;
    if (applying) {
      bar.set(applying.total ? applying.done / applying.total : 0);
      setText(stepOf, `Step ${count(Math.min(applying.done + 1, applying.total))} of ${count(applying.total)}`);
      setText(sofar, applying.freed > 0 ? `${bytes(applying.freed)} freed` : '');
      sofar.hidden = !(applying.freed > 0);
      setBusy(stop, Boolean(applying.stopping));
      setDisabled(stop, Boolean(applying.stopping), 'Stopping after this step');
    }
    const key = ready ? `${plan.confirm}|${applying?.done ?? -1}` : '';
    if (key === drawn) return;
    drawn = key;
    if (!ready) {
      stepsLabel.hidden = true;
      steps.replaceChildren();
      more.hidden = true;
      cant.replaceChildren();
      cant.hidden = cantLabel.hidden = true;
      return;
    }
    setText(frees, freesWords(plan.frees) || 'Frees nothing');
    cost.replaceChildren(...costFacts(plan).map((f) => h('span', { class: 'plan-cost' }, f.icon ? icon(f.icon, 14) : null, h('span', null, f.words))));
    stepsLabel.hidden = !plan.steps.length;
    label(stepsLabel, 'Steps', plan.steps.length);
    const shown = plan.steps.slice(0, STEPS_SHOWN);
    steps.replaceChildren(...shown.map((s, i) => stepElement(s, { last: i === shown.length - 1, state: stepState(i, applying) })));
    const hidden = plan.steps.length - shown.length;
    more.hidden = hidden <= 0;
    setText(more, hidden > 0 ? `And ${counted(hidden, 'more step')}. Copy the plan as text to see them all.` : '');
    const refused = plan.refused ?? [];
    cant.hidden = cantLabel.hidden = !refused.length;
    label(cantLabel, 'Not in the plan', refused.length);
    cant.replaceChildren(...refused.map((r) => h('li', { class: 'plan-cant-row' },
      h('span', { class: 'plan-file' }, r.name || 'An item no longer on the list'),
      h('span', { class: 'plan-said' }, whyWords(r.why)))));
  }

  return { pane, apply, copy, stop, update };
}
