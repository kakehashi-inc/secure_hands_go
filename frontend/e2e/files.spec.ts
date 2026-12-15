import { expect, type Browser, type Page, type Route } from '@playwright/test';
import { existsSync } from 'node:fs';
import { join } from 'node:path';
import {
    ADMIN,
    adminTest as test,
    apiSession,
    createUser,
    dataDir,
    expectAccessible,
    logIn,
    signedOutContext,
    watchPage,
} from './support';

test.use({ locale: 'en-US' });

/** Opens /files with the expiry and download limit of the upload panel chosen. */
async function openUpload(page: Page, opts: { password?: string } = {}): Promise<void> {
    await page.goto('files');
    const panel = page.getByRole('region', { name: 'Upload', exact: true });
    if (!(await panel.isVisible())) {
        await page.getByRole('button', { name: 'Upload', exact: true }).first().click();
    }
    await panel.getByLabel('Expiry').selectOption({ label: '7 days' });
    await panel.getByLabel('Download limit').selectOption({ label: '5 times' });
    const protect = panel.getByLabel('Protect with a password');
    if ((await protect.isChecked()) !== (opts.password !== undefined)) {
        await protect.click();
    }
    if (opts.password !== undefined) {
        await panel.getByLabel('Password', { exact: true }).fill(opts.password);
    }
}

/** Waits until the upload queue shows name as done. */
async function expectUploaded(page: Page, name: string): Promise<void> {
    const queue = page.getByRole('region', { name: 'Uploads', exact: true });
    await expect(queue.getByRole('listitem').filter({ hasText: name })).toContainText('Done', { timeout: 30_000 });
}

test('a selected file is uploaded, listed and keeps the settings as the next initial values', async ({ page }) => {
    const watch = await watchPage(page);
    const name = `e2e-select-${Date.now()}.txt`;
    await openUpload(page);
    await expectAccessible(page);
    await page
        .getByTestId('upload-input')
        .setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from('hello') });
    await expectUploaded(page, name);
    await expect(page.getByRole('link', { name })).toBeVisible();

    await page.reload();
    const panel = page.getByRole('region', { name: 'Upload', exact: true });
    await expect(panel.getByLabel('Expiry')).toHaveValue(`s:${7 * 86_400}`);
    await expect(panel.getByLabel('Download limit')).toHaveValue('n:5');
    await watch.expectClean();
});

test('several dropped files are uploaded in one batch', async ({ page }) => {
    await openUpload(page);
    const stamp = Date.now();
    const names = [`e2e-drop-a-${stamp}.txt`, `e2e-drop-b-${stamp}.txt`];
    const transfer = await page.evaluateHandle(list => {
        const dt = new DataTransfer();
        for (const n of list) {
            dt.items.add(new File([`content of ${n}`], n, { type: 'text/plain' }));
        }
        return dt;
    }, names);
    const zone = page.getByText('Drop files here');
    await zone.dispatchEvent('dragover', { dataTransfer: transfer });
    await zone.dispatchEvent('drop', { dataTransfer: transfer });
    for (const n of names) {
        await expectUploaded(page, n);
    }
});

/**
 * Dispatches a paste of text on the document. Firefox builds the clipboard
 * data of a constructed paste event from its own dataType and data members
 * and ignores clipboardData, so both are given.
 */
async function pasteText(page: Page, text: string): Promise<void> {
    await page.evaluate(value => {
        const data = new DataTransfer();
        data.setData('text/plain', value);
        const init: ClipboardEventInit & { dataType: string; data: string } = {
            clipboardData: data,
            dataType: 'text/plain',
            data: value,
            bubbles: true,
        };
        document.dispatchEvent(new ClipboardEvent('paste', init));
    }, text);
}

