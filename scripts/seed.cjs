#!/usr/bin/env node
// What seed.sh puts on disk, and the file server its downloads come from.
//
//   node scripts/seed.cjs files <dir>          the scratch HOME and the files to serve
//   node scripts/seed.cjs serve <dir> [port]   serve <dir>/served on 127.0.0.1 (8791)
//
// files makes <dir>/home/ComfyUI, an install the app finds on first run (spec.md § 9): about 45
// small model files with real headers across the six kinds and several base models, with
// duplicates, files that can't be read, records and other tools' files beside some, previews,
// a workflow and output pictures that name them; and <dir>/served, files to download. The
// same call makes the same bytes.
//
// serve answers HEAD and GET with ranges (206, 416), so a download resumes:
//   /files/<name>     at full speed
//   /slow/<name>      64 KB/s a connection, to watch a download and pause it
//   /norange/<name>   the whole file whatever the range asked, so nothing proves ranges
//   /denied/<name>    403
//   anything else     404
// A link to it is plain HTTP to this PC, which the app takes only typed or pasted in the add
// box (spec.md § 5, "ModelScope and direct links"): no rule is changed for it.
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const zlib = require('node:zlib');

// bytes(seed, n): n bytes that only this seed gives, so no two files are one by accident.
function bytes(seed, n) {
  const out = Buffer.alloc(n);
  let block = crypto.createHash('sha256').update(String(seed)).digest();
  for (let i = 0; i < n; i += 32) {
    block.copy(out, i, 0, Math.min(32, n - i));
    block = crypto.createHash('sha256').update(block).digest();
  }
  return out;
}

// safetensors(meta, tensors, dtype, size): a header naming the tensors, and size bytes of data
// shared between them.
function safetensors(seed, meta, names, dtype, size) {
  const width = { F16: 2, BF16: 2, F32: 4, F8_E4M3: 1 }[dtype];
  const each = Math.max(width, Math.floor(size / names.length / width) * width);
  const header = { __metadata__: meta };
  names.forEach((name, i) => {
    header[name] = { dtype, shape: [each / width], data_offsets: [i * each, (i + 1) * each] };
  });
  const json = Buffer.from(JSON.stringify(header));
  const len = Buffer.alloc(8);
  len.writeBigUInt64LE(BigInt(json.length));
  return Buffer.concat([len, json, bytes(seed, each * names.length)]);
}

const TENSORS = {
  checkpoint: [
    'model.diffusion_model.input_blocks.0.0.weight', 'model.diffusion_model.out.2.weight',
    'first_stage_model.encoder.down.0.block.0.conv1.weight', 'first_stage_model.decoder.up.0.block.0.conv1.weight',
    'cond_stage_model.transformer.text_model.embeddings.position_embedding.weight',
  ],
  lora: [
    'lora_unet_down_blocks_0_attentions_0_proj_in.lora_down.weight',
    'lora_unet_down_blocks_0_attentions_0_proj_in.lora_up.weight',
    'lora_te_text_model_encoder_layers_0_mlp_fc1.lora_down.weight',
    'lora_te_text_model_encoder_layers_0_mlp_fc1.lora_up.weight',
  ],
  vae: ['encoder.down.0.block.0.conv1.weight', 'decoder.up.0.block.0.conv1.weight', 'quant_conv.weight', 'post_quant_conv.weight'],
  controlnet: ['control_model.input_blocks.0.0.weight', 'control_model.input_hint_block.0.weight', 'control_model.zero_convs.0.0.weight'],
  embedding: ['emb_params'],
  embeddingXL: ['clip_l', 'clip_g'],
  upscaler: ['model.0.weight', 'model.1.sub.0.RDB1.conv1.0.weight', 'model.3.weight'],
  textEncoder: ['encoder.block.0.layer.0.SelfAttention.q.weight', 'encoder.block.0.layer.1.DenseReluDense.wi_0.weight'],
  diffusion: ['double_blocks.0.img_attn.qkv.weight', 'single_blocks.0.linear1.weight'],
};
const ARCH = { 'SDXL': 'stable-diffusion-xl-v1-base', 'SD 1.5': 'stable-diffusion-v1' };
const KOHYA = { 'SDXL': 'sdxl_base_v1-0', 'SD 1.5': 'sd_v1', 'Flux.1': 'flux1' };

