import { test, expect, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync, appendFileSync } from 'node:fs';
import { join } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

let c: RunningConsole;
test.beforeEach(async () => {
  c = await startConsole();
  writeFileSync(join(c.fakes, 'events.stream'), '');
  docker(shop());
});
test.afterEach(async () => { await c.stop(); cleanup(c); });

const id = (ch: string) => ch.repeat(64);
type Box = { id: string; name: string; project?: string; status: string; health?: string; exit?: number; port?: string };

const shop = (): Box[] => [
  { id: id('a'), name: 'api', project: 'shop', status: 'running', health: 'healthy', port: '8000' },
  { id: id('b'), name: 'search', project: 'shop', status: 'running', health: 'unhealthy' },
  { id: id('c'), name: 'worker', project: 'shop', status: 'restarting', exit: 1 },
  { id: id('d'), name: 'migrate', project: 'shop', status: 'exited' },
  { id: id('e'), name: 'loner', status: 'running' },
];

/** Scripts the fake `docker` to hold these containers; `first` rules win. */
function docker(boxes: Box[], first: object[] = []) {
  writeFileSync(join(c.fakes, 'docker.script.json'), JSON.stringify([
    ...first,
    { args: ['ps'], stdout: boxes.map((b) => b.id).join('\n') + '\n' },
    { args: ['inspect'], stdout: inspectOf(boxes) },
    { args: ['events'], follow: 'events.stream' },
  ]));
}

/** What `docker inspect` says of these containers. */
function inspectOf(boxes: Box[]): string {
  return JSON.stringify(boxes.map((b) => ({
    Id: b.id, Name: `/${b.name}`, RestartCount: b.status === 'restarting' ? 3 : 0,
    State: { Status: b.status, ExitCode: b.exit ?? 0, StartedAt: new Date(Date.now() - 3 * 86_400_000).toISOString(),
      FinishedAt: '2026-01-02T04:00:00Z', ...(b.health && { Health: { Status: b.health } }) },
    Config: { Labels: b.project ? { 'com.docker.compose.project': b.project, 'com.docker.compose.service': b.name } : {} },
    NetworkSettings: { Ports: b.port ? { '8000/tcp': [{ HostPort: b.port }] } : {} },
  })));
}

const emit = (action: string, container: string) =>
  appendFileSync(join(c.fakes, 'events.stream'), JSON.stringify({ Action: action, Actor: { ID: container, Attributes: {} } }) + '\n');

/** The docker commands that change something. */
const ran = () => readFileSync(join(c.fakes, 'docker.calls.jsonl'), 'utf8').trim().split('\n')
  .map((l) => (JSON.parse(l) as { args: string[] }).args).filter((a) => ['start', 'stop', 'restart'].includes(a[0]));

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const row = (page: Page, name: string) => page.locator('main .row', { has: page.locator('.row-title', { hasText: new RegExp(`^${name}$`) }) });
const openServices = async (page: Page) => { await page.goto(c.url); await tab(page, 'Services').click(); };

test('containers are grouped by Compose project, each with its status in words, and change on their own', async ({ page }) => {
  await openServices(page);
  await expect(page.getByRole('heading', { level: 2 })).toHaveText(['shop · Compose', 'Other']);
  await expect(row(page, 'api')).toContainText('Running · up 3 d · :8000');
  await expect(row(page, 'search')).toContainText('Unhealthy');
  await expect(row(page, 'worker')).toContainText('Crashed · exit 1 · restarting');
  await expect(row(page, 'migrate')).toContainText(/Stopped · \d+ d ago/);
  await expect(page.locator('.appbar .pill')).toHaveText('1 crashed');

  docker(shop().map((b) => b.name === 'api' ? { ...b, status: 'exited', health: undefined } : b));
  emit('stop', id('a'));
  emit('die', id('a'));
  await expect(row(page, 'api')).toContainText('Stopped');
});

