import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

let c: RunningConsole;
test.beforeEach(async () => { c = await startConsole(); });
test.afterEach(async () => { await c.stop(); cleanup(c); });

const tab = (page: Page, name: string) => page.getByRole('navigation', { name: 'Sections' }).getByRole('button', { name });
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const rows = (page: Page) => page.locator('main .row-title');

/** Makes git repos (folders with a .git folder) and plain folders under the Console's home. */
function repos(...names: string[]) {
  for (const n of names) mkdirSync(join(c.home, 'dev/projects', n, '.git'), { recursive: true });
}
function folders(...paths: string[]) {
  for (const p of paths) mkdirSync(join(c.home, p), { recursive: true });
}

test('repos are listed on their own, a new one appears after a refresh, and search filters by name', async ({ page }) => {
  repos('hariku', 'odoo-dev', 'odoo-pos');
  folders('dev/projects/not-a-repo');
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await expect(title(page)).toHaveText('Projects');
  await expect(rows(page)).toHaveText(['hariku', 'odoo-dev', 'odoo-pos']);
  // Each row shows its Remote Control: the status in words and the switch.
  const hariku = page.locator('main .row', { hasText: 'hariku' });
  await expect(hariku.getByText('Off')).toBeVisible();
  await expect(hariku.getByRole('switch', { name: 'Remote Control for hariku' })).toHaveAttribute('aria-checked', 'false');

  repos('fresh');
  await page.reload();
  await tab(page, 'Projects').click();
  await expect(rows(page)).toHaveText(['fresh', 'hariku', 'odoo-dev', 'odoo-pos']);

  const search = page.getByRole('searchbox', { name: 'Find a Project' });
  await search.fill('ODOO');
  await expect(rows(page)).toHaveText(['odoo-dev', 'odoo-pos']);
  await search.fill('zzz');
  await expect(page.getByRole('heading', { name: 'No Project matches “zzz”' })).toBeVisible();
  await expect(rows(page)).toHaveCount(0);
  await search.fill('');
  await expect(rows(page)).toHaveCount(4);
});

test('an empty ~/dev/projects says so and offers to add a folder', async ({ page }) => {
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await expect(page.getByRole('heading', { name: 'No Projects yet' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Add a folder as a Project' })).toBeVisible();
});

test('adding a folder, ~ included, and hiding survive a Console restart; a hidden Project can be shown again', async ({ page }) => {
  repos('hariku', 'noise');
  folders('scratch/notes');
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await expect(rows(page)).toHaveText(['hariku', 'noise']);

  // A refused path says why and keeps the sheet open.
  await page.getByRole('button', { name: 'Add a folder as a Project' }).click();
  const sheet = page.getByRole('dialog', { name: 'Add a folder as a Project' });
  const field = sheet.getByLabel('Folder');
  await expect(field).toHaveValue('~/');
  await field.fill('~/missing');
  await sheet.getByRole('button', { name: 'Add' }).click();
  await expect(sheet.getByRole('alert')).toHaveText('~/missing does not exist.');
  await expect(field).toHaveAttribute('aria-invalid', 'true');

  await field.fill('~/scratch/notes');
  await sheet.getByRole('button', { name: 'Add' }).click();
  await expect(sheet).toBeHidden();
  await expect(rows(page)).toHaveText(['hariku', 'noise', 'notes']);

  await page.getByRole('button', { name: 'Add a folder as a Project' }).click();
  await sheet.getByLabel('Folder').fill('~');
  await sheet.getByRole('button', { name: 'Add' }).click();
  await expect(sheet).toBeHidden();
  await expect(rows(page)).toHaveText(['hariku', 'noise', 'notes', '~']);

  // Hide from the Project screen; it goes back to the list.
  await page.getByRole('button', { name: /^noise/ }).click();
  await expect(title(page)).toHaveText('noise');
  await page.getByRole('button', { name: 'Hide from Projects' }).click();
  await expect(title(page)).toHaveText('Projects');
  await expect(rows(page)).toHaveText(['hariku', 'notes', '~', 'Hidden projects']);

  // Everything survives a restart of the Console.
  await c.stop();
  await c.restart();
  await page.reload();
  await tab(page, 'Projects').click();
  await expect(rows(page)).toHaveText(['hariku', 'notes', '~', 'Hidden projects']);

  // A hidden Project can be shown again.
  await page.getByRole('button', { name: /Hidden projects/ }).click();
  await expect(title(page)).toHaveText('Hidden projects');
  await page.getByRole('button', { name: 'Show noise' }).click();
  await expect(page.getByRole('heading', { name: 'No hidden Projects' })).toBeVisible();
  await page.getByRole('button', { name: 'Back' }).click();
  await expect(rows(page)).toHaveText(['hariku', 'noise', 'notes', '~']);
});
