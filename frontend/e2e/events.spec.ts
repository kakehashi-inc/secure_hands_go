import { expect, type Page } from '@playwright/test';
import { ADMIN, adminTest as test, apiSession, watchPage } from './support';

test.use({ locale: 'en-US' });

test('one stream per browser updates every tab', async ({ page, context }) => {
    const streams: string[] = [];
    context.on('request', req => {
        if (req.url().includes('/api/v1/events')) {
            streams.push(req.url());
        }
    });
    const watch = await watchPage(page);
    const name = `e2e event ${Date.now()}`;
    // The list is in the order of the names, so the groups of other tests may push the group off its first page: both
    // tabs search for it before it is made.
    const search = async (tab: Page) => {
        await tab.goto('admin/groups');
        await tab.getByLabel('Search by group name', { exact: true }).fill(name);
        await expect(tab.getByText('No groups match.')).toBeVisible();
    };
    await search(page);
    const second = await context.newPage();
    await search(second);
    await expect.poll(() => streams.length).toBe(1);

    await (await apiSession(page.request, ADMIN.password)).reauth();
    await (await apiSession(page.request, ADMIN.password)).post('groups', { name }, 201);
    await expect(page.getByRole('link', { name })).toBeVisible();
    await expect(second.getByRole('link', { name })).toBeVisible();
    expect(streams).toHaveLength(1);
    await watch.expectClean();
    await second.close();
});