// The models: [path in models/, kind, base the header says ("" leaves it to the folder), dtype,
// bytes of data, what is beside it]. Beside: r our record (Civitai), h ours from Hugging Face,
// c a .civitai.info, a A1111's .json, l LoRA Manager's, s Stability Matrix's, p a preview,
// P a same-named picture, t trigger words.
const MODELS = [
  ['checkpoints/SDXL/juggernautXL_v10.safetensors', 'checkpoint', 'SDXL', 'F16', 380000, 'rp'],
  ['checkpoints/SDXL/dreamshaperXL_turbo.safetensors', 'checkpoint', 'SDXL', 'F16', 260000, 'cp'],
  ['checkpoints/SDXL/realvisXL_v50_fp32.safetensors', 'checkpoint', 'SDXL', 'F32', 520000, ''],
  ['checkpoints/SD1.5/dreamshaper_8.safetensors', 'checkpoint', 'SD 1.5', 'F16', 120000, 'rp'],
  ['checkpoints/SD1.5/revAnimated_v2.safetensors', 'checkpoint', 'SD 1.5', 'F16', 110000, 'a'],
  ['checkpoints/Illustrious/waiIllustrious_v14.safetensors', 'checkpoint', '', 'F16', 300000, 'rp'],
  ['checkpoints/Pony/ponyDiffusionV6XL.safetensors', 'checkpoint', '', 'F16', 310000, 'sp'],
  ['checkpoints/a_very_long_checkpoint_file_name_that_goes_on_and_on_to_see_how_a_row_and_a_title_cut_it_off_v1.0_final_final2_fp16_pruned_emaonly.safetensors', 'checkpoint', 'SDXL', 'F16', 90000, ''],
  ['loras/SDXL/detail_tweaker_xl.safetensors', 'lora', 'SDXL', 'F16', 42000, 'rpt'],
  ['loras/SDXL/pixel_art_xl_v1.1.safetensors', 'lora', 'SDXL', 'F16', 61000, 'rp'],
  ['loras/SDXL/add_brightness_xl.safetensors', 'lora', 'SDXL', 'F16', 23000, 'cp'],
  ['loras/SDXL/characters/moonlit_knight_xl.safetensors', 'lora', 'SDXL', 'F16', 88000, 'lp'],
  ['loras/SDXL/characters/harbor_witch_xl.safetensors', 'lora', 'SDXL', 'BF16', 76000, ''],
  ['loras/SD1.5/epi_noiseoffset2.safetensors', 'lora', 'SD 1.5', 'F16', 18000, 'ap'],
  ['loras/SD1.5/add_detail.safetensors', 'lora', 'SD 1.5', 'F16', 9000, 'rp'],
  ['loras/SD1.5/lcm_lora_sd15.safetensors', 'lora', 'SD 1.5', 'F16', 33000, 'h'],
  ['loras/Flux/flux_realism_lora.safetensors', 'lora', 'Flux.1', 'F16', 140000, 'rp'],
  ['loras/Flux/amateur_photo_v6.safetensors', 'lora', 'Flux.1', 'BF16', 150000, 'P'],
  ['loras/Flux/neon_city_flux.safetensors', 'lora', 'Flux.1', 'F16', 70000, ''],
  ['loras/Illustrious/velvet_lineart_il.safetensors', 'lora', '', 'F16', 54000, 'rp'],
  ['loras/Illustrious/ember_style_il.safetensors', 'lora', '', 'F16', 47000, ''],
  ['loras/Pony/frost_style_pony.safetensors', 'lora', '', 'F16', 39000, 'cp'],
  ['loras/Qwen-Image/qwen_lightning_8steps.safetensors', 'lora', '', 'BF16', 210000, 'h'],
  ['loras/夜の街_ネオン_style.safetensors', 'lora', 'SDXL', 'F16', 28000, ''],
  ['loras/unsorted lora (1).safetensors', 'lora', '', 'F16', 12000, ''],
  ['vae/sdxl_vae.safetensors', 'vae', '', 'F16', 160000, 'h'],
  ['vae/vae-ft-mse-840000-ema-pruned.safetensors', 'vae', '', 'F32', 200000, 'p'],
  ['vae/ae.safetensors', 'vae', '', 'F32', 170000, ''],
  ['vae/SDXL/sdxl_vae_fp16_fix.safetensors', 'vae', '', 'F16', 80000, ''],
  ['vae/kl-f8-anime2.safetensors', 'vae', '', 'F32', 190000, ''],
  ['controlnet/SDXL/controlnet_canny_sdxl.safetensors', 'controlnet', '', 'F16', 240000, 'rp'],
  ['controlnet/SDXL/controlnet_depth_sdxl.safetensors', 'controlnet', '', 'F16', 230000, ''],
  ['controlnet/SD1.5/control_v11p_sd15_openpose.safetensors', 'controlnet', '', 'F16', 130000, 'h'],
  ['controlnet/SD1.5/control_v11f1e_sd15_tile.safetensors', 'controlnet', '', 'F16', 125000, ''],
  ['controlnet/controlnet_union_promax.safetensors', 'controlnet', '', 'F32', 330000, ''],
  ['embeddings/EasyNegative.safetensors', 'embedding', '', 'F32', 3072, 'rp'],
  ['embeddings/badhandv4.safetensors', 'embedding', '', 'F32', 3072, 'a'],
  ['embeddings/SDXL/unaestheticXL_v31.safetensors', 'embeddingXL', '', 'F32', 8192, 'cp'],
  ['embeddings/SDXL/negativeXL_D.safetensors', 'embeddingXL', '', 'F32', 8192, ''],
  ['embeddings/ng_deepnegative_v1_75t.safetensors', 'embedding', '', 'F32', 6144, ''],
  ['upscale_models/4x-UltraSharp.safetensors', 'upscaler', '', 'F32', 66000, 'p'],
  ['upscale_models/4x_NMKD-Siax_200k.safetensors', 'upscaler', '', 'F32', 66500, ''],
  ['upscale_models/RealESRGAN_x4plus.safetensors', 'upscaler', '', 'F32', 64000, ''],
  ['upscale_models/2x_AnimeSharp.safetensors', 'upscaler', '', 'F16', 31000, ''],
  ['text_encoders/t5xxl_fp16.safetensors', 'textEncoder', '', 'F16', 400000, ''],
  ['diffusion_models/flux1-dev-fp8.safetensors', 'diffusion', '', 'F8_E4M3', 450000, 'h'],
];

