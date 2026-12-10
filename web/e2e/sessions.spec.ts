import { test, expect, type Page } from '@playwright/test';
import { chmodSync, existsSync, mkdirSync, readFileSync, realpathSync, rmSync, utimesSync, writeFileSync } from 'node:fs';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { dirname, join, resolve } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

// Claude sessions end to end: the real tmux on a socket of this test's own (never the owner's
// sessions) and a stand-in `claude` that echoes what it is sent, so the Terminal screen is real.
const TMUX = ['/opt/homebrew/bin/tmux', '/usr/local/bin/tmux', '/usr/bin/tmux'].find((p) => existsSync(p));
test.skip(!TMUX, 'tmux is not installed');

let c: RunningConsole;
let sock: string;
test.beforeEach(async () => {
  c = await startConsole();
  sock = `ce2e${process.pid}${Date.now() % 1e6}`;
  // Replace the fakes of tmux and claude before the Console runs either.
  rmSync(join(c.fakes, 'tmux')); rmSync(join(c.fakes, 'claude'));
  writeFileSync(join(c.fakes, 'tmux'), `#!/bin/sh\nexec ${TMUX} -L ${sock} -f /dev/null "$@"\n`);
  writeFileSync(join(c.fakes, 'claude'), `#!/bin/sh
echo "Claude stand-in ready"
while IFS= read -r line; do
  echo "got $line"
  case "$line" in *"/exit") exit 0;; esac
done
`);
  chmodSync(join(c.fakes, 'tmux'), 0o755); chmodSync(join(c.fakes, 'claude'), 0o755);
  mkdirSync(join(c.home, 'dev/projects/app/.git'), { recursive: true });
});
test.afterEach(async () => {
  // A hook still waiting for an answer is this test's own to stop.
  for (const p of waiting.splice(0)) if (p.exitCode === null && p.signalCode === null) p.kill('SIGKILL');
  try { execFileSync(join(c.fakes, 'tmux'), ['kill-server'], { stdio: 'ignore' }); } catch { /* none left */ }
  await c.stop(); cleanup(c);
});

/** The `console hook --wait` processes the current test started. */
const waiting: ChildProcess[] = [];

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });

test('start a session, use it on the Terminal screen, see it on its Project, and end it', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await expect(page.getByText('No sessions running. Start one with New session.')).toBeVisible();

  await page.getByRole('button', { name: 'New session' }).click();
  const sheet = page.getByRole('dialog', { name: 'New Claude session' });
  await expect(sheet.getByRole('button', { name: 'This folder' })).toHaveAttribute('aria-pressed', 'true');
  await sheet.getByRole('button', { name: 'Start' }).click();

  // The Terminal screen: the Project in the app bar, the stand-in's output in the terminal.
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('app');
  const term = page.locator('.term');
  await expect(term).toContainText('Claude stand-in ready');
  await page.getByRole('textbox', { name: 'Claude session in app' }).pressSequentially('hello');
  await page.keyboard.press('Enter');
  await expect(term).toContainText('got hello');

  // Back on the Project: one running session (Done: the stand-in sends no hook events); the Projects row counts it.
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  const row = page.locator('main .row', { hasText: 'Done' });
  await expect(row).toHaveCount(1);
  await tab(page, 'Projects').click();
  await expect(page.locator('main .row', { hasText: 'app' }).locator('.row-meta')).toHaveText('1 session');
  await page.getByRole('button', { name: /^app/ }).click();

  // End asks first; closing the sheet ends nothing.
  await row.getByRole('button', { name: /^End / }).click();
  const confirm = page.getByRole('dialog', { name: 'End this session?' });
  await confirm.getByRole('button', { name: 'Close' }).click();
  await expect(confirm).toBeHidden();
  await expect(row).toHaveCount(1);
  await row.getByRole('button', { name: /^End / }).click();
  await confirm.getByRole('button', { name: 'End session' }).click();
  await expect(page.getByText('No sessions running. Start one with New session.')).toBeVisible();
});

test('a session that ends while open says so', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await page.getByRole('textbox', { name: 'Claude session in app' }).pressSequentially('/exit');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toBeVisible();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('app');
});

test('on the phone, the key row and the composer type into the session', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  const term = page.locator('.term');
  await expect(term).toContainText('Claude stand-in ready');

  // The composer types the text, then Enter.
  const composer = page.getByRole('textbox', { name: 'Message Claude' });
  await composer.fill('hello from the phone');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(term).toContainText('got hello from the phone');
  await expect(composer).toHaveValue('');

  // Insert types the text without Enter: Claude gets it only with the next Enter; focus stays put.
  await composer.focus();
  await composer.fill('first half');
  await page.getByRole('button', { name: 'Insert' }).click();
  await expect(term).toContainText('first half');
  await expect(composer).toHaveValue('');
  await expect(composer).toBeFocused();
  await expect(page.getByRole('button', { name: 'Insert' })).toBeDisabled();
  await composer.fill(' and the rest');
  await page.getByRole('button', { name: 'Send' }).click();
  // One row, as the stand-in got one line (xterm's rows read as one text, so match a row).
  await expect(term.locator('.xterm-rows > div', { hasText: 'got first half and the rest' })).toHaveCount(1);

  // A key sends its sequence (the terminal echoes ↓ as ^[[B); Enter ends the line; focus stays put.
  await composer.focus();
  const keys = page.getByRole('group', { name: 'Terminal keys' });
  await keys.getByRole('button', { name: 'Down' }).click();
  await keys.getByRole('button', { name: 'Enter' }).click();
  await expect(term).toContainText('^[[B'); // the line discipline's echo of ESC [ B
  await expect(composer).toBeFocused();

  // ^C interrupts: the stand-in stops and the session ends.
  await keys.getByRole('button', { name: 'Control C' }).click();
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toBeVisible();
});

