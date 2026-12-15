import { expect } from '@playwright/test';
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
    await page.goto('admin/groups');
    await expect(page.getByText('Show deleted')).toBeVisible();
    const second = await context.newPage();
    await second.goto('admin/groups');
    await expect(second.getByText('Show deleted')).toBeVisible();
    await expect.poll(() => streams.length).toBe(1);

    const name = `e2e event ${Date.now()}`;
    await (await apiSession(page.request, ADMIN.password)).reauth();
    await (await apiSession(page.request, ADMIN.password)).post('groups', { name }, 201);
    await expect(page.getByRole('link', { name })).toBeVisible();
    await expect(second.getByRole('link', { name })).toBeVisible();
    expect(streams).toHaveLength(1);
    await watch.expectClean();
    await second.close();
});
