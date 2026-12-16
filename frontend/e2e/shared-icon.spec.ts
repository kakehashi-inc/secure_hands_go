import { expect, type Locator, type Page } from '@playwright/test';
import languages from '../src/i18n/languages.json' with { type: 'json' };
import {
    adminTest as test,
    apiSession,
    createUser,
    fontsLoaded,
    localeText,
    logIn,
    signedOutContext,
    watchPage,
} from './support';

/** Expects locator to hold exactly one workspaces icon, shown and hidden from screen readers. */
async function expectWorkspacesIcon(locator: Locator): Promise<void> {
    const icon = locator.locator('.material-icons').filter({ hasText: /^workspaces$/ });
    await expect(icon).toHaveCount(1);
    await expect(icon).toBeVisible();
    await expect(icon).toHaveAttribute('aria-hidden', 'true');
}

/** Returns the label of the radio button named name in the group named legend of scope. */
async function radioLabel(page: Page, scope: Locator, legend: string, name: string): Promise<Locator> {
    const radio = scope.getByRole('group', { name: legend, exact: true }).getByRole('radio', { name, exact: true });
    const id = await radio.getAttribute('id');
    expect(id).not.toBeNull();
    return page.locator(`label[for="${id}"]`);
}

for (const { code } of languages) {
    test(`${code}: Shared carries the workspaces icon in the tabs, the owners and the storage-location choices`, async ({
        page,
        browser,
    }) => {
        const user = await createUser(page.request, {
            prefix: `shared-icon-${code}`,
            language: code,
            permissions: ['shared.manage', 'requests.create'],
        });
        const context = await signedOutContext(browser, { locale: 'en-US' });
        const p = await context.newPage();
        await logIn(p, user);
        await expect(p).toHaveURL(/\/files$/);
        await expect(p.locator('html')).toHaveAttribute('lang', code);
        await fontsLoaded(p);
        // Watched from here: the reload after the login may abort the font
        // download of the login page, which Firefox reports as an error.
        const watch = await watchPage(p);

        // A file and a file request link in Shared.
        const session = await apiSession(p.request, user.password);
        const name = `e2e-shared-${code}-${Date.now()}.txt`;
        const content = Buffer.from(name);
        const upload = await session.post<{ id: string }>(
            'uploads',
            {
                name,
                size: content.length,
                content_type: 'text/plain',
                expires_in: 86_400,
                downloads_remaining: 5,
                shared: true,
            },
            201
        );
        await session.put(`uploads/${upload.id}/chunks/0`, content);
        await session.post(`uploads/${upload.id}/complete`, undefined, 201);
        const title = `e2e-shared-${code}-${Date.now()}`;
        await session.post('file-requests', { title, password: 'access password', shared: true }, 201);

        const shared = localeText(code, 'owner.shared');
        const owner = localeText(code, 'limits.owner');

        await p.reload();
        await expect(p.getByRole('heading', { level: 1 })).toHaveText(localeText(code, 'page.files'));
        await expectWorkspacesIcon(p.getByRole('tab', { name: localeText(code, 'files.scopes.shared'), exact: true }));
        await expectWorkspacesIcon(
            p.getByRole('row').filter({ hasText: name }).getByRole('cell', { name: shared, exact: true })
        );
        const panel = p.getByRole('region', { name: localeText(code, 'upload.panel'), exact: true });
        await expectWorkspacesIcon(await radioLabel(p, panel, owner, shared));
        await fontsLoaded(p);

        await p.goto('requests');
        await expect(p.getByRole('heading', { level: 1 })).toHaveText(localeText(code, 'page.requests'));
        await expectWorkspacesIcon(
            p.getByRole('tab', { name: localeText(code, 'requests.scopes.shared'), exact: true })
        );
        await expectWorkspacesIcon(
            p.getByRole('row').filter({ hasText: title }).getByRole('cell', { name: shared, exact: true })
        );
        await p
            .getByRole('button', { name: localeText(code, 'requests.create'), exact: true })
            .first()
            .click();
        const dialog = p.getByRole('dialog', { name: localeText(code, 'requests.form.newTitle'), exact: true });
        await expectWorkspacesIcon(await radioLabel(p, dialog, owner, shared));
        await watch.expectClean();
        await context.close();
    });
}