test('on the phone, a file sent from the composer lands on the Host and its path is added to the draft, unsent', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  const term = page.locator('.term');
  await expect(term).toContainText('Claude stand-in ready');
  const composer = page.getByRole('textbox', { name: 'Message Claude' });
  const send = page.getByRole('button', { name: 'Attach a file' });

  // The button opens the device's own picker: any file, and no capture, so the phone offers the camera, photos and files.
  const input = page.locator('.compose input[type="file"]');
  await expect(input).toHaveCount(1);
  expect(await input.getAttribute('capture')).toBeNull();
  expect(await input.getAttribute('accept')).toBeNull();
  const chooser = page.waitForEvent('filechooser');
  await send.click();
  const png = Buffer.from('\x89PNG\r\n\x1a\nfake picture', 'binary');
  await (await chooser).setFiles({ name: 'Screenshot.PNG', mimeType: 'image/png', buffer: png });

  await expect(composer).toHaveValue(/^\/\S+\/Library\/Caches\/Console\/uploads\/[0-9a-f]{8}\/\d{8}-\d{6}-[0-9a-f]{4}\.png $/);
  const path = (await composer.inputValue()).trim();
  expect(path.startsWith(realpathSync(c.home)) || path.startsWith(c.home)).toBe(true);
  expect(readFileSync(path)).toEqual(png);
  // Nothing was sent: the stand-in got no line with it.
  await page.waitForTimeout(300);
  await expect(term).not.toContainText('got ');

  // A second file is added after what is already in the draft, with a space.
  await composer.fill('look at');
  await input.setInputFiles({ name: 'notes.md', mimeType: 'text/markdown', buffer: Buffer.from('# notes') });
  await expect(composer).toHaveValue(/^look at \/\S+\.md $/);

  // While it uploads the button shows a spinner and cannot be pressed again.
  let release!: () => void;
  const held = new Promise<void>((r) => { release = r; });
  await page.route('**/upload?*', async (route) => { await held; await route.continue(); });
  await input.setInputFiles({ name: 'a.txt', mimeType: 'text/plain', buffer: Buffer.from('a') });
  await expect(page.getByRole('button', { name: 'Attaching' })).toBeDisabled();
  await expect(page.locator('.compose .spin')).toBeVisible();
  release();
  await expect(send).toBeEnabled();
  await page.unroute('**/upload?*');

  // Refused: the reason under the composer; the draft is left as it was; the next file clears it.
  const before = await composer.inputValue();
  await page.route('**/upload?*', (route) => route.fulfill({ status: 413, contentType: 'application/json',
    body: JSON.stringify({ error: 'This file is larger than 25 MB, the most the Console takes.' }) }));
  await input.setInputFiles({ name: 'big.mov', mimeType: 'video/quicktime', buffer: Buffer.from('x') });
  const err = page.locator('.termbar > .field-err');
  await expect(err).toHaveText('This file is larger than 25 MB, the most the Console takes.');
  await expect(composer).toHaveValue(before);
  await page.unroute('**/upload?*');
  await input.setInputFiles({ name: 'b.txt', mimeType: 'text/plain', buffer: Buffer.from('b') });
  await expect(err).toHaveCount(0);

  // The field keeps room to type beside 📎, Insert and Send.
  expect((await composer.boundingBox())!.width).toBeGreaterThanOrEqual(120);
});

