import { expect, type APIRequestContext, type Browser } from '@playwright/test';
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

// Each test signs in a user of its own. The list of API keys follows the
// change notifications, and a row that moves between the press and the
// release of a click, when another test adds or removes a key of the same
// user, makes the click reach no button.

/**
 * Creates a user who may create API keys, signs it in in a browser context of
 * its own and returns its API keys page, the watch of that page and the
 * context.
 */
async function keyOwnerPage(request: APIRequestContext, browser: Browser) {
    const user = await createUser(request, { prefix: 'keys', permissions: ['api_keys.create', 'requests.create'] });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const page = await context.newPage();
    const watch = await watchPage(page);
    await logIn(page, user, loginReturningTo(test.info(), 'api-keys'));
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('API keys');
    return { page, watch, context };
}

test('an API key is shown in full once, then revoked and deleted', async ({ request, browser }) => {
    const { page, watch, context } = await keyOwnerPage(request, browser);
    const name = `e2e key ${Date.now()}`;
    await page.getByRole('button', { name: 'Create API key' }).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog.getByText('Enter a value.')).toBeVisible();
    await dialog.getByLabel('Name').fill(name);
    await dialog.getByRole('radio', { name: 'Upload' }).check();
    await dialog.getByLabel('Expiry').selectOption('30');
    await expectAccessible(page);
    await dialog.getByRole('button', { name: 'Create' }).click();

    await expect(dialog.getByRole('heading', { name: 'API key created' })).toBeVisible();
    const key = await dialog.getByLabel('API key').inputValue();
    expect(key).toMatch(/^shk_[0-9A-Za-z]{46}$/);
    await dialog.getByRole('button', { name: 'Close' }).first().click();
    await expect(dialog).toBeHidden();

    const row = page.getByRole('row').filter({ hasText: name });
    await expect(row).toContainText(key.slice(0, 12));
    await expect(row).not.toContainText(key);
    await expect(row).toContainText('files:write');
    await expect(row).toContainText('Active');

    await row.getByRole('button', { name: `Actions for ${name}` }).click();
    await row.getByRole('button', { name: 'Revoke' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Revoke' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(row).toContainText('Revoked');

    await row.getByRole('button', { name: `Actions for ${name}` }).click();
    await row.getByRole('button', { name: 'Delete' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByRole('row').filter({ hasText: name })).toHaveCount(0);
    await watch.expectClean();
    await context.close();
});

test('an API key can be renamed and narrowed', async ({ request, browser }) => {
    const { page, watch, context } = await keyOwnerPage(request, browser);
    const name = `e2e edit ${Date.now()}`;
    await page.getByRole('button', { name: 'Create API key' }).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name').fill(name);
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog.getByRole('heading', { name: 'API key created' })).toBeVisible();
    await dialog.getByRole('button', { name: 'Close' }).first().click();
    await expect(dialog).toBeHidden();

    const row = page.getByRole('row').filter({ hasText: name });
    await row.getByRole('button', { name: `Edit ${name}` }).click();
    const edit = page.getByRole('dialog');
    await edit.getByLabel('Name').fill(`${name} renamed`);
    await edit.getByRole('checkbox', { name: 'Read file requests' }).uncheck();
    await expectAccessible(page);
    await edit.getByRole('button', { name: 'Save' }).click();
    await expect(edit).toBeHidden();
    const renamed = page.getByRole('row').filter({ hasText: `${name} renamed` });
    await expect(renamed).toContainText('files:read');
    await expect(renamed).not.toContainText('requests:read');
    await watch.expectClean();
    await context.close();
});

test('the expiry of an API key is moved earlier in the date and time field', async ({ request, browser }) => {
    const { page, watch, context } = await keyOwnerPage(request, browser);
    const name = `e2e expiry ${Date.now()}`;
    await page.getByRole('button', { name: 'Create API key' }).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name').fill(name);
    await dialog.getByLabel('Expiry').selectOption('30');
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog.getByRole('heading', { name: 'API key created' })).toBeVisible();
    await dialog.getByRole('button', { name: 'Close' }).first().click();
    await expect(dialog).toBeHidden();

    const row = page.getByRole('row').filter({ hasText: name });
    await row.getByRole('button', { name: `Edit ${name}` }).click();
    const edit = page.getByRole('dialog');
    const field = edit.getByRole('group', { name: 'Expires' });
    await expect(field.getByText(/^Time zone: /)).toBeVisible();
    const date = field.getByLabel('Date');
    const current = await date.inputValue();
    expect(current).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    const shift = (days: number) => {
        const d = new Date(`${current}T00:00:00Z`);
        d.setUTCDate(d.getUTCDate() + days);
        return d.toISOString().slice(0, 10);
    };

    await date.fill(shift(1));
    await edit.getByRole('button', { name: 'Save' }).click();
    await expect(field.getByText('Choose a time no later than the current expiry.')).toBeVisible();
    await date.fill(shift(-10));
    await expectAccessible(page);
    await edit.getByRole('button', { name: 'Save' }).click();
    await expect(edit).toBeHidden();

    await row.getByRole('button', { name: `Edit ${name}` }).click();
    await expect(page.getByRole('dialog').getByRole('group', { name: 'Expires' }).getByLabel('Date')).toHaveValue(
        shift(-10)
    );
    await watch.expectClean();
    await context.close();
});
