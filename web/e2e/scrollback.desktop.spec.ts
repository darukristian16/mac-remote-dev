import { test, expect, type Page } from '@playwright/test';
import { chmodSync, existsSync, mkdirSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

// On a computer, with a mouse and the page's own scrollbar (the desktop project; the phone has none).
const TMUX = ['/opt/homebrew/bin/tmux', '/usr/local/bin/tmux', '/usr/bin/tmux'].find((p) => existsSync(p));
test.skip(!TMUX, 'tmux is not installed');

let c: RunningConsole;
test.beforeEach(async () => {
  c = await startConsole();
  const sock = `ce2e${process.pid}${Date.now() % 1e6}`;
  rmSync(join(c.fakes, 'tmux')); rmSync(join(c.fakes, 'claude'));
  writeFileSync(join(c.fakes, 'tmux'), `#!/bin/sh\nexec ${TMUX} -L ${sock} -f /dev/null "$@"\n`);
  writeFileSync(join(c.fakes, 'claude'), `#!/bin/sh\necho "Claude stand-in ready"\nwhile IFS= read -r line; do :; done\n`);
  chmodSync(join(c.fakes, 'tmux'), 0o755); chmodSync(join(c.fakes, 'claude'), 0o755);
  mkdirSync(join(c.home, 'dev/projects/app/.git'), { recursive: true });
  test.info().annotations.push({ type: 'tmux socket', description: sock });
});
test.afterEach(async () => {
  const sock = test.info().annotations.find((a) => a.type === 'tmux socket')?.description;
  await c.stop();
  if (sock) { try { (await import('node:child_process')).execFileSync(TMUX!, ['-L', sock, 'kill-server']); } catch { /* none running */ } }
  // tmux can leave a killed server's socket file behind, where -L puts it.
  if (sock) rmSync(join(realpathSync(process.env.TMUX_TMPDIR || '/tmp'), `tmux-${process.getuid!()}`, sock), { force: true });
  cleanup(c);
});

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });

// Scrollback opens at the newest line and goes there again when the text is evened to the terminal's
// cells (after the fonts load). Someone who has moved since must be left where they are: on a
// computer that is a drag of the page's scrollbar, which fires no wheel, touch or key event.
test('Scrollback stays where a drag of the scrollbar left it, however late the fonts load', async ({ page }) => {
  await page.route('**/*.woff2', async (r) => { await new Promise((ok) => setTimeout(ok, 2500)); await r.continue(); });
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await page.getByRole('button', { name: 'New session' }).click();
  await page.getByRole('dialog', { name: 'New Claude session' }).getByRole('button', { name: 'Start' }).click();
  await expect(page.locator('.term')).toContainText('Claude stand-in ready');
  const text = Array.from({ length: 400 }, (_, i) => `line ${i} ✅ some text to scroll through ❯ ⏺`).join('\n');
  await page.route('**/api/sessions/*/scrollback', (r) => r.fulfill({ json: { text, cols: 80 } }));
  await page.getByRole('button', { name: 'Scrollback' }).click();
  await expect(page.locator('main pre.prose')).toContainText('line 399');
  const y = () => page.evaluate(() => Math.round(scrollY));
  const max = await page.evaluate(() => document.documentElement.scrollHeight - innerHeight);
  expect(await y()).toBeGreaterThan(max - 5); // opened at the newest line

  // Drag the scrollbar's thumb up while the fonts are still loading.
  const { w, h } = await page.evaluate(() => ({ w: innerWidth, h: innerHeight }));
  expect(await page.evaluate(() => innerWidth - document.documentElement.clientWidth)).toBeGreaterThan(0); // a scrollbar to drag
  await page.mouse.move(w - 6, h - 80);
  await page.mouse.down();
  for (let i = 1; i <= 12; i++) await page.mouse.move(w - 6, h - 80 - i * 25);
  await page.mouse.up();
  const dragged = await y();
  expect(dragged).toBeLessThan(max - 300);

  await page.waitForTimeout(4000); // the fonts arrive, the text is evened
  await expect(page.locator('main pre.prose span[style*="letter-spacing"]').first()).toBeAttached();
  expect(Math.abs((await y()) - dragged)).toBeLessThan(20);
});
