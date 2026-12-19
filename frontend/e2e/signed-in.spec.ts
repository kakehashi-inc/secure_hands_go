import { expect, type Page } from '@playwright/test';
import {
    ADMIN,
    adminStateFile,
    adminTest as test,
    expectAccessible,
    expectFitsEveryWidth,
    loginReturningTo,
    uploadPanel,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

/** The pages after login of the administrator with their headings and a text that shows they loaded. */
const PAGES = [
    { path: 'files', heading: 'Files', loaded: 'Files' },
    { path: 'api-keys', heading: 'API keys', loaded: 'Show the keys of all users' },
    { path: 'account', heading: 'Personal settings', loaded: 'Profile' },
    { path: 'account/sessions', heading: 'Personal settings', loaded: 'This browser' },
    { path: 'account/access', heading: 'Personal settings', loaded: 'Your groups' },
    { path: 'account/e2e', heading: 'Personal settings', loaded: 'Create E2E key' },
    { path: 'requests', heading: 'File requests', loaded: 'Create link' },
    { path: 'admin/users', heading: 'Users', loaded: ADMIN.email },
    { path: 'admin/groups', heading: 'Groups', loaded: 'Show deleted' },
    { path: 'admin/settings/general', heading: 'Settings', loaded: 'Public URL' },
    { path: 'admin/settings/branding', heading: 'Settings', loaded: 'Site name' },
    { path: 'admin/settings/uploads', heading: 'Settings', loaded: 'Maximum file size' },
    { path: 'admin/settings/security', heading: 'Settings', loaded: 'Minimum password length' },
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

    test(`/${path} after login fits every width from a phone to a large screen`, async ({ page }) => {
        await page.goto(path);
        await expect(page.getByText(loaded).filter({ visible: true }).first()).toBeVisible();
        await expectFitsEveryWidth(page);
    });
}

test('the server puts the theme and the session in the page', async ({ page }) => {
    await page.goto('files');
    await expect(page.locator('meta[name="sh-signed-in"]')).toHaveAttribute('content', 'true');
    await expect(page.locator('meta[name="sh-theme"]')).toHaveAttribute('content', 'auto');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
});

test('the login page goes on to next when a session exists', async ({ page }) => {
    await page.goto(loginReturningTo(test.info(), 'account/sessions'));
    await expect(page).toHaveURL(/\/account\/sessions$/);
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
    await expect(page.getByRole('link', { name: 'Licenses' })).toHaveAttribute('href', /\/legal$/);
});

test('the layout follows the width and not the kind of the device', async ({ page, browser }, info) => {
    const touch = await browser.newContext({
        locale: 'en-US',
        reducedMotion: 'reduce',
        storageState: adminStateFile(info),
        hasTouch: true,
        isMobile: true,
        viewport: { width: 820, height: 1180 },
    });
    const tablet = await touch.newPage();
    const places = async (p: Page, width: number) => {
        await p.setViewportSize({ width, height: 900 });
        return p
            .locator('header, main, main button, main input, main select, main a')
            .filter({ visible: true })
            .evaluateAll(all =>
                all.map(el => {
                    const box = el.getBoundingClientRect();
                    return [el.tagName, box.x, box.y, box.width, box.height].map(v =>
                        typeof v === 'number' ? Math.round(v) : v
                    );
                })
            );
    };
    for (const p of [page, tablet]) {
        await p.goto('account');
        await expect(p.getByText('Profile')).toBeVisible();
    }
    for (const width of [390, 820, 1180]) {
        expect(await places(tablet, width), `${width} px wide`).toEqual(await places(page, width));
    }
    await touch.close();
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

test('the user menu holds the personal settings and logout and works with the keyboard', async ({ page }) => {
    const watch = await watchPage(page);
    await page.goto('files');
    const button = page.getByRole('button', { name: ADMIN.displayName });
    const settings = page.getByRole('link', { name: 'Personal settings' });
    await button.focus();
    await page.keyboard.press('Enter');
    await expect(button).toHaveAttribute('aria-expanded', 'true');
    await expect(settings).toBeVisible();
    await expectAccessible(page);
    const entries = page.getByRole('list').filter({ has: settings }).getByRole('listitem');
    await expect(entries).toHaveText(['Personal settings', 'Log out']);
    await page.keyboard.press('Escape');
    await expect(settings).toBeHidden();
    await expect(button).toBeFocused();

    await page.keyboard.press('Enter');
    await page.keyboard.press('Tab');
    await expect(settings).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/account$/);
    await expect(settings).toBeHidden();
    await watch.expectClean();
});

test('the upload button of the header goes to the drop zone', async ({ page }) => {
    await page.goto('account');
    await page.getByRole('button', { name: 'Upload', exact: true }).click();
    await expect(page).toHaveURL(/\/files$/);
    await expect(uploadPanel(page).getByRole('button', { name: 'Choose files' })).toBeFocused();
});
