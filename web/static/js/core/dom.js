// Building elements without HTML strings. Strings always become text; there is
// no way to pass markup (docs/security.md, "The UI").

const SVG = 'http://www.w3.org/2000/svg';
const PROPERTIES = new Set(['value', 'checked', 'disabled', 'hidden', 'selected', 'tabIndex', 'indeterminate']);

function set(el, props) {
  if (!props) return;
  for (const [key, value] of Object.entries(props)) {
    if (value === undefined || value === null || value === false) continue;
    if (/HTML$|^srcdoc$/i.test(key)) {
      throw new TypeError(`dom: "${key}" would insert markup`);
    }
    if (key === 'style') {
      throw new TypeError('dom: use a class, or element.style, not a style attribute');
    }
    if (key.startsWith('on')) {
      if (typeof value !== 'function') throw new TypeError(`dom: ${key} must be a function`);
      el.addEventListener(key.slice(2).toLowerCase(), value);
    } else if (key === 'class') {
      el.setAttribute('class', Array.isArray(value) ? value.filter(Boolean).join(' ') : value);
    } else if (key === 'dataset') {
      Object.assign(el.dataset, value);
    } else if (PROPERTIES.has(key)) {
      el[key] = value;
    } else {
      el.setAttribute(key, value === true ? '' : String(value));
    }
  }
}

// append adds children: nodes as they are, anything else as text.
export function append(el, ...children) {
  for (const child of children.flat(Infinity)) {
    if (child === null || child === undefined || child === false) continue;
    el.append(child instanceof Node ? child : String(child));
  }
  return el;
}

// h builds an HTML element: h('button', {class: 'btn', onclick}, 'Close').
export function h(tag, props, ...children) {
  const el = document.createElement(tag);
  set(el, props);
  return append(el, children);
}

// svg builds an SVG element, for icons.
export function svg(tag, props, ...children) {
  const el = document.createElementNS(SVG, tag);
  set(el, props);
  return append(el, children);
}

// setText changes an element's text only when it differs, sparing the DOM.
export function setText(el, text) {
  const s = String(text);
  if (el.textContent !== s) el.textContent = s;
}

// setChildren makes nodes parent's children, in order, touching only those
// that come, go or move: one that stays keeps its focus and a press on it
// (docs/frontend.md, "Performance").
export function setChildren(parent, nodes) {
  const want = new Set(nodes);
  for (const c of [...parent.children]) if (!want.has(c)) c.remove();
  nodes.forEach((n, i) => {
    if (parent.children[i] !== n) parent.insertBefore(n, parent.children[i] ?? null);
  });
}