// The same bytes under another name: Tidy up's duplicates.
const COPIES = [
  ['loras/SDXL/detail_tweaker_xl.safetensors', 'loras/backup/detail_tweaker_xl (copy).safetensors'],
  ['checkpoints/SD1.5/dreamshaper_8.safetensors', 'checkpoints/dreamshaper_8_duplicate.safetensors'],
  ['vae/sdxl_vae.safetensors', 'vae/SDXL/sdxl_vae.safetensors'],
];

function write(file, data) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, data);
}

function chunk(type, data) {
  const body = Buffer.concat([Buffer.from(type, 'latin1'), data]);
  const head = Buffer.alloc(4);
  head.writeUInt32BE(data.length);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(zlib.crc32(body));
  return Buffer.concat([head, body, crc]);
}

// png(seed, w, h, text): a picture of two colours' slope, with tEXt chunks.
function png(seed, w, h, text = {}) {
  const c = bytes(`png${seed}`, 6);
  const rows = Buffer.alloc(h * (1 + w * 3));
  for (let y = 0; y < h; y++) {
    const at = y * (1 + w * 3);
    for (let x = 0; x < w; x++) {
      const t = (x + y) / (w + h);
      for (let k = 0; k < 3; k++) rows[at + 1 + x * 3 + k] = Math.round(c[k] * (1 - t) + c[3 + k] * t);
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr.set([8, 2, 0, 0, 0], 8);
  const texts = Object.entries(text).map(([k, v]) => chunk('tEXt', Buffer.concat([Buffer.from(k, 'latin1'), Buffer.from([0]), Buffer.from(v, 'latin1')])));
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', ihdr), ...texts, chunk('IDAT', zlib.deflateSync(rows)), chunk('IEND', Buffer.alloc(0)),
  ]);
}

