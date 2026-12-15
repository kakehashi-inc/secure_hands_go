import { expect } from '@playwright/test';
import {
    adminTest as test,
    createUser,
    expectAccessible,
    logIn,
    loginReturningTo,
    signedOutContext,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

test('personal settings save the display name, the language and the theme', async ({ page, browser }) => {
    const user = await createUser(page.request, { prefix: 'prefs' });
    const context = await signedOutContext(browser, { locale: 'en-US', colorScheme: 'light' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await p.goto('account');
    await expect(p).toHaveURL(/\/account\/preferences$/);
    await expect(p.getByText('You do not belong to any group.')).toBeVisible();

    const name = p.getByLabel('Display name');
    await name.fill('');
    await expect(p.getByText('Enter 1 to 100 characters.')).toBeVisible();
    await name.fill('Hanako Test');
    await expect(p.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    await expect(p.getByRole('button', { name: 'Hanako Test' })).toBeVisible();

    await p.getByRole('radio', { name: 'Dark' }).check();
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');

    await p.getByLabel('Search time zones').fill('tokyo');
    await p.getByRole('listbox', { name: 'Time zone' }).selectOption('Asia/Tokyo');
    await expect.poll(async () => (await (await p.request.get('api/v1/me')).json()).timezone).toBe('Asia/Tokyo');

    await p.getByLabel('Language').selectOption('ja');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('個人設定');
    await expect(p.locator('html')).toHaveAttribute('lang', 'ja');

    await p.reload();
    await expect(p.locator('html')).toHaveAttribute('lang', 'ja');
    await expect(p.locator('meta[name="sh-theme"]')).toHaveAttribute('content', 'dark');
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(p.getByLabel('表示名')).toHaveValue('Hanako Test');
    await expectAccessible(p);
    await watch.expectClean();
    await context.close();
});

test('a user without administration sees no administration and the forbidden page', async ({ page, browser }) => {
    const user = await createUser(page.request, { prefix: 'plain', permissions: [] });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user);
    const menu = p.getByRole('navigation', { name: 'Menu' });
    await expect(menu.getByRole('link', { name: 'Files' })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Users' })).toHaveCount(0);
    await expect(menu.getByRole('link', { name: 'API keys' })).toHaveCount(0);
    await p.goto('admin/users');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('You do not have permission to view this page');
    await expect(p.getByRole('link', { name: 'Return to files' })).toBeVisible();
    await p.goto('api-keys');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('You do not have permission to view this page');
    await expectAccessible(p);
    await watch.expectClean();
    await context.close();
});

test('the security page shows the email address guidance and ends other sessions', async ({ page, browser }) => {
    const user = await createUser(page.request, { prefix: 'sessions' });
    const other = await signedOutContext(browser, { locale: 'en-US' });
    const otherPage = await other.newPage();
    await logIn(otherPage, user);
    await expect(otherPage.getByRole('heading', { level: 1 })).toHaveText('Files');

    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user, loginReturningTo(test.info(), 'account/security'));
    await expect(p.getByRole('heading', { level: 2, name: 'Browser sessions' })).toBeVisible();
    await expect(p.getByText('Ask an administrator to change your email address.')).toBeVisible();
    await expect(p.getByText('This browser').filter({ visible: true })).toBeVisible();
    await p.getByRole('button', { name: 'Log out all other sessions' }).click();
    await p.getByRole('dialog').getByRole('button', { name: 'Log out all other sessions' }).click();
    await expect(p.getByText('All other sessions have been logged out')).toBeVisible();
    await expect(p.getByRole('button', { name: 'Log out all other sessions' })).toHaveCount(0);
    await watch.expectClean();

    await otherPage.goto('account/preferences');
    await expect(otherPage.getByRole('heading', { level: 1 })).toHaveText('Log in');
    await context.close();
    await other.close();
});
