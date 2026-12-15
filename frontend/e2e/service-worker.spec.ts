import { readFile } from 'node:fs/promises';
import { expect, test } from '@playwright/test';
import { UNKNOWN_SHARE, basePath, watchPage } from './support';

// The check of the download Service Worker (#sw-probe on the download page):
// registration under the CSP and Trusted Types, and saving 1 MiB of fixed
// data through it. The worker's requests are not routed or replaced.

// The probe runs on the download page of an unknown link, which answers 404.
const PROBE_PAGE = `s/${UNKNOWN_SHARE.token}#sw-probe`;
const PROBE_SIZE = 1024 * 1024;

/** The test data that the probe saves: byte i is i modulo 251. */
function probeData(): Buffer {
    const b = Buffer.alloc(PROBE_SIZE);
    for (let i = 0; i < b.length; i++) {
        b[i] = i % 251;
    }
    return b;
}

test.use({ locale: 'en-US' });

test('the worker registers through Trusted Types and activates in its scope', async ({ page }, info) => {
    const watch = await watchPage(page);
    await page.goto(PROBE_PAGE);
    const state = page.locator('[data-sw-state]');
    await expect(state).toHaveAttribute('data-sw-state', 'activated', { timeout: 15_000 });
    const scope = new URL(`${basePath(info)}/_sw/dl/`, page.url()).href;
    await expect(page.locator('[data-sw-scope]')).toHaveAttribute('data-sw-scope', scope);
    const registration = await page.evaluate(async s => {
        const reg = await navigator.serviceWorker.getRegistration(s);
        return {
            scope: reg?.scope,
            state: reg?.active?.state,
            script: reg?.active?.scriptURL,
            trustedTypes: typeof window.trustedTypes,
        };
    }, scope);
    expect(registration).toEqual({
        scope,
        state: 'activated',
        script: new URL(`${basePath(info)}/_sw/download.js`, page.url()).href,
        trustedTypes: 'object',
    });
    await watch.expectClean(UNKNOWN_SHARE.errors, UNKNOWN_SHARE.responses);
});

test('1 MiB is saved through the worker with the same content', async ({ page }) => {
    const watch = await watchPage(page);
    await page.goto(PROBE_PAGE);
    await expect(page.locator('[data-sw-state]')).toHaveAttribute('data-sw-state', 'activated', {
        timeout: 15_000,
    });
    const downloading = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Save test data' }).click();
    const download = await downloading;
    expect(download.suggestedFilename()).toBe('sw-probe.bin');
    const saved = await readFile(await download.path());
    expect(saved.length).toBe(PROBE_SIZE);
    expect(saved.equals(probeData())).toBe(true);
    await expect(page.locator('[data-sw-save]')).toHaveAttribute('data-sw-save', 'saved');
    await watch.expectClean(UNKNOWN_SHARE.errors, UNKNOWN_SHARE.responses);
});

test('without Trusted Types the worker registers with the URL string', async ({ page }) => {
    // A browser without Trusted Types ignores the Trusted Types directives of
    // the CSP and has no window.trustedTypes. The page is served with the rest
    // of its CSP; the worker's own requests are not routed.
    await page.route(/\/s\/[^/]+$/, async route => {
        const response = await route.fetch();
        const headers = response.headers();
        headers['content-security-policy'] = headers['content-security-policy']
            .split(';')
            .map(d => d.trim())
            .filter(d => !d.startsWith('require-trusted-types-for') && !d.startsWith('trusted-types'))
            .join('; ');
        await route.fulfill({ response, headers });
    });
    await page.addInitScript(() => {
        Object.defineProperty(window, 'trustedTypes', { value: undefined, configurable: true });
    });
    const watch = await watchPage(page);
    await page.goto(PROBE_PAGE);
    expect(await page.evaluate(() => window.trustedTypes)).toBeUndefined();
    await expect(page.locator('[data-sw-state]')).toHaveAttribute('data-sw-state', 'activated', {
        timeout: 15_000,
    });
    await watch.expectClean(UNKNOWN_SHARE.errors, UNKNOWN_SHARE.responses);
});
