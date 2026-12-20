import { expect } from '@playwright/test';
import languages from '../src/i18n/languages.json' with { type: 'json' };
import {
    adminTest as test,
    apiSession,
    createUser,
    expectAccessible,
    fullWidth,
    hasMail,
    logIn,
    loginReturningTo,
    signedOutContext,
    sinkMails,
    uniqueEmail,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

test('personal settings save the name, the theme, the time zone and the language', async ({ page, browser }) => {
    const user = await createUser(page.request, { prefix: 'prefs' });
    const context = await signedOutContext(browser, { locale: 'en-US', colorScheme: 'light' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await p.goto('account/access');
    await expect(p.getByText('You do not belong to any group.')).toBeVisible();
    await p.goto('account');

    const name = p.getByLabel('Display name');
    await name.fill('');
    await expect(p.getByText('Enter 1 to 100 characters.')).toBeVisible();
    await name.fill('Hanako Test');
    await expect(p.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    await expect(p.getByRole('button', { name: 'Hanako Test' })).toBeVisible();

    // The theme follows the device until the user chooses one.
    await expect(p.getByRole('radio', { name: 'Automatic' })).toBeChecked();
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'light');
    await p.emulateMedia({ colorScheme: 'dark' });
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');
    await p.emulateMedia({ colorScheme: 'light' });
    await p.getByRole('radio', { name: 'Dark' }).check();
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');

    await p.getByLabel('Time zone').selectOption('Asia/Tokyo');
    await expect.poll(async () => (await (await p.request.get('api/v1/me')).json()).timezone).toBe('Asia/Tokyo');

    // Every language other than ja and en is marked as machine translated
    // in the language of the page.
    const choices = await p
        .getByLabel('Language')
        .locator('option')
        .evaluateAll(options => options.map(o => `${o.getAttribute('value')}=${o.textContent}`));
    expect(choices).toEqual(
        languages.map(l => `${l.code}=${l.status === 'machine' ? `${l.name} (machine translation)` : l.name}`)
    );
    await p.getByLabel('Language').selectOption('ja');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('個人設定');
    await expect(p.locator('html')).toHaveAttribute('lang', 'ja');

    await p.reload();
    await expect(p.locator('html')).toHaveAttribute('lang', 'ja');
    await expect(p.getByLabel('言語', { exact: true }).locator('option[value="de"]')).toHaveText('Deutsch（機械翻訳）');
    await expect(p.getByLabel('言語', { exact: true }).locator('option[value="en"]')).toHaveText('English');
    await expect(p.locator('meta[name="sh-theme"]')).toHaveAttribute('content', 'dark');
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(p.getByLabel('名前')).toHaveValue('Hanako Test');
    await expectAccessible(p);
    await watch.expectClean();
    await context.close();
});

test('a name that was just typed is saved also when the page is left at once', async ({ page, browser }) => {
    const user = await createUser(page.request, { prefix: 'leaving' });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await p.goto('account');
    await p.getByLabel('Display name').fill('Left At Once');
    await p.getByRole('link', { name: 'Logged-in devices' }).click();
    await expect(p.getByRole('button', { name: 'Left At Once' })).toBeVisible();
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
    await expect(menu.getByRole('link', { name: 'Logs' })).toHaveCount(0);
    await p.goto('admin/users');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('You do not have permission to view this page');
    await p.goto('admin/logs');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('You do not have permission to view this page');
    await expect(p.getByRole('link', { name: 'Return to files' })).toBeVisible();
    await p.goto('api-keys');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('You do not have permission to view this page');
    await expectAccessible(p);
    await watch.expectClean();
    await context.close();
});

test('personal settings offer the email address change or its guidance and end other sessions', async ({
    page,
    browser,
}) => {
    const user = await createUser(page.request, { prefix: 'sessions' });
    const other = await signedOutContext(browser, { locale: 'en-US' });
    const otherPage = await other.newPage();
    await logIn(otherPage, user);
    await expect(otherPage.getByRole('heading', { level: 1 })).toHaveText('Files');

    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user, loginReturningTo(test.info(), 'account'));
    const email = p.getByRole('group', { name: 'Email address' });
    await expect(email).toContainText(user.email);
    if (hasMail(test.info())) {
        await expect(email.getByRole('button', { name: 'Change' })).toBeVisible();
    } else {
        await expect(email.getByText('Ask an administrator to change your email address.')).toBeVisible();
        await expect(email.getByRole('button', { name: 'Change' })).toHaveCount(0);
    }
    await p.getByRole('link', { name: 'Logged-in devices' }).click();
    await expect(p.getByRole('heading', { level: 2, name: 'Browser sessions' })).toBeVisible();
    await expect(p.getByText('This browser', { exact: true }).filter({ visible: true })).toBeVisible();
    await p.getByRole('button', { name: 'Log out all other sessions' }).click();
    await p.getByRole('dialog').getByRole('button', { name: 'Log out all other sessions' }).click();
    await expect(p.getByText('All other sessions have been logged out')).toBeVisible();
    await expect(p.getByRole('button', { name: 'Log out all other sessions' })).toHaveCount(0);
    await watch.expectClean();

    // The open page of the ended session moves to the login page by itself at any moment, so a new page of the same
    // browser opens the personal settings. It moves to the login page as soon as it finds the session ended, which may
    // be before it has loaded.
    await otherPage.close();
    const later = await other.newPage();
    await later.goto('account', { waitUntil: 'commit' });
    await expect(later.getByRole('heading', { level: 1 })).toHaveText('Log in');
    await context.close();
    await other.close();
});

test('a user changes the email address with the code sent to the new address', async ({ page, browser }) => {
    test.skip(!hasMail(test.info()), 'the server under /share has no SMTP');
    const user = await createUser(page.request, { prefix: 'email-change' });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user, loginReturningTo(test.info(), 'account'));
    const email = p.getByRole('group', { name: 'Email address' });
    await expect(email).toContainText(user.email);
    await (await apiSession(p.request, user.password)).reauth();

    const next = uniqueEmail('email-changed');
    await email.getByRole('button', { name: 'Change' }).click();
    await p.getByLabel('New email address').fill(next);
    await p.getByRole('button', { name: 'Send verification code' }).click();
    await expect(p.getByRole('dialog').getByText(`A verification code has been sent to ${next}.`)).toBeVisible();
    let code = '';
    await expect
        .poll(() => {
            const mail = sinkMails(test.info()).find(m => m.to.includes(next));
            code = /Verification code: (\d{6})/.exec(mail?.body ?? '')?.[1] ?? '';
            return code;
        })
        .not.toBe('');
    await expectAccessible(p);

    // A code typed in full-width digits is the same code.
    await p.getByLabel('Verification code').fill(fullWidth(code));
    await p.getByRole('button', { name: 'Confirm and change' }).click();
    await expect(p.getByText('Your email address has been changed')).toBeVisible();
    await expect(p.getByRole('dialog')).toBeHidden();
    await expect(email.getByText(next, { exact: true })).toBeVisible();
    await watch.expectClean();
    await context.close();
});
