import { expect, type Page } from '@playwright/test';
import { createHmac } from 'node:crypto';
import {
    ADMIN,
    adminTest as test,
    apiSession,
    createUser,
    expectAccessible,
    logIn,
    signedOutContext,
    watchPage,
    type TestUser,
} from './support';

test.use({ locale: 'en-US' });

const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

/** Decodes unpadded base32 (RFC 4648). */
function base32Decode(text: string): Buffer {
    const out: number[] = [];
    let value = 0;
    let bits = 0;
    for (const c of text) {
        const digit = BASE32.indexOf(c);
        if (digit < 0) {
            throw new Error(`not a base32 character: ${c}`);
        }
        value = ((value << 5) | digit) & 0xffff;
        bits += 5;
        if (bits >= 8) {
            bits -= 8;
            out.push((value >> bits) & 0xff);
        }
    }
    return Buffer.from(out);
}

/** The 30-second time step of now (RFC 6238 with T0 = 0). */
function currentStep(): number {
    return Math.floor(Date.now() / 30_000);
}

/** The 6-digit code of the base32 secret for the time step (RFC 6238 with HMAC-SHA1). */
function totp(secret: string, step: number): string {
    const counter = Buffer.alloc(8);
    counter.writeBigUInt64BE(BigInt(step));
    const mac = createHmac('sha1', base32Decode(secret)).update(counter).digest();
    const offset = mac[mac.length - 1] & 0x0f;
    return String((mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, '0');
}

/** The row of two-factor authentication on the personal settings, which opens its dialog. */
function twoFactorRow(page: Page) {
    return page.getByRole('group', { name: 'Two-factor authentication' });
}

/** Opens the dialog of two-factor authentication on the personal settings. */
async function openTwoFactor(page: Page) {
    await page.goto('account');
    await twoFactorRow(page).getByRole('button', { name: 'Settings' }).click();
    const dialog = page.getByRole('dialog', { name: 'Two-factor authentication' });
    await expect(dialog).toBeVisible();
    return dialog;
}

/** Logs the user out through the user menu and waits for the login page. */
async function logOut(page: Page, user: TestUser): Promise<void> {
    await page.getByRole('button', { name: user.email.replace(/@.*/, '') }).click();
    await page.getByRole('button', { name: 'Log out' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Log in');
}

test('a user turns on two-factor authentication and logs in with a code and with a recovery code', async ({
    page,
    browser,
}) => {
    const user = await createUser(page.request, { prefix: 'two-factor' });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');

    const setup = await openTwoFactor(p);
    await expect(twoFactorRow(p)).toContainText('Off');
    await setup.getByRole('button', { name: 'Start setup' }).click();
    await expect(setup.getByRole('img', { name: 'QR code for the authenticator app' })).toBeVisible();
    const secret = (await setup.getByLabel('Setup key').inputValue()).replace(/\s/g, '');
    expect(secret).toMatch(/^[A-Z2-7]{32}$/);
    await expectAccessible(p);
    await setup.getByLabel('Code from the authenticator app').fill(totp(secret, currentStep()));
    await setup.getByRole('button', { name: 'Turn on' }).click();

    const dialog = p.getByRole('dialog', { name: 'Save your recovery codes' });
    const items = dialog.getByTestId('recovery-codes').getByRole('listitem');
    await expect(items).toHaveCount(10);
    const codes = await items.allTextContents();
    for (const code of codes) {
        expect(code).toMatch(/^[a-z2-7]{5}-[a-z2-7]{5}-[a-z2-7]{5}-[a-z2-7]{5}-[a-z2-7]{6}$/);
    }
    await expectAccessible(p);
    await expect(dialog.getByRole('button', { name: 'Done' })).toBeDisabled();
    await dialog.getByLabel('I saved them in a safe place').check();
    await dialog.getByRole('button', { name: 'Done' }).click();
    await expect(dialog).toBeHidden();
    await expect(twoFactorRow(p)).toContainText('On');
    await expect(await openTwoFactor(p)).toContainText('Unused recovery codes: 10');
    await p.keyboard.press('Escape');

    // The code of the next time step: the step used to turn it on cannot be
    // used again.
    await logOut(p, user);
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 2, name: 'Two-factor authentication' })).toBeVisible();
    await expectAccessible(p);
    await p.getByLabel('Two-factor authentication code').fill(totp(secret, currentStep() + 1));
    await p.getByRole('button', { name: 'Verify' }).click();
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');

    // A recovery code is read without its case, spaces and hyphens.
    await logOut(p, user);
    await logIn(p, user);
    await p.getByRole('button', { name: 'Use a recovery code' }).click();
    await p.getByLabel('Recovery code').fill(` ${codes[0].toUpperCase().replace(/-/g, ' - ')} `);
    await p.getByRole('button', { name: 'Verify' }).click();
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await expect(await openTwoFactor(p)).toContainText('Unused recovery codes: 9');
    await watch.expectClean();
    await context.close();

    // An administrator resets it for a user who lost the app and the codes.
    await (await apiSession(page.request, ADMIN.password)).reauth();
    await page.goto(`admin/users/${user.id}/login`);
    await page.getByRole('button', { name: 'Reset two-factor authentication' }).click();
    await page
        .getByRole('dialog', { name: 'Reset two-factor authentication' })
        .getByRole('button', { name: 'Reset two-factor authentication' })
        .click();
    await expect(page.getByText('Two-factor authentication has been reset')).toBeVisible();

    const after = await signedOutContext(browser, { locale: 'en-US' });
    const q = await after.newPage();
    await logIn(q, user);
    await expect(q.getByRole('heading', { level: 1 })).toHaveText('Files');
    await after.close();
});
