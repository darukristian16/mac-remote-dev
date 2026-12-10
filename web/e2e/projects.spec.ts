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
  // With no Claude session running, a row shows its folder.
  const hariku = page.locator('main .row', { hasText: 'hariku' });
  await expect(hariku.locator('.row-meta')).toHaveText('~/dev/projects/hariku');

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
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(rows(page)).toHaveText(['hariku', 'noise', 'notes', '~']);
});

// Preact runs a component's effects after the next frame. On a busy page that frame is late, and
// whatever was typed in the meantime must not be wiped by the sheet resetting itself as it opens.
test('what is typed into a sheet just opened is kept, however late its first frame is', async ({ page }) => {
  await page.addInitScript(() => {
    const raf = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (cb) => raf(() => { setTimeout(() => cb(performance.now()), 400); return 0; }) as unknown as number;
  });
  repos('hariku');
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: 'Add a folder as a Project' }).click();
  const sheet = page.getByRole('dialog', { name: 'Add a folder as a Project' });
  const field = sheet.getByLabel('Folder');
  await expect(field).toHaveValue('~/');
  await field.fill('~/missing');
  await page.waitForTimeout(900); // past the late frame and the effects it runs
  await expect(field).toHaveValue('~/missing');
  await sheet.getByRole('button', { name: 'Add' }).click();
  await expect(sheet.getByRole('alert')).toHaveText('~/missing does not exist.');

  // Closed and opened again, it starts clean: the reset on opening is still there.
  await sheet.getByRole('button', { name: 'Close' }).click();
  await expect(sheet).toBeHidden();
  await page.getByRole('button', { name: 'Add a folder as a Project' }).click();
  await expect(field).toHaveValue('~/');
  await expect(sheet.getByRole('alert')).toHaveCount(0);
});

const section = (page: Page, name: string) => page.locator('main .section', { has: page.getByRole('heading', { name, exact: true }) });

test('a pinned Project lists first, under Pinned projects, and pins survive a restart', async ({ page }) => {
  repos('alpha', 'beta', 'gamma', 'delta');
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  // Nothing pinned: no Pinned projects section.
  await expect(page.getByRole('heading', { name: 'Pinned projects' })).toHaveCount(0);
  await expect(rows(page)).toHaveText(['alpha', 'beta', 'delta', 'gamma']);

  // Pin from a row: it moves up to Pinned projects, and its button turns into Unpin.
  await page.getByRole('button', { name: 'Pin gamma', exact: true }).click();
  await expect(section(page, 'Pinned projects').locator('.row-title')).toHaveText(['gamma']);
  await expect(section(page, 'Other projects').locator('.row-title')).toHaveText(['alpha', 'beta', 'delta']);
  await expect(page.getByRole('button', { name: 'Unpin gamma', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Pin gamma', exact: true })).toHaveCount(0);

  // Pin from the Project's own screen.
  await page.getByRole('button', { name: /^beta/ }).click();
  await expect(title(page)).toHaveText('beta');
  await page.getByRole('button', { name: 'Pin', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Unpin', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(section(page, 'Pinned projects').locator('.row-title')).toHaveText(['beta', 'gamma']);

  // Search keeps both sections, pinned first; a search that matches only one drops the other.
  const search = page.getByRole('searchbox', { name: 'Find a Project' });
  await search.fill('a');
  await expect(section(page, 'Pinned projects').locator('.row-title')).toHaveText(['beta', 'gamma']);
  await expect(section(page, 'Other projects').locator('.row-title')).toHaveText(['alpha', 'delta']);
  await search.fill('alp');
  await expect(page.getByRole('heading', { name: 'Pinned projects' })).toHaveCount(0);
  await expect(rows(page)).toHaveText(['alpha']);
  await search.fill('');

  // Pins are kept: a restart of the Console, and a reload of the page.
  await c.stop();
  await c.restart();
  await page.reload();
  await tab(page, 'Projects').click();
  await expect(section(page, 'Pinned projects').locator('.row-title')).toHaveText(['beta', 'gamma']);

  // Unpin from a row, and from the Project's screen.
  await page.getByRole('button', { name: 'Unpin gamma', exact: true }).click();
  await expect(section(page, 'Pinned projects').locator('.row-title')).toHaveText(['beta']);
  await page.getByRole('button', { name: /^beta/ }).click();
  await page.getByRole('button', { name: 'Unpin', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Pin', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Pinned projects' })).toHaveCount(0);
  await expect(rows(page)).toHaveText(['alpha', 'beta', 'delta', 'gamma']);
});

test('a pin the Host refuses says why, on the row and on the Project screen, and changes nothing', async ({ page }) => {
  repos('alpha', 'beta');
  await page.route('**/api/projects/pin', (r) => r.fulfill({ status: 404, contentType: 'application/json',
    body: JSON.stringify({ error: '~/dev/projects/alpha is not a Project.' }) }));
  await page.goto(c.url);
  await tab(page, 'Projects').click();
  await page.getByRole('button', { name: 'Pin alpha', exact: true }).click();
  await expect(page.getByRole('alert')).toHaveText('~/dev/projects/alpha is not a Project.');
  // Not inside the row's button: tapping the reason does not open the Project.
  await expect(page.locator('button [role="alert"]')).toHaveCount(0);
  await page.getByRole('alert').click();
  await expect(title(page)).toHaveText('Projects');
  await expect(page.getByRole('heading', { name: 'Pinned projects' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Pin alpha', exact: true })).toBeEnabled();

  await page.getByRole('button', { name: /^alpha/ }).click();
  await page.getByRole('button', { name: 'Pin', exact: true }).click();
  await expect(page.getByRole('alert')).toHaveText('~/dev/projects/alpha is not a Project.');
  await expect(page.getByRole('button', { name: 'Pin', exact: true })).toBeEnabled();
});
