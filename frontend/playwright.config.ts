import { defineConfig, devices, type PlaywrightTestOptions, type PlaywrightWorkerOptions } from '@playwright/test';

// Two servers of the same build: one at the root of the origin and one under
// the base path /share.
const ROOT_URL = 'http://127.0.0.1:18080';
const SUBPATH_URL = 'http://127.0.0.1:18081/share';

const browsers: { name: string; device: Partial<PlaywrightTestOptions & PlaywrightWorkerOptions> }[] = [
    { name: 'chromium', device: devices['Desktop Chrome'] },
    { name: 'firefox', device: devices['Desktop Firefox'] },
    { name: 'webkit', device: devices['Desktop Safari'] },
];

// SECURE_HANDS_E2E_CHROME, the path of a Google Chrome executable, adds the
// same tests in that browser.
const chrome = process.env.SECURE_HANDS_E2E_CHROME;
if (chrome) {
    browsers.push({
        name: 'chrome',
        device: { ...devices['Desktop Chrome'], launchOptions: { executablePath: chrome } },
    });
}

function server(publicURL: string) {
    return {
        command: `node e2e/serve.mjs ${publicURL}`,
        url: `${publicURL}/healthz`,
        reuseExistingServer: false,
        timeout: 30_000,
        gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
    };
}

export default defineConfig({
    testDir: 'e2e',
    fullyParallel: true,
    forbidOnly: true,
    retries: 0,
    reporter: [['list']],
    use: { trace: 'retain-on-failure' },
    projects: browsers.flatMap(({ name, device }) => [
        { name, use: { ...device, baseURL: `${ROOT_URL}/` } },
        { name: `${name}-subpath`, use: { ...device, baseURL: `${SUBPATH_URL}/` } },
    ]),
    webServer: [server(ROOT_URL), server(SUBPATH_URL)],
});
