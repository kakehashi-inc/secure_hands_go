import { expect, type Page, type Route } from '@playwright/test';
import { adminTest as test, createUser, logIn, signedOutContext, watchPage } from './support';

test.use({ locale: 'en-US' });

const PASSPHRASE = 'correct horse battery staple';

/** Creates the E2E key of the signed-in user on the personal settings and confirms the recovery key. */
async function createKey(page: Page): Promise<void> {
    await page.goto('account/e2e');
    await page.getByLabel('New passphrase', { exact: true }).fill(PASSPHRASE);
    await page.getByLabel('Confirm new passphrase', { exact: true }).fill(PASSPHRASE);
    await page.getByRole('button', { name: 'Create E2E key' }).click();
    const dialog = page.getByRole('dialog', { name: 'Save your recovery key' });
    const shown = (await dialog.getByTestId('recovery-key').innerText()).replace(/[\s-]/g, '');
    await dialog.getByLabel('I saved it in a safe place').check();
    await dialog.getByLabel('To confirm, type the last 4 characters of the recovery key').fill(shown.slice(-4));
    await dialog.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByTestId('e2e-state')).toHaveText('Unlocked');
}

/** Returns every value of localStorage and sessionStorage and the names of the IndexedDB databases of page. */
async function storedText(page: Page): Promise<string> {
    return page.evaluate(async () => {
        const values: string[] = [];
        for (const s of [localStorage, sessionStorage]) {
            for (let i = 0; i < s.length; i++) {
                const k = s.key(i) ?? '';
                values.push(k, s.getItem(k) ?? '');
            }
        }
        const dbs = typeof indexedDB.databases === 'function' ? await indexedDB.databases() : [];
        values.push(...dbs.map(d => d.name ?? ''));
        return values.join('\n');
    });
}

test('an E2E file is uploaded, its link opens it without a sign-in and its key is stored nowhere', async ({
    request,
    browser,
}) => {
    // Working out the passphrase key (PBKDF2, 600,000 rounds) takes a few seconds in some browsers.
    test.setTimeout(90_000);
    const user = await createUser(request, { prefix: 'e2e-files' });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const own = await context.newPage();
    const watch = await watchPage(own);
    await logIn(own, user);
    await expect(own.getByRole('heading', { level: 1 })).toHaveText('Files');
    await createKey(own);

    const name = `e2e-secret-${Date.now()}.txt`;
    const content = 'only the holder of the link can read this';
    await own.goto('files');
    const panel = own.getByRole('region', { name: 'Upload', exact: true });
    if (!(await panel.isVisible())) {
        await own.getByRole('button', { name: 'Upload', exact: true }).first().click();
    }
    await panel.getByLabel('Expiry').selectOption({ label: '7 days' });
    await panel.getByLabel('Download limit').selectOption({ label: '5 times' });
    await panel.getByLabel('Encrypt end to end (E2E)').check();
    await own.getByTestId('upload-input').setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from(content) });
    // Opening the page again cleared the unlocked key from the tab, so the upload asks for the passphrase first.
    const unlock = own.getByRole('dialog', { name: 'Unlock E2E key' });
    await unlock.getByLabel('Passphrase', { exact: true }).fill(PASSPHRASE);
    await unlock.getByRole('button', { name: 'Unlock', exact: true }).click();
    const queue = own.getByRole('region', { name: 'Uploads', exact: true });
    await expect(queue.getByRole('listitem').filter({ hasText: name })).toContainText('Done', { timeout: 30_000 });

    // The list of the unlocked tab shows the name; the detail shows the link with its key.
    await own.getByRole('link', { name }).click();
    const link = await own.getByLabel('Download page', { exact: true }).inputValue();
    expect(link).toMatch(/#k=[A-Za-z0-9_-]{43}$/);
    const key = link.slice(link.indexOf('#k=') + 3);
    expect(await storedText(own)).not.toContain(key);
    expect(await storedText(own)).not.toContain(PASSPHRASE);

    // The download page takes the key out of the address at once and keeps it in history.state only.
    const visitor = await signedOutContext(browser, { locale: 'en-US', acceptDownloads: true });
    await visitor.addInitScript(() => {
        // File System Access opens a native picker that a test cannot answer; the Blob save is checked instead.
        delete (window as { showSaveFilePicker?: unknown }).showSaveFilePicker;
    });
    const share = await visitor.newPage();
    await share.goto(link);
    await expect(share.getByTestId('e2e-name')).toHaveText(name);
    expect(new URL(share.url()).hash).toBe('');
    expect(await share.evaluate(() => (history.state as { shK?: string } | null)?.shK)).toBe(key);
    expect(await storedText(share)).not.toContain(key);

    await share.reload();
    await expect(share.getByTestId('e2e-name')).toHaveText(name);

    const download = share.waitForEvent('download');
    await share.getByTestId('e2e-download').click();
    const saved = await download;
    expect(saved.suggestedFilename()).toBe(name);
    const stream = await saved.createReadStream();
    const chunks: Buffer[] = [];
    for await (const c of stream) {
        chunks.push(c as Buffer);
    }
    expect(Buffer.concat(chunks).toString()).toBe(content);

    await watch.expectClean();
    await visitor.close();
    await context.close();
});

test('leaving the personal settings while the new key hands out the pending keys leaves no error', async ({
    request,
    browser,
}) => {
    test.setTimeout(90_000);
    const user = await createUser(request, { prefix: 'e2e-leave' });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const own = await context.newPage();
    const watch = await watchPage(own);
    await logIn(own, user);
    await expect(own.getByRole('heading', { level: 1 })).toHaveText('Files');

    // The pending keys that the new key hands out wait until the page is left, so leaving it cancels the request.
    const held: Route[] = [];
    let asked: () => void = () => undefined;
    const requested = new Promise<void>(resolve => {
        asked = resolve;
    });
    await own.route(/\/api\/v1\/me\/e2e-key\/pending-shares(\?|$)/, route => {
        held.push(route);
        asked();
    });
    await createKey(own);
    await requested;
    await own.goto('files');
    await expect(own.getByRole('heading', { level: 1 })).toHaveText('Files');
    for (const route of held) {
        await route.abort().catch(() => undefined);
    }

    await watch.expectClean();
    await context.close();
});

test('a page without a secure context says that E2E is not available and registers no worker', async ({ page }) => {
    await page.addInitScript(() => {
        Object.defineProperty(window, 'isSecureContext', { value: false });
    });
    await page.goto('account/e2e');
    await expect(
        page.getByText('This site is not served over https, so E2E cannot be used in this browser.')
    ).toBeVisible();
    await expect(page.getByRole('button', { name: 'Create E2E key' })).toHaveCount(0);

    await page.goto('s/0123456789abcdef#k=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA');
    expect(new URL(page.url()).hash).toBe('');
    const workers = await page.evaluate(async () =>
        navigator.serviceWorker === undefined ? 0 : (await navigator.serviceWorker.getRegistrations()).length
    );
    expect(workers).toBe(0);
});
