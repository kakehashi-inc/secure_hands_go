import { expect } from '@playwright/test';
import {
    ADMIN,
    adminTest as test,
    apiSession,
    expectAccessible,
    hasMail,
    sinkMails,
    uniqueEmail,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

/** A PNG image of one pixel. */
const PIXEL_PNG = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=',
    'base64'
);

test('the settings open at the general section and mark which mail settings are required', async ({ page }) => {
    const watch = await watchPage(page);
    await page.goto('admin/settings');
    await expect(page).toHaveURL(/\/admin\/settings\/general$/);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Settings');
    const sections = page.getByRole('navigation', { name: 'Settings sections' });
    await expect(sections.getByRole('link')).toHaveCount(10);
    await expect(page.getByRole('textbox', { name: /^Public URL/ })).toHaveValue(
        String(test.info().project.use.baseURL).replace(/\/$/, '')
    );

    await sections.getByRole('link', { name: 'Mail (SMTP)' }).click();
    await expect(page).toHaveURL(/\/admin\/settings\/mail$/);
    await expect(page.getByRole('textbox', { name: /^SMTP server\s*Required$/ })).toBeVisible();
    await expect(page.getByRole('textbox', { name: /^Sender name\s*Optional$/ })).toBeVisible();
    await expect(page.getByRole('textbox', { name: /^User name/ })).toHaveCount(0);
    await page.getByRole('checkbox', { name: /^Use authentication/ }).check();
    await expect(page.getByRole('textbox', { name: /^User name\s*Required with authentication$/ })).toBeVisible();
    if (hasMail(test.info())) {
        await expect(page.getByText('This connection is not encrypted')).toBeVisible();
        await expect(page.getByText('There are unsaved changes.')).toBeVisible();
    } else {
        await expect(page.getByText('No SMTP server is set. Save the settings, then send.')).toBeVisible();
    }
    await page.getByRole('button', { name: 'Discard changes' }).click();
    await expect(page.getByRole('textbox', { name: /^User name/ })).toHaveCount(0);
    await expectAccessible(page);

    await sections.getByRole('link', { name: 'Logs' }).click();
    await expect(page.getByText("IP addresses written to the server's log files are not affected")).toBeVisible();
    await watch.expectClean();
});

test('a test mail goes through the SMTP server', async ({ page }) => {
    test.skip(!hasMail(test.info()), 'the server under /share has no SMTP');
    const watch = await watchPage(page);
    await (await apiSession(page.request, ADMIN.password)).reauth();
    const to = uniqueEmail('test-mail');
    await page.goto('admin/settings/mail');
    await page.getByLabel('To', { exact: true }).fill(to);
    await page.getByRole('button', { name: 'Send a test mail' }).click();
    await expect(page.getByText('The mail was sent.')).toBeVisible();
    await expect
        .poll(() => sinkMails(test.info()).flatMap(m => (m.to.includes(to) ? [m.subject] : [])))
        .toEqual(['[SecureHands] Test email']);
    await watch.expectClean();
});

test('a setting that takes effect after a restart is saved after a confirmation', async ({ page }) => {
    const watch = await watchPage(page);
    await (await apiSession(page.request, ADMIN.password)).reauth();
    const octet = () => Math.floor(Math.random() * 250) + 1;
    const network = `10.${octet()}.${octet()}.0/24`;
    // The other browsers save the settings at the same time; a save that
    // meets one of theirs is refused, and the page is read again.
    await expect(async () => {
        await page.goto('admin/settings/general');
        await page.getByText('Advanced settings').click();
        await page.getByRole('textbox', { name: /^Trusted reverse proxies/ }).fill(`127.0.0.1/32\n::1/128\n${network}`);
        await page.getByRole('button', { name: 'Save', exact: true }).click();
        const dialog = page.getByRole('dialog', { name: 'Save the settings?' });
        await expect(dialog).toContainText(
            'These settings take effect after the server restarts: Trusted reverse proxies',
            { timeout: 5_000 }
        );
        await dialog.getByRole('button', { name: 'Save', exact: true }).click();
        await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible({ timeout: 5_000 });
    }).toPass({ timeout: 60_000 });
    await page.reload();
    await page.getByText('Advanced settings').click();
    await expect(page.getByRole('textbox', { name: /^Trusted reverse proxies/ })).toHaveValue(
        new RegExp(network.replaceAll('.', '\\.'))
    );
    await watch.expectClean(/status of (412|503)/, /^(412|503) \S*\/api\/v1\/settings(\?|$)/);
});

test('a logo takes the place of the site name in the header with the name as its text', async ({ page }) => {
    test.skip(
        test.info().project.name.replace(/-subpath$/, '') !== 'chromium',
        'the logo is the same for every browser, so one browser per server changes it'
    );
    const watch = await watchPage(page);
    await (await apiSession(page.request, ADMIN.password)).reauth();
    await page.goto('admin/settings/branding');
    await expect(page.getByText('No logo. The site name is shown as text.')).toBeVisible();
    await page
        .locator('input[type="file"]')
        .setInputFiles({ name: 'logo.png', mimeType: 'image/png', buffer: PIXEL_PNG });
    await expect(page.getByText('The logo has been saved')).toBeVisible();
    // The link of the site name in the header; the logo panel shows the logo too.
    const siteLogo = page.getByRole('link').getByRole('img', { name: 'SecureHands' });
    await expect(siteLogo).toHaveCount(1);
    await expect.poll(() => siteLogo.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    await expectAccessible(page);

    await page.getByRole('button', { name: 'Remove the logo' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Remove the logo' }).click();
    await expect(page.getByText('No logo. The site name is shown as text.')).toBeVisible();
    await expect(siteLogo).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'SecureHands', exact: true })).toHaveCount(1);
    await watch.expectClean();
});

test('the status page reads the state when it opens and on reload only', async ({ page }) => {
    const watch = await watchPage(page);
    let reads = 0;
    page.on('request', req => {
        if (new URL(req.url()).pathname.endsWith('/api/v1/system/status')) {
            reads++;
        }
    });
    await page.goto('admin/status');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Status');
    await expect(page.getByText('Go version')).toBeVisible();
    expect(reads).toBe(1);
    await page.getByRole('button', { name: 'Reload' }).click();
    await expect.poll(() => reads).toBe(2);
    await expect(page.getByText('Go version')).toBeVisible();
    await expectAccessible(page);
    await watch.expectClean();
});