test('a new session and a resume ask for the size this device last saw its terminal at', async ({ page }) => {
  const app = realpathSync(join(c.home, 'dev/projects/app'));
  const id = 'abcdef03-0000-4000-8000-000000000000';
  past(app, id, 'hello', new Date());
  const startBody = () => page.waitForRequest((r) => r.url().endsWith('/api/sessions') && r.method() === 'POST').then((r) => r.postDataJSON());
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();

  // Nothing seen yet on this device: no size is sent, and the Console starts at its own.
  await page.getByRole('button', { name: 'New session' }).click();
  let sent = startBody();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  expect(await sent).toEqual({ path: expect.any(String), worktree: false });
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');

  // The terminal's size, as the page fitted it, is kept for the next start.
  const kept = () => page.evaluate(() => {
    const raw = localStorage.getItem('console.term-size');
    return raw && JSON.parse(raw);
  });
  const seen = await kept();
  expect(seen.cols).toBeGreaterThan(20);
  expect(seen.rows).toBeGreaterThan(5);

  // The short terminal above an open keyboard is not kept.
  const rowsShown = () => page.locator('.term .xterm-rows > div').count();
  const full = await rowsShown();
  await page.getByRole('textbox', { name: 'Message Claude' }).focus();
  const vp = page.viewportSize()!;
  await page.setViewportSize({ width: vp.width, height: Math.round(vp.height / 2) });
  await expect(page.locator('body.kb-open')).toHaveCount(1);
  await expect.poll(rowsShown).toBeLessThan(full);
  await page.waitForTimeout(300);
  expect(await kept()).toEqual(seen);
  await page.getByRole('textbox', { name: 'Message Claude' }).blur();
  await page.setViewportSize(vp);
  await expect(page.locator('body.kb-open')).toHaveCount(0);
  await expect.poll(rowsShown).toBe(full);
  await expect.poll(kept).toEqual(seen);
  await page.getByRole('textbox', { name: 'Claude session in app' }).pressSequentially('/exit');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toBeVisible();
  await page.getByRole('button', { name: 'Back', exact: true }).click();

  await page.getByRole('button', { name: 'New session' }).click();
  sent = startBody();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  expect(await sent).toEqual({ path: expect.any(String), worktree: false, cols: seen.cols, rows: seen.rows });
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await page.getByRole('button', { name: 'Back', exact: true }).click();

  // Resume asks for it too.
  const resumed = page.waitForRequest((r) => r.url().endsWith('/api/sessions/resume')).then((r) => r.postDataJSON());
  await page.locator('main .row', { hasText: 'hello' }).getByRole('button', { name: 'Resume hello' }).click();
  expect(await resumed).toEqual({ path: expect.any(String), id, cols: seen.cols, rows: seen.rows });
});

// Preact runs a component's effects after the next frame; on a busy page that is late, and a choice
// made in the sheet meanwhile must not be reset by the sheet opening.
test('a choice made in the New session sheet is kept, however late its first frame is', async ({ page }) => {
  await page.addInitScript(() => {
    const raf = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (cb) => raf(() => { setTimeout(() => cb(performance.now()), 1500); return 0; }) as unknown as number;
  });
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  const sheet = page.getByRole('dialog', { name: 'New Claude session' });
  // At once, without waiting for the sheet's rise to settle: before the late frame.
  await sheet.getByRole('button', { name: 'A new worktree' }).dispatchEvent('click');
  await page.waitForTimeout(2200); // past the late frame and the effects it runs
  await expect(sheet.getByRole('button', { name: 'A new worktree' })).toHaveAttribute('aria-pressed', 'true');
  const sent = page.waitForRequest((r) => r.url().endsWith('/api/sessions') && r.method() === 'POST').then((r) => r.postDataJSON());
  await sheet.getByRole('button', { name: 'Start' }).click();
  expect((await sent).worktree).toBe(true);
});

