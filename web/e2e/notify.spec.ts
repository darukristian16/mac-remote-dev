import { test, expect, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { startConsole, cleanup, type RunningConsole } from './console';

const ROOT = resolve(import.meta.dirname, '../..');

// The default headless shell always reports notifications as blocked; the full browser does not.
test.use({ channel: 'chromium' });

let c: RunningConsole;
test.beforeEach(async () => { c = await startConsole(); });
test.afterEach(async () => { await c.stop(); cleanup(c); });

const title = (page: Page) => page.getByRole('heading', { level: 1 });

/**
 * Stands in for the browser's push subscription, which needs Google's service. The keys are the
 * example ones of RFC 8291; no test makes the Console send to the address.
 */
async function fakePush(page: Page) {
  await page.context().grantPermissions(['notifications']);
  await page.addInitScript(() => {
    const read = () => localStorage.getItem('test.sub') === '1';
    let key: ArrayBuffer | null = null;
    const sub = {
      endpoint: 'https://fcm.googleapis.com/e2e-not-a-device',
      get options() { return { applicationServerKey: key }; },
      toJSON() {
        return { endpoint: this.endpoint, keys: {
          p256dh: 'BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4',
          auth: 'BTBZMqHH6r4Tts7J_aSIgg' } };
      },
      unsubscribe() { localStorage.removeItem('test.sub'); return Promise.resolve(true); },
    };
    PushManager.prototype.getSubscription = () => Promise.resolve(read() ? sub as unknown as PushSubscription : null);
    PushManager.prototype.subscribe = (o) => {
      key = (o!.applicationServerKey as Uint8Array).slice().buffer;
      localStorage.setItem('test.sub', '1');
      return Promise.resolve(sub as unknown as PushSubscription);
    };
  });
}

const openHost = async (page: Page) => {
  await page.getByRole('button', { name: /^Host/ }).click();
  await expect(title(page)).toContainText('Host');
};

test('notifications are turned on and off for this device, and a test one can be asked for', async ({ page }) => {
  await fakePush(page);
  const asked: string[] = [];
  page.on('request', (r) => { if (r.url().includes('/api/push/')) asked.push(new URL(r.url()).pathname); });
  await page.route('**/api/push/test', (route) => route.fulfill({ status: 422, json: { error: 'The push service refused the notification (403 Forbidden).' } }));
  await page.goto(c.url);
  await openHost(page);
  const row = page.getByRole('button', { name: /Notifications/ });
  await expect(row).toContainText('Off');
  await row.click();
  const sheet = page.getByRole('dialog', { name: 'Notifications' });
  await expect(sheet.getByRole('button', { name: 'Off', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(sheet.getByRole('button', { name: /test notification/ })).toHaveCount(0);

  await sheet.getByRole('button', { name: 'On', exact: true }).click();
  await expect(sheet.getByRole('button', { name: 'On', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(row).toContainText('On');
  expect(asked).toContain('/api/push/subscribe');

  await sheet.getByRole('button', { name: /test notification/ }).click();
  await expect(sheet.getByRole('alert')).toContainText('refused the notification');

  // A reload reads the subscription back and tells the Console again.
  asked.length = 0;
  await page.reload();
  await openHost(page);
  await expect(row).toContainText('On');
  await expect.poll(() => asked).toContain('/api/push/subscribe');

  await row.click();
  await sheet.getByRole('button', { name: 'Off', exact: true }).click();
  await expect(row).toContainText('Off');
  await expect.poll(() => asked).toContain('/api/push/unsubscribe');
});

test('blocked notifications say where to allow them', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(Notification, 'permission', { get: () => 'denied' }));
  await page.goto(c.url);
  await openHost(page);
  const row = page.getByRole('button', { name: /Notifications/ });
  await expect(row).toContainText('Blocked');
  await row.click();
  await expect(page.getByRole('dialog', { name: 'Notifications' })).toContainText('site settings');
});

test('the service worker shows a push as a notification', async ({ page }) => {
  await page.context().grantPermissions(['notifications']);
  await page.goto(c.url);
  await page.evaluate(() => navigator.serviceWorker.ready);
  const cdp = await page.context().newCDPSession(page);
  const ids: string[] = [];
  cdp.on('ServiceWorker.workerRegistrationUpdated', (e) => { ids.push(...e.registrations.map((r) => r.registrationId)); });
  await cdp.send('ServiceWorker.enable');
  await expect.poll(() => ids.length).toBeGreaterThan(0);
  // A push sent while the worker is still starting is lost, so it is sent until it shows; the tag keeps it one.
  await expect(async () => {
    await cdp.send('ServiceWorker.deliverPushMessage', { origin: c.url, registrationId: ids[0],
      data: JSON.stringify({ title: 'app · Done', body: 'All tests pass.', tag: 'abc', url: '/?open=session:abc' }) });
    expect(await page.evaluate(async () => (await (await navigator.serviceWorker.ready).getNotifications())
      .map((n) => [n.title, n.body, n.tag, n.data.url]))).toEqual([['app · Done', 'All tests pass.', 'abc', '/?open=session:abc']]);
  }).toPass({ timeout: 15_000 });
});

test('a notification about a session with no terminal opens the Sessions tab', async ({ page }) => {
  const id = '5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c';
  const event = readFileSync(join(ROOT, 'internal/sessions/testdata/hooks/07-stop.json'), 'utf8').replaceAll('{{home}}', c.home);
  execFileSync(join(ROOT, 'bin/console'), ['hook'], { input: event,
    env: { PATH: process.env.PATH!, CONSOLE_HOOK_SOCKET: join(dirname(c.config), 'console.sock') } });
  await page.goto(`${c.url}/?open=session:${id}`);
  await expect(title(page)).toHaveText('Sessions');
  expect(new URL(page.url()).search).toBe('');
});

test('the manifest and service worker are served as what they are', async ({ request }) => {
  const manifest = await request.get(`${c.url}/manifest.webmanifest`);
  expect(manifest.headers()['content-type']).toMatch(/json/);
  const sw = await request.get(`${c.url}/sw.js`);
  expect(sw.headers()['content-type']).toMatch(/javascript/);
  expect(sw.headers()['cache-control']).toBe('no-cache');
});
