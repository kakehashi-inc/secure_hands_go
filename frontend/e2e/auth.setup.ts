import { test as setup, expect } from '@playwright/test';
import { ADMIN, adminStateFile, logIn, watchPage } from './support';

setup.use({ locale: 'en-US' });

setup('log in as the administrator', async ({ page }, info) => {
    const watch = await watchPage(page);
    await logIn(page, ADMIN);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Files');
    await expect(page.getByRole('button', { name: ADMIN.displayName })).toBeVisible();
    await watch.expectClean();
    await page.context().storageState({ path: adminStateFile(info, info.project.name.replace(/-setup$/, '')) });
});