test('Scrollback shows the session as text, finds in it from the newest match, and Back returns', async ({ page }) => {
  // xterm sizes its cells by canvas metrics and spaces the page's text to them; on a phone the two
  // differ (the page draws Plex Mono about 1.5% wider). Narrow the canvas's by 3% to be such a phone.
  await page.addInitScript(() => {
    const m = OffscreenCanvasRenderingContext2D.prototype.measureText;
    OffscreenCanvasRenderingContext2D.prototype.measureText = function (t: string) {
      const r = m.call(this, t);
      return new Proxy(r, { get: (o, k) => (k === 'width' ? o.width * 0.97 : Reflect.get(o, k)) });
    };
  });
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  const term = page.locator('.term');
  await expect(term).toContainText('Claude stand-in ready');
  const composer = page.getByRole('textbox', { name: 'Message Claude' });
  // ⏺ (Claude's bullet) draws from the symbol font, wider than a mono cell: "got " and 44 of them
  // are a full 48-column row.
  const dots = '⏺'.repeat(44);
  for (const m of ['alpha one', 'beta', dots, 'alpha two']) {
    await composer.fill(m);
    await page.getByRole('button', { name: 'Send' }).click();
    await expect(term).toContainText(`got ${m}`);
  }

  // The width the terminal lays its rows out in: Scrollback's text gets the same, so a full row fits
  // on one line there too instead of wrapping a second time.
  const inner = (el: Element) => {
    const s = getComputedStyle(el);
    return el.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight);
  };
  const termWidth = await term.evaluate(inner);
  // The terminal's cell, from what it drew: four cells of "got ".
  const cellOf = (el: Element) => {
    const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    while (w.nextNode()) {
      const n = w.currentNode as Text, i = n.data.indexOf('got beta');
      if (i < 0) continue;
      const r = document.createRange();
      r.setStart(n, i); r.setEnd(n, i + 4);
      return r.getBoundingClientRect().width / 4;
    }
    return 0;
  };
  const termCell = await term.evaluate(cellOf);
  expect(termCell).toBeGreaterThan(0);
  const termFont = await term.locator('.xterm-rows').evaluate((el) => getComputedStyle(el).fontFamily);
  expect(termFont).toContain('Console Symbols');

  await page.getByRole('button', { name: 'Scrollback' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Scrollback');
  const text = page.locator('main pre.prose');
  await expect(text).toContainText('got alpha two');
  await expect(text).toContainText('Claude stand-in ready');
  expect(await text.evaluate(inner)).toBe(termWidth);
  // Claude's status-line symbols (⏵⏵, ←) come from the same symbol fallback fonts as the terminal's.
  expect(await text.evaluate((el) => getComputedStyle(el).fontFamily)).toBe(termFont);

  // Its cells are the terminal's cells, not the font's own width (xterm rounds a row's width to a
  // whole pixel, so they may differ by up to half a pixel over a row).
  await expect.poll(() => text.evaluate(cellOf).then((x) => Math.abs(x - termCell) < 0.02)).toBe(true);
  expect(await text.evaluate(cellOf)).toBeLessThanOrEqual(termCell); // a full row is never wider
  // Each character takes whole cells, as in the terminal: the row of ⏺ is 48 cells on one line.
  const row = (el: Element, want: string) => {
    const nodes: Text[] = [];
    const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    while (w.nextNode()) nodes.push(w.currentNode as Text);
    const all = nodes.map((n) => n.data).join('');
    const at = (i: number): [Text, number] => {
      for (const n of nodes) { if (i <= n.data.length) return [n, i]; i -= n.data.length; }
      throw new Error('past the end');
    };
    const box = (from: number, to: number) => {
      const r = document.createRange();
      r.setStart(...at(from)); r.setEnd(...at(to));
      return r.getBoundingClientRect();
    };
    const i = all.indexOf(want);
    const line = box(i, i + want.length), cells4 = box(i, i + 4);
    return { width: line.width, height: line.height, cell: cells4.width / 4, lineHeight: parseFloat(getComputedStyle(el).lineHeight) };
  };
  await expect.poll(async () => {
    const r = await text.evaluate(row, `got ${dots}`);
    return r.height < 1.5 * r.lineHeight && Math.abs(r.width - 48 * r.cell) < 1;
  }).toBe(true);

  // Each line is there twice: the terminal's echo and the stand-in's answer. Finding starts at the newest.
  await page.getByRole('searchbox', { name: 'Find in scrollback' }).fill('ALPHA');
  await expect(page.getByText('4 of 4')).toBeVisible();
  await expect(text.locator('mark')).toHaveCount(4);
  await expect(text.locator('mark[aria-current="true"]')).toHaveCount(1);
  await page.getByRole('button', { name: 'Previous match' }).click();
  await expect(page.getByText('3 of 4')).toBeVisible();
  await page.getByRole('button', { name: 'Next match' }).click();
  await page.getByRole('button', { name: 'Next match' }).click();
  await expect(page.getByText('1 of 4')).toBeVisible(); // past the last, back to the first
  // A match with an evened character in it is still one match, marked whole.
  await page.getByRole('searchbox', { name: 'Find in scrollback' }).fill(`got ${dots}`);
  await expect(page.getByText('1 of 1')).toBeVisible();
  await expect(text.locator('mark')).toHaveText(`got ${dots}`);
  await page.getByRole('searchbox', { name: 'Find in scrollback' }).fill('gamma');
  await expect(page.getByText('No matches')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Next match' })).toBeDisabled();

  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(term).toBeVisible();
  await expect(term).toContainText('got alpha two');
});

// A character cluster takes the cells the terminal gives it: xterm with its graphemes add-on, which
// counts as tmux does (an emoji is two cells, however many code points make it). Scrollback puts each
// cluster in exactly those cells, so what follows it is in the column the terminal has it in. The
// numbers are read back from xterm itself, with the add-on.
test('Scrollback puts a character cluster in the cells xterm gives it, so the text after it is in its column', async ({ page }) => {
  const cases: [string, string, number][] = [
    ['heart with VS16', '❤️', 2], ['heart', '❤', 1], ['thumbs up', '👍', 2], ['thumbs up with a skin tone', '👍🏽', 2],
    ['family joined by ZWJ', '👨‍👩‍👧', 2], ['flag', '🇯🇵', 2], ['e with an accent mark', 'é', 1],
    ['ka with a dakuten mark', 'が', 2], ['woman, heart, man joined', '👩‍❤️‍👨', 2], ['keycap 1', '1️⃣', 2],
    ['wide', 'が', 2], ['check mark button', '✅', 2], ['C1 control (none)', '\u0085', 0],
    ['mark joined to its letter', 'कऺ', 1],
  ];
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  const lines = ['0123456789', ...cases.map(([, g], i) => `[${i}:A${g}]`)];
  await page.route('**/api/sessions/*/scrollback', (r) => r.fulfill({ json: { text: lines.join('\n'), cols: 80 } }));
  await page.getByRole('button', { name: 'Scrollback' }).click();
  const text = page.locator('main pre.prose');
  await expect(text).toContainText(`[${cases.length - 1}:A`);
  await page.evaluate(() => document.fonts.ready);

  // From each line's A to its ] is one cell for A and the cluster's cells.
  const got = await text.evaluate((root, n) => {
    const nodes: Text[] = [];
    const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let t = w.nextNode(); t; t = w.nextNode()) nodes.push(t as Text);
    const full = nodes.map((t) => t.data).join('');
    const x = (g: number) => {
      let o = g, t = nodes[0];
      for (const node of nodes) { t = node; if (o < node.data.length) break; o -= node.data.length; }
      const r = document.createRange(); r.setStart(t, o); r.setEnd(t, o + 1);
      return r.getBoundingClientRect().left;
    };
    const ref = full.indexOf('0123456789');
    const pitch = (x(ref + 9) - x(ref)) / 9;
    const out: number[] = [];
    let from = ref + 10;
    for (let i = 0; i < n; i++) {
      const a = full.indexOf(`[${i}:A`, from);
      const close = full.indexOf(']', a);
      from = close;
      out.push(Math.round(((x(close) - x(a + `[${i}:`.length)) / pitch - 1) * 100) / 100);
    }
    return out;
  }, cases.length);
  const off = cases.map(([name, , want], i) => ({ name, want, got: got[i] })).filter((r) => Math.abs(r.got - r.want) > 0.06);
  expect(off).toEqual([]);
});

test('Scrollback fits a full row in the terminal\'s own columns, even where they are tighter than the font', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  const term = page.locator('.term');
  await expect(term).toContainText('Claude stand-in ready');

  // On a phone xterm can fit one column more than the font's own width allows (it lets the last
  // cell overflow by a fraction of a pixel): such a pane, one column wider than the width holds.
  const cols = await term.evaluate((el) => {
    const s = getComputedStyle(el);
    const room = el.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight);
    const ctx = new OffscreenCanvas(1, 1).getContext('2d')!;
    ctx.font = `12px ${getComputedStyle(el.querySelector('.xterm-rows')!).fontFamily}`;
    return Math.floor(room / ctx.measureText('W').width) + 1;
  });
  await page.route('**/api/sessions/*/scrollback', (r) =>
    r.fulfill({ json: { text: `${'x'.repeat(cols)}\n${'─'.repeat(cols)}`, cols } }));

  await page.getByRole('button', { name: 'Scrollback' }).click();
  const text = page.locator('main pre.prose');
  await expect(text).toContainText('x'.repeat(cols));
  const rows = (el: Element) => {
    const lh = parseFloat(getComputedStyle(el).lineHeight);
    const r = document.createRange();
    r.selectNodeContents(el);
    return Math.round(r.getBoundingClientRect().height / lh);
  };
  await expect.poll(() => text.evaluate(rows)).toBe(2);
  // With room to spare: a full row is never flush against the edge, where layout's rounding wraps it.
  const spare = await text.evaluate((el) => {
    const s = getComputedStyle(el);
    const room = el.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight);
    const r = document.createRange();
    r.selectNodeContents(el.querySelector('span') ?? el);
    return room - r.getBoundingClientRect().width;
  });
  expect(spare).toBeGreaterThanOrEqual(1 / await page.evaluate(() => devicePixelRatio) - 0.02);
});

