import { test, expect, type Page } from '@playwright/test';
import { startConsole, cleanup, type RunningConsole } from './console';

let c: RunningConsole;
test.beforeEach(async () => { c = await startConsole(); });
test.afterEach(async () => { await c.stop(); cleanup(c); });

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });
const title = (page: Page) => page.getByRole('heading', { level: 1 });

test('five tabs, a stack per tab, and Android Back', async ({ page }) => {
  // Hold the first answer back to see the loading state.
  let release!: () => void;
  const held = new Promise<void>((r) => { release = r; });
  await page.route('**/api/host', async (route) => { await held; await route.continue(); });

  await page.goto(c.url);
  await expect(page.getByLabel('Loading')).toBeVisible();
  release();
  await expect(page.getByLabel('Loading')).toBeHidden();

  // The five tabs, each opening its root screen.
  for (const name of ['Sessions', 'Projects', 'Services', 'Files', 'Home']) {
    await tab(page, name).click();
    await expect(title(page)).toHaveText(name);
    await expect(tab(page, name)).toHaveAttribute('aria-current', 'page');
  }

  // Drill down on Home; another tab does not lose it.
  await page.getByRole('button', { name: 'Host' }).click();
  await expect(title(page)).toContainText('Host');
  await page.getByRole('button', { name: /Licences/ }).click();
  await expect(title(page)).toHaveText('Licences');
  await tab(page, 'Files').click();
  await expect(title(page)).toHaveText('Files');
  await tab(page, 'Home').click();
  await expect(title(page)).toHaveText('Licences');

  // Back pops one screen at a time.
  await page.goBack();
  await expect(title(page)).toContainText('Host');

  // Back closes a sheet first, and leaves the screen where it was.
  await page.getByRole('button', { name: /Appearance/ }).click();
  await expect(page.getByRole('dialog', { name: 'Appearance' })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole('dialog')).toBeHidden();
  await expect(title(page)).toContainText('Host');

  // The sheet's close button and the app bar's Back do the same as Android Back.
  await page.getByRole('button', { name: /Appearance/ }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('dialog')).toBeHidden();
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(title(page)).toHaveText('Home');

  // Back from another tab's root returns to Home.
  await tab(page, 'Services').click();
  await page.goBack();
  await expect(title(page)).toHaveText('Home');
  await expect(tab(page, 'Home')).toHaveAttribute('aria-current', 'page');
});

test('losing the Host shows the unreachable banner, and it clears when the Host is back', async ({ page }) => {
  await page.goto(c.url);
  await expect(page.getByRole('button', { name: 'Host' })).toContainText('Host OK');
  await expect(page.getByRole('alert')).toBeHidden();

  await c.stop();
  const banner = page.getByRole('alert');
  await expect(banner).toContainText('Host unreachable');
  await expect(page.getByRole('button', { name: 'Host' })).toContainText('Unreachable');
  // The last data stays on screen.
  await expect(title(page)).toHaveText('Home');
  await expect(page.getByText('Nothing to show yet')).toBeVisible();

  await c.restart();
  await banner.getByRole('button', { name: 'Retry' }).click();
  await expect(banner).toBeHidden();
  await expect(page.getByRole('button', { name: 'Host' })).toContainText('Host OK');
});
