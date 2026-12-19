import { expect } from '@playwright/test';
import {
    ADMIN,
    adminTest as test,
    apiSession,
    createUser,
    expectAccessible,
    logIn,
    signedOutContext,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

/** The date offset days from today as YYYY-MM-DD (UTC). */
function day(offset: number): string {
    return new Date(Date.now() + offset * 86_400_000).toISOString().slice(0, 10);
}

test('the logs filter the audit log, export it and delete only records older than 30 days', async ({ page }) => {
    const watch = await watchPage(page);
    await (await apiSession(page.request, ADMIN.password)).reauth();
    await page.goto('admin/logs');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Logs');
    await expect(page.getByText(/^[\d,]+ records$/)).toBeVisible();

    const filter = page.getByRole('form', { name: 'Log filter' });
    await filter.getByRole('button', { name: 'More conditions' }).click();
    await filter.getByRole('textbox', { name: 'Actor', exact: true }).fill(ADMIN.email);
    await filter.getByRole('button', { name: 'Filter' }).click();
    await expect(page).toHaveURL(/[?&]actor=/);
    await expect(page.getByText(/^[\d,]+ records$/)).toBeVisible();
    const download = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export', exact: true }).click();
    await page.getByRole('button', { name: 'Export CSV' }).click();
    expect((await download).suggestedFilename()).toMatch(/\.csv$/);
    await expectAccessible(page);

    await page.getByRole('navigation', { name: 'Log types' }).getByRole('link', { name: 'Access log' }).click();
    await expect(page).toHaveURL(/[?&]kind=access/);
    await filter.getByRole('button', { name: 'More conditions' }).click();
    await expect(filter.getByRole('textbox', { name: 'IP address', exact: true })).toBeVisible();
    await expect(filter.getByRole('textbox', { name: 'Actor', exact: true })).toHaveCount(0);

    await page.getByRole('button', { name: 'More actions' }).click();
    await page.getByRole('button', { name: 'Delete old records' }).click();
    const dialog = page.getByRole('dialog', { name: 'Delete old records' });
    await dialog.getByRole('radio', { name: 'Older than 30 days' }).check();
    await dialog.getByRole('button', { name: 'Next' }).click();
    await expect(dialog).toContainText('Access log: the records before');
    await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(page.getByText('0 records have been deleted')).toBeVisible();
    await watch.expectClean();
});

test('a personal data request finds the records of an address and anonymizes them', async ({ page }) => {
    const watch = await watchPage(page);
    await (await apiSession(page.request, ADMIN.password)).reauth();
    await page.goto('admin/logs');
    await page.getByRole('button', { name: 'More actions' }).click();
    await page.getByRole('button', { name: 'Personal data requests' }).click();
    await expect(page).toHaveURL(/\/admin\/logs\/privacy$/);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Personal data requests');
    await page.getByRole('group', { name: 'From', exact: true }).getByLabel('Date', { exact: true }).fill(day(-1));
    await page.getByRole('group', { name: 'To', exact: true }).getByLabel('Date', { exact: true }).fill(day(1));
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(page.getByText('Enter an IP address, a file ID or a file request ID.')).toBeVisible();

    // An address of the documentation range, which no request comes from.
    await page.getByRole('textbox', { name: 'IP address', exact: true }).fill('192.0.2.1');
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(page.getByText('No records match the conditions.')).toHaveCount(2);
    await expectAccessible(page);

    await page.getByRole('button', { name: 'Anonymize', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Anonymize the records?' });
    await expect(dialog).toContainText('Access log: 0 records');
    await expect(dialog).toContainText('Audit log: 0 records');
    await dialog.getByRole('button', { name: 'Anonymize', exact: true }).click();
    await expect(page.getByText('The records have been changed (access log 0, audit log 0, uploads 0)')).toBeVisible();
    await watch.expectClean();
});

test('a deleted user is marked in the audit log and can be anonymized', async ({ page, browser }) => {
    const watch = await watchPage(page);
    const user = await createUser(page.request, { prefix: 'anonymize' });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const userPage = await context.newPage();
    await logIn(userPage, user);
    await expect(userPage.getByRole('heading', { level: 1 })).toHaveText('Files');
    await context.close();

    const session = await apiSession(page.request, ADMIN.password);
    await session.reauth();
    await session.delete(`users/${user.id}?files=delete`);
    await page.goto(`admin/logs?kind=audit&actor=${user.id}`);
    await expect(page.getByText('(deleted)').filter({ visible: true }).first()).toBeVisible();

    await page.goto(`admin/users/${user.id}`);
    await page.getByRole('button', { name: 'Anonymize', exact: true }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Anonymize', exact: true }).click();
    await expect(page.getByText('The user has been anonymized')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Anonymize', exact: true })).toHaveCount(0);
    await watch.expectClean();
});
