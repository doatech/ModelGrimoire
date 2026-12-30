// The action registry (docs/frontend.md, "Actions and keys"): every action
// is one entry, which menus, the selection bar, a view's buttons and
// Search's actions all take from. A place adds its own; the frame runs them.

// KEYS is the key that does an action, by the action's id, as
// aria-keyshortcuts names it, for each action a key does where it is offered
// (design.md, "Interaction"): a menu item or a button that names its action
// says the key, so no place spells one. An id says its place: a download's
// Open is Enter in Downloads. A download's first act, whichever it is, is
// Space.
export const KEYS = {
  'model.open': 'Enter',
  'model.rename': 'F2',
  'model.delete': 'Delete',
  'model.menu': 'Shift+F10',
  'library.select-all': 'Control+A',
  'download.pause': 'Space',
  'download.resume': 'Space',
  'download.retry': 'Space',
  'download.choose': 'Space',
  'download.open': 'Enter',
  'download.again': 'Enter',
  'download.cancel': 'Delete',
  'download.remove': 'Delete',
  'search.open': 'Control+F',
  'app.back': 'Alt+ArrowLeft',
};

// WORDS are the keys Windows writes otherwise than aria-keyshortcuts does.
const WORDS = { Control: 'Ctrl', Escape: 'Esc', ArrowLeft: '←', ArrowRight: '→', ArrowUp: '↑', ArrowDown: '↓' };

// keyWords writes a key as Windows' menus do: "Ctrl+F", "Alt+←", "Delete";
// of several, the first.
export const keyWords = (shortcut) => (shortcut.split(' ')[0] ?? '').split('+').map((k) => WORDS[k] ?? k).join('+');

// createActions answers {add, get, offered, run}.
//   add({id, title, say, icon, when, menus, search, group, run}): title is its
//   words, say(ctx) its words when they follow what it acts on; when(ctx)
//   whether it is offered now; menus the menus it is in; search whether
//   Search lists it. It answers a function that takes it away.
export function createActions() {
  const byId = new Map();
  return {
    add(action) {
      if (!action.id || !action.title || typeof action.run !== 'function') throw new Error('actions: an action needs an id, a title and run');
      if (byId.has(action.id)) throw new Error(`actions: "${action.id}" is there already`);
      byId.set(action.id, action);
      return () => {
        if (byId.get(action.id) === action) byId.delete(action.id);
      };
    },
    get: (id) => byId.get(id) ?? null,
    // offered lists the actions tagged for where ('search' or a menu's name)
    // that pass when(ctx). A context with only offers only those.
    offered(where, ctx = {}) {
      const out = [];
      for (const a of byId.values()) {
        const tagged = where === 'search' ? a.search : a.menus?.includes(where);
        if (!tagged) continue;
        if (ctx.only && !ctx.only.includes(a.id)) continue;
        if (a.when && !a.when(ctx)) continue;
        out.push(a);
      }
      return out;
    },
    // run runs an action by id; it answers false when there is none, or it
    // isn't offered in ctx.
    async run(id, ctx = {}) {
      const a = byId.get(id);
      if (!a || (ctx.only && !ctx.only.includes(id))) return false;
      await a.run(ctx);
      return true;
    },
    // words is what an action says in ctx: its say(ctx), else its title.
    words: (a, ctx = {}) => a.say?.(ctx) ?? a.title,
  };
}
