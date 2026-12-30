// Tidy up's Automatic (docs/design.md, "Tidy up", Sidebar; spec § 7
// "Automatic rules"): the rules, each a row with its name and switch, what
// it does in its tooltip, and, while on, a line on when it last ran. The
// whole row is the switch's label, so a click anywhere on it switches it. A
// switch saves at once; one that couldn't be saved goes back and says why
// under it.

import { h, setText } from '../../core/dom.js';
import { LEFTOVER_DAYS, RULES, ruleDays, ruleLine, ruleOn } from './words.js';

// createRules(app) answers {el, draw(view)}: view is {rules (GET
// /api/tend/rules'), unchecked (null until the counts are read)}.
export function createRules(app) {
  const rows = RULES.map((r) => {
    const id = r.key;
    const input = h('input', { type: 'checkbox', role: 'switch', class: 'switch tidy-rule-switch', 'data-rule': id });
    const name = h('span', { class: 'tidy-rule-name', id: `tidy-rule-name-${id}` }, r.label);
    // What it does is the row's tooltip, and the switch's description: a
    // description is read from an element hidden, as this one is.
    const does = h('span', { id: `tidy-rule-does-${id}`, hidden: true });
    const line = h('span', { class: 'tidy-rule-line', id: `tidy-rule-line-${id}` });
    const why = h('span', { class: 'tidy-rule-why', id: `tidy-rule-why-${id}`, hidden: true });
    input.setAttribute('aria-labelledby', name.id);
    input.setAttribute('aria-describedby', `${does.id} ${line.id} ${why.id}`);
    const el = h('label', { class: 'tidy-rule' }, name, input, does, line, why);
    input.addEventListener('change', async () => {
      for (const x of rows) x.why.hidden = true;
      const on = input.checked;
      el.classList.toggle('is-on', on);
      // Saved through the page's one line of settings saves, the days read
      // in the save's own turn.
      const err = await app.saveSettings('background', (held) => (r.key === 'leftoverDays'
        ? { leftoverDays: on ? (held.background?.leftoverDays > 0 ? held.background.leftoverDays : LEFTOVER_DAYS) : 0 }
        : { [r.key]: on }));
      if (!err) return;
      input.checked = ruleOn(app.stores.settings.get()?.settings?.background, r.key);
      el.classList.toggle('is-on', input.checked);
      setText(why, err.message);
      why.hidden = false;
    });
    return { r, input, does, line, why, el };
  });
  const el = h('div', { class: 'tidy-rules' }, ...rows.map((x) => x.el));

  let view = { rules: [], unchecked: null };
  function draw(next = view) {
    view = next;
    const bg = app.stores.settings.get()?.settings?.background;
    const days = ruleDays(bg);
    for (const x of rows) {
      const on = ruleOn(bg, x.r.key);
      x.input.checked = on;
      x.el.classList.toggle('is-on', on);
      setText(x.does, x.r.does(days));
      x.el.dataset.tip = x.r.does(days);
      const rule = x.r.rule ? view.rules.find((y) => y.rule === x.r.rule) : null;
      const said = ruleLine(x.r, { on, ran: rule?.ran ?? null, unchecked: view.unchecked });
      setText(x.line, said);
      x.line.hidden = !said;
    }
  }
  draw();
  return { el, draw };
}
