import { expect, type Locator, type Page } from '@playwright/test';
import { adminTest as test, expectAccessible, expectUploaded, sendChosen, sendFile, uploadPanel } from './support';

test.use({ locale: 'en-US' });

/** Keeps the text that the page copies, which a test cannot read back in every browser; returns a reader of it. */
async function watchClipboard(page: Page): Promise<() => Promise<string>> {
    await page.evaluate(() => {
        document.documentElement.dataset.copied = '';
        navigator.clipboard.writeText = text => {
            document.documentElement.dataset.copied = text;
            return Promise.resolve();
        };
    });
    return () => page.evaluate(() => document.documentElement.dataset.copied ?? '');
}

const generator = (page: Page) => page.getByRole('dialog', { name: 'Generate a password' });
const passwordOf = (area: Locator) => area.getByRole('textbox', { name: 'Password' });

test('a password is generated in a dialog, as often as asked, and only applying changes the field', async ({
    page,
}) => {
    await page.goto('files');
    const panel = uploadPanel(page);
    const field = passwordOf(panel);
    const check = panel.getByRole('checkbox', { name: 'Password' });
    await field.fill('typed by hand');
    await check.uncheck();

    const shown = generator(page).getByTestId('generated-password');
    for (const close of [
        () => generator(page).getByRole('button', { name: 'Cancel' }).click(),
        () => generator(page).getByRole('button', { name: 'Close' }).click(),
        () => page.keyboard.press('Escape'),
    ]) {
        await panel.getByRole('button', { name: 'Generate a password' }).click();
        await expect(shown).toHaveText(/^[A-HJ-NP-Za-km-z2-9]{16}$/);
        await close();
        await expect(generator(page)).toHaveCount(0);
        await expect(field).toHaveValue('typed by hand');
        await expect(check).not.toBeChecked();
    }

    await panel.getByRole('button', { name: 'Generate a password' }).click();
    await expectAccessible(page);
    const seen = new Set<string>([await shown.innerText()]);
    for (let i = 0; i < 3; i++) {
        await generator(page).getByRole('button', { name: 'Generate another' }).click();
        seen.add(await shown.innerText());
    }
    expect(seen.size).toBe(4);
    const copied = await watchClipboard(page);
    const password = await shown.innerText();
    await generator(page).getByRole('button', { name: 'Copy the password' }).click();
    expect(await copied()).toBe(password);

    await generator(page).getByRole('button', { name: 'Apply' }).click();
    await expect(generator(page)).toHaveCount(0);
    await expect(field).toHaveValue(password);
    await expect(check).toBeChecked();
});

test('the field hides and copies its password without being one that browsers save', async ({ page }) => {
    await page.goto('files');
    const panel = uploadPanel(page);
    const field = passwordOf(panel);
    const copy = panel.getByRole('button', { name: 'Copy the password' });
    await expect(copy).toBeDisabled();
    await field.fill('copied from here');
    await expect(field).toHaveCSS('-webkit-text-security', 'disc');
    await expect(field).toHaveAttribute('type', 'text');
    await expect(field).toHaveAttribute('autocomplete', 'off');
    await expect(page.locator('input[type="password"]')).toHaveCount(0);

    await panel.getByRole('button', { name: 'Show the password' }).click();
    await expect(field).toHaveCSS('-webkit-text-security', 'none');
    await expect(field).toHaveValue('copied from here');
    await panel.getByRole('button', { name: 'Hide the password' }).click();
    await expect(field).toHaveCSS('-webkit-text-security', 'disc');

    const copied = await watchClipboard(page);
    await copy.click();
    expect(await copied()).toBe('copied from here');
    await expect(panel.getByText('Copied', { exact: true })).toBeAttached();
});

test('a password that is too short is answered before anything is sent', async ({ page }) => {
    const name = `e2e-short-password-${Date.now()}.txt`;
    await page.goto('files');
    const panel = uploadPanel(page);
    await passwordOf(panel).fill('seven77');
    await sendFile(page, { name, mimeType: 'text/plain', buffer: Buffer.from('short') });
    await expect(passwordOf(panel)).toHaveAccessibleDescription('Use at least 8 characters.');
    await expect(page.getByRole('list', { name: 'Chosen files' }).getByText(name)).toBeVisible();
    await expect(page.getByRole('region', { name: 'Uploads', exact: true })).toHaveCount(0);

    await passwordOf(panel).fill('eight888');
    await sendChosen(page);
    await expectUploaded(page, name);
});

test('the password of a file is generated over its detail', async ({ page }) => {
    const name = `e2e-generate-${Date.now()}.txt`;
    await page.goto('files');
    await uploadPanel(page).getByRole('checkbox', { name: 'Password' }).uncheck();
    await sendFile(page, { name, mimeType: 'text/plain', buffer: Buffer.from('generated') });
    await expectUploaded(page, name);
    await page.getByRole('link', { name }).first().click();
    const detail = page.getByRole('dialog', { name });
    await detail.getByRole('button', { name: 'Generate a password' }).click();
    await page.keyboard.press('Escape');
    await expect(generator(page)).toHaveCount(0);
    await expect(detail).toBeVisible();

    await detail.getByRole('button', { name: 'Generate a password' }).click();
    await generator(page).getByRole('button', { name: 'Apply' }).click();
    await detail.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByText('Saved', { exact: false }).first()).toBeVisible();
    await expect(passwordOf(detail)).toHaveAttribute('placeholder', 'Set');
    await expect(passwordOf(detail)).toHaveValue('');
});