test('stop offers Undo, a crashed one restarts from its row, and Restart all leaves stopped ones', async ({ page }) => {
  await openServices(page);
  await page.getByRole('button', { name: 'Restart worker' }).click();
  await expect(page.getByRole('status')).toContainText('worker restarted');

  await page.getByRole('button', { name: 'Restart all in shop' }).click();
  await expect(page.getByRole('status')).toContainText('Restarted 3 containers in shop');

  await row(page, 'api').getByRole('button').first().click();
  await expect(title(page)).toHaveText('api');
  await page.getByRole('button', { name: 'Stop' }).click();
  await expect(page.getByRole('status')).toContainText('api stopped');
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByRole('status')).toContainText('api started');
  expect(ran()).toEqual([['restart', id('c')], ['restart', id('a'), id('b'), id('c')], ['stop', id('a')], ['start', id('a')]]);
});

test('a failed action shows Docker\'s reason where it was asked', async ({ page }) => {
  docker(shop(), [{ args: ['restart'], stderr: 'Error response from daemon: port is already allocated\n', exit: 1 }]);
  await openServices(page);
  await page.getByRole('button', { name: 'Restart worker' }).click();
  await expect(row(page, 'worker').getByRole('alert')).toContainText('port is already allocated');
});

test('the reason stays when the failed action changed the container\'s status', async ({ page }) => {
  // The restart takes it down and cannot bring it back.
  const after = shop().map((b) => b.name === 'search' ? { ...b, status: 'exited', health: undefined, exit: 137 } : b);
  docker(shop(), [
    { args: ['restart'], stderr: 'Error response from daemon: port is already allocated\n', exit: 1, creates: 'down' },
    { args: ['inspect'], requires: 'down', stdout: inspectOf(after) },
  ]);
  await openServices(page);
  await row(page, 'search').getByRole('button').first().click();
  await page.getByRole('button', { name: 'Restart' }).click();
  await expect(page.locator('.kv .status-label')).toHaveText('Stopped');
  // Long enough for the reading the Host's "services changed" asks for.
  await page.waitForTimeout(1000);
  await expect(page.getByRole('alert')).toContainText('port is already allocated');
});

test('Docker not answering is said, not shown as an empty list', async ({ page }) => {
  writeFileSync(join(c.fakes, 'docker.script.json'), JSON.stringify([{ stderr: 'Cannot connect to the Docker daemon\n', exit: 1 }]));
  await openServices(page);
  // The list from before is replaced at the next read, which an event asks for.
  await expect(page.getByText('Docker is not answering')).toBeVisible({ timeout: 20_000 });
});

test('a notification about a container opens its screen', async ({ page }) => {
  await openServices(page);
  await expect(row(page, 'api')).toBeVisible();
  await page.goto(`${c.url}/?open=service:${id('a')}`);
  await expect(title(page)).toHaveText('api');
  await expect(tab(page, 'Services')).toHaveAttribute('aria-current', 'page');
  await page.goto(`${c.url}/?open=service:${id('f')}`);
  await expect(title(page)).toHaveText('Services');
});

const logLine = (n: number, text = `line ${n}`) => `2026-01-02T03:${String(Math.floor(n / 60)).padStart(2, '0')}:${String(n % 60).padStart(2, '0')}.000000000Z ${text}\n`;

/** A container screen whose log has count lines and stays open. */
async function openLog(page: Page, count: number) {
  writeFileSync(join(c.fakes, 'logs.stream'), Array.from({ length: count }, (_, i) => logLine(i)).join(''));
  docker(shop(), [{ args: ['logs'], follow: 'logs.stream' }]);
  await openServices(page);
  await row(page, 'api').getByRole('button').first().click();
  return page.getByRole('log', { name: 'Logs' });
}
const append = (text: string) => appendFileSync(join(c.fakes, 'logs.stream'), text);
const fromEnd = (log: ReturnType<Page['getByRole']>) => log.evaluate((e) => Math.round(e.scrollHeight - e.scrollTop - e.clientHeight));

