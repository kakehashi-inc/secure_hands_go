import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { watchPage } from './support';

const PAGES = [
    { path: 'login', heading: 'Log in' },
    { path: 'files', heading: 'Files' },
    { path: 's/0123456789abcdef', heading: 'Download file' },
];

test.use({ locale: 'en-US' });

for (const { path, heading } of PAGES) {
    test(`/${path} runs under the CSP without errors`, async ({ page }) => {
        const watch = await watchPage(page);
        await page.goto(path);
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading);
        await expect(page.locator('html')).toHaveAttribute('data-app', 'ready');
        await expect(page.locator('#unsupported')).toBeHidden();
        await watch.expectClean();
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
            const result = await new AxeBuilder({ page })
                .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
                .analyze();
            expect(result.violations).toEqual([]);
        });
    }
}

test('the theme follows a change of the OS preference', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'light' });
    await page.goto('login');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await page.emulateMedia({ colorScheme: 'dark' });
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute('content', '#0b0f17');
});

test('the root opens the files page', async ({ page }) => {
    await page.goto('');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Files');
    await expect(page).toHaveURL(/\/files$/);
    await expect(page).toHaveTitle('Files - SecureHands');
});

test('an unknown path shows the not-found page', async ({ page }) => {
    await page.goto('no/such/page');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Page not found');
    await page.getByRole('link', { name: 'Return to files' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Files');
});
