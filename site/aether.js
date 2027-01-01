// The air behind the page: soft mist, and a turning globe with glyphs on it, so large that only a
// sweep of its edge is ever in view. Glyphs glow near the pointer. The mist is drawn small, since it is soft, then
// enlarged, coloured and dithered. Without WebGL 2 the page keeps the still picture in site.css;
// for reduced motion, or where no graphics card draws it, one frame is drawn and holds.
const sky = document.querySelector('.sky');
const canvas = document.createElement('canvas');
const gl = canvas.getContext('webgl2', { alpha: false, antialias: false, depth: false, powerPreference: 'low-power' });
// Chrome draws WebGL on the processor where there is no graphics card, and says so in the name.
const named = gl?.getExtension('WEBGL_debug_renderer_info');
const card = !/swiftshader|llvmpipe|software|basic render/i.test(gl?.getParameter(named ? named.UNMASKED_RENDERER_WEBGL : gl.RENDERER));
const still = matchMedia('(prefers-reduced-motion: reduce)');

const SCREEN = `#version 300 es
void main() { gl_Position = vec4(vec2(gl_VertexID & 1, gl_VertexID >> 1) * 4. - 1., 0., 1.); }`;

// red: how thick the mist is; green: its bright folds; blue: which colour it leans to.
const MIST = `#version 300 es
precision highp float;
uniform vec2 size, pointer; uniform float time, scroll, stir;
out vec4 o;
float corner(ivec2 i, vec2 f, ivec2 c) {
  uvec2 q = uvec2(i + c) * uvec2(1597334677u, 3812015801u);
  float a = float((q.x ^ q.y) * 1597334677u) * 1.4629e-9;
  return dot(vec2(cos(a), sin(a)), f - vec2(c));
}
float noise(vec2 p) {
  ivec2 i = ivec2(floor(p)); vec2 f = fract(p), u = f * f * f * (f * (f * 6. - 15.) + 10.);
  return .5 + .72 * mix(mix(corner(i, f, ivec2(0)), corner(i, f, ivec2(1, 0)), u.x), mix(corner(i, f, ivec2(0, 1)), corner(i, f, ivec2(1)), u.x), u.y);
}
const mat2 TURN = mat2(.8, .6, -.6, .8);
float fbm(vec2 p) {
  float v = 0., a = .5;
  for (int i = 0; i < 4; i++) { v += a * noise(p); p = TURN * p * 2.03 + 17.; a *= .5; }
  return v;
}
void main() {
  vec2 p = gl_FragCoord.xy / size.y;
  vec2 d = p - pointer; float near = stir * exp(-dot(d, d) * 14.);
  p += near * .06 * vec2(-d.y, d.x) / (length(d) + .06);
  p = p * 1.1 - vec2(0., scroll * .22);
  float t = time * .018;
  vec2 q = vec2(fbm(p + vec2(t, -t * 1.6)), fbm(p + vec2(5.2 - t, 1.3 - t)));
  vec2 r = vec2(fbm(p * vec2(1.1, .8) + 1.7 * q + vec2(1.7, 9.2 - t * 1.4)), fbm(p + 1.7 * q + vec2(8.3 + t, 2.8)));
  float f = fbm(p * vec2(1.2, .8) + 1.9 * r);
  float fold = 1. - abs(2. * fbm(p * vec2(1.5, .8) + 1.8 * r + vec2(t, 4.)) - 1.);
  o = vec4(smoothstep(.27, .68, f), smoothstep(.6, 1., fold), smoothstep(.36, .62, r.x), 1.);
}`;