test('the log follows its newest line, stays put once scrolled up, and Live goes back', async ({ page }) => {
  const log = await openLog(page, 200);
  await expect(log).toContainText('line 199');
  await expect.poll(() => fromEnd(log)).toBeLessThan(8);
  await expect(page.getByRole('button', { name: 'Live' })).toHaveCount(0);
  append(logLine(200, 'newest one'));
  await expect(log).toContainText('newest one');
  await expect.poll(() => fromEnd(log)).toBeLessThan(8);

  await log.evaluate((e) => { e.scrollTop = 0; });
  await expect(page.getByRole('button', { name: 'Live' })).toBeVisible();
  append(logLine(201, 'while away'));
  await expect(log).toContainText('while away');
  expect(await log.evaluate((e) => e.scrollTop)).toBe(0);

  await page.getByRole('button', { name: 'Live' }).click();
  await expect.poll(() => fromEnd(log)).toBeLessThan(8);
  await expect(page.getByRole('button', { name: 'Live' })).toHaveCount(0);
});

test('a log is shown as text, and says when the container is not running', async ({ page }) => {
  writeFileSync(join(c.fakes, 'logs.stream'), '');
  docker(shop(), [{ args: ['logs'], stdout: logLine(1, '<img src=x onerror=alert(1)> \u001b[31mred\u001b[0m') }]);
  await openServices(page);
  await row(page, 'migrate').getByRole('button').first().click();
  const log = page.getByRole('log', { name: 'Logs' });
  await expect(log).toContainText('<img src=x onerror=alert(1)> red');
  await expect(log.locator('img')).toHaveCount(0);
  await expect(page.locator('main')).toContainText('Not running');
});

test('a failed restart on the list leads to the logs', async ({ page }) => {
  docker(shop(), [{ args: ['restart'], stderr: 'Error response from daemon: port is already allocated\n', exit: 1 }]);
  await openServices(page);
  await page.getByRole('button', { name: 'Restart worker' }).click();
  await page.getByRole('button', { name: 'Logs of worker' }).click();
  await expect(title(page)).toHaveText('worker');
  await expect(page.getByRole('log', { name: 'Logs' })).toBeVisible();
});

test('a log that could not be read is tried again', async ({ page }) => {
  // The first read fails and sets the flag that lets the next one succeed.
  docker(shop(), [{ args: ['logs'], requires: 'failed-once', stdout: logLine(1, 'here now') },
    { args: ['logs'], stderr: 'Error response from daemon: try later\n', exit: 1, creates: 'failed-once' }]);
  await openServices(page);
  await row(page, 'api').getByRole('button').first().click();
  await expect(page.getByRole('alert')).toContainText('try later');
  await expect(page.getByRole('log', { name: 'Logs' })).toContainText('here now', { timeout: 10_000 });
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('lines do not slide under someone reading further up a full log', async ({ page }) => {
  // In two parts: one burst holds a line fewer than the page keeps.
  const log = await openLog(page, 1000);
  await expect(log).toContainText('line 999');
  append(Array.from({ length: 500 }, (_, i) => logLine(1000 + i)).join(''));
  await expect(log).toContainText('line 1499');
  await log.evaluate((e) => { e.scrollTop = 0; });
  await expect(page.getByRole('button', { name: 'Live' })).toBeVisible();
  append(Array.from({ length: 100 }, (_, i) => logLine(1500 + i)).join(''));
  await expect(log).toContainText('line 1599');
  await expect(log.locator(':scope > div').first()).toContainText(/line 0$/);
  // Back at the newest line, the oldest go again.
  await page.getByRole('button', { name: 'Live' }).click();
  append(logLine(1600));
  await expect(log).toContainText('line 1600');
  await expect(log.locator(':scope > div')).toHaveCount(1500);
});

test('a retried log that has nothing to say yet is left open, without the old reason', async ({ page }) => {
  writeFileSync(join(c.fakes, 'logs.stream'), '');
  docker(shop(), [{ args: ['logs'], requires: 'failed-once', follow: 'logs.stream' },
    { args: ['logs'], stderr: 'Error response from daemon: try later\n', exit: 1, creates: 'failed-once' }]);
  await openServices(page);
  await row(page, 'api').getByRole('button').first().click();
  await expect(page.getByRole('alert')).toContainText('try later');
  await expect(page.getByRole('alert')).toHaveCount(0, { timeout: 10_000 });
  const reads = () => readFileSync(join(c.fakes, 'docker.calls.jsonl'), 'utf8').split('\n').filter((l) => l.includes('"logs"')).length;
  await page.waitForTimeout(7000);
  expect(reads()).toBe(2);
});
