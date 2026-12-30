// The services' names are one table (core/format.js): every id the API
// sends draws its name wherever a place shows one.

import { SERVICES, serviceName } from '../core/format.js';
import { deepEqual, equal, test } from './runner.js';

// What the API sends as a model's or a download's source, beside `direct`.
const SENT = { civitai: 'Civitai', huggingface: 'Hugging Face', modelscope: 'ModelScope' };

test('the table holds every service the API names, once, in the order Hosts shows', () => {
  deepEqual(SERVICES.map((s) => s.id), Object.keys(SENT));
  deepEqual(SERVICES.map((s) => s.site), ['civitai.com', 'huggingface.co', 'modelscope.cn']);
  for (const [id, name] of Object.entries(SENT)) equal(serviceName(id), name);
  for (const id of ['direct', '', undefined, 'toString', '__proto__']) equal(serviceName(id), undefined, `${id} is no service`);
});