const SKY = `#version 300 es
precision highp float;
uniform sampler2D mist; uniform vec2 size, pointer; uniform float scroll, stir, foot; uniform vec4 globe;
out vec4 o;
float dither(vec2 p) { return fract(52.9829189 * fract(dot(p, vec2(.06711056, .00583715)))); }
void main() {
  vec2 uv = gl_FragCoord.xy / size, p = gl_FragCoord.xy / size.y;
  vec3 m = texture(mist, uv).rgb;
  // The globe's edge lights the mist, most of all near it.
  float deep = length(p - globe.xy) - globe.z;
  float halo = exp(-deep * (deep > 0. ? 1.9 : -.75)) * globe.w;
  float light = .2 + .1 * uv.x + .95 * halo;
  vec2 d = p - pointer;
  light += stir * .14 * exp(-dot(d, d) * 14.);
  vec3 tint = mix(vec3(.36, .35, .66), vec3(.44, .60, .80), m.b);
  vec3 c = tint * m.r * m.r * .62 + mix(tint, vec3(.84, .88, 1.), .5) * m.g * m.r * .34;
  c += vec3(.34, .40, .78) * halo * .11;
  // The foot of the page is dark ground under the glow, where its text is.
  c *= light * mix(1., .16 + .84 * smoothstep(.06, .3, uv.y), foot); c /= 1. + 1.3 * c;
  vec2 n = (p - globe.xy) / globe.z;
  float in_ = smoothstep(.002, -.002, deep), lit = smoothstep(-.2, 1., n.y * .75 - n.x * .5) * globe.w;
  c *= mix(1., .8, in_ * globe.w);
  c += vec3(.48, .56, 1.) * lit * mix(.13 * exp(-deep * 15.), .05 * exp(deep * 2.6) + .15 * exp(deep * 22.), in_);
  // Faint, and nearly the app's own neutral grey.
  c = mix(vec3(dot(c, vec3(.3, .55, .15))), c, .42) * .58;
  o = vec4(vec3(.0353) + c + (dither(gl_FragCoord.xy) - .5) / 255., 1.);
}`;

const GLYPH = `#version 300 es
uniform vec2 size; layout(location = 0) in vec2 at; layout(location = 1) in vec4 axes; layout(location = 2) in vec4 look;
out vec2 uv; flat out vec3 v;
void main() {
  vec2 c = vec2(gl_VertexID & 1, gl_VertexID >> 1);
  vec2 p = at + mat2(axes) * (c - .5);
  gl_Position = vec4(p / size * vec2(2., -2.) + vec2(-1., 1.), 0., 1.);
  uv = (vec2(mod(look.x, 4.), floor(look.x / 4.)) + c) / 4.; v = look.yzw;
}`;
// The globe's rings, as short lines with soft edges.
const LINE = `#version 300 es
uniform vec2 size; layout(location = 0) in vec4 ends; layout(location = 1) in float light;
out float side; flat out float v;
void main() {
  vec2 along = normalize(ends.zw - ends.xy + 1e-5);
  side = float(gl_VertexID & 1) * 2. - 1.; v = light;
  vec2 p = mix(ends.xy, ends.zw, float(gl_VertexID >> 1)) + vec2(-along.y, along.x) * side * 1.3;
  gl_Position = vec4(p / size * vec2(2., -2.) + vec2(-1., 1.), 0., 1.);
}`;
const LINE_LIGHT = `#version 300 es
precision highp float;
in float side; flat in float v; out vec4 o;
void main() { o = vec4(vec3(.46, .48, .56) * v * (1. - side * side), 0.); }`;
const GLYPH_LIGHT = `#version 300 es
precision highp float;
uniform sampler2D ink; in vec2 uv; flat in vec3 v; out vec4 o;
void main() {
  vec2 i = texture(ink, uv, v.z).rg;
  o = vec4(vec3(.62, .64, .72) * i.r * v.x + vec3(.34, .37, .50) * i.g * v.y, 0.);
}`;

// Made-up glyphs, each around 0,0 and about 28 across; img/glyphs.svg has the same ones.
const ring = (x, y, r) => `M${x - r} ${y}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0`;
const GLYPHS = [
  `${ring(0, 0, 9)}${ring(0, 0, 1)}M0-15v2M0 13v2`,
  `M6-11A12 12 0 1 0 6 11A14 14 0 0 1 6-11z${ring(8, 0, 1)}`,
  'M0-13l3 10 10 3-10 3-3 10-3-10-10-3 10-3z',
  `${ring(0, -6, 6)}M0 0v14M-5 9a5 5 0 0 0 10 0`,
  `M-12 0a12 12 0 0 1 24 0M-7 0a7 7 0 0 1 14 0${ring(0, 7, 1.4)}`,
  `${ring(-6, 0, 7)}${ring(6, 0, 7)}`,
  `M-12.4 6.6A14 5.5-28 1 0 12.4-6.6A14 5.5-28 1 0-12.4 6.6${ring(0, 0, 3)}${ring(11, -10, 1)}`,
  `M-13 0Q0-14 13 0Q0 14-13 0z${ring(0, 0, 3.4)}`,
  `M-10-10a10 10 0 0 0 20 0M0 0v13${ring(0, -10, 2)}`,
  `M-10 9L0-10L10 9z${ring(0, 3, 2.6)}`,
  'M0-13c9 7 9 19 0 26c-9-7-9-19 0-26zM0-4v8',
  `${ring(0, 0, 12)}M-12 0q6-7 12 0t12 0`,
  `M-12-6q6 5 12 0t12 0M-12 6q6 5 12 0t12 0${ring(0, -12, 1.2)}`,
  'M-9-12h18M-6-12c0 8 12 16 12 24M6-12c0 8-12 16-12 24M-9 12h18',
  // A mote of dust.
  ring(0, 0, 1.1),
];
const MOTE = GLYPHS.length - 1;