test('a dropped folder is skipped and counted, and the files beside it are uploaded', async ({ page }) => {
    await openUpload(page);
    const stamp = Date.now();
    const file = `e2e-beside-folder-${stamp}.txt`;
    const folder = `e2e-folder-${stamp}`;
    // A constructed drop cannot carry a directory, so the entry of the item
    // named like the folder reports one.
    const transfer = await page.evaluateHandle(
        ([fileName, folderName]) => {
            const getEntry = DataTransferItem.prototype.webkitGetAsEntry;
            DataTransferItem.prototype.webkitGetAsEntry = function (this: DataTransferItem) {
                const f = this.getAsFile();
                return f !== null && f.name === folderName
                    ? ({ isDirectory: true, isFile: false, name: folderName } as FileSystemEntry)
                    : getEntry.call(this);
            };
            const dt = new DataTransfer();
            dt.items.add(new File(['inside'], folderName));
            dt.items.add(new File(['beside'], fileName, { type: 'text/plain' }));
            return dt;
        },
        [file, folder]
    );
    const zone = page.getByText('Drop files here');
    await zone.dispatchEvent('dragover', { dataTransfer: transfer });
    await zone.dispatchEvent('drop', { dataTransfer: transfer });
    await expect(page.getByText('Folders are not supported, so 1 folder was skipped.')).toBeVisible();
    await expectUploaded(page, file);
    const queue = page.getByRole('region', { name: 'Uploads', exact: true });
    await expect(queue.getByText(folder)).toHaveCount(0);
});

/** Opens a page signed in as a new user without permissions or last values. */
async function newUserPage(page: Page, browser: Browser, prefix: string): Promise<Page> {
    const user = await createUser(page.request, { prefix, permissions: [] });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    return p;
}

test('the first upload waits until an expiry and a download limit are chosen', async ({ page, browser }) => {
    const p = await newUserPage(page, browser, 'first-upload');
    const panel = p.getByRole('region', { name: 'Upload', exact: true });
    const choose = panel.getByRole('button', { name: 'Choose files' });
    await expect(panel.getByLabel('Expiry')).toHaveValue('');
    await expect(panel.getByLabel('Download limit')).toHaveValue('');
    await expect(choose).toBeDisabled();
    await expect(panel.getByText('Choose an expiry and a download limit.')).toBeVisible();
    await panel.getByLabel('Expiry').selectOption({ label: '7 days' });
    await expect(choose).toBeDisabled();
    await panel.getByLabel('Download limit').selectOption({ label: '5 times' });
    await expect(choose).toBeEnabled();
    await p.context().close();
});

test('a reload during an upload cancels it, removes its data and releases the quota', async ({ page, browser }) => {
    const p = await newUserPage(page, browser, 'reload');
    const panel = p.getByRole('region', { name: 'Upload', exact: true });
    await panel.getByLabel('Expiry').selectOption({ label: '7 days' });
    await panel.getByLabel('Download limit').selectOption({ label: '5 times' });

    // The first chunk arrives; the others wait until the reload.
    const held: Route[] = [];
    await p.route(/\/api\/v1\/uploads\/[^/]+\/chunks\/[1-9]\d*$/, route => {
        held.push(route);
    });
    const created = p.waitForResponse(r => r.request().method() === 'POST' && /\/api\/v1\/uploads$/.test(r.url()));
    const first = p.waitForResponse(r => r.request().method() === 'PUT' && /\/chunks\/0$/.test(r.url()));
    const size = 20 * 1024 * 1024;
    await p.getByTestId('upload-input').setInputFiles({
        name: `e2e-reload-${Date.now()}.bin`,
        mimeType: 'application/octet-stream',
        buffer: Buffer.alloc(size, 7),
    });
    const { id, chunk_count: chunks } = (await (await created).json()) as { id: string; chunk_count: number };
    expect(chunks).toBeGreaterThan(1);
    expect((await first).ok()).toBe(true);
    const temp = join(dataDir(test.info()), 'tmp', 'uploads', id);
    expect(existsSync(temp)).toBe(true);
    const quota = async () => {
        const res = await p.request.get('api/v1/me');
        return ((await res.json()) as { quota: { used_bytes: number } }).quota.used_bytes;
    };
    expect(await quota()).toBe(size);

    await p.reload();
    for (const route of held) {
        await route.abort().catch(() => undefined);
    }
    await expect
        .poll(async () => {
            const res = await p.request.get(`api/v1/uploads/${id}`);
            return res.status() === 200 ? ((await res.json()) as { status: string }).status : 'gone';
        })
        .toMatch(/^(aborted|gone)$/);
    await expect.poll(quota).toBe(0);
    await expect.poll(() => existsSync(temp)).toBe(false);
    await p.context().close();
});

