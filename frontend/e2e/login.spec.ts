import { expect, test } from '@playwright/test';
import {
    adminTest,
    createUser,
    expectAccessible,
    logIn,
    loginReturningTo,
    signedOutContext,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

test('the login page asks for the login ID and the password without placeholders', async ({ page }) => {
    const watch = await watchPage(page);
    let requests = 0;
    page.on('request', req => {
        if (req.url().includes('/api/v1/auth/login')) {
            requests++;
        }
    });
    await page.goto('login');
    const loginId = page.getByLabel('Login ID', { exact: true });
    await expect(loginId).toHaveAttribute('autocomplete', 'username');
    await expect(loginId).toHaveAttribute('inputmode', 'email');
    await expect(loginId).toHaveAttribute('type', 'text');
    await expect(page.locator('input[placeholder]')).toHaveCount(0);
    await expect(page.getByText(/email/i)).toHaveCount(0);
    await page.getByRole('button', { name: 'Log in' }).click();
    await expect(page.getByText('Enter a value.')).toHaveCount(2);
    await expect(loginId).toHaveAttribute('aria-invalid', 'true');
    expect(requests).toBe(0);
    await expectAccessible(page);
    await watch.expectClean();
});

test.describe('ja', () => {
    test.use({ locale: 'ja-JP' });

    test('the login page asks for the login ID and the password in Japanese without placeholders', async ({ page }) => {
        const watch = await watchPage(page);
        await page.goto('login');
        await expect(page.locator('html')).toHaveAttribute('lang', 'ja');
        await expect(page.getByLabel('ログイン ID', { exact: true })).toHaveAttribute('autocomplete', 'username');
        await expect(page.getByLabel('パスワード', { exact: true })).toHaveAttribute('type', 'password');
        await expect(page.locator('input[placeholder]')).toHaveCount(0);
        await expect(page.getByText('メールアドレス')).toHaveCount(0);
        await expectAccessible(page);
        await watch.expectClean();
    });
});

test('a wrong password is refused with one message', async ({ page }) => {
    const watch = await watchPage(page);
    await logIn(page, { email: 'nobody@example.com', password: 'wrong-password-1' });
    const alerts = page.getByRole('alert').filter({ hasText: /\S/ });
    await expect(alerts).toHaveCount(1);
    await expect(alerts).toContainText('The login ID or the password is incorrect.');
    expect(watch.failedResponses).toEqual([expect.stringMatching(/^401 .*\/api\/v1\/auth\/login$/)]);
});

adminTest.describe('with users created by the administrator', () => {
    adminTest('a new user changes the password first and sees the API keys', async ({ page, browser }) => {
        const user = await createUser(page.request, { prefix: 'first-login', mustChange: true });
        const context = await signedOutContext(browser, { locale: 'en-US' });
        const userPage = await context.newPage();
        const watch = await watchPage(userPage);
        await logIn(userPage, user, loginReturningTo(adminTest.info(), 'account/security'));
        await expect(userPage.getByRole('heading', { level: 1 })).toHaveText('Change password');
        await expect(userPage).toHaveURL(/\/password\/change$/);
        await expectAccessible(userPage);
        await userPage.goto('admin/users');
        await expect(userPage).toHaveURL(/\/password\/change$/);
        await userPage.getByLabel('Current password').fill(user.password);
        await userPage.getByLabel('New password', { exact: true }).fill(`${user.password}-new`);
        await userPage.getByLabel('Confirm new password').fill(`${user.password}-other`);
        await userPage.getByRole('button', { name: 'Change password' }).click();
        await expect(userPage.getByText('The passwords do not match.')).toBeVisible();
        await userPage.getByLabel('Confirm new password').fill(`${user.password}-new`);
        await userPage.getByRole('button', { name: 'Change password' }).click();
        await expect(userPage.getByRole('status').filter({ hasText: 'Your password has been changed.' })).toBeVisible();
        await expect(userPage.getByText('You have no active API keys.')).toBeVisible();
        await userPage.getByRole('link', { name: 'Continue to files' }).click();
        await expect(userPage.getByRole('heading', { level: 1 })).toHaveText('Files');
        await watch.expectClean();
        await context.close();
    });

    adminTest('the login outlives the browser only when the user chooses so', async ({ page, browser }) => {
        const user = await createUser(page.request, { prefix: 'remember' });
        for (const remember of [false, true]) {
            const context = await signedOutContext(browser, { locale: 'en-US' });
            const userPage = await context.newPage();
            const watch = await watchPage(userPage);
            await userPage.goto('login');
            const stay = userPage.getByRole('checkbox', { name: 'Stay logged in' });
            await expect(stay).not.toBeChecked();
            await userPage.getByLabel('Login ID', { exact: true }).fill(user.email);
            await userPage.getByLabel('Password', { exact: true }).fill(user.password);
            await stay.setChecked(remember);
            await userPage.getByRole('button', { name: 'Log in' }).click();
            await expect(userPage.getByRole('heading', { level: 1 })).toHaveText('Files');
            const session = (await context.cookies()).find(c => c.name.endsWith('sh_session'));
            // A cookie without an expiry has the time -1.
            expect((session?.expires ?? 0) > 0).toBe(remember);
            expect(session?.expires === -1).toBe(!remember);
            await watch.expectClean();
            await context.close();
        }
    });

    adminTest('logging out in one tab ends the session in the other tabs', async ({ page, browser }) => {
        const user = await createUser(page.request, { prefix: 'logout' });
        const context = await signedOutContext(browser, { locale: 'en-US' });
        const first = await context.newPage();
        await logIn(first, user);
        await expect(first.getByRole('heading', { level: 1 })).toHaveText('Files');
        const second = await context.newPage();
        await second.goto('account/preferences');
        await expect(second.getByRole('heading', { level: 1 })).toHaveText('Personal settings');
        await first.getByRole('button', { name: user.email.replace(/@.*/, '') }).click();
        await first.getByRole('button', { name: 'Log out' }).click();
        await expect(first.getByRole('heading', { level: 1 })).toHaveText('Log in');
        await expect(second.getByRole('heading', { level: 1 })).toHaveText('Log in');
        await context.close();
    });
});
