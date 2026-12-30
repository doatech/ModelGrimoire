#!/usr/bin/env node
// A screenshot of the running app at 1440×900, in one call: starts the app on a data folder,
// opens the page, runs the steps that bring it to the state wanted, saves <out>/<name>.png,
// and stops the app. The app is dark only, so one picture is the whole of it.
//
//   node scripts/shots.cjs <out-dir> <name> [--hash '#/downloads'] [--steps steps.cjs]
//                                  [--data <folder>] [--url <a running app's address>] [--scale 2]
//
// steps.cjs is `module.exports = async (page) => { ... }`, with Playwright's page: click, type
// and wait there until the screen is in the state the issue names. A new data folder opens on
// first run. --scale is the device pixel ratio, 1 by default as on a plain 1440×900 screen.
// Needs Playwright (`require('playwright')`) with its Chromium.
const { spawn } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const args = process.argv.slice(2);
const flag = (name) => {
  const i = args.indexOf(name);
  return i < 0 ? undefined : args.splice(i, 2)[1];
};
const hash = flag('--hash') || '';
const steps = flag('--steps');
const given = flag('--url');
const scale = Number(flag('--scale') || 1);
const data = flag('--data') || fs.mkdtempSync(path.join(os.tmpdir(), 'mg-shots-'));
const [out, name] = args;
if (!out || !name) {
  console.error('usage: shots.cjs <out-dir> <name> [--hash #/place] [--steps file.cjs] [--data dir] [--url address] [--scale n]');
  process.exit(2);
}

// The app prints its address when the server is up, without its token as
// this reads a pipe: the data folder's instance.json has the token.
function start() {
  const root = path.resolve(__dirname, '..');
  const app = spawn('go', ['run', './cmd/modelgrimoire', '-no-gui', '-dev', '-port', '0', '-data', data], {
    cwd: root,
    detached: true,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  const address = new Promise((resolve, reject) => {
    let seen = '';
    const read = (chunk) => {
      seen += chunk;
      const m = seen.match(/running at (http:\/\/127\.0\.0\.1:\d+)\//);
      if (!m) return;
      // The app runs in root, so a relative --data is a folder there.
      const file = path.resolve(root, data, 'instance.json');
      try {
        const { token } = JSON.parse(fs.readFileSync(file, 'utf8'));
        resolve(`${m[1]}/#token=${token}`);
      } catch (err) {
        reject(new Error(`no token in ${file}: ${err.message}`));
      }
    };
    app.stdout.on('data', read);
    app.stderr.on('data', read);
    app.on('exit', (code) => reject(new Error(`the app stopped (${code}) before it printed its address:\n${seen}`)));
    setTimeout(() => reject(new Error(`no address after 120 s:\n${seen}`)), 120000);
  });
  // go run's child is the server: stop the whole group.
  const stop = () => {
    try {
      process.kill(-app.pid, 'SIGTERM');
    } catch {}
  };
  return { address, stop };
}

(async () => {
  let playwright;
  try {
    playwright = require('playwright');
  } catch {
    console.error('shots: Playwright is not installed here; take the screenshots by hand.');
    process.exit(1);
  }
  const app = given ? { address: Promise.resolve(given), stop() {} } : start();
  let failed = false;
  try {
    const address = await app.address;
    fs.mkdirSync(out, { recursive: true });
    const browser = await playwright.chromium.launch();
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: scale });
    const page = await context.newPage();
    const errors = [];
    page.on('pageerror', (e) => errors.push(String(e)));
    // The event stream never goes idle: wait for what boot shows (frontend.md, "Boot"): the
    // frame with its place chosen in the sidebar, once the app's state is read, or first run
    // with its buttons.
    await page.goto(address, { waitUntil: 'load' });
    await page.waitForFunction(() => {
      const frame = document.querySelector('.frame');
      const first = document.querySelector('.first-run');
      return (!frame.hidden && document.querySelector('.sidebar-item[aria-current="page"]'))
        || (!first.hidden && first.querySelector('button'));
    }, null, { timeout: 60000 });
    if (hash) await page.evaluate((h) => { location.hash = h; }, hash);
    if (steps) await require(path.resolve(steps))(page);
    await page.evaluate(() => document.fonts.ready.then(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))));
    const file = path.join(out, `${name}.png`);
    await page.screenshot({ path: file });
    console.log(file);
    if (errors.length) console.log(`page errors: ${errors.join('; ')}`);
    await browser.close();
  } catch (e) {
    console.error(`shots: ${e.message}`);
    failed = true;
  } finally {
    app.stop();
  }
  process.exit(failed ? 1 : 0);
})();
