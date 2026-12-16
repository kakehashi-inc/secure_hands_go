import { expect } from '@playwright/test';
import {
    ADMIN,
    adminTest as test,
    createUser,
    expectAccessible,
    expectNoSideScroll,
    logIn,
    loginReturningTo,
    signedOutContext,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

/** The pages after login of the administrator with their headings and a text that shows they loaded. */
const PAGES = [
    { path: 'files', heading: 'Files', loaded: 'Files' },
    { path: 'api-keys', heading: 'API keys', loaded: 'Keys shown' },
    { path: 'account/preferences', heading: 'Personal settings', loaded: 'Your groups' },
    { path: 'account/security', heading: 'Personal settings', loaded: 'This browser' },
    { path: 'admin/users', heading: 'Users', loaded: ADMIN.email },
    { path: 'admin/groups', heading: 'Groups', loaded: 'Show deleted' },
    { path: 'admin/settings/general', heading: 'Settings', loaded: 'Public URL' },
    { path: 'admin/settings/mail', heading: 'Settings', loaded: 'Test mail' },
    { path: 'admin/settings/storage', heading: 'Settings', loaded: 'Data directory' },
    { path: 'admin/status', heading: 'Status', loaded: 'Go version' },
    { path: 'admin/logs', heading: 'Logs', loaded: /^[\d,]+ records$/ },
    { path: 'admin/logs/privacy', heading: 'Personal data requests', loaded: 'Conditions' },
    { path: 'no/such/page', heading: 'Page not found', loaded: 'Return to files' },
];

for (const { path, heading, loaded } of PAGES) {
    test(`/${path} after login runs under the CSP without errors`, async ({ page }) => {
        const watch = await watchPage(page);
        await page.goto(path);
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading);
        await expect(page.getByText(loaded).filter({ visible: true }).first()).toBeVisible();
        await expect(page.getByRole('button', { name: ADMIN.displayName })).toBeVisible();
        await watch.expectClean();
    });

    for (const colorScheme of ['light', 'dark'] as const) {
        test(`/${path} after login passes axe in the ${colorScheme} theme`, async ({ page }) => {
            await page.emulateMedia({ colorScheme });
            await page.goto(path);
            await expect(page.getByText(loaded).filter({ visible: true }).first()).toBeVisible();
            await expect(page.locator('html')).toHaveAttribute('data-theme', colorScheme);
            await expectAccessible(page);
        });
    }

    test(`/${path} after login fits a 320 px wide screen`, async ({ page }) => {
        await page.setViewportSize({ width: 320, height: 640 });
        await page.goto(path);
        await expect(page.getByText(loaded).filter({ visible: true }).first()).toBeVisible();
        await expectNoSideScroll(page);
    });
}

test('the server puts the theme and the session in the page', async ({ page }) => {
    await page.goto('files');
    await expect(page.locator('meta[name="sh-signed-in"]')).toHaveAttribute('content', 'true');
    await expect(page.locator('meta[name="sh-theme"]')).toHaveAttribute('content', 'auto');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
});

test('the login page goes on to next when a session exists', async ({ page }) => {
    await page.goto(loginReturningTo(test.info(), 'account/security'));
    await expect(page).toHaveURL(/\/account\/security$/);
    await page.goto('login?next=%2F%2Fexample.com%2F');
    await expect(page).toHaveURL(/\/files$/);
});

test('the menu shows the administration and its bottom links', async ({ page }) => {
    await page.goto('files');
    const menu = page.getByRole('navigation', { name: 'Menu' });
    await expect(menu.getByRole('link', { name: 'Files' })).toHaveAttribute('aria-current', 'page');
    await expect(menu.getByRole('link', { name: 'API keys' })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Users' })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Groups' })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Settings', exact: true })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Status' })).toBeVisible();
    await expect(menu.getByRole('link', { name: 'Logs' })).toBeVisible();
    await expect(page.getByText(/^Version /)).toBeVisible();
    await expect(page.getByRole('link', { name: 'API specification' })).toHaveAttribute(
        'href',
        /\/api\/v1\/openapi\.json$/
    );
    await expect(page.getByRole('link', { name: 'Licenses' })).toHaveAttribute(
        'href',
        /\/legal\/THIRD_PARTY_LICENSES\.txt$/
    );
});

test('the drawer holds the menu below the lg width', async ({ page }) => {
    const watch = await watchPage(page);
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto('files');
    await page.getByRole('button', { name: 'Open menu' }).click();
    const drawer = page.getByRole('dialog', { name: 'Menu' });
    await expect(drawer).toBeVisible();
    await expectAccessible(page);
    await drawer.getByRole('link', { name: 'Users' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Users');
    await expect(drawer).toBeHidden();
    await watch.expectClean();
});

test('the user menu switches the theme', async ({ page, browser }) => {
    const user = await createUser(page.request, { prefix: 'theme' });
    const context = await signedOutContext(browser, { locale: 'en-US', colorScheme: 'light' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user);
    const menuButton = p.getByRole('button', { name: user.email.replace(/@.*/, '') });
    await menuButton.click();
    await expect(p.getByRole('link', { name: 'Personal settings' })).toBeVisible();
    await p.getByRole('button', { name: 'Dark' }).click();
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(p.getByRole('button', { name: 'Dark' })).toHaveAttribute('aria-pressed', 'true');
    await p.reload();
    await expect(p.locator('meta[name="sh-theme"]')).toHaveAttribute('content', 'dark');
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'dark');
    await menuButton.click();
    await p.getByRole('button', { name: 'Automatic' }).click();
    await expect(p.locator('html')).toHaveAttribute('data-theme', 'light');
    await p.keyboard.press('Escape');
    await expect(p.getByRole('button', { name: 'Automatic' })).toBeHidden();
    await watch.expectClean();
    await context.close();
});
