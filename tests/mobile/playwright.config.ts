import { defineConfig, devices } from '@playwright/test'

const phonePort = 5174
const prebuiltWeb = process.env['DROI_PREBUILT_WEB'] === '1'
const workers = process.env['PW_WORKERS'] ? Number(process.env['PW_WORKERS']) : 4

// ADR 0006: the Phone App's web build (react-native-web) in a phone-sized
// browser against the Fake Daemon. The build exists only for these tests;
// native hardware is replaced by web stand-ins.
export default defineConfig({
  testDir: '.',
  fullyParallel: true,
  forbidOnly: !!process.env['CI'],
  retries: process.env['CI'] ? 1 : 0,
  reporter: process.env['CI'] ? 'github' : 'list',
  workers,
  use: {
    baseURL: `http://localhost:${phonePort}`,
    trace: process.env['CI'] || process.env['PW_TRACE'] ? 'retain-on-failure' : 'off',
  },
  webServer: {
    // --clear: Metro's cache outlives a release and would keep the old version in
    // expoConfig, which the Gateway's /meta then contradicts. CI passes
    // DROI_PREBUILT_WEB=1 after exporting with a version-keyed cache.
    command: prebuiltWeb
      ? `pnpm --filter @droi/mobile exec expo serve --port ${phonePort}`
      : `pnpm --filter @droi/mobile exec expo export --platform web --clear && pnpm --filter @droi/mobile exec expo serve --port ${phonePort}`,
    url: `http://localhost:${phonePort}`,
    reuseExistingServer: !process.env['CI'],
    timeout: 240_000,
  },
  projects: [
    {
      name: 'phone-app',
      // The iPhone's size and touch, in the Chromium the CI installs.
      use: { ...devices['iPhone 15'], defaultBrowserType: 'chromium' },
    },
  ],
})
