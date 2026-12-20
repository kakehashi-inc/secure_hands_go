import { expect, test } from '@playwright/test';
import {
    adminTest,
    createUser,
    expectAccessible,
    fullWidth,
    hasMail,
    logIn,
    signedOutContext,
    sinkMails,
    watchPage,
} from './support';
import { NO_RESET_URL } from './servers';

test.use({ locale: 'en-US' });

adminTest('a user sets a new password with the link of the reset mail', async ({ page, browser }) => {
    adminTest.skip(!hasMail(adminTest.info()), 'the server under /share has no SMTP');
    const user = await createUser(page.request, { prefix: 'reset' });
    // A session from before the reset, which the reset ends.
    const before = await signedOutContext(browser, { locale: 'en-US' });
    const beforePage = await before.newPage();
    await logIn(beforePage, user);
    await expect(beforePage.getByRole('heading', { level: 1 })).toHaveText('Files');

    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await p.goto('login');
    await p.getByRole('link', { name: 'Forgot your password?' }).click();
    await expect(p).toHaveURL(/\/password\/forgot$/);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Reset your password');
    const loginId = p.getByLabel('Login ID', { exact: true });
    await expect(loginId).toHaveAttribute('autocomplete', 'username');
    await expect(p.getByText(/email/i)).toHaveCount(0);
    // A login ID typed in full-width characters is the same login ID.
    await loginId.fill(fullWidth(user.email));
    await p.getByRole('button', { name: 'Send the link' }).click();
    await expect(p.getByText('Your request has been received.')).toBeVisible();
    await expectAccessible(p);

    let link = '';
    await expect
        .poll(() => {
            const mail = sinkMails(adminTest.info()).find(m => m.to.includes(user.email));
            link = /\S+\/password\/reset#token=\S+/.exec(mail?.body ?? '')?.[0] ?? '';
            return link;
        })
        .not.toBe('');
    await p.goto(link);
    // The token leaves the address bar as soon as the page reads it.
    await expect(p).toHaveURL(/\/password\/reset$/);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Set a new password');
    const password = `${user.password}-reset`;
    await p.getByLabel('New password', { exact: true }).fill(password);
    await p.getByLabel('Confirm new password').fill(password);
    await expect(p.getByText(/email/i)).toHaveCount(0);
    await expectAccessible(p);
    await p.getByRole('button', { name: 'Set password' }).click();
    await expect(p).toHaveURL(/\/login$/);
    await expect(p.getByText('Your password has been set.')).toBeVisible();

    await logIn(p, { email: user.email, password });
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await watch.expectClean();
    await context.close();

    // The open page of the ended session moves to the login page by itself at any moment, so a new page of the same
    // browser opens the personal settings. It moves to the login page as soon as it finds the session ended, which may
    // be before it has loaded.
    await beforePage.close();
    const later = await before.newPage();
    await later.goto('account', { waitUntil: 'commit' });
    await expect(later).toHaveURL(/\/login\?next=/);
    await expect(later.getByRole('heading', { level: 1 })).toHaveText('Log in');
    await before.close();
});

test('a reset link with an unknown token says that it cannot be used', async ({ page }) => {
    test.skip(!hasMail(test.info()), 'the server under /share has no SMTP');
    const watch = await watchPage(page);
    await page.goto('password/reset#token=shp_unknown');
    await expect(page).toHaveURL(/\/password\/reset$/);
    await expect(page.getByText('This link cannot be used.')).toBeVisible();
    await page.getByRole('link', { name: 'Request a new link' }).click();
    await expect(page).toHaveURL(/\/password\/forgot$/);
    await watch.expectClean(/status of 404/, /^404 \S*\/api\/v1\/auth\/password-reset\/check$/);
});

test('with SMTP but password resets turned off the login page offers no password reset', async ({ page }) => {
    // The server of NO_RESET_URL serves no project; the projects at the root
    // check it once per browser.
    test.skip(!hasMail(test.info()), 'checked by the projects at the root');
    const watch = await watchPage(page);
    const checked = page.waitForResponse(res => res.url() === `${NO_RESET_URL}/api/v1/auth/password-reset`);
    await page.goto(`${NO_RESET_URL}/login`);
    expect(await (await checked).json()).toEqual({ available: false });
    await expect(page.getByRole('button', { name: 'Log in' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Forgot your password?' })).toHaveCount(0);
    await page.goto(`${NO_RESET_URL}/password/forgot`);
    await expect(page.getByText('This feature is unavailable.')).toBeVisible();
    await expect(page.getByLabel('Login ID', { exact: true })).toHaveCount(0);
    await watch.expectClean();
});

test('without SMTP the login page offers no password reset', async ({ page }) => {
    test.skip(hasMail(test.info()), 'the server at the root has SMTP');
    const watch = await watchPage(page);
    const checked = page.waitForResponse(res => new URL(res.url()).pathname.endsWith('/api/v1/auth/password-reset'));
    await page.goto('login');
    await checked;
    await expect(page.getByRole('button', { name: 'Log in' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Forgot your password?' })).toHaveCount(0);
    await page.goto('password/forgot');
    await expect(page.getByText('This feature is unavailable.')).toBeVisible();
    await expect(page.getByLabel('Login ID', { exact: true })).toHaveCount(0);
    await watch.expectClean();
});

test.describe('ja', () => {
    test.use({ locale: 'ja-JP' });

    test('the password reset page asks for the login ID without the words for an email address', async ({ page }) => {
        test.skip(!hasMail(test.info()), 'the server under /share has no SMTP');
        const watch = await watchPage(page);
        let requests = 0;
        page.on('request', req => {
            if (req.method() === 'POST' && new URL(req.url()).pathname.endsWith('/api/v1/auth/password-reset')) {
                requests++;
            }
        });
        await page.goto('password/forgot');
        await expect(page.locator('html')).toHaveAttribute('lang', 'ja');
        const loginId = page.getByLabel('ログイン ID', { exact: true });
        const send = page.getByRole('button', { name: 'リンクを送る' });
        // An empty login ID is refused on the page; any other value goes to
        // the server, which checks it.
        await send.click();
        await expect(page.getByText('入力してください。', { exact: true })).toBeVisible();
        expect(requests).toBe(0);
        await loginId.fill('not-a-login-id');
        await send.click();
        await expect(page.getByText('ログイン ID の形が正しくありません。')).toBeVisible();
        await expect(page.getByText('メールアドレス')).toHaveCount(0);
        expect(requests).toBe(1);
        await expectAccessible(page);
        await watch.expectClean(/status of 400/, /^400 \S*\/api\/v1\/auth\/password-reset$/);
    });
});
