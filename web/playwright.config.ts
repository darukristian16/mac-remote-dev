import { defineConfig, devices } from '@playwright/test';

// Runs against the built executable (`make e2e` builds it first); each test starts its own Console
// in loopback dev mode with fakes in place of the Host's programs (see e2e/console.ts).
export default defineConfig({
  testDir: 'e2e',
  fullyParallel: true,
  reporter: [['list']],
  use: { ...devices['Pixel 7'], trace: 'retain-on-failure' },
  projects: [
    { name: 'phone', use: { ...devices['Pixel 7'] }, testIgnore: /\.desktop\.spec\.ts/ },
    // A mouse and the page's own scrollbar (Chromium hides it by default in tests).
    {
      name: 'desktop',
      testMatch: /\.desktop\.spec\.ts/,
      use: { ...devices['Desktop Chrome'], viewport: { width: 1200, height: 700 }, launchOptions: { ignoreDefaultArgs: ['--hide-scrollbars'] } },
    },
  ],
});
