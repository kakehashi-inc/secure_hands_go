import { expect } from '@playwright/test';
import {
    ADMIN,
    adminTest as test,
    apiSession,
    expectAccessible,
    expectNoSideScroll,
    signedOutContext,
    watchPage,
} from './support';

// The main flows on a phone: the upload, the download page (/s) and the file
// request link page (/r).

test.use({ locale: 'en-US' });

test('a file is uploaded on a phone and downloaded from its download page', async ({ page, browser }) => {
    const watch = await watchPage(page);
    const name = `e2e-mobile-${Date.now()}.txt`;
    await page.goto('files');
    const panel = page.getByRole('region', { name: 'Upload', exact: true });
    await expect(panel).toBeVisible();
    await panel.getByLabel('Expiry').selectOption({ label: '7 days' });
    await panel.getByLabel('Download limit').selectOption({ label: '5 times' });
    await expectNoSideScroll(page);
    await expectAccessible(page);
    await page.getByTestId('upload-input').setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from('m') });
    const queue = page.getByRole('region', { name: 'Uploads', exact: true });
    await expect(queue.getByRole('listitem').filter({ hasText: name })).toContainText('Done', { timeout: 30_000 });
    await expect(page.getByRole('link', { name })).toBeVisible();
    await expectNoSideScroll(page);
    await watch.expectClean();

    const session = await apiSession(page.request, ADMIN.password);
    const list = await session.get<{ items: { share_url: string }[] }>(`files?q=${encodeURIComponent(name)}`);
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const visitor = await context.newPage();
    const visitorWatch = await watchPage(visitor);
    await visitor.goto(list.items[0].share_url);
    await expect(visitor.getByText(name)).toBeVisible();
    await expectNoSideScroll(visitor);
    await expectAccessible(visitor);
    const download = visitor.waitForEvent('download');
    await visitor.getByRole('link', { name: 'Download' }).click();
    expect((await download).suggestedFilename()).toBe(name);
    await visitorWatch.expectClean();
    await context.close();
});

test('a file is sent on a phone through a file request link', async ({ page, browser }) => {
    const stamp = Date.now();
    const password = `pw-${stamp}`;
    const name = `e2e-mobile-received-${stamp}.txt`;
    const session = await apiSession(page.request, ADMIN.password);
    const request = await session.post<{ url: string }>(
        'file-requests',
        { title: `e2e mobile request ${stamp}`, password },
        201
    );

    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await p.goto(request.url);
    await expect(p.getByText('This link is protected by an access password.')).toBeVisible();
    await expectNoSideScroll(p);
    await expectAccessible(p);
    await p.getByLabel('Access password', { exact: true }).fill(password);
    await p.getByRole('button', { name: 'Unlock' }).click();
    await p
        .getByTestId('request-upload-input')
        .setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.from(`content of ${name}`) });
    await p.getByLabel(`Comment for ${name}`, { exact: true }).fill('sent from a phone');
    await expectNoSideScroll(p);
    await expectAccessible(p);
    await p.getByRole('button', { name: 'Send 1 file' }).click();
    await expect(p.getByRole('status').filter({ hasText: '1 file sent.' })).toBeVisible({ timeout: 30_000 });
    await expect(p.getByRole('region', { name: 'Files you sent' }).getByText(name)).toBeVisible();
    await expectNoSideScroll(p);
    await watch.expectClean();
    await context.close();
});