// An emoji is wider than a cell: it must have the cells to be drawn in, or it paints over what
// follows it (issue 30: the ] after ❤️ was hidden on the Phone).
test('no emoji paints over the character after it, in Scrollback or in the terminal', async ({ page }) => {
  const line = '[✅ 👨‍👩‍👧 🇯🇵 が 👍🏽 ❤️]';
  const emoji = ['✅', '👨‍👩‍👧', '🇯🇵', '👍🏽', '❤️'];
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  const term = page.locator('.term');
  await expect(term).toContainText('Claude stand-in ready');

  // The terminal: each emoji's box is as wide as the glyph drawn in it.
  await page.getByRole('textbox', { name: 'Message Claude' }).fill(line);
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(term).toContainText(`got ${line.slice(0, 2)}`);
  await page.evaluate(() => document.fonts.ready);
  const inTerminal = await term.evaluate((el, emoji) => {
    const rows = el.querySelector('.xterm-rows')!;
    const ctx = new OffscreenCanvas(1, 1).getContext('2d')!;
    const cs = getComputedStyle(rows);
    ctx.font = `${cs.fontSize} ${cs.fontFamily}`;
    return emoji.map((g) => {
      const span = [...rows.querySelectorAll('span')].find((x) => x.textContent === g);
      return { g, glyph: ctx.measureText(g).width, room: span ? span.getBoundingClientRect().width : 0 };
    });
  }, emoji);
  expect(inTerminal.filter((r) => r.room < r.glyph - 1.5)).toEqual([]);

  // Scrollback: the next character starts where the glyph ends, or later.
  await page.route('**/api/sessions/*/scrollback', (r) => r.fulfill({ json: { text: line, cols: 48 } }));
  await page.getByRole('button', { name: 'Scrollback' }).click();
  const text = page.locator('main pre.prose');
  await expect(text).toContainText(']');
  await page.evaluate(() => document.fonts.ready);
  const overlaps = () => text.evaluate((root, emoji) => {
    const nodes: Text[] = [];
    const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let t = w.nextNode(); t; t = w.nextNode()) nodes.push(t as Text);
    const full = nodes.map((t) => t.data).join('');
    const left = (i: number) => {
      let o = i, t = nodes[0];
      for (const n of nodes) { t = n; if (o < n.data.length) break; o -= n.data.length; }
      const r = document.createRange(); r.setStart(t, o); r.setEnd(t, o + 1);
      return r.getBoundingClientRect().left;
    };
    const ctx = new OffscreenCanvas(1, 1).getContext('2d')!;
    const cs = getComputedStyle(root);
    ctx.font = `${cs.fontSize} ${cs.fontFamily}`;
    return emoji.map((g) => {
      const at = full.indexOf(g);
      return { g, glyph: ctx.measureText(g).width, room: left(at + g.length) - left(at) };
    }).filter((r) => r.room < r.glyph - 1.5);
  }, emoji);
  await expect.poll(overlaps).toEqual([]);
});

