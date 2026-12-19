import { defineConfig, devices, type PlaywrightTestOptions, type PlaywrightWorkerOptions } from '@playwright/test';
import { NO_RESET_URL, ROOT_URL, SUBPATH_URL } from './e2e/servers';

type Device = Partial<PlaywrightTestOptions & PlaywrightWorkerOptions>;

const browsers: { name: string; device: Device }[] = [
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

// The mobile devices run only the flows of e2e/mobile.spec.ts (the upload,
// the download page and the file request link page) on the server at the
// root.
const MOBILE_SPEC = /mobile\.spec\.ts$/;
const mobiles: { name: string; device: Device }[] = [
    { name: 'pixel-7', device: devices['Pixel 7'] },
    { name: 'iphone-15', device: devices['iPhone 15'] },
];

function server(publicURL: string, option?: '--smtp' | '--smtp-without-reset') {
    return {
        command: `node e2e/serve.mjs ${publicURL}${option ? ` ${option}` : ''}`,
        url: `${publicURL}/healthz`,
        reuseExistingServer: false,
        timeout: 30_000,
        gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
    };
}

/**
 * The projects of one device and site: the login of the administrator once
 * (e2e/auth.setup.ts), whose session the tests that need it reuse, and the
 * tests.
 */
function projects(name: string, device: Device, baseURL: string, tests: { testMatch?: RegExp; testIgnore?: RegExp }) {
    return [
        { name: `${name}-setup`, testMatch: /auth\.setup\.ts$/, use: { ...device, baseURL } },
        { name, dependencies: [`${name}-setup`], ...tests, use: { ...device, baseURL } },
    ];
}

export default defineConfig({
    testDir: 'e2e',
    fullyParallel: true,
    forbidOnly: true,
    retries: 0,
    reporter: [['list']],
    use: { trace: 'retain-on-failure', contextOptions: { reducedMotion: 'reduce' } },
    projects: [
        ...browsers.flatMap(({ name, device }) => [
            ...projects(name, device, `${ROOT_URL}/`, { testIgnore: MOBILE_SPEC }),
            ...projects(`${name}-subpath`, device, `${SUBPATH_URL}/`, { testIgnore: MOBILE_SPEC }),
        ]),
        ...mobiles.flatMap(({ name, device }) => projects(name, device, `${ROOT_URL}/`, { testMatch: MOBILE_SPEC })),
    ],
    webServer: [server(ROOT_URL, '--smtp'), server(SUBPATH_URL), server(NO_RESET_URL, '--smtp-without-reset')],
});
