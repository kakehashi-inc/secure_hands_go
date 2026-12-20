import { expect } from '@playwright/test';
import { ADMIN, adminTest as test, apiSession, createUser, expectAccessible, uniqueEmail, watchPage } from './support';

test.use({ locale: 'en-US' });

test('an administrator creates a user, edits it, puts it in a group and deletes it', async ({ page }) => {
    const watch = await watchPage(page);
    const email = uniqueEmail('created');
    const group = `e2e group ${Date.now()}`;
    await (await apiSession(page.request, ADMIN.password)).post('groups', { name: group }, 201);

    await page.goto('admin/users');
    await page.getByRole('link', { name: 'Create user' }).click();
    await expect(page).toHaveURL(/\/admin\/users\/new$/);
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog.getByText('Enter a value.')).toBeVisible();
    await expectAccessible(page);
    const loginId = dialog.getByLabel('Email address');
    await expect(loginId).toHaveAttribute('autocomplete', 'email');
    await loginId.fill(email);
    await dialog.getByLabel('Display name').fill('Created User');
    await dialog.getByRole('radio', { name: 'Generate' }).check();
    await dialog.getByText('Advanced settings').click();
    await dialog.getByRole('checkbox', { name: 'Manage Shared' }).check();
    await expect(dialog.getByRole('checkbox', { name: 'View Shared' })).toBeChecked();
    await dialog.getByRole('button', { name: 'Create' }).click();

    await expect(dialog.getByRole('heading', { name: 'User created' })).toBeVisible();
    await expect(dialog.getByLabel('Initial password')).toHaveValue(/^[A-HJ-NP-Za-km-z2-9]{16}$/);
    await dialog.getByRole('link', { name: 'Open details' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Created User');
    await expect(page.getByText(email, { exact: true }).first()).toBeVisible();
    await expect(page.getByText('Password change pending')).toBeVisible();
    await expectAccessible(page);

    await page.getByLabel('Display name').fill('Renamed User');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Renamed User');

    await page.getByRole('link', { name: 'Permissions and groups' }).click();
    await expect(page).toHaveURL(/\/access$/);
    await page.getByLabel('Add to group (group name)').fill(group);
    await page.getByRole('button', { name: 'Add', exact: true }).click();
    await expect(page.getByRole('link', { name: group })).toBeVisible();
    await expectAccessible(page);

    await page.getByRole('link', { name: 'General', exact: true }).click();
    await page.getByRole('button', { name: 'Delete', exact: true }).click();
    const del = page.getByRole('dialog');
    await expect(del.getByRole('button', { name: 'Delete user' })).toBeDisabled();
    await del.getByLabel(`Type "${email}" to confirm`).fill(email);
    await expectAccessible(page);
    await del.getByRole('button', { name: 'Delete user' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Users');
    // The users of the tests that run in parallel may push the user off the first page, so the list is searched.
    await page.getByLabel('Search by email address or display name', { exact: true }).fill(email);
    await expect(page.getByText('No users match.')).toBeVisible();
    await page.getByRole('checkbox', { name: 'Show deleted' }).check();
    await expect(page.getByRole('link', { name: new RegExp(email) })).toBeVisible();
    await expect(page.getByText('Deleted', { exact: true }).first()).toBeVisible();
    await watch.expectClean();
});

test('an administrator creates an administrator, promotes a user and demotes it again', async ({ page }) => {
    const watch = await watchPage(page);
    const session = await apiSession(page.request, ADMIN.password);
    await session.reauth();
    type Access = { role: string; permissions: string[] };

    // A new administrator gets no direct permissions.
    const email = uniqueEmail('web-admin');
    await page.goto('admin/users/new');
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Email address').fill(email);
    await dialog.getByRole('radio', { name: 'Administrator', exact: true }).check();
    await dialog.getByText('Advanced settings').click();
    await expect(dialog.getByRole('checkbox', { name: 'Manage Shared' })).toHaveCount(0);
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(dialog.getByRole('heading', { name: 'User created' })).toBeVisible();
    await dialog.getByRole('link', { name: 'Open details' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(email.split('@')[0]);
    const createdId = /\/admin\/users\/(\d+)$/.exec(page.url())?.[1];
    expect(createdId).toBeDefined();
    const created = await session.get<Access>(`users/${createdId}`);
    expect([created.role, created.permissions]).toEqual(['admin', []]);

    // Promoting a user removes its direct permissions.
    const user = await createUser(page.request, { prefix: 'promoted', permissions: ['requests.create'] });
    await page.goto(`admin/users/${user.id}/access`);
    await page.getByRole('button', { name: 'Change role' }).click();
    const promote = page.getByRole('dialog');
    await expect(promote.getByRole('heading', { name: 'Make this user an administrator?' })).toBeVisible();
    await expectAccessible(page);
    await promote.getByRole('button', { name: 'Change role' }).click();
    await expect(promote).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Save permissions' })).toHaveCount(0);
    const promoted = await session.get<Access>(`users/${user.id}`);
    expect([promoted.role, promoted.permissions]).toEqual(['admin', []]);

    // Demoting gives the default permissions of the site.
    await page.getByRole('button', { name: 'Change role' }).click();
    const demote = page.getByRole('dialog');
    await expect(demote.getByRole('heading', { name: 'Make this user a regular user?' })).toBeVisible();
    await demote.getByRole('button', { name: 'Change role' }).click();
    await expect(demote).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Save permissions' })).toBeVisible();
    const demoted = await session.get<Access>(`users/${user.id}`);
    expect([demoted.role, [...demoted.permissions].sort()]).toEqual(['user', ['api_keys.create', 'requests.create']]);
    await watch.expectClean();
});

test('a wrong value in the folded settings of a new user unfolds them and gets the focus', async ({ page }) => {
    await page.goto('admin/users/new');
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Email address').fill(uniqueEmail('web-folded'));
    await dialog.getByText('Advanced settings').click();
    const amount = dialog.getByRole('textbox', { name: 'Storage limit amount' });
    await amount.fill('0');
    await dialog.getByText('Advanced settings').click();
    await expect(amount).toBeHidden();
    await dialog.getByRole('button', { name: 'Create' }).click();
    await expect(amount).toBeFocused();
    await expect(amount).toBeInViewport();
    await expect(dialog.getByText('Enter a number greater than 0.')).toBeInViewport();
});

test('an administrator creates a group with a member, changes it and deletes it', async ({ page }) => {
    const watch = await watchPage(page);
    const session = await apiSession(page.request, ADMIN.password);
    await session.reauth();
    const memberEmail = uniqueEmail('member');
    await session.post('users', { email: memberEmail, generate_password: true }, 201);
    const name = `e2e group ${Date.now()}`;

    await page.goto('admin/groups');
    await page.getByRole('link', { name: 'Create group' }).first().click();
    const dialog = page.getByRole('dialog');
    await dialog.getByLabel('Group name').fill(name);
    await dialog.getByLabel('Description').fill('Made by the browser test');
    await dialog.getByRole('checkbox', { name: 'Create file requests' }).check();
    await dialog.getByLabel('Group members').fill(memberEmail);
    await expectAccessible(page);
    await dialog.getByRole('button', { name: 'Create' }).click();

    await expect(page.getByRole('heading', { level: 1 })).toHaveText(name);
    const members = page.getByRole('table', { name: 'Group members' });
    await expect(members).toContainText(memberEmail);
    await expectAccessible(page);

    await page.getByRole('checkbox', { name: 'View logs' }).check();
    await page.getByRole('button', { name: 'Save permissions' }).click();
    await expect(page.getByText('Saved').first()).toBeVisible();

    await members.getByRole('button', { name: 'Remove' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
    await expect(page.getByText('This group has no group members.')).toBeVisible();

    await page.getByRole('button', { name: 'Delete', exact: true }).click();
    const del = page.getByRole('dialog');
    await del.getByLabel(`Type "${name}" to confirm`).fill(name);
    await del.getByRole('button', { name: 'Delete group' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Groups');
    // The list is in the order of the names, so the groups of other tests may push the group off its first page.
    await page.getByLabel('Search by group name', { exact: true }).fill(name);
    await page.getByRole('checkbox', { name: 'Show deleted' }).check();
    await expect(page.getByRole('link', { name: `Deleted group: ${name}` })).toBeVisible();
    await watch.expectClean();
});

test('the administrator cannot delete or reissue the own account', async ({ page }) => {
    const watch = await watchPage(page);
    await page.goto('admin/users');
    await page
        .getByRole('link', { name: new RegExp(ADMIN.email) })
        .first()
        .click();
    await expect(page.getByText('You', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Delete', exact: true })).toHaveCount(0);
    await expect(page.getByRole('textbox', { name: 'Email address' })).toHaveCount(0);
    await page.getByRole('link', { name: 'Sign-in and API keys' }).click();
    await expect(page.getByRole('heading', { name: 'Password and two-factor authentication' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Reissue password' })).toHaveCount(0);
    await watch.expectClean();
});