// Setting up is done in short steps, so that the page answers in between.
const pause = () => new Promise(done => setTimeout(done));

// The glyphs' lines in red and their glow in green, sixteen cells of 256.
async function drawInk() {
  const ink = Object.assign(document.createElement('canvas'), { width: 1024, height: 1024 }), c = ink.getContext('2d');
  c.fillStyle = '#000'; c.fillRect(0, 0, 1024, 1024);
  Object.assign(c, { strokeStyle: '#f00', shadowColor: '#0f0', shadowBlur: 44, lineWidth: 1.5, lineCap: 'round', lineJoin: 'round', globalCompositeOperation: 'lighter' });
  for (const [i, d] of GLYPHS.entries()) {
    c.setTransform(5, 0, 0, 5, (i % 4) * 256 + 128, (i >> 2) * 256 + 128);
    c.stroke(new Path2D(d));
    if (i % 4 === 3) await pause();
  }
  return ink;
}

function program(vertex, fragment) {
  const p = gl.createProgram();
  for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]]) {
    const s = gl.createShader(type);
    gl.shaderSource(s, source); gl.compileShader(s); gl.attachShader(p, s);
  }
  gl.linkProgram(p);
  if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p));
  const at = {};
  for (let i = gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS); i--;) { const { name } = gl.getActiveUniform(p, i); at[name] = gl.getUniformLocation(p, name); }
  return { p, at };
}

const TAU = 2 * Math.PI, { sin, cos, min, max, exp, hypot, round, random } = Math;
const between = (a, b) => a + random() * (b - a);

// Points spread over a unit globe, evenly but not in rows: first the glyphs, then the dust.
const spread = (count, make) => Array.from({ length: count }, (_, i) => {
  const loose = 1.1 / Math.sqrt(count), y = max(-1, min(1, 1 - (2 * i + 1) / count + between(-loose, loose))), k = Math.sqrt(1 - y * y), a = i * 2.39996 + between(-loose, loose) / max(k, .2);
  return { n: [k * cos(a), y, k * sin(a)], phase: between(0, 60), pace: between(.25, .8), lit: 0, ...make() };
});
const MARKS = [
  ...spread(620, () => ({ kind: Math.floor(random() * MOTE), size: between(.05, .078) })),
  ...spread(2200, () => ({ kind: MOTE, size: between(.02, .05) })),
];
// Rings around it: size, tilt, turn, speed. The first has ticks, like an astrolabe's scale.
const RINGS = [[1.07, 1.2, .5, .006], [1.14, 1.42, -.42, -.008], [1, 0, 0, 0]];