function gguf(arch, fileType) {
  const u32 = (n) => { const b = Buffer.alloc(4); b.writeUInt32LE(n); return b; };
  const u64 = (n) => { const b = Buffer.alloc(8); b.writeBigUInt64LE(BigInt(n)); return b; };
  const str = (s) => Buffer.concat([u64(Buffer.byteLength(s)), Buffer.from(s)]);
  return Buffer.concat([
    Buffer.from('GGUF'), u32(3), u64(0), u64(2),
    str('general.architecture'), u32(8), str(arch),
    str('general.file_type'), u32(4), u32(fileType),
    bytes('gguf', 90000),
  ]);
}

function files(dir) {
  const comfy = path.join(dir, 'home', 'ComfyUI');
  const models = path.join(comfy, 'models');
  write(path.join(comfy, 'main.py'), '# a stand-in: the app looks for the install, it runs nothing\n');
  const title = (rel) => path.basename(rel, '.safetensors').replace(/[_-]+/g, ' ').replace(/\b\w/g, (m) => m.toUpperCase());
  const civitaiType = { checkpoint: 'Checkpoint', lora: 'LORA', vae: 'VAE', controlnet: 'Controlnet', embedding: 'TextualInversion', embeddingXL: 'TextualInversion', upscaler: 'Upscaler' };

  MODELS.forEach(([rel, kind, base, dtype, size, beside], i) => {
    const meta = {};
    if (kind === 'lora') {
      meta.ss_network_module = 'networks.lora';
      meta.ss_network_dim = String([4, 8, 16, 32, 64][i % 5]);
      if (KOHYA[base]) meta.ss_base_model_version = KOHYA[base];
    } else if (ARCH[base]) {
      meta['modelspec.architecture'] = ARCH[base];
    }
    const data = safetensors(rel, meta, TENSORS[kind], dtype, size);
    const file = path.join(models, rel);
    write(file, data);
    // Added over the last year, so "this week" and "earlier" both hold some.
    const when = new Date(Date.UTC(2026, 10, 30) - i * i * 3.6e6 * 4);
    fs.utimesSync(file, when, when);

    const stem = file.replace(/\.safetensors$/, '');
    const sha = crypto.createHash('sha256').update(data).digest('hex');
    const id = 100000 + i * 37;
    const label = base || { Illustrious: 'Illustrious', Pony: 'Pony', 'Qwen-Image': 'Qwen-Image' }[rel.split('/')[1]] || '';
    const words = [`${title(rel).split(' ')[0].toLowerCase()} style`, 'masterpiece'];
    if (beside.includes('r')) {
      write(`${file}.json`, JSON.stringify({
        schema: 1, filename: path.basename(file), downloaded_at: '2026-10-28T14:03:11+0100',
        source: {
          provider: 'civitai', url: `https://civitai.com/api/download/models/${id + 1}`, page: `https://civitai.com/models/${id}?modelVersionId=${id + 1}`,
          repo_id: '', commit: '', model_id: id, version_id: id + 1, file_id: id + 2, model_name: title(rel), version_name: `v${1 + (i % 3)}.0`,
          // The app keeps a description as plain text (spec.md, "Files beside a model").
          published_at: '2026-06-01T10:00:00Z', about: `${title(rel)}: a seeded model, for trying the app.`,
        },
        integrity: { sha256: sha, size: data.length },
        note: i % 4 === 0 ? 'Works best at 0.6 to 0.8. Seeded note.' : '', nsfw_mark: null,
        classification: { category: '', confidence: '', reason: '', service_called_it: civitaiType[kind] || '' },
        previews: [], usage: { base_model: label, trigger_words: kind === 'lora' ? words : [], precision: '', nsfw: false, suggested_strength: 0, suggested_settings: '' },
      }, null, 1));
    }
    if (beside.includes('h')) {
      const repo = `seeded/${path.basename(stem).replace(/[^A-Za-z0-9._-]/g, '-')}`;
      write(`${file}.json`, JSON.stringify({
        schema: 1, filename: path.basename(file), downloaded_at: '2026-09-12T09:30:00+0200',
        source: {
          provider: 'huggingface', url: `https://huggingface.co/${repo}/resolve/main/${path.basename(file)}`, page: `https://huggingface.co/${repo}`,
          repo_id: repo, commit: 'a'.repeat(40), model_id: 0, version_id: 0, file_id: 0, model_name: '', version_name: '', published_at: '', about: '',
        },
        integrity: { sha256: sha, size: data.length }, note: '', nsfw_mark: null,
        classification: { category: '', confidence: '', reason: '', service_called_it: '' },
        previews: [], usage: { base_model: label, trigger_words: [], precision: '', nsfw: false, suggested_strength: 0, suggested_settings: '' },
      }, null, 1));
    }
    if (beside.includes('c')) {
      write(`${stem}.civitai.info`, JSON.stringify({
        id: id + 1, modelId: id, name: 'v2.0', baseModel: label || 'SDXL 1.0', trainedWords: words, description: '<p>From a .civitai.info.</p>',
        model: { name: title(rel), type: civitaiType[kind] || 'Other', nsfw: false },
        files: [{ id: id + 2, hashes: { SHA256: sha.toUpperCase() } }], images: [],
      }, null, 1));
    }
    if (beside.includes('a')) {
      write(`${stem}.json`, JSON.stringify({ description: 'Written by A1111.', 'sd version': 'SD1', 'activation text': words.join(', '), 'preferred weight': 0.7, notes: 'A1111 notes stay its own.' }));
    }
    if (beside.includes('l')) {
      write(`${stem}.metadata.json`, JSON.stringify({ model_name: title(rel), sha256: sha, base_model: 'SDXL 1.0', usage_tips: '{"strength": 0.8}' }));
    }
    if (beside.includes('s')) {
      write(`${stem}.cm-info.json`, JSON.stringify({ ModelId: id, ModelName: title(rel), VersionId: id + 1, VersionName: 'V6', BaseModel: 'Pony', ModelType: 'Checkpoint', Nsfw: false, TrainedWords: ['score_9'], ModelDescription: 'From Stability Matrix.', Hashes: { SHA256: sha.toUpperCase() } }));
    }
    if (beside.includes('p')) write(`${stem}.preview.png`, png(rel, 96, 128));
    if (beside.includes('P')) write(`${stem}.png`, png(rel, 128, 96));
    if (beside.includes('t')) write(`${stem}.txt`, words.join(', '));
  });

  for (const [from, to] of COPIES) write(path.join(models, to), fs.readFileSync(path.join(models, from)));

  // Files that can't be read: a header longer than its file, one that isn't JSON, a length no
  // file has, and nothing at all.
  const cut = safetensors('cut', {}, TENSORS.lora, 'F16', 4000);
  write(path.join(models, 'loras/damaged_cut_short.safetensors'), cut.subarray(0, 120));
  const notJSON = Buffer.concat([Buffer.alloc(8), Buffer.from('{"this is not": json at all, ]]]')]);
  notJSON.writeBigUInt64LE(BigInt(notJSON.length - 8));
  write(path.join(models, 'checkpoints/damaged_not_json.safetensors'), notJSON);
  const absurd = Buffer.alloc(64);
  absurd.writeBigUInt64LE(1n << 60n);
  write(path.join(models, 'loras/damaged_absurd_length.safetensors'), absurd);
  write(path.join(models, 'vae/damaged_empty.safetensors'), Buffer.alloc(0));
  // A pickle and a GGUF: "can run code", and a quant for a precision.
  write(path.join(models, 'embeddings/old_style_embedding.pt'), Buffer.concat([
    Buffer.from('\x80\x02}q\x00X\x0f\x00\x00\x00string_to_paramq\x01}q\x02X\x01\x00\x00\x00*q\x03K\x01ss.', 'latin1'), bytes('pt', 2000),
  ]));
  write(path.join(models, 'diffusion_models/flux1-dev-Q4_K_S.gguf'), gguf('flux', 14));
  // What the walk skips, and a file that is no model.
  write(path.join(models, 'loras/.hidden/skipped.safetensors'), safetensors('skipped', {}, TENSORS.lora, 'F16', 2000));
  write(path.join(models, 'loras/readme.txt'), 'Not a model.\n');

  // A workflow in ComfyUI's own folder: two models here, one not, one it declares with a link.
  const node = (id, type, widgets, extra = {}) => ({
    id, type, pos: [id * 320, 100], size: [300, 120], flags: {}, order: id, mode: 0, inputs: [], outputs: [],
    properties: { 'Node name for S&R': type, ...extra }, widgets_values: widgets,
  });
  write(path.join(comfy, 'user/default/workflows/sdxl_portrait.json'), JSON.stringify({
    last_node_id: 5, last_link_id: 0,
    nodes: [
      node(1, 'CheckpointLoaderSimple', ['SDXL/juggernautXL_v10.safetensors']),
      node(2, 'LoraLoader', ['SDXL/detail_tweaker_xl.safetensors', 0.8, 0.8]),
      node(3, 'VAELoader', ['sdxl_vae.safetensors']),
      node(4, 'LoraLoader', ['SDXL/not_in_the_library_xl.safetensors', 1, 1]),
      node(5, 'UNETLoader', ['flux1-schnell.safetensors', 'default'], {
        models: [{ name: 'flux1-schnell.safetensors', url: 'https://huggingface.co/black-forest-labs/FLUX.1-schnell/resolve/main/flux1-schnell.safetensors', directory: 'diffusion_models' }],
      }),
    ],
    links: [], groups: [], config: {}, extra: {}, version: 0.4,
  }, null, 1));

  // Output pictures: ComfyUI's with a prompt, one of A1111's with parameters.
  const out = path.join(comfy, 'output');
  const prompts = [
    ['SDXL/juggernautXL_v10.safetensors', 'SDXL/detail_tweaker_xl.safetensors'],
    ['SDXL/juggernautXL_v10.safetensors', 'SDXL/pixel_art_xl_v1.1.safetensors'],
    ['SDXL/dreamshaperXL_turbo.safetensors', 'SDXL/detail_tweaker_xl.safetensors'],
    ['SD1.5/dreamshaper_8.safetensors', 'SD1.5/add_detail.safetensors'],
    ['Illustrious/waiIllustrious_v14.safetensors', 'Illustrious/velvet_lineart_il.safetensors'],
    ['SDXL/juggernautXL_v10.safetensors', 'SDXL/gone_from_the_library.safetensors'],
  ];
  prompts.forEach(([ckpt, lora], i) => {
    const prompt = {
      1: { class_type: 'CheckpointLoaderSimple', inputs: { ckpt_name: ckpt } },
      2: { class_type: 'LoraLoader', inputs: { lora_name: lora, strength_model: 0.8, strength_clip: 0.8, model: ['1', 0], clip: ['1', 1] } },
      3: { class_type: 'CLIPTextEncode', inputs: { text: 'a portrait, moonlit lake', clip: ['2', 1] } },
    };
    const file = path.join(out, `ComfyUI_${String(i + 1).padStart(5, '0')}_.png`);
    write(file, png(`out${i}`, 192, 256, { prompt: JSON.stringify(prompt) }));
    const when = new Date(Date.UTC(2026, 11, 1) - i * 86400e3 * 9);
    fs.utimesSync(file, when, when);
  });
  write(path.join(out, 'forge', '00001-1234.png'), png('a1111', 192, 256, {
    parameters: 'a cafe in a storm <lora:add_detail:0.7>\nNegative prompt: blurry\nSteps: 20, Sampler: Euler a, CFG scale: 7, Seed: 1234, Size: 512x768, Model: dreamshaper_8, Lora hashes: "add_detail: 7c6bad76eb54"',
  }));

  // What the file server gives.
  const served = path.join(dir, 'served');
  write(path.join(served, 'tiny_lora.safetensors'), safetensors('tiny', { ss_network_module: 'networks.lora', ss_base_model_version: 'sdxl_base_v1-0', ss_network_dim: '8' }, TENSORS.lora, 'F16', 64 << 10));
  write(path.join(served, 'detail_lora_v2.safetensors'), safetensors('detail2', { ss_network_module: 'networks.lora', ss_base_model_version: 'sd_v1', ss_network_dim: '16' }, TENSORS.lora, 'F16', 3 << 20));
  write(path.join(served, 'big_checkpoint_xl.safetensors'), safetensors('big', { 'modelspec.architecture': ARCH.SDXL }, TENSORS.checkpoint, 'F16', 48 << 20));
  write(path.join(served, 'sdxl_vae_new.safetensors'), safetensors('vaenew', {}, TENSORS.vae, 'F16', 1 << 20));
  write(path.join(served, 'not_a_model.txt'), 'Plain text, not a model.\n');
  console.log(`files: ${MODELS.length + COPIES.length + 6} model files in ${models}`);
}

