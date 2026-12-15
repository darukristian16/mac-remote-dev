import { test, expect, type Page } from '@playwright/test';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

// Quick commands end to end: the real tmux on a socket of this test's own, and zsh without rc files
// as the owner's shell, so what a command prints and exits with is what the page shows.
const TMUX = ['/opt/homebrew/bin/tmux', '/usr/local/bin/tmux', '/usr/bin/tmux'].find((p) => existsSync(p));
test.skip(!TMUX, 'tmux is not installed');

let c: RunningConsole;
let sock: string;
let shellDir: string;
test.beforeEach(async () => {
  shellDir = mkdtempSync(join(tmpdir(), 'console-shell-'));
  writeFileSync(join(shellDir, 'zsh'), '#!/bin/sh\nexec /bin/zsh -f "$@"\n');
  chmodSync(join(shellDir, 'zsh'), 0o755);
  c = await startConsole({ SHELL: join(shellDir, 'zsh') });
  sock = `cq2e${process.pid}${Date.now() % 1e6}`;
  rmSync(join(c.fakes, 'tmux'));
  writeFileSync(join(c.fakes, 'tmux'), `#!/bin/sh\nexec ${TMUX} -L ${sock} -f /dev/null "$@"\n`);
  chmodSync(join(c.fakes, 'tmux'), 0o755);
  mkdirSync(join(c.home, 'dev/projects/app/.git'), { recursive: true });
});
test.afterEach(async () => {
  await c.stop();
  try { execFileSync(join(c.fakes, 'tmux'), ['kill-server'], { stdio: 'ignore' }); } catch { /* none left */ }
  cleanup(c);
  rmSync(shellDir, { recursive: true, force: true });
  rmSync(join(realpathSync(process.env.TMUX_TMPDIR || '/tmp'), `tmux-${process.getuid!()}`, sock), { force: true });
});

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const sheet = (page: Page) => page.getByRole('dialog');

async function openProject(page: Page) {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: /^app/ }).click();
  await expect(title(page)).toHaveText('app');
}

/** Saves a Quick command through the editor sheet. */
async function add(page: Page, name: string, command: string, ask = false) {
  await page.getByRole('button', { name: 'Add a Quick command' }).click();
  await sheet(page).getByLabel('Name').fill(name);
  await sheet(page).getByLabel('Command').fill(command);
  if (ask) await sheet(page).getByRole('button', { name: 'Ask first' }).click();
  await sheet(page).getByRole('button', { name: 'Save' }).click();
  await expect(sheet(page)).toBeHidden();
  await expect(page.getByRole('button', { name: new RegExp(`^${name}`) })).toBeVisible();
}

