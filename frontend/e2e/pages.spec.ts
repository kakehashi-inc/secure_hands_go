import { expect, test } from '@playwright/test';
import { UNKNOWN_SHARE, expectAccessible, expectNoSideScroll, watchPage } from './support';

// The download page of an unknown link answers 404, as its public API does.
const PAGES: { path: string; heading: string; expected?: { errors: RegExp; responses: RegExp } }[] = [
    { path: 'login', heading: 'Log in' },
    { path: `s/${UNKNOWN_SHARE.token}`, heading: 'Download file', expected: UNKNOWN_SHARE },
    { path: 'no/such/page', heading: 'Page not found' },
    { path: 'legal', heading: 'Open source licenses' },
];

test.use({ locale: 'en-US' });

for (const { path, heading, expected } of PAGES) {
    test(`/${path} runs under the CSP without errors`, async ({ page }) => {
        const watch = await watchPage(page);
        await page.goto(path);
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading);
        await expect(page.locator('html')).toHaveAttribute('data-app', 'ready');
        await expect(page.locator('#unsupported')).toBeHidden();
        await watch.expectClean(expected?.errors, expected?.responses);
    });

    for (const colorScheme of ['light', 'dark'] as const) {
        test(`/${path} follows the ${colorScheme} OS theme and passes axe`, async ({ page }) => {
            await page.emulateMedia({ colorScheme });
            await page.goto(path);
            await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading);
            await expect(page.locator('html')).toHaveAttribute('data-theme', colorScheme);
            await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute(
                'content',
                colorScheme === 'dark' ? '#0b0f17' : '#f8fafc'
            );
            await expectAccessible(page);
        });
    }

    test(`/${path} fits a 320 px wide screen`, async ({ page }) => {
        await page.setViewportSize({ width: 320, height: 640 });
        await page.goto(path);
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading);
        await expectNoSideScroll(page);
    });
}

test('/legal shows the copyright holder, the license texts and the third-party software', async ({ page }) => {
    const watch = await watchPage(page);
    await page.goto('login');
    await page.getByRole('contentinfo').getByRole('link', { name: 'Licenses' }).click();
    await expect(page).toHaveURL(/\/legal$/);
    await expect(page.getByRole('heading', { level: 2, name: 'SecureHands' })).toBeVisible();
    await expect(page.getByText(/^Copyright 2026 \S/)).toBeVisible();
    await expect(page.getByText('SecureHands is licensed under the Apache License, Version 2.0.')).toBeVisible();
    for (const name of ['LICENSE.txt', 'NOTICE.txt', 'THIRD_PARTY_LICENSES.txt']) {
        await expect(page.getByRole('link', { name, exact: true })).toHaveAttribute(
            'href',
            new RegExp(`/legal/${name.replace('.', '\\.')}$`)
        );
    }
    const go = page.locator('details').filter({ hasText: 'Go (runtime and standard library)' });
    await expect(go.getByText('Copyright 2009 The Go Authors.')).toBeHidden();
    await go.locator('summary').click();
    await expect(go.getByText('Copyright 2009 The Go Authors.')).toBeVisible();
    await expect(page.getByText('QR Code is registered trademark of DENSO WAVE INCORPORATED.')).toBeVisible();
    await expect(page.getByText(/SecureHands v?\d/)).toHaveCount(0);
    await watch.expectClean();
});

test('the theme follows a change of the OS preference', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'light' });
    await page.goto('login');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await page.emulateMedia({ colorScheme: 'dark' });
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute('content', '#0b0f17');
});

test('a page after login opens the login page with next without asking the API', async ({ page }) => {
    const watch = await watchPage(page);
    const apiCalls: string[] = [];
    // The login page itself only asks whether the password reset is
    // available, to show its link.
    page.on('request', req => {
        if (req.url().includes('/api/') && !req.url().endsWith('/api/v1/auth/password-reset')) {
            apiCalls.push(req.url());
        }
    });
    await page.goto('admin/users?q=a');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Log in');
    expect(new URL(page.url()).searchParams.get('next')).toMatch(/\/admin\/users\?q=a$/);
    await expect(page).toHaveTitle('Log in - SecureHands');
    expect(apiCalls).toEqual([]);
    await watch.expectClean();
});

test('the root opens the login page without a session', async ({ page }) => {
    await page.goto('');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Log in');
});

test('the not-found page links to the files', async ({ page }) => {
    await page.goto('no/such/page');
    await page.getByRole('link', { name: 'Return to files' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Log in');
});
