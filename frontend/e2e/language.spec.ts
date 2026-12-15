import { expect, test } from '@playwright/test';
import { watchPage } from './support';

test.describe('ja', () => {
    test.use({ locale: 'ja-JP' });

    test('pages open in Japanese without the machine translation note', async ({ page }) => {
        await page.goto('login');
        await expect(page.locator('html')).toHaveAttribute('lang', 'ja');
        await expect(page.getByRole('heading', { level: 1 })).toHaveText('ログイン');
        await expect(page).toHaveTitle('ログイン - SecureHands');
        await expect(page.getByText('この画面は機械翻訳で表示しています')).toHaveCount(0);
    });
});

test.describe('de', () => {
    test.use({ locale: 'de-DE' });

    test('a machine-translated language is loaded and marked', async ({ page }) => {
        const watch = await watchPage(page);
        await page.goto('s/0123456789abcdef');
        await expect(page.locator('html')).toHaveAttribute('lang', 'de');
        await expect(page.getByRole('heading', { level: 1 })).toHaveText('Datei herunterladen');
        await expect(page).toHaveTitle('Datei herunterladen - SecureHands');
        await expect(page.getByText('Diese Seite wird maschinell übersetzt angezeigt')).toBeVisible();
        await watch.expectClean();
    });
});

test.describe('zh-TW', () => {
    test.use({ locale: 'zh-TW' });

    test('Traditional Chinese is chosen for Taiwan', async ({ page }) => {
        await page.goto('login');
        await expect(page.locator('html')).toHaveAttribute('lang', 'zh-Hant');
        await expect(page.getByRole('heading', { level: 1 })).toHaveText('登入');
    });
});

test.describe('unsupported language', () => {
    test.use({ locale: 'nb-NO' });

    test('falls back to English', async ({ page }) => {
        await page.goto('login');
        await expect(page.locator('html')).toHaveAttribute('lang', 'en');
        await expect(page.getByRole('heading', { level: 1 })).toHaveText('Log in');
    });
});
