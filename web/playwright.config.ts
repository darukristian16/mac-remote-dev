import { defineConfig, devices } from '@playwright/test';

// Runs against the built executable (`make e2e` builds it first); each test starts its own Console
// in loopback dev mode with fakes in place of the Host's programs (see e2e/console.ts).
export default defineConfig({
  testDir: 'e2e',
  fullyParallel: true,
  reporter: [['list']],
  use: { ...devices['Pixel 7'], trace: 'retain-on-failure' },
  projects: [
    { name: 'phone', use: { ...devices['Pixel 7'] } },
  ],
});