test('the row menu offers only what the user may do with a shared file', async ({ page, browser }) => {
    const mover = await createUser(page.request, { prefix: 'mover', permissions: ['shared.manage'] });
    const viewer = await createUser(page.request, { prefix: 'viewer', permissions: ['shared.view'] });
    const name = `e2e-shared-${Date.now()}.txt`;
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    await logIn(p, mover);
    const panel = p.getByRole('region', { name: 'Upload', exact: true });
    await panel.getByLabel('Expiry').selectOption({ label: '7 days' });
    await panel.getByLabel('Download limit').selectOption({ label: '5 times' });
    await p.getByTestId('upload-input').setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from('s') });
    await expectUploaded(p, name);
    const session = await apiSession(p.request, mover.password);
    const list = await session.get<{ items: { id: number }[] }>(`files?q=${encodeURIComponent(name)}`);
    const id = list.items[0].id;
    await session.post(`files/${id}/move-to-shared`, undefined);

    const other = await signedOutContext(browser, { locale: 'en-US' });
    const v = await other.newPage();
    await logIn(v, viewer);
    await v.getByRole('button', { name: `Actions for ${name}` }).first().click();
    const viewerMenu = v.getByRole('list', { name: `Actions for ${name}` });
    await expect(viewerMenu.getByRole('button', { name: 'Download' })).toBeVisible();
    for (const label of ['Duplicate', 'Delete', 'Return to me']) {
        await expect(viewerMenu.getByRole('button', { name: label })).toHaveCount(0);
    }
    await other.close();

    await p.reload();
    await p.getByRole('button', { name: `Actions for ${name}` }).first().click();
    const moverMenu = p.getByRole('list', { name: `Actions for ${name}` });
    await moverMenu.getByRole('button', { name: 'Return to me' }).click();
    await expect(p.getByText(`${name} is yours again.`)).toBeVisible();
    const file = await session.get<{ owner_kind: string }>(`files/${id}`);
    expect(file.owner_kind).toBe('user');
    await context.close();
});

test('pasted text becomes a text file named after the time', async ({ page }) => {
    await openUpload(page);
    await page.locator('body').click({ position: { x: 5, y: 5 } });
    await pasteText(page, 'pasted from the clipboard');
    const queue = page.getByRole('region', { name: 'Uploads', exact: true });
    await expect(queue.getByText(/^pasted-text-\d{8}-\d{6}(-\d+)?\.txt$/).first()).toBeVisible();

    await pasteText(page, '   ');
    await expect(page.getByText('The pasted content is empty.')).toBeVisible();
});

test('the share dialog gives the download page, which unlocks with the password', async ({ page, browser }) => {
    const name = `e2e-share-${Date.now()}.txt`;
    await openUpload(page, { password: 'correct horse' });
    await page
        .getByTestId('upload-input')
        .setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from('secret') });
    await expectUploaded(page, name);

    await page
        .getByRole('button', { name: `Share ${name}` })
        .first()
        .click();
    const dialog = page.getByRole('dialog', { name: `Share ${name}` });
    await expect(dialog.getByText('Send the password separately from this link.')).toBeVisible();
    const url = await dialog.getByLabel('URL').inputValue();
    expect(url).toMatch(/\/s\/[A-Za-z0-9_-]+$/);
    await dialog.getByRole('button', { name: 'QR code' }).click();
    await expect(dialog.getByRole('img', { name: `QR code of the link to ${name}` })).toBeVisible();
    await expectAccessible(page);
    await dialog.getByRole('button', { name: 'Close' }).first().click();

    const context = await signedOutContext(browser, { locale: 'en-US' });
    const visitor = await context.newPage();
    await visitor.goto(url);
    await expect(visitor.getByText('This file is protected by a password.')).toBeVisible();
    await expect(visitor.getByText(name)).toHaveCount(0);
    await visitor.getByLabel('Download password').fill('wrong');
    await visitor.getByRole('button', { name: 'Unlock' }).click();
    await expect(visitor.getByText('The password is incorrect.')).toBeVisible();
    await visitor.getByLabel('Download password').fill('correct horse');
    await visitor.getByRole('button', { name: 'Unlock' }).click();
    await expect(visitor.getByText(name)).toBeVisible();
    await expect(visitor.getByText('5 left')).toBeVisible();
    const download = visitor.waitForEvent('download');
    await visitor.getByRole('link', { name: 'Download' }).click();
    expect((await download).suggestedFilename()).toBe(name);
    await context.close();
});