const tmuxSessions = () => {
  try { return execFileSync(join(c.fakes, 'tmux'), ['list-sessions', '-F', '#{session_name}'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim(); } catch { return ''; }
};

test('save a Quick command, run it, read its output and how it ended, and run it again', async ({ page }) => {
  await openProject(page);
  await expect(page.getByText('Save a command you run often')).toBeVisible();
  await add(page, 'Say hello', 'echo hello world; echo second line');

  await page.getByRole('button', { name: /^Say hello/ }).click();
  await expect(title(page)).toHaveText('Say hello');
  await expect(page.locator('main .cmd')).toHaveText('echo hello world; echo second line');
  const output = page.getByRole('log', { name: 'Output' });
  await expect(output).toContainText('hello world');
  await expect(output).toContainText('second line');
  await expect(page.locator('.pill')).toContainText('Done');
  await expect(page.getByRole('button', { name: 'Run again' })).toBeVisible();

  await page.getByRole('button', { name: 'Run again' }).click();
  await expect.poll(async () => (await (await page.request.get(c.url + '/api/runs')).json()).runs.length).toBe(2);
  await expect(page.locator('.pill')).toContainText('Done');

  // Back goes to the first run, then to the Project, whose recent runs say how each ended.
  await page.goBack();
  await expect(title(page)).toHaveText('Say hello');
  await page.goBack();
  await expect(title(page)).toHaveText('app');
  const recent = page.locator('section', { has: page.getByRole('heading', { name: 'Recent runs' }) });
  await expect(recent.locator('.row')).toHaveCount(2);
  await expect(recent.locator('.row').first()).toContainText('Done');
});

test('the exit code decides the words', async ({ page }) => {
  await openProject(page);
  await add(page, 'Break', 'echo about to fail; exit 3');
  await page.getByRole('button', { name: /^Break/ }).click();
  await expect(page.locator('.pill')).toContainText('Failed · exit 3');
  await expect(page.locator('.pill svg.status-failed')).toBeVisible();
  await expect(page.getByRole('log', { name: 'Output' })).toContainText('about to fail');
});

test('output arrives while the command runs, and Stop ends it', async ({ page }) => {
  await openProject(page);
  await add(page, 'Ticker', 'echo started; sleep 60');
  await page.getByRole('button', { name: /^Ticker/ }).click();
  await expect(page.locator('.pill')).toContainText('Running');
  await expect(page.getByRole('log', { name: 'Output' })).toContainText('started');
  // Running again is not offered, and the Project's button leads to the run.
  await expect(page.getByRole('button', { name: 'Run again' })).toBeHidden();

  await page.getByRole('button', { name: 'Stop' }).click();
  await expect(sheet(page).getByRole('heading', { name: 'Stop this run?' })).toBeVisible();
  await sheet(page).getByRole('button', { name: 'Stop', exact: true }).click();
  await expect(page.locator('.pill')).toContainText('Stopped');
  await expect.poll(tmuxSessions).not.toContain('cq-');
});

test('a command that asks first shows what it will run, and cancelling runs nothing', async ({ page }) => {
  await openProject(page);
  await add(page, 'Deploy', 'echo deployed', true);
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(sheet(page).getByRole('heading', { name: /Run “Deploy”\?/ })).toBeVisible();
  await expect(sheet(page).locator('.cmd')).toHaveText('echo deployed');

  // Cancelling is closing the sheet (Android Back).
  await page.goBack();
  await expect(sheet(page)).toBeHidden();
  await expect(title(page)).toHaveText('app');
  await page.waitForTimeout(500);
  expect(tmuxSessions()).toBe('');
  await expect(page.getByRole('heading', { name: 'Recent runs' })).toBeHidden();

  await page.getByRole('button', { name: /^Deploy/ }).click();
  await sheet(page).getByRole('button', { name: /^Run Deploy/ }).click();
  await expect(title(page)).toHaveText('Deploy');
  await expect(page.getByRole('log', { name: 'Output' })).toContainText('deployed');
});

test('a Quick command is edited, and deleted with Undo', async ({ page }) => {
  await openProject(page);
  await add(page, 'Tests', 'make test');
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByRole('button', { name: /^Tests/ }).click();
  await expect(sheet(page).getByRole('heading', { name: 'Edit Quick command' })).toBeVisible();
  await sheet(page).getByLabel('Name').fill('All tests');
  await sheet(page).getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('button', { name: /^All tests/ })).toBeVisible();

  await page.getByRole('button', { name: /^All tests/ }).click();
  await sheet(page).getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('button', { name: /^All tests/ })).toBeHidden();
  await page.getByRole('status').getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByRole('button', { name: /^All tests/ })).toBeVisible();
});

test('a refused Quick command says why', async ({ page }) => {
  await openProject(page);
  await add(page, 'Tests', 'make test');
  await page.getByRole('button', { name: 'Add a Quick command' }).click();
  await sheet(page).getByLabel('Name').fill('tests');
  await sheet(page).getByLabel('Command').fill('x');
  await sheet(page).getByRole('button', { name: 'Save' }).click();
  await expect(sheet(page).getByRole('alert')).toContainText('already has a Quick command called');
});

test('a notification about a run opens it, under its Project', async ({ page }) => {
  await openProject(page);
  await add(page, 'Hello', 'echo hi');
  await page.getByRole('button', { name: /^Hello/ }).click();
  await expect(page.locator('.pill')).toContainText('Done');
  const id = (await (await page.request.get(c.url + '/api/runs')).json()).runs[0].id as string;
  await page.goto(`${c.url}/?open=run:${id}`);
  await expect(title(page)).toHaveText('Hello');
  await page.goBack();
  await expect(title(page)).toHaveText('app');
});

test('a run that ends is a card on Home with its last line and See output, and one of Recent Quick commands', async ({ page }) => {
  await openProject(page);
  await add(page, 'Run tests', 'echo 41 passed, 1 failed; exit 1');
  await page.getByRole('button', { name: /^Run tests/ }).click();
  await expect(page.locator('.pill')).toContainText('Failed');
  await tab(page, 'Home').click();
  const card = page.locator('article.alert', { hasText: 'Run tests failed' });
  await expect(card).toContainText('app · Failed · exit 1 · 41 passed, 1 failed');
  await expect(tab(page, 'Home')).toContainText('1 needs you');
  await expect(page.locator('section', { has: page.getByRole('heading', { name: 'Recent Quick commands' }) }).locator('.row-title')).toHaveText(['Run tests']);
  await card.getByRole('button', { name: 'See output' }).click();
  await expect(title(page)).toHaveText('Run tests');
  await expect(page.getByRole('log', { name: 'Output' })).toContainText('41 passed, 1 failed');
});
