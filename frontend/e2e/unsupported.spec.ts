import { expect, test } from '@playwright/test';
import { watchPage } from './support';

test.use({ locale: 'de-DE' });

const MESSAGE_DE = 'Diese Seite kann in Ihrem Browser nicht angezeigt werden.';

test('a slow translation file does not show the browser message', async ({ page }) => {
    const watch = await watchPage(page);
    await page.route(/\/assets\/de-[^/]+\.js$/, async route => {
        await new Promise(resolve => setTimeout(resolve, 3_000));
        await route.continue();
    });
    await page.goto('login', { waitUntil: 'load' });
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Anmelden', { timeout: 10_000 });
    await expect(page.locator('#unsupported')).toBeHidden();
    await watch.expectClean();
});

test('a bundle that the browser cannot parse shows the message in the page language', async ({ page }) => {
    const watch = await watchPage(page);
    await page.route(/\/assets\/index-[^/]+\.js$/, route =>
        route.fulfill({ contentType: 'text/javascript', body: 'let let = ;' })
    );
    await page.goto('login', { waitUntil: 'load' });
    await expect(page.locator('#unsupported')).toBeVisible();
    await expect(page.locator('#unsupported')).toContainText(MESSAGE_DE);
    await expect(page.locator('html')).not.toHaveAttribute('data-app', /.*/);
    // The syntax error of the replaced bundle is the only expected error.
    expect(
        watch.consoleErrors.some(e => /SyntaxError/.test(e)),
        'the syntax error'
    ).toBe(true);
    await watch.expectClean(/SyntaxError/);
});

test.describe('without JavaScript', () => {
    test.use({ javaScriptEnabled: false });

    test('the noscript message is shown', async ({ page }) => {
        await page.goto('login');
        // The rendered text: the same message in the hidden #unsupported does
        // not count.
        await expect(page.locator('#unsupported')).toBeHidden();
        await expect(page.locator('body')).toContainText(MESSAGE_DE, { useInnerText: true });
    });
});