test('a chip narrows the list and is kept in the URL', async ({ page }) => {
    const stamp = Date.now();
    const locked = `e2e-chip-locked-${stamp}.txt`;
    const open = `e2e-chip-open-${stamp}.txt`;
    await openUpload(page, { password: 'chip password' });
    await page
        .getByTestId('upload-input')
        .setInputFiles({ name: locked, mimeType: 'text/plain', buffer: Buffer.from('a') });
    await expectUploaded(page, locked);
    await openUpload(page);
    await page
        .getByTestId('upload-input')
        .setInputFiles({ name: open, mimeType: 'text/plain', buffer: Buffer.from('b') });
    await expectUploaded(page, open);

    // exact: the chip of the applied filter is "Remove With password".
    const chip = page.getByRole('button', { name: 'With password', exact: true });
    await chip.click();
    await expect(page).toHaveURL(/has_password=true/);
    await expect(page.getByRole('link', { name: locked })).toBeVisible();
    await expect(page.getByRole('link', { name: open })).toHaveCount(0);
    await page.reload();
    await expect(chip).toHaveAttribute('aria-pressed', 'true');
    await page.getByRole('button', { name: 'Clear all' }).click();
    await expect(page).not.toHaveURL(/has_password/);
});

test('a hotlink is created for an image and deleted again', async ({ page }) => {
    const name = `e2e-image-${Date.now()}.png`;
    // A 1x1 transparent PNG.
    const png = Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=',
        'base64'
    );
    await openUpload(page);
    await page.getByTestId('upload-input').setInputFiles({ name, mimeType: 'image/png', buffer: png });
    await expectUploaded(page, name);
    await page.getByRole('link', { name }).click();
    const dialog = page.getByRole('dialog', { name });
    await dialog.getByRole('button', { name: 'Create hotlink' }).click();
    await expect(dialog.getByLabel('Hotlink')).toHaveValue(/\/i\/[A-Za-z0-9_-]+\.png$/);
    await dialog.getByRole('button', { name: 'Delete hotlink' }).click();
    await page
        .getByRole('dialog', { name: 'Delete the hotlink' })
        .getByRole('button', { name: 'Delete hotlink' })
        .click();
    await expect(page.getByRole('dialog', { name }).getByRole('button', { name: 'Create hotlink' })).toBeVisible();
});

test('an upload left in the tab storage is cancelled on the next load', async ({ page }) => {
    await page.goto('files');
    const session = await apiSession(page.request, ADMIN.password);
    const created = await session.post<{ id: string }>(
        'uploads',
        { name: 'e2e-left.txt', size: 5, content_type: 'text/plain', expires_in: 86_400, downloads_remaining: 1 },
        201
    );
    await page.evaluate(id => sessionStorage.setItem('secure_hands.pending_uploads', JSON.stringify([id])), created.id);
    await page.reload();
    await expect
        .poll(async () => {
            const res = await page.request.get(`api/v1/uploads/${created.id}`);
            return res.status() === 200 ? ((await res.json()) as { status: string }).status : 'gone';
        })
        .toMatch(/^(aborted|gone)$/);
    expect(await page.evaluate(() => sessionStorage.getItem('secure_hands.pending_uploads'))).toBe(null);
});

test('the expiry date input reads a 24-hour time in the time zone of the user', async ({ page }) => {
    await openUpload(page);
    const panel = page.getByRole('region', { name: 'Upload', exact: true });
    await panel.getByLabel('Expiry').selectOption({ label: 'Enter a date and time' });
    const field = panel.getByRole('group', { name: 'Expiry date and time' });
    await expect(field.getByText(/^Time zone: /)).toBeVisible();
    await field.getByLabel('Date').fill('2001-02-30');
    await field.getByLabel('Hour').focus();
    await expect(field.getByText('Enter an existing date as YYYY-MM-DD.')).toBeVisible();
    await field.getByLabel('Date').fill('2001-02-03');
    await field.getByLabel('Hour').fill('23');
    await field.getByLabel('Minute').fill('7');
    await field.getByLabel('Minute').blur();
    await expect(field.getByLabel('Minute')).toHaveValue('07');
    await expect(panel.getByText('Choose an expiry at least one minute from now.')).toBeVisible();
    await field.getByRole('button', { name: 'Open the calendar' }).click();
    await expect(page.getByRole('dialog', { name: 'Choose a date' })).toBeVisible();
    await page.keyboard.press('Escape');
});
