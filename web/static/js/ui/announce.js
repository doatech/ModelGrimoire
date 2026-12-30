// One polite live region for what a screen reader is told (docs/frontend.md,
// "Accessibility"): each line is a new node, so the same words twice are read
// twice, and lines read go.

import { h } from '../core/dom.js';

const KEEP = 3;

export function createAnnouncer(region) {
  return (text) => {
    if (!text) return;
    region.append(h('p', null, text));
    while (region.childElementCount > KEEP) region.firstElementChild.remove();
  };
}