// ---- the Sessions board, fed by Claude Code hooks ---------------------------------------------

const BIN = resolve(import.meta.dirname, '../../bin/console');
const HOOKS = resolve(import.meta.dirname, '../../internal/sessions/testdata/hooks');

/** A recorded event, for session `id` in Project `project`. Paths are resolved, as Claude Code reports them. */
function event(id: string, file: string, project = 'app') {
  const home = realpathSync(c.home);
  return readFileSync(join(HOOKS, file), 'utf8')
    .replaceAll('{{home}}/dev/projects/alpha', join(home, 'dev/projects', project))
    .replaceAll('{{home}}', home)
    .replaceAll('5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c', id);
}

/** The environment of a hook that reports to this test's Console, never the owner's. */
const hookEnv = () => ({ ...process.env, CONSOLE_HOOK_SOCKET: join(dirname(c.config), 'console.sock') });

/** Runs `console hook` as Claude Code would, with a recorded event. */
function hook(id: string, file: string, project = 'app') {
  const out = execFileSync(BIN, ['hook'], { input: event(id, file, project), env: hookEnv() });
  expect(out.toString()).toBe('');
}

/**
 * Starts `console hook --wait` as Claude Code does at a permission prompt in a terminal. `out` is what
 * it prints, once it exits.
 */
function waitHook(id: string, input = event(id, '04-permission.json')) {
  const proc = spawn(BIN, ['hook', '--wait'], { env: { ...hookEnv(), CLAUDE_CODE_SESSION_ATTENDED: '1' }, stdio: ['pipe', 'pipe', 'ignore'] });
  waiting.push(proc);
  let text = '';
  proc.stdout!.on('data', (b: Buffer) => { text += b.toString(); });
  const out = new Promise<string>((done) => proc.on('close', () => done(text)));
  proc.stdin!.end(input);
  return { proc, out };
}

test('the Sessions board groups every session by status, Needs you first', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Sessions').click();
  await expect(page.getByRole('heading', { name: 'No Claude sessions' })).toBeVisible();

  // Two sessions started outside the Console (as in Ghostty): one working, one asking permission.
  hook('11111111-1111-4111-8111-111111111111', '03-pretool.json');
  hook('22222222-2222-4222-8222-222222222222', '02-prompt.json');
  hook('22222222-2222-4222-8222-222222222222', '04-permission.json');
  const heads = page.locator('main .section-head h2');
  await expect(heads).toHaveText(['Needs you', 'Working']);
  const needs = page.locator('main .section', { hasText: 'Needs you' }).locator('.row');
  await expect(needs).toContainText('app');
  await expect(needs).toContainText('Needs you · Manual');
  // Its title says when it started, so two rows of one Project differ.
  await expect(needs.locator('.row-title')).toHaveText(/^app · \d{1,2}[:.]\d{2}(\s[AP]M)?$/);
  await expect(needs).toContainText('Asks to use Bash: Create empty file made-by-claude.txt');
  // A session the Console did not start opens nothing.
  await expect(needs.getByRole('button')).toHaveCount(0);
  // The tab counts it; the Project's row says so.
  await expect(tab(page, 'Sessions')).toHaveAccessibleName("Sessions 1 needs you");
  await tab(page, 'Projects').click();
  await expect(page.locator('main .row', { hasText: 'app' }).locator('.row-meta')).toHaveText('Needs you · 2 sessions');

  // Its next events move it: Done with Claude's last line, then Ended under the rest.
  hook('22222222-2222-4222-8222-222222222222', '07-stop.json');
  await tab(page, 'Sessions').click();
  await expect(heads).toHaveText(['Working', 'Done']);
  await expect(page.locator('main .section', { hasText: 'Done' }).locator('.row')).toContainText('Done. Created made-by-claude.txt.');
  await expect(tab(page, 'Sessions')).toHaveAccessibleName('Sessions');
  hook('22222222-2222-4222-8222-222222222222', '09-end.json');
  await expect(heads).toHaveText(['Working', 'Ended']);

  // A session started here shows too, and opens its Terminal screen.
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await tab(page, 'Sessions').click();
  await expect(heads).toHaveText(['Working', 'Done', 'Ended']);
  await page.locator('main .section', { hasText: 'Done' }).getByRole('button', { name: /^app/ }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
});

// ---- Allow or Deny a waiting command from the board -------------------------------------------

const ASKING = '33333333-3333-4333-8333-333333333333';
const GONE = 'That prompt was already answered or timed out.';
const IN_TERMINAL = 'Answer in the terminal on the Host.';
const section = (page: Page, title: string) => page.locator('main .section', { has: page.getByRole('heading', { name: title, exact: true }) });

