import { expect } from '@playwright/test';
import { adminTest as test, expectAccessible, watchPage } from './support';

test.use({ locale: 'en-US' });

test('an API key is shown in full once, then revoked and deleted', async ({ page }) => {
    const watch = await watchPage(page);
    const name = `e2e key ${Date.now()}`;
    await page.goto('api-keys');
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

    await row.getByRole('button', { name: 'Revoke' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Revoke' }).click();
    await expect(row).toContainText('Revoked');

    await row.getByRole('button', { name: 'Delete' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
    await expect(page.getByRole('row').filter({ hasText: name })).toHaveCount(0);
    await watch.expectClean();
});

test('an API key can be renamed and narrowed', async ({ page }) => {
    const watch = await watchPage(page);
    const name = `e2e edit ${Date.now()}`;
    await page.goto('api-keys');
    await page.getByRole('button', { name: 'Create API key' }).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Name').fill(name);
    await dialog.getByRole('button', { name: 'Create' }).click();
    await dialog.getByRole('button', { name: 'Close' }).first().click();

    const row = page.getByRole('row').filter({ hasText: name });
    await row.getByRole('button', { name: 'Edit' }).click();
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
});
