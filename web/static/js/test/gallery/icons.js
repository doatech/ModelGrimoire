// The Icons board: every icon by its name, the kinds' shapes and the state
// shapes (design.md, "Icons" and "Colour").

import { icon, iconNames, kindIcon } from '../../ui/icons.js';
import { stateNames, stateShape } from '../../ui/states.js';
import { group } from './gallery.js';

const KINDS = [['checkpoint', 'Checkpoint'], ['lora', 'LoRA'], ['vae', 'VAE'], ['controlnet', 'ControlNet'],
  ['embedding', 'Embedding'], ['upscaler', 'Upscaler'], ['text_encoder', 'Any other kind']];

export const iconsBoard = {
  id: 'icons',
  title: 'Icons',
  intro: 'Our own line drawings, in currentColor: muted on their own, the colour of their words beside them.',
  groups: () => [
    group('Icons', 'Each at its own size: 16 on a 16 grid; the chevrons 10, the caret 8, pause and resume 12.',
      iconNames.map((name) => ({ label: name, show: icon(name) }))),
    group('Kinds of model', 'A shape each, never coloured.',
      KINDS.map(([kind, label]) => ({ label, show: kindIcon(kind) }))),
    group('State shapes', 'Each state has its colour and a shape of its own, so it reads without colour.',
      stateNames.map((state) => ({ label: state, show: stateShape(state, { fraction: 0.4 }) }))),
    group('The working circle', 'Filled as far as it has got; with no end known it turns.',
      [0, 0.25, 0.5, 0.75, 1].map((fraction) => ({ label: `${fraction * 100} %`, show: stateShape('working', { fraction }) }))
        .concat({ label: 'no end known', show: stateShape('working') })),
  ],
};