function serve(dir, port) {
  const root = path.join(dir, 'served');
  const server = http.createServer((req, res) => {
    const m = /^\/(files|slow|norange|denied)\/([^/?]+)/.exec(req.url);
    let name = '';
    try {
      name = m ? decodeURIComponent(m[2]) : '';
    } catch {
      // a bad escape names no file
    }
    const file = name && !name.includes('..') && path.join(root, path.basename(name));
    if (!file || !fs.existsSync(file)) return res.writeHead(404).end('Not found\n');
    if (m[1] === 'denied') return res.writeHead(403).end('Forbidden\n');
    const { size, mtime } = fs.statSync(file);
    const head = { 'Content-Type': 'application/octet-stream', 'Last-Modified': mtime.toUTCString(), ETag: `"${size}-${mtime.getTime()}"` };
    let start = 0;
    let end = size - 1;
    let status = 200;
    const range = m[1] !== 'norange' && /^bytes=(\d*)-(\d*)$/.exec(req.headers.range || '');
    if (m[1] !== 'norange') head['Accept-Ranges'] = 'bytes';
    if (range && (range[1] || range[2])) {
      if (range[1]) {
        start = Number(range[1]);
        if (range[2]) end = Math.min(end, Number(range[2]));
      } else {
        start = Math.max(0, size - Number(range[2]));
      }
      if (start > end || start >= size) return res.writeHead(416, { 'Content-Range': `bytes */${size}` }).end();
      status = 206;
      head['Content-Range'] = `bytes ${start}-${end}/${size}`;
    }
    head['Content-Length'] = end - start + 1;
    res.writeHead(status, head);
    if (req.method === 'HEAD') return res.end();
    const stream = fs.createReadStream(file, { start, end, highWaterMark: m[1] === 'slow' ? 16 << 10 : 256 << 10 });
    if (m[1] !== 'slow') return stream.pipe(res);
    // 16 KB every quarter of a second.
    stream.on('data', (part) => {
      res.write(part);
      stream.pause();
      setTimeout(() => stream.resume(), 250);
    });
    stream.on('end', () => res.end());
    res.on('close', () => stream.destroy());
    return undefined;
  });
  server.listen(port, '127.0.0.1', () => console.log(`serving ${root} at http://127.0.0.1:${server.address().port}/files/<name> (also /slow/, /norange/, /denied/)`));
}

const [cmd, dir, port] = process.argv.slice(2);
if (cmd === 'files' && dir) files(path.resolve(dir));
else if (cmd === 'serve' && dir) serve(path.resolve(dir), Number(port || 8791));
else {
  console.error('usage: seed.cjs files <dir> | serve <dir> [port]');
  process.exit(2);
}
