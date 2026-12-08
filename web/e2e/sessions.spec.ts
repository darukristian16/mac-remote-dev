import { test, expect, type Page } from '@playwright/test';
import { chmodSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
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
  try { execFileSync(join(c.fakes, 'tmux'), ['kill-server'], { stdio: 'ignore' }); } catch { /* none left */ }
  await c.stop(); cleanup(c);
});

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
  await page.getByRole('button', { name: 'Back' }).click();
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

// ---- the Sessions board, fed by Claude Code hooks ---------------------------------------------

const BIN = resolve(import.meta.dirname, '../../bin/console');
const HOOKS = resolve(import.meta.dirname, '../../internal/sessions/testdata/hooks');

/** Runs `console hook` as Claude Code would, with a recorded event for session `id` in Project `project`. */
function hook(id: string, file: string, project = 'app') {
  const ev = readFileSync(join(HOOKS, file), 'utf8')
    .replaceAll('{{home}}/dev/projects/alpha', join(c.home, 'dev/projects', project))
    .replaceAll('{{home}}', c.home)
    .replaceAll('5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c', id);
  const out = execFileSync(BIN, ['hook'], { input: ev, env: { ...process.env, CONSOLE_HOOK_SOCKET: join(dirname(c.config), 'console.sock') } });
  expect(out.toString()).toBe('');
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
