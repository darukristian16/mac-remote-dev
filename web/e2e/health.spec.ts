import { test, expect, type Page } from '@playwright/test';
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

let c: RunningConsole;
test.beforeEach(async () => { c = await startConsole(); });
test.afterEach(async () => { await c.stop(); cleanup(c); });

const title = (page: Page) => page.getByRole('heading', { level: 1 });
const pill = (page: Page) => page.getByRole('button', { name: /^Host:/ });

/** What `df -k ~` prints for a disk of 1,000,000 KiB blocks, this much in use. */
const df = (pct: number) =>
  `Filesystem 1024-blocks Used Available Capacity iused ifree %iused Mounted on\n/dev/disk9s1 1000000 ${pct * 10000} ${(100 - pct) * 10000} ${pct}% 1 1 0% /System/Volumes/Data\n`;
const top = `CPU usage: 30.00% user, 10.00% sys, 60.00% idle\nPhysMem: 12G used (2G wired, 3G compressor), 100M unused.\nCPU usage: 20.00% user, 10.00% sys, 70.00% idle\nPhysMem: 12G used (2G wired, 3G compressor), 100M unused.\n`;

/** Starts the Console again over a Host that reads like this, so its first reading is the one scripted. */
async function hostIs(o: { disk?: number; tailscale?: string } = {}) {
  host(o);
  await c.stop();
  await c.restart();
}

/** Scripts the Host's readings: 40% disk, 30% CPU, 12 of 16 GiB, up since a fixed time, Tailscale running. */
function host(o: { disk?: number; tailscale?: string }) {
  const script = (name: string, rules: object[]) => writeFileSync(join(c.fakes, `${name}.script.json`), JSON.stringify(rules));
  script('df', [{ stdout: df(o.disk ?? 40) }]);
  script('top', [{ stdout: top }]);
  script('sysctl', [
    { args: ['-n', 'hw.memsize'], stdout: '17179869184\n' },
    { args: ['-n', 'kern.boottime'], stdout: `{ sec = ${Math.floor(Date.now() / 1000) - 3 * 86_400 - 5 * 3600}, usec = 0 }\n` },
  ]);
  script('tailscale', [{ args: ['status', '--json'], stdout: JSON.stringify({ BackendState: o.tailscale ?? 'Running' }) }]);
}

test('Host health shows disk, CPU, memory, uptime, Tailscale and sign-in, and the pill says Host OK', async ({ page }) => {
  await hostIs();
  await page.goto(c.url);
  await expect(pill(page)).toContainText('Host OK');
  await pill(page).click();
  await expect(title(page)).toHaveText('Host health');
  await expect(page.getByRole('meter', { name: 'Disk' })).toHaveAttribute('aria-valuenow', '40');
  await expect(page.getByText('40% · 586 MB free')).toBeVisible();
  await expect(page.getByRole('meter', { name: 'CPU' })).toHaveAttribute('aria-valuenow', '30');
  await expect(page.getByText('12 GB of 16 GB')).toBeVisible();
  await expect(page.getByText('3 days 5 h')).toBeVisible();
  await expect(page.getByText('Connected')).toBeVisible();
  await expect(page.getByText('Signed in').locator('..')).toContainText('Yes');
  await expect(page.getByText('Nearly full')).toBeHidden();
});

test('a nearly full disk is said on the pill and on the screen, with a shape and words', async ({ page }) => {
  await hostIs({ disk: 91 });
  await page.goto(c.url);
  await expect(pill(page)).toContainText('Disk 91%');
  await expect(pill(page).locator('svg.status-attention')).toBeVisible();
  await pill(page).click();
  await expect(page.getByText('Nearly full')).toBeVisible();
});

test('Tailscale signed out is said on the pill and the screen', async ({ page }) => {
  await hostIs({ tailscale: 'NeedsLogin' });
  await page.goto(c.url);
  await expect(pill(page)).toContainText('Tailscale signed out');
  await pill(page).click();
  await expect(page.getByText('Signed out', { exact: true })).toBeVisible();
  await expect(page.getByText('Signed in').locator('..')).toContainText('No');
});

test('a reading that cannot be taken says Unknown and nothing else breaks', async ({ page }) => {
  host({});
  writeFileSync(join(c.fakes, 'tailscale.script.json'), JSON.stringify([{ exit: 1, stderr: 'not running' }]));
  await c.stop();
  await c.restart();
  await page.goto(c.url);
  await expect(pill(page)).toContainText('Host OK');
  await pill(page).click();
  await expect(page.getByText('Unknown', { exact: true }).first()).toBeVisible();
  await expect(page.getByRole('meter', { name: 'Disk' })).toBeVisible();
});

test('the screen follows the Host while open, and keeps the last values when the Host is lost', async ({ page }) => {
  await hostIs();
  await page.goto(c.url);
  await pill(page).click();
  await expect(page.getByRole('meter', { name: 'Disk' })).toHaveAttribute('aria-valuenow', '40');
  host({ disk: 92 });
  await expect(page.getByRole('meter', { name: 'Disk' })).toHaveAttribute('aria-valuenow', '92', { timeout: 20_000 });
  await c.stop();
  await expect(page.getByRole('alert')).toContainText('Host unreachable');
  await expect(page.getByRole('meter', { name: 'Disk' })).toHaveAttribute('aria-valuenow', '92');
});

test('a notification about the Host opens Host health', async ({ page }) => {
  await page.goto(c.url + '/?open=host');
  await expect(title(page)).toHaveText('Host health');
});
