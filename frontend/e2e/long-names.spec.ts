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
    // The items of the tests that run in parallel may push these items off the first page of a list, so the lists with
    // a search field are searched for them: the label of the field and the list of the API that answers the search.
    const searches: Record<string, { label: string; list: string }> = {
        files: { label: 'Search by file name', list: 'files' },
        'admin/users': { label: 'Search by email address or display name', list: 'users' },
        'admin/groups': { label: 'Search by group name', list: 'groups' },
    };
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
            const search = searches[path];
            if (search !== undefined) {
                // Until the answer to the search arrives, the list shows its first page or nothing, so the checks wait for it.
                const searched = page.waitForResponse(res => {
                    const url = new URL(res.url());
                    return url.pathname.endsWith(`/api/v1/${search.list}`) && url.searchParams.get('q') === unique;
                });
                await page.getByLabel(search.label, { exact: true }).fill(unique);
                expect((await searched).ok()).toBe(true);
            }
            await expect(page.getByText(unique).filter({ visible: true }).first()).toBeVisible();
            await expectFitsEveryWidth(page);
        });
    }
});