async function start() {
  const programs = [];
  for (const pair of [[SCREEN, MIST], [SCREEN, SKY], [GLYPH, GLYPH_LIGHT], [LINE, LINE_LIGHT]]) { programs.push(program(...pair)); await pause(); }
  const [mist, air, glyph, line] = programs, drawn = await drawInk();
  const filter = (low, high) => { gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, low); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, high); };
  const ink = gl.createTexture(), small = gl.createTexture(), frame = gl.createFramebuffer();
  gl.bindTexture(gl.TEXTURE_2D, ink);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, drawn);
  gl.generateMipmap(gl.TEXTURE_2D); filter(gl.LINEAR_MIPMAP_LINEAR, gl.LINEAR);
  gl.bindTexture(gl.TEXTURE_2D, small); filter(gl.LINEAR, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  await pause();
  const empty = gl.createVertexArray();
  const buffer = (...sizes) => {
    const vao = gl.createVertexArray(), data = gl.createBuffer(), stride = sizes.reduce((a, b) => a + b);
    gl.bindVertexArray(vao); gl.bindBuffer(gl.ARRAY_BUFFER, data);
    sizes.reduce((from, n, i) => { gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, n, gl.FLOAT, false, stride * 4, from * 4); gl.vertexAttribDivisor(i, 1); return from + n; }, 0);
    return (program, values) => {
      gl.useProgram(program.p); gl.uniform2f(program.at.size, w, h);
      gl.bindVertexArray(vao); gl.bindBuffer(gl.ARRAY_BUFFER, data); gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(values), gl.DYNAMIC_DRAW);
      gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, values.length / stride);
    };
  };
  const sprites = buffer(2, 4, 4), lines = buffer(4, 1);

  let w, h, mw, mh, loose = [], texts = [], globe, foot;
  const pointer = { x: 0, y: 0, tx: 0, ty: 0, stir: 0, on: false };

  function fit() {
    w = innerWidth; h = canvas.clientHeight || innerHeight;
    const scale = card ? min(devicePixelRatio, 2) : 1, k = min(.3, 420 / max(w, h));
    canvas.width = round(w * scale); canvas.height = round(h * scale); mw = Math.ceil(w * k); mh = Math.ceil(h * k);
    gl.bindTexture(gl.TEXTURE_2D, small);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, mw, mh, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
    gl.bindFramebuffer(gl.FRAMEBUFFER, frame);
    gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, small, 0);
    // Glyphs adrift in the whole page's air, at different depths.
    loose.length = min(loose.length, round(min(90, 24 + w * h / 20000)));
    while (loose.length < round(min(90, 24 + w * h / 20000))) {
      const mote = loose.length % 6 > 0, depth = random();
      loose.push({
        kind: mote ? MOTE : Math.floor(random() * MOTE), depth, x: random(), y: random(), size: mote ? between(36, 84) : 50 + depth * depth * 80,
        blur: mote ? 0 : Math.abs(depth - .4) * 3.6, rise: between(3, 8) * (.5 + depth), turn: between(-.22, .22), phase: between(0, 60), pace: between(.25, .7), lit: 0,
      });
    }
    const box = e => { const a = document.createRange(); a.selectNodeContents(e); const b = a.getBoundingClientRect(); return [b.left, b.top + scrollY, b.right, b.bottom + scrollY]; };
    // Glyphs fade behind text, which stays easy to read.
    texts = [...document.querySelectorAll('h1, .hero p, .go, h2, footer p')].map(box);
    const [l, t, right] = box(document.querySelector('.app')), wide = right - l;
    foot = document.documentElement.scrollHeight - h;
    // It rises on the right, clear of the headline; on a narrow screen its edge passes over the headline.
    globe = w > 860 ? { x: right + wide * .14, y: t + wide * .53, r: wide * .93, light: 1 } : { x: w * .8, y: 96 + w * 2.2, r: w * 2.2, light: .8 };
  }

  const room = (x, y, reach) => {
    let c = 1;
    for (const [l, t, r, b] of texts) c = min(c, hypot(max(l - x, 0, x - r), max(t - y, 0, y - b)) / reach);
    return max(0, c - .3) / .7;
  };

  function draw(time, step) {
    const top = scrollY, toward = k => 1 - exp(-step * k);
    pointer.x += (pointer.tx - pointer.x) * toward(5); pointer.y += (pointer.ty - pointer.y) * toward(5);
    pointer.stir += (pointer.on - pointer.stir) * toward(2);
    const gx = globe.x, gr = globe.r, gy = globe.y - top * .3, shown = globe.light, ground = foot > 0 ? max(0, 1 - (foot - top) / 300) : 0;
    const screen = ({ p, at }, sw, sh) => {
      gl.useProgram(p); gl.uniform2f(at.size, sw, sh); gl.uniform2f(at.pointer, pointer.x / h, 1 - pointer.y / h);
      gl.uniform1f(at.time, time); gl.uniform1f(at.scroll, top / h); gl.uniform1f(at.stir, pointer.stir); gl.uniform1f(at.foot, ground);
      gl.uniform4f(at.globe, gx / h, 1 - gy / h, gr / h, shown);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    };
    gl.disable(gl.BLEND); gl.bindVertexArray(empty);
    gl.bindFramebuffer(gl.FRAMEBUFFER, frame); gl.viewport(0, 0, mw, mh); screen(mist, mw, mh);
    gl.bindFramebuffer(gl.FRAMEBUFFER, null); gl.viewport(0, 0, canvas.width, canvas.height);
    gl.bindTexture(gl.TEXTURE_2D, small); screen(air, canvas.width, canvas.height);

    // How much the pointer lights something: uneven, so that there is no circle.
    const wake = (g, x, y, reach) => {
      const away = (x - pointer.x) ** 2 + (y - pointer.y) ** 2, to = pointer.stir * exp(-away / reach) * (.3 + .7 * sin(g.phase * 7 + time * .5) ** 2);
      g.lit += (to - g.lit) * toward(to > g.lit ? 3.2 : .8);
      return g.lit;
    };
    const out = [], rings = [];
    for (const g of loose) {
      const mote = g.kind === MOTE, tall = h + 160;
      const x = g.x * (w + 120) - 60 + sin(time * .11 * g.pace + g.phase) * 18;
      const y = (((g.y * tall - time * g.rise - top * (.12 + g.depth * .4)) % tall) + tall) % tall - 80;
      const pulse = max(0, sin(time * g.pace * .55 + g.phase)) ** 3, lit = wake(g, x, y, 17000);
      const a = room(x, y + top, mote ? 16 : 30 + g.size * .5) * min(1, (y + 80) / 120, (h + 80 - y) / 120);
      const turn = mote ? 0 : g.turn + sin(time * .07 * g.pace + g.phase) * .12, c = cos(turn) * g.size, s = sin(turn) * g.size;
      out.push(x, y, c, s, -s, c, g.kind, (mote ? .14 + .4 * pulse : .07 + .16 * pulse + .6 * lit) * a, (mote ? .08 + .3 * pulse + .3 * lit : .02 + .14 * pulse + .8 * lit) * a, mote ? 0 : g.blur * (1 - .8 * lit));
    }
    if (shown > 0) {
      // The globe turns on a tilted axis and leans a little to the pointer.
      const spin = time * .009, lean = .38 + pointer.stir * (pointer.y / h - .5) * .05, roll = -.3, ca = cos(spin + pointer.stir * (pointer.x / w - .5) * .06), sa = sin(spin + pointer.stir * (pointer.x / w - .5) * .06);
      const cl = cos(lean), sl = sin(lean), cr = cos(roll), sr = sin(roll);
      const tip = ([x, y, z]) => { const y1 = y * cl - z * sl, z1 = y * sl + z * cl; return [x * cr - y1 * sr, x * sr + y1 * cr, z1]; };
      const turned = ([x, y, z]) => tip([x * ca + z * sa, y, z * ca - x * sa]);
      // Most marks are on the far side: how near each is comes first, without the rest.
      const zx = -sa * cl, zz = ca * cl;
      for (const g of MARKS) {
        const mote = g.kind === MOTE, [nx, ny, nz] = g.n;
        if (nx * zx + ny * sl + nz * zz < 0) continue;
        const [x, y, z] = turned(g.n);
        const px = gx + x * gr, py = gy - y * gr;
        if (px < -60 || px > w + 60 || py < -60 || py > h + 60) continue;
        const pulse = max(0, sin(time * g.pace * .5 + g.phase)) ** 4, lit = wake(g, px, py, 14000);
        const a = shown * (.45 + .55 * z) * (.25 + .75 * room(px, py + top, 46));
        const size = g.size * gr;
        // A glyph lies on the globe's surface, so it narrows towards the edge.
        const k = hypot(nx, nz) || 1, e = mote ? [1, 0] : turned([nz / k, 0, -nx / k]), u = mote ? [0, 1] : turned([-nx * ny / k, k, -nz * ny / k]);
        out.push(px, py, e[0] * size, -e[1] * size, -u[0] * size, u[1] * size, g.kind, (mote ? .3 + .6 * pulse : .22 + .42 * pulse + .95 * lit) * a, (mote ? .12 + .5 * pulse + .3 * lit : .05 + .45 * pulse + 1.1 * lit) * a, mote ? 0 : .2);
      }
      RINGS.forEach(([size, tilt, turn, speed], i) => {
        const edge = size === 1, N = 240, ct = cos(tilt), st = sin(tilt), cu = cos(turn + time * speed), su = sin(turn + time * speed);
        const at = (a, grow = 1) => {
          const x = cos(a) * size * grow, y = sin(a) * size * grow;
          if (edge) return [gx + x * gr, gy - y * gr, .2];
          const y1 = y * ct, z1 = y * st, v = [x * cu - y1 * su, x * su + y1 * cu, z1];
          return [gx + v[0] * gr, gy - v[1] * gr, v[2]];
        };
        // A light runs round each ring and leaves a tail.
        const head = time * (i ? -.09 : .12) + i * 2;
        for (let j = 0; j < N; j++) {
          const a = j / N * TAU, p = at(a), q = at(a + TAU / N), behind = (((head - a) * (i ? -1 : 1)) % TAU + TAU) % TAU;
          const inside = p[2] < 0 && hypot(p[0] - gx, p[1] - gy) < gr;
          const v = shown * (edge ? .1 + .16 * max(0, sin(a + .5)) : (.13 + .75 * exp(-behind * 1.5)) * (p[2] < 0 ? .5 : 1) * (inside ? .5 : 1)) * (.3 + .7 * room(p[0], p[1] + top, 30));
          rings.push(p[0], p[1], q[0], q[1], v);
          if (!i) { const o = at(a, j % 5 ? 1.006 : 1.013); rings.push(p[0], p[1], o[0], o[1], v * .9); }
        }
        if (!edge) { const p = at(head), s = 58, a = shown * (p[2] < 0 ? .5 : 1) * room(p[0], p[1] + top, 46); out.push(p[0], p[1], s, 0, 0, s, 2, .9 * a, 1.2 * a, .3); }
      });
    }
    gl.enable(gl.BLEND); gl.blendFunc(gl.ONE, gl.ONE); gl.bindTexture(gl.TEXTURE_2D, ink);
    if (rings.length) lines(line, rings);
    sprites(glyph, out);
  }

  // Sixty frames a second at most, thirty on a small screen. A device too slow for that gets a still
  // frame, which follows the page only when a scroll ends.
  let time = 60, last = 0, slow = card ? 0 : 20, held = !card || still.matches, asked = 0, settle;
  function tick(now) {
    asked = 0;
    const gap = now - last;
    if (!held && gap < (w > 860 ? 15 : 30)) return ask();
    last = now;
    if (!held && gap < 1000) slow = gap > 45 ? slow + 1 : max(0, slow - 1);
    if (slow >= 20) held = true;
    const step = held ? 0 : min(gap / 1000, .05);
    time += step; draw(time, step);
    if (!held) ask();
  }
  function ask() { asked ||= requestAnimationFrame(tick); }
  sky.append(canvas); fit(); ask();
  requestAnimationFrame(() => sky.classList.add('on'));

  addEventListener('resize', () => { fit(); ask(); });
  addEventListener('scroll', () => {
    if (slow < 20) return ask();
    clearTimeout(settle); settle = setTimeout(ask, 180);
  }, { passive: true });
  document.fonts.ready.then(() => { fit(); ask(); });
  still.addEventListener('change', () => { held = still.matches || slow >= 20; ask(); });
  const follow = e => {
    if (!pointer.on && pointer.stir < .05) { pointer.x = e.clientX; pointer.y = e.clientY; }
    pointer.tx = e.clientX; pointer.ty = e.clientY; pointer.on = true;
  };
  addEventListener('pointermove', follow, { passive: true });
  addEventListener('pointerdown', follow, { passive: true });
  document.documentElement.addEventListener('pointerleave', () => { pointer.on = false; });
  canvas.addEventListener('webglcontextlost', () => { held = true; sky.classList.remove('on'); canvas.remove(); });
}

async function begin() { try { await start(); } catch { sky.classList.remove('on'); canvas.remove(); } }
// After the page itself has loaded.
if (gl) document.readyState === 'complete' ? begin() : addEventListener('load', () => setTimeout(begin));
