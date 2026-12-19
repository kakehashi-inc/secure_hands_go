import { expect } from '@playwright/test';
import { ADMIN, adminTest as test, apiSession, expectFitsEveryWidth } from './support';

test.use({ locale: 'en-US' });

// One word without a place to break, as long as the API takes.
const WORD = 'abcdefghijklmnopqrstuvwxyz'.repeat(8);

test('names and addresses of one long word fit every screen that shows them', async ({ page }) => {
    const unique = `${Date.now()}`;
    const s = await apiSession(page.request, ADMIN.password);
    await s.reauth();
    const user = await s.post<{ id: number }>(
        'users',
        {
            email: `${unique}${WORD.slice(0, 40)}@${WORD.slice(0, 60)}.example.com`,
            display_name: `${unique}${WORD.slice(0, 60)}`,
            password: `T3st-${unique}`,
            role: 'user',
            must_change_password: false,
            language: 'en',
        },
        201
    );
    const group = await s.post<{ id: number }>(
        'groups',
        { name: `${unique}${WORD.slice(0, 50)}`, description: WORD, permissions: [], member_user_ids: [user.id] },
        201
    );
    const link = await s.post<{ id: number }>(
        'file-requests',
        { title: `${unique}${WORD.slice(0, 180)}`, note: WORD, password: 'long-names', owner_group_id: group.id },
        201
    );
    const upload = await s.post<{ id: string }>(
        'uploads',
        {
            name: `${unique}${WORD.slice(0, 180)}.txt`,
            size: 4,
            content_type: 'text/plain',
            no_expiry: true,
            unlimited_downloads: true,
            owner_group_id: group.id,
        },
        201
    );
    await s.put(`uploads/${upload.id}/chunks/0`, Buffer.from('long'));
    const file = await s.post<{ id: number }>(`uploads/${upload.id}/complete`, undefined, 201);
    for (const path of [
        'files',
        `files/${file.id}`,
        'requests',
        `requests/${link.id}`,
        'admin/users',
        `admin/users/${user.id}`,
        `admin/users/${user.id}/access`,
        'admin/groups',
        `admin/groups/${group.id}`,
    ]) {
        await test.step(path, async () => {
            await page.goto(path);
            await expect(page.getByText(unique).filter({ visible: true }).first()).toBeVisible();
            await expectFitsEveryWidth(page);
        });
    }
});
