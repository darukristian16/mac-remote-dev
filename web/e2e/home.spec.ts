import { test, expect, type Page } from '@playwright/test';
import { appendFileSync, mkdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

let c: RunningConsole;
test.beforeEach(async () => { c = await startConsole(); writeFileSync(join(c.fakes, 'events.stream'), ''); });
test.afterEach(async () => { await c.stop(); cleanup(c); });

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const card = (page: Page, text: string | RegExp) => page.locator('article.alert', { hasText: text });
const section = (page: Page, name: string) => page.locator('section', { has: page.getByRole('heading', { name, exact: false }) });

const id = (ch: string) => ch.repeat(64);
type Box = { id: string; name: string; project?: string; status: string; health?: string; exit?: number };

/** What `docker inspect` says of these containers; `docker ps` lists their ids. */
function docker(boxes: Box[]) {
  const inspect = JSON.stringify(boxes.map((b) => ({
    Id: b.id, Name: `/${b.name}`, RestartCount: b.status === 'restarting' ? 3 : 0,
    State: { Status: b.status, ExitCode: b.exit ?? 0, StartedAt: new Date(Date.now() - 86_400_000).toISOString(),
      FinishedAt: '2026-01-02T04:00:00Z', ...(b.health && { Health: { Status: b.health } }) },
    Config: { Labels: b.project ? { 'com.docker.compose.project': b.project, 'com.docker.compose.service': b.name } : {} },
    NetworkSettings: { Ports: {} },
  })));
  writeFileSync(join(c.fakes, 'docker.script.json'), JSON.stringify([
    { args: ['ps'], stdout: boxes.map((b) => b.id).join('\n') + '\n' },
    { args: ['inspect'], stdout: inspect },
    { args: ['events'], follow: 'events.stream' },
  ]));
}
const emit = (action: string, container: string) =>
  appendFileSync(join(c.fakes, 'events.stream'), JSON.stringify({ Action: action, Actor: { ID: container, Attributes: {} } }) + '\n');

const df = (pct: number) =>
  `Filesystem 1024-blocks Used Available Capacity iused ifree %iused Mounted on\n/dev/disk9s1 1000000 ${pct * 10000} ${(100 - pct) * 10000} ${pct}% 1 1 0% /\n`;
function host(o: { disk?: number; tailscale?: string }) {
  const script = (name: string, rules: object[]) => writeFileSync(join(c.fakes, `${name}.script.json`), JSON.stringify(rules));
  script('df', [{ stdout: df(o.disk ?? 40) }]);
  script('top', [{ stdout: 'CPU usage: 1% user, 1% sys, 98.00% idle\nPhysMem: 4G used (1G wired, 1G compressor), 100M unused.\n' }]);
  script('sysctl', [{ args: ['-n', 'hw.memsize'], stdout: '17179869184\n' }, { args: ['-n', 'kern.boottime'], stdout: '{ sec = 1700000000, usec = 0 }\n' }]);
  script('tailscale', [{ args: ['status', '--json'], stdout: JSON.stringify({ BackendState: o.tailscale ?? 'Running' }) }]);
}
/** Starts the Console again over a Host that reads like this, so its first readings are the scripted ones. */
async function hostIs(boxes: Box[], o: { disk?: number; tailscale?: string } = {}) {
  docker(boxes);
  host(o);
  await c.stop();
  await c.restart();
}

const shop = (): Box[] => [
  { id: id('a'), name: 'api', project: 'shop', status: 'running', health: 'healthy' },
  { id: id('c'), name: 'worker', project: 'shop', status: 'restarting', exit: 1 },
];

test('with nothing wrong, Home says all quiet and the Home tab has no badge', async ({ page }) => {
  await hostIs([{ id: id('a'), name: 'api', status: 'running' }]);
  await page.goto(c.url);
  await expect(page.getByRole('heading', { name: 'All quiet' })).toBeVisible();
  await expect(page.getByText('Nothing has crashed and nothing is waiting for you.')).toBeVisible();
  await expect(tab(page, 'Home').locator('.sr')).toHaveCount(0);
});

test('what needs the owner is a card, most urgent first, each with its action, and the tab counts them', async ({ page }) => {
  await hostIs(shop(), { disk: 91, tailscale: 'NeedsLogin' });
  await page.goto(c.url);
  const cards = page.locator('article.alert .a-title');
  await expect(cards).toHaveText(['worker crashed', 'Disk nearly full', 'Tailscale signed out']);
  await expect(page.getByRole('heading', { name: 'Needs you · 3' })).toBeVisible();
  await expect(tab(page, 'Home')).toContainText('3 need you');
  await expect(card(page, 'worker crashed')).toContainText('shop · exited with code 1');
  await expect(card(page, 'Disk nearly full')).toContainText('91% used');

  await card(page, 'Disk nearly full').getByRole('button', { name: 'Open Host health' }).click();
  await expect(title(page)).toHaveText('Host health');
  await page.goBack();
  await card(page, 'Tailscale signed out').getByRole('button', { name: 'Details' }).click();
  await expect(title(page)).toHaveText('Host health');
  await page.goBack();
  await card(page, 'worker crashed').getByRole('button', { name: 'Logs' }).click();
  await expect(title(page)).toHaveText('worker');
});

test('a crashed Service is restarted from its card, and its card goes to Earlier when it is up', async ({ page }) => {
  await hostIs(shop());
  await page.goto(c.url);
  await card(page, 'worker crashed').getByRole('button', { name: 'Restart worker' }).click();
  await expect(page.getByRole('status')).toContainText('worker restarted');
  const ran = readFileSync(join(c.fakes, 'docker.calls.jsonl'), 'utf8').trim().split('\n').map((l) => (JSON.parse(l) as { args: string[] }).args);
  expect(ran.some((a) => a[0] === 'restart' && a[1] === id('c'))).toBe(true);

  // Up again: the card is over.
  docker(shop().map((b) => (b.name === 'worker' ? { ...b, status: 'running', exit: 0 } : b)));
  emit('start', id('c'));
  await expect(card(page, 'worker crashed')).toBeHidden();
  await expect(page.getByRole('heading', { name: 'All quiet' })).toBeVisible();
  await expect(section(page, 'Earlier').locator('.row-title')).toHaveText(['worker crashed']);
});

test('Dismiss and Clear all move cards to Earlier, for every device and after a reload', async ({ page }) => {
  await hostIs(shop(), { disk: 91, tailscale: 'NeedsLogin' });
  await page.goto(c.url);
  await expect(page.locator('article.alert')).toHaveCount(3);

  await page.getByRole('button', { name: 'Dismiss Disk nearly full' }).click();
  await expect(page.locator('article.alert .a-title')).toHaveText(['worker crashed', 'Tailscale signed out']);
  await expect(tab(page, 'Home')).toContainText('2 need you');
  await expect(section(page, 'Earlier').locator('.row-title')).toHaveText(['Disk nearly full']);

  await page.reload();
  await expect(page.locator('article.alert')).toHaveCount(2);
  // The same Console from a second page: it sees the change without asking.
  const other = await page.context().newPage();
  await other.goto(c.url);
  await expect(other.locator('article.alert')).toHaveCount(2);

  await page.getByRole('button', { name: 'Clear all' }).click();
  await expect(page.getByRole('heading', { name: 'All quiet' })).toBeVisible();
  await expect(other.getByRole('heading', { name: 'All quiet' })).toBeVisible();
  await expect(section(page, 'Earlier').locator('.row')).toHaveCount(3);
  // What still holds does not come back.
  await page.waitForTimeout(1500);
  await expect(page.getByRole('heading', { name: 'All quiet' })).toBeVisible();
});

test('a Claude session that needs you or failed is a card with Open, and it goes when the session moves on', async ({ page }) => {
  await hostIs([]);
  mkdirSync(join(c.home, 'dev/projects/app/.git'), { recursive: true });
  const session = (status: string, detail: string) => ({
    id: 'aaaaaaaa-0000-4000-8000-000000000000', project: join(realpathSync(c.home), 'dev/projects/app'), started: new Date().toISOString(), owned: false,
    status, detail, changed: new Date().toISOString(), openable: false,
  });
  let now = session('needs_you', 'Asks to use Bash: make deploy');
  await page.route('**/api/sessions', (r) => r.fulfill({ json: { sessions: [now] } }));
  await page.goto(c.url);
  await expect(card(page, /Needs you/)).toContainText('Asks to use Bash: make deploy');
  await expect(tab(page, 'Home')).toContainText('1 needs you');
  // No dismiss: it goes when Claude moves on.
  await expect(card(page, /Needs you/).getByRole('button', { name: /Dismiss/ })).toHaveCount(0);

  await card(page, /Needs you/).getByRole('button', { name: 'Open' }).click();
  await expect(title(page)).toHaveText('Sessions');
  await tab(page, 'Home').click();

  now = session('failed', 'Stopped: rate limited');
  await page.reload();
  await expect(card(page, /Failed/)).toContainText('Stopped: rate limited');
  now = session('done', 'Done.');
  await page.reload();
  await expect(page.getByRole('heading', { name: 'All quiet' })).toBeVisible();
});

test('Pinned projects are on Home, and a Project with a Claude session running is Also running', async ({ page }) => {
  await hostIs([]);
  for (const n of ['alpha', 'beta']) mkdirSync(join(c.home, 'dev/projects', n, '.git'), { recursive: true });
  await page.goto(c.url);
  await expect(page.getByText('Pin a Project to keep it here')).toBeVisible();
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: 'Pin alpha' }).click();
  await tab(page, 'Home').click();
  await expect(section(page, 'Pinned projects').locator('.row-title')).toHaveText(['alpha']);
  await expect(page.getByRole('heading', { name: 'Also running' })).toBeHidden();

  await page.route('**/api/sessions', (r) => r.fulfill({ json: { sessions: [{
    id: 'bbbbbbbb-0000-4000-8000-000000000000', project: join(realpathSync(c.home), 'dev/projects/beta'), started: new Date().toISOString(), owned: false,
    status: 'working', changed: new Date().toISOString(),
  }] } }));
  await page.reload();
  await expect(section(page, 'Also running').locator('.row-title')).toHaveText(['beta']);
});