/** The Sessions board with one session, started outside the Console, working. */
async function board(page: Page) {
  await page.goto(c.url);
  await tab(page, 'Sessions').click();
  hook(ASKING, '02-prompt.json');
  await expect(section(page, 'Working').locator('.row')).toHaveCount(1);
}

test('Deny answers a waiting session from the board', async ({ page }) => {
  await board(page);
  const asked = waitHook(ASKING);
  const row = section(page, 'Needs you').locator('.row');
  await expect(row).toContainText('Asks to run in ~/dev/projects/app:');
  await expect(row.locator('pre')).toHaveText('touch made-by-claude.txt');
  // Right-to-left letters cannot reorder what the owner reads before approving.
  await expect(row.locator('pre')).toHaveCSS('direction', 'ltr');
  await expect(row.locator('pre')).toHaveCSS('unicode-bidi', 'bidi-override');
  // Claude's description is not shown in the command's place, and the buttons are the answer.
  await expect(row).not.toContainText('Create empty file');
  await expect(row).not.toContainText(IN_TERMINAL);
  await expect(row.getByRole('button', { name: /^Allow / })).toBeVisible();

  await row.getByRole('button', { name: /^Deny / }).click();
  expect(await asked.out).toContain('"deny"');
  const working = section(page, 'Working').locator('.row');
  await expect(working).toContainText('Sent Deny from the Console');
  await expect(working.getByRole('button')).toHaveCount(0);
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('Allow asks first', async ({ page }) => {
  await board(page);
  const asked = waitHook(ASKING);
  const row = section(page, 'Needs you').locator('.row');
  const sheet = page.getByRole('dialog', { name: 'Allow this command?' });
  await row.getByRole('button', { name: /^Allow / }).click();
  await expect(sheet).toContainText('Asks to run in ~/dev/projects/app:');
  await expect(sheet.locator('pre')).toHaveText('touch made-by-claude.txt');
  await expect(sheet.locator('pre')).toHaveCSS('unicode-bidi', 'bidi-override');

  // Closing it answers nothing.
  await sheet.getByRole('button', { name: 'Close' }).click();
  await expect(sheet).toBeHidden();
  await expect(row.locator('pre')).toBeVisible();
  expect(asked.proc.exitCode).toBeNull();

  await row.getByRole('button', { name: /^Allow / }).click();
  await sheet.getByRole('button', { name: 'Allow', exact: true }).click();
  expect(await asked.out).toContain('"allow"');
  await expect(sheet).toBeHidden();
  await expect(section(page, 'Working').locator('.row')).toContainText('Sent Allow from the Console');
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('the sheet never allows a different prompt', async ({ page }) => {
  await board(page);
  const first = waitHook(ASKING);
  await section(page, 'Needs you').locator('.row').getByRole('button', { name: /^Allow / }).click();
  const sheet = page.getByRole('dialog', { name: 'Allow this command?' });
  const allow = sheet.getByRole('button', { name: 'Allow', exact: true });
  await expect(allow).toBeEnabled();

  hook(ASKING, '07-stop.json');
  expect(await first.out).toBe('');
  // The same command again: only the prompt's id tells the two apart.
  const second = waitHook(ASKING);
  await expect(section(page, 'Needs you').locator('.row pre')).toHaveText('touch made-by-claude.txt');

  await expect(sheet.getByRole('alert')).toHaveText(GONE);
  await expect(allow).toBeDisabled();
  // It still shows the command it was opened for.
  await expect(sheet.locator('pre')).toHaveText('touch made-by-claude.txt');
  expect(second.proc.exitCode).toBeNull();
});

test('an answer to a prompt that is gone says why under the row, after the buttons are gone', async ({ page }) => {
  await board(page);
  const asked = waitHook(ASKING);
  // The answer is held on its way, while the prompt is dropped.
  let send = () => {};
  const held = new Promise<void>((ok) => { send = ok; });
  await page.route('**/api/sessions/answer', async (route) => { await held; await route.continue(); });
  await section(page, 'Needs you').locator('.row').getByRole('button', { name: /^Deny / }).click();
  // While it is on its way, neither button can be pressed again.
  const row = section(page, 'Needs you').locator('.row');
  await expect(row.getByRole('button', { name: /^Denying / })).toBeDisabled();
  await expect(row.getByRole('button', { name: /^Allow / })).toBeDisabled();
  hook(ASKING, '07-stop.json');
  expect(await asked.out).toBe('');
  const done = section(page, 'Done').locator('.row');
  await expect(done).toHaveCount(1);
  send();
  await expect(done.getByRole('alert')).toHaveText(GONE);
  await expect(done.locator('pre')).toHaveCount(0);
});

test('a command too long to show has no buttons', async ({ page }) => {
  await board(page);
  const ev = JSON.parse(event(ASKING, '04-permission.json'));
  ev.tool_input.command = 'x'.repeat(601);
  const asked = waitHook(ASKING, JSON.stringify(ev));
  // Not held: the hook ends at once, with no decision.
  expect(await asked.out).toBe('');
  const row = section(page, 'Needs you').locator('.row');
  await expect(row).toContainText(IN_TERMINAL);
  await expect(row.getByRole('button')).toHaveCount(0);
  await expect(row.locator('pre')).toHaveCount(0);
});

// ---- past sessions and Resume --------------------------------------------------------------------

/** Writes a synthetic transcript (shaped like claude 2.1.339's) of a past session that ran in cwd. */
function past(cwd: string, id: string, prompt: string, at: Date) {
  const dir = join(c.home, '.claude/projects', cwd.replace(/[^A-Za-z0-9]/g, '-'));
  mkdirSync(dir, { recursive: true });
  const ts = at.toISOString();
  const lines = [
    { type: 'mode', sessionId: id },
    { type: 'attachment', cwd, sessionId: id, timestamp: ts },
    { type: 'user', cwd, sessionId: id, timestamp: ts, message: { role: 'user', content: '<command-name>/clear</command-name>' } },
    { type: 'user', cwd, sessionId: id, timestamp: ts, message: { role: 'user', content: prompt } },
  ];
  const f = join(dir, `${id}.jsonl`);
  writeFileSync(f, lines.map((l) => JSON.stringify(l)).join('\n') + '\n');
  utimesSync(f, at, at);
}

test('a Project lists its past sessions, newest first, and Resume opens one', async ({ page }) => {
  const app = realpathSync(join(c.home, 'dev/projects/app'));
  const now = Date.now();
  for (let i = 1; i <= 12; i++) {
    past(app, `${String(i).padStart(8, '0')}-0000-4000-8000-000000000000`, `task ${i}`, new Date(now - (13 - i) * 60_000));
  }
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();

  const section = page.locator('main .section', { has: page.getByRole('heading', { name: 'Past sessions' }) });
  const rows = section.locator('.row');
  await expect(rows).toHaveCount(10);
  await expect(rows.first().locator('.row-title')).toHaveText('task 12');
  await expect(rows.first().locator('.row-meta')).toHaveText(/^Today, \d{1,2}[:.]\d{2}(\s[AP]M)?$/);
  await section.getByRole('button', { name: 'Show all (12)' }).click();
  await expect(rows).toHaveCount(12);
  await expect(rows.last().locator('.row-title')).toHaveText('task 1');
  // Focus moves to the first row Show all showed, not to the page.
  await expect(rows.nth(10).getByRole('button', { name: 'Resume task 2' })).toBeFocused();

  // Resume: the Terminal screen of the same session; back on the Project it runs, and is past no more.
  await rows.first().getByRole('button', { name: 'Resume task 12' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(page.locator('main .section', { hasText: 'Claude sessions' }).locator('.row')).toHaveCount(1);
  await expect(rows).toHaveCount(10);
  await expect(rows.first().locator('.row-title')).toHaveText('task 11');
  await expect(section.getByRole('button', { name: 'Show all (11)' })).toBeVisible();
});

test('a session that ended while open can be resumed from the screen that says so', async ({ page }) => {
  const app = realpathSync(join(c.home, 'dev/projects/app'));
  const id = 'abcdef02-0000-4000-8000-000000000000';
  past(app, id, 'hello', new Date());
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.locator('main .row', { hasText: 'hello' }).getByRole('button', { name: 'Resume hello' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await page.getByRole('textbox', { name: 'Claude session in app' }).pressSequentially('/exit');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toBeVisible();

  // Its transcript gone: Resume says why, under the button, and the screen stays.
  const resume = page.getByRole('button', { name: 'Resume this session' });
  rmSync(join(c.home, '.claude/projects'), { recursive: true });
  await resume.click();
  await expect(page.locator('.empty').getByRole('alert')).toContainText('No transcript of this session is left');
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toBeVisible();

  // The transcript back: Resume opens the same conversation on its Terminal screen.
  past(app, id, 'hello', new Date());
  await resume.click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toHaveCount(0);
});

test('an Ended session on the board has Resume; one that cannot resume says why', async ({ page }) => {
  const app = realpathSync(join(c.home, 'dev/projects/app'));
  const id = 'abcdef01-0000-4000-8000-000000000000';
  past(app, id, 'hello', new Date());
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.locator('main .row', { hasText: 'hello' }).getByRole('button', { name: 'Resume hello' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  await page.getByRole('textbox', { name: 'Claude session in app' }).pressSequentially('/exit');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'This session has ended' })).toBeVisible();

  await tab(page, 'Sessions').click();
  const ended = page.locator('main .section', { hasText: 'Ended' }).locator('.row');
  await expect(ended).toHaveCount(1);
  await expect(ended.getByRole('button', { name: /^End / })).toHaveCount(0);

  // Its transcript gone: Resume fails with the reason, under the row; the row stays.
  rmSync(join(c.home, '.claude/projects'), { recursive: true });
  await ended.getByRole('button', { name: /^Resume app/ }).click();
  await expect(ended.getByRole('alert')).toContainText('No transcript of this session is left');
  await expect(ended).toHaveCount(1);

  // Back: Resume opens it again.
  past(app, id, 'hello', new Date());
  await ended.getByRole('button', { name: /^Resume app/ }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
});
