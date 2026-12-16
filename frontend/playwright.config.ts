import { defineConfig, devices, type PlaywrightTestOptions, type PlaywrightWorkerOptions } from '@playwright/test';

// Two servers of the same build: one at the root of the origin that sends its
// mail to tools/smtpsink and offers password resets, and one under the base
// path /share without SMTP.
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

function server(publicURL: string, smtp: boolean) {
    return {
        command: `node e2e/serve.mjs ${publicURL}${smtp ? ' --smtp' : ''}`,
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
    // Each project first logs in the administrator once (e2e/auth.setup.ts);
    // the tests that need the session reuse it.
    projects: browsers.flatMap(({ name, device }) =>
        [
            { name, baseURL: `${ROOT_URL}/` },
            { name: `${name}-subpath`, baseURL: `${SUBPATH_URL}/` },
        ].flatMap(p => [
            { name: `${p.name}-setup`, testMatch: /auth\.setup\.ts$/, use: { ...device, baseURL: p.baseURL } },
            { name: p.name, dependencies: [`${p.name}-setup`], use: { ...device, baseURL: p.baseURL } },
        ])
    ),
    webServer: [server(ROOT_URL, true), server(SUBPATH_URL, false)],
});
