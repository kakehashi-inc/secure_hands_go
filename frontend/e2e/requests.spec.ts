import { expect, type Browser, type Page } from '@playwright/test';
import {
    ADMIN,
    adminTest as test,
    apiSession,
    createUser,
    expectAccessible,
    logIn,
    signedOutContext,
    watchPage,
    type PageWatch,
} from './support';

test.use({ locale: 'en-US' });

/** Creates a file request with an access password through the dialog of /requests and returns its URL. */
async function createRequest(page: Page, title: string, password: string): Promise<string> {
    await page.goto('requests');
    // The header holds the button; an empty list repeats it.
    await page.getByRole('button', { name: 'Create link' }).first().click();
    const dialog = page.getByRole('dialog', { name: 'Create file request' });
    await dialog.getByLabel('Title', { exact: true }).fill(title);
    await expect(dialog.getByRole('checkbox', { name: 'Access password' })).toBeChecked();
    await dialog.getByRole('textbox', { name: 'Access password' }).fill(password);
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible();
    return page.getByLabel('File request link', { exact: true }).inputValue();
}

/**
 * Opens url signed out, runs check on the locked page, unlocks it with
 * password and sends a file named name with comment; returns the page, which
 * stays open, and what it reported.
 */
async function sendThroughLink(
    browser: Browser,
    url: string,
    opts: { password: string; name: string; comment: string; check?: (page: Page) => Promise<void> }
): Promise<{ page: Page; watch: PageWatch }> {
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const page = await context.newPage();
    const watch = await watchPage(page);
    await page.goto(url);
    await expect(page.getByText('This link is protected by an access password.')).toBeVisible();
    await opts.check?.(page);
    await page.getByLabel('Access password', { exact: true }).fill(opts.password);
    await page.getByRole('button', { name: 'Open' }).click();
    await page
        .getByTestId('request-upload-input')
        .setInputFiles({ name: opts.name, mimeType: 'text/plain', buffer: Buffer.from(`content of ${opts.name}`) });
    await page.getByLabel(`Comment for ${opts.name}`, { exact: true }).fill(opts.comment);
    await page.getByRole('button', { name: 'Send 1 file' }).click();
    await expect(page.getByRole('status').filter({ hasText: '1 file sent.' })).toBeVisible({ timeout: 30_000 });
    return { page, watch };
}

test('a link receives a file with a comment through its URL, and the file is listed as received', async ({
    page,
    browser,
}) => {
    const stamp = Date.now();
    const title = `e2e request ${stamp}`;
    const password = `pw-${stamp}`;
    const name = `e2e-received-${stamp}.txt`;
    const comment = `comment ${stamp}`;
    const url = await createRequest(page, title, password);
    await expectAccessible(page);

    const { page: sender, watch } = await sendThroughLink(browser, url, {
        password,
        name,
        comment,
        check: async p => {
            // Before the password only the site name, the title and the password field are shown.
            await expect(p.getByRole('heading', { name: title, level: 1 })).toBeVisible();
            await expect(p.getByTestId('request-upload-input')).toHaveCount(0);
            await expectAccessible(p);
        },
    });
    // The unlocked page names the owner of the link, never an email address.
    await expect(sender.getByText(ADMIN.displayName, { exact: true })).toBeVisible();
    await expect(sender.getByText(ADMIN.email)).toHaveCount(0);
    const mine = sender.getByRole('region', { name: 'Files you sent' });
    await expect(mine.getByText(name)).toBeVisible();
    await expect(mine.getByText(comment)).toBeVisible();
    await expectAccessible(sender);
    // The acceptance cookie of the unlock keeps the link open after a reload.
    await sender.reload();
    await expect(sender.getByText('Drop files here')).toBeVisible();
    await expect(mine.getByText(name)).toBeVisible();
    await expect(sender.getByLabel('Access password', { exact: true })).toHaveCount(0);

    // A new access password makes the cookie stale, so the next reload asks for the password.
    await page.getByRole('button', { name: 'Change settings' }).click();
    const settings = page.getByRole('dialog', { name: 'Change link settings' });
    await settings.getByRole('textbox', { name: 'Access password' }).fill(`${password}-new`);
    await settings.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('Settings saved.')).toBeVisible();
    await sender.reload();
    await expect(sender.getByText('This link is protected by an access password.')).toBeVisible();
    await expect(sender.getByLabel('Access password', { exact: true })).toBeVisible();
    await expect(sender.getByText('Drop files here')).toHaveCount(0);
    await watch.expectClean();
    await sender.context().close();

    await page.goto('files?view=received');
    const table = page.getByRole('table', { name: 'Received files' });
    const row = table.getByRole('row').filter({ hasText: name });
    await expect(row).toContainText(comment);
    await expect(row).toContainText(title);
    await expectAccessible(page);
});

test('a file chosen with its comment while another file is being sent stays until it is sent', async ({
    page,
    browser,
}) => {
    const stamp = Date.now();
    const password = `pw-${stamp}`;
    const first = `e2e-first-${stamp}.txt`;
    const next = `e2e-next-${stamp}.txt`;
    const comment = `chosen while sending ${stamp}`;
    const url = await createRequest(page, `e2e while sending ${stamp}`, password);

    const context = await signedOutContext(browser, { locale: 'en-US' });
    const sender = await context.newPage();
    const watch = await watchPage(sender);
    // The first file stays in its last step until the next file has been chosen.
    let finish = () => {};
    const finishing = new Promise<void>(resolve => (finish = resolve));
    await sender.route('**/api/v1/public/uploads/*/complete', async route => {
        await finishing;
        await route.continue();
    });
    await sender.goto(url);
    await sender.getByLabel('Access password', { exact: true }).fill(password);
    await sender.getByRole('button', { name: 'Open' }).click();
    const input = sender.getByTestId('request-upload-input');
    const file = (name: string) => ({ name, mimeType: 'text/plain', buffer: Buffer.from(`content of ${name}`) });
    await input.setInputFiles(file(first));
    await sender.getByRole('button', { name: 'Send 1 file' }).click();
    const queue = sender.getByRole('region', { name: 'Sending' });
    await expect(queue.getByRole('listitem').filter({ hasText: first })).toContainText('Finishing');

    await input.setInputFiles(file(next));
    const nextComment = sender.getByLabel(`Comment for ${next}`, { exact: true });
    await nextComment.fill(comment);
    finish();
    await expect(sender.getByRole('status').filter({ hasText: '1 file sent.' })).toBeVisible({ timeout: 30_000 });
    const staged = sender.getByRole('list', { name: 'Files to send' });
    await expect(staged.getByText(next)).toBeVisible();
    await expect(nextComment).toHaveValue(comment);
    await expectAccessible(sender);

    await sender.getByRole('button', { name: 'Send 1 file' }).click();
    await expect(sender.getByRole('status').filter({ hasText: '2 files sent.' })).toBeVisible({ timeout: 30_000 });
    await expect(staged).toHaveCount(0);
    const mine = sender.getByRole('region', { name: 'Files you sent' });
    await expect(mine.getByText(first)).toBeVisible();
    await expect(mine.getByText(next)).toBeVisible();
    await expect(mine.getByText(comment)).toBeVisible();
    await watch.expectClean();
    await context.close();
});

test('deleting a link with received files asks what happens to them, and the deletion can be undone', async ({
    page,
    browser,
}) => {
    const stamp = Date.now();
    const title = `e2e delete ${stamp}`;
    const password = `pw-${stamp}`;
    const name = `e2e-delete-${stamp}.txt`;
    const url = await createRequest(page, title, password);
    const { page: sender } = await sendThroughLink(browser, url, { password, name, comment: 'kept with the link' });
    await sender.context().close();

    await page.reload();
    await page.getByRole('button', { name: 'More actions' }).click();
    await page.getByRole('button', { name: 'Delete', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: `Delete ${title}` });
    await expect(dialog.getByText('It has 1 received file')).toBeVisible();
    // No handling is chosen in advance, so the deletion waits for the choice.
    await expect(dialog.getByRole('button', { name: 'Delete', exact: true })).toBeDisabled();
    await dialog.getByRole('radio', { name: 'Delete them with the link' }).check();
    await expectAccessible(page);
    await dialog.getByRole('button', { name: 'Delete', exact: true }).click();

    await expect(page).toHaveURL(/\/requests$/);
    await expect(page.getByText(`${title} deleted.`)).toBeVisible();
    await page.getByRole('button', { name: 'Undo' }).click();
    await expect(page.getByText(`${title} restored.`)).toBeVisible();
    await expect(page.getByRole('link', { name: title }).first()).toBeVisible();

    const opened = await signedOutContext(browser, { locale: 'en-US' });
    const visitor = await opened.newPage();
    await visitor.goto(url);
    await expect(visitor.getByText('This link is protected by an access password.')).toBeVisible();
    await opened.close();
});

test('the person who sent a file unlocks the link after a wrong password, then renames, comments on, deletes and restores the file', async ({
    page,
    browser,
}) => {
    const stamp = Date.now();
    const title = `e2e sender ${stamp}`;
    const password = `pw-${stamp}`;
    const name = `e2e-sent-${stamp}.txt`;
    const renamed = `e2e-renamed-${stamp}.txt`;
    const comment = `edited comment ${stamp}`;
    const url = await createRequest(page, title, password);

    const { page: sender, watch } = await sendThroughLink(browser, url, {
        password,
        name,
        comment: `first comment ${stamp}`,
        check: async p => {
            // A wrong password is refused and the link stays locked.
            await p.getByLabel('Access password', { exact: true }).fill(`wrong-${stamp}`);
            await p.getByRole('button', { name: 'Open' }).click();
            await expect(p.getByText('The password is incorrect.')).toBeVisible();
            await expect(p.getByTestId('request-upload-input')).toHaveCount(0);
        },
    });
    const mine = sender.getByRole('region', { name: 'Files you sent' });
    await expect(mine.getByText(name)).toBeVisible();

    await mine.getByRole('button', { name: `Actions for ${name}` }).click();
    await mine.getByRole('button', { name: 'Rename' }).click();
    const rename = sender.getByRole('dialog', { name: 'Rename' });
    await rename.getByLabel('Name', { exact: true }).fill(renamed);
    await rename.getByRole('button', { name: 'Save' }).click();
    await expect(mine.getByText(renamed)).toBeVisible();

    await mine.getByRole('button', { name: `Actions for ${renamed}` }).click();
    await mine.getByRole('button', { name: 'Edit comment' }).click();
    const edit = sender.getByRole('dialog', { name: 'Edit comment' });
    await edit.getByLabel('Comment', { exact: true }).fill(comment);
    await edit.getByRole('button', { name: 'Save' }).click();
    await expect(mine.getByText(comment)).toBeVisible();
    await expectAccessible(sender);

    // Deleting the only file hides the list until the deletion is undone.
    await mine.getByRole('button', { name: `Delete ${renamed}` }).click();
    await expect(sender.getByText(`${renamed} deleted.`)).toBeVisible();
    await expect(mine).toHaveCount(0);
    await sender.getByRole('button', { name: 'Undo' }).click();
    await expect(sender.getByText(`${renamed} restored.`)).toBeVisible();
    await expect(mine.getByText(renamed)).toBeVisible();
    await watch.expectClean(/status of 401/, /^401 \S*\/api\/v1\/public\/requests\/[^/]+\/unlock$/);
    await sender.context().close();

    await page.goto('files?view=received');
    const row = page.getByRole('table', { name: 'Received files' }).getByRole('row').filter({ hasText: renamed });
    await expect(row).toContainText(comment);
    await expect(row).toContainText(title);
});

test('Enter in the search of members searches and does not create the link', async ({ page }) => {
    const title = `e2e enter ${Date.now()}`;
    await page.goto('requests/new');
    const dialog = page.getByRole('dialog', { name: 'Create file request' });
    await dialog.getByLabel('Title', { exact: true }).fill(title);
    await dialog.getByRole('textbox', { name: 'Access password' }).fill('enter-searches');
    await dialog.getByLabel('Search users', { exact: true }).fill(ADMIN.email);
    await page.keyboard.press('Enter');
    await expect(dialog.getByRole('listitem').filter({ hasText: ADMIN.email })).toBeVisible();
    await expect(dialog).toBeVisible();
    await expect(page).toHaveURL(/\/requests\/new$/);
    const links = await (
        await apiSession(page.request, ADMIN.password)
    ).get<{ items: { title: string }[] }>('file-requests');
    expect(links.items.map(l => l.title)).not.toContain(title);
});

test('a link that cannot be created says why: at the first wrong input, or above the buttons', async ({
    page,
    browser,
}) => {
    const session = await apiSession(page.request, ADMIN.password);
    const user = await createUser(page.request, { prefix: 'request-refused', permissions: ['requests.create'] });
    const name = `e2e refused ${Date.now()}`;
    const group = await session.post<{ id: number }>('groups', { name, member_emails: [user.email] }, 201);
    const context = await signedOutContext(browser, { locale: 'en-US', viewport: { width: 390, height: 600 } });
    const own = await context.newPage();
    await logIn(own, user);
    await expect(own.getByRole('heading', { level: 1 })).toHaveText('Files');
    await own.goto('requests/new');
    const dialog = own.getByRole('dialog', { name: 'Create file request' });
    const title = dialog.getByLabel('Title', { exact: true });
    await dialog.getByRole('textbox', { name: 'Access password' }).fill('refused-link');
    await dialog.getByRole('radio', { name: /^Group/ }).check();
    await expect(title).not.toBeInViewport();
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(title).toBeFocused();
    await expect(title).toBeInViewport();

    // The user leaves the group while the dialog is open.
    await title.fill(name);
    await session.reauth();
    await session.delete(`groups/${group.id}/members/${user.id}`);
    await dialog.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await context.close();
});

test('the owner adds a user and a group as members, the member user handles the received files, and a removed member loses the link', async ({
    page,
    browser,
}) => {
    const stamp = Date.now();
    const title = `e2e members ${stamp}`;
    const password = `pw-${stamp}`;
    const name = `e2e-member-${stamp}.txt`;
    const comment = `for the members ${stamp}`;
    const groupName = `e2e member group ${stamp}`;
    const member = await createUser(page.request, { prefix: 'request-member', permissions: [] });
    const memberName = member.email.split('@')[0];
    await (await apiSession(page.request, ADMIN.password)).post('groups', { name: groupName }, 201);
    const url = await createRequest(page, title, password);
    const { page: sender } = await sendThroughLink(browser, url, { password, name, comment });
    await sender.context().close();

    const members = page
        .locator('section')
        .filter({ has: page.getByRole('heading', { name: 'Members', level: 2, exact: true }) });
    // The rows of the members carry a remove button; the search results carry an add button.
    const memberRow = (text: string) =>
        members
            .getByRole('listitem')
            .filter({ hasText: text })
            .filter({ has: page.getByRole('button', { name: 'Remove', exact: true }) });
    await expect(members.getByText('There are no members.')).toBeVisible();
    await members.getByLabel('Search users', { exact: true }).fill(member.email);
    await members
        .getByRole('listitem')
        .filter({ hasText: member.email })
        .getByRole('button', { name: 'Add', exact: true })
        .click();
    await expect(page.getByText(`${memberName} added as a member.`)).toBeVisible();
    await members.getByLabel('Search groups', { exact: true }).fill(groupName);
    await members
        .getByRole('listitem')
        .filter({ hasText: groupName })
        .getByRole('button', { name: 'Add', exact: true })
        .click();
    await expect(page.getByText(`${groupName} added as a member.`)).toBeVisible();
    await expect(memberRow(member.email)).toBeVisible();
    await expect(memberRow(groupName)).toBeVisible();
    await expectAccessible(page);

    // Being a member of a link brings the switch to the received files and the list of the links.
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    const watch = await watchPage(p);
    await logIn(p, member);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await p
        .getByRole('navigation', { name: 'Switch between sent and received files' })
        .getByRole('link', { name: 'Received', exact: true })
        .click();
    const received = p.getByRole('table', { name: 'Received files' }).getByRole('row').filter({ hasText: name });
    await expect(received).toContainText(comment);
    await expect(received).toContainText(title);

    await p.getByRole('navigation', { name: 'Menu' }).getByRole('link', { name: 'File requests' }).click();
    const memberTab = p.getByRole('tab', { name: 'Member of', exact: true });
    await memberTab.click();
    await expect(memberTab).toHaveAttribute('aria-selected', 'true');
    await p.getByRole('link', { name: title }).first().click();
    await expect(p.getByRole('heading', { name: title, level: 1 })).toBeVisible();
    // A member handles the received files and changes the settings, but does not change the members.
    await expect(p.getByRole('link', { name })).toBeVisible();
    await expect(p.getByRole('button', { name: 'Change settings' })).toBeVisible();
    const memberView = p
        .locator('section')
        .filter({ has: p.getByRole('heading', { name: 'Members', level: 2, exact: true }) });
    await expect(memberView.getByText(groupName)).toBeVisible();
    await expect(memberView.getByRole('button')).toHaveCount(0);
    await expectAccessible(p);
    await watch.expectClean();
    await p.goto('files');

    await memberRow(member.email).getByRole('button', { name: 'Remove', exact: true }).click();
    await expect(page.getByText(`${memberName} removed from the members.`)).toBeVisible();
    await expect(memberRow(member.email)).toHaveCount(0);
    await expect(memberRow(groupName)).toBeVisible();

    // Without a link the user is shown the sent files only.
    await p.goto('files?view=received');
    await expect(p).toHaveURL(/\/files$/);
    await expect(p.getByRole('navigation', { name: 'Switch between sent and received files' })).toHaveCount(0);
    await context.close();
});

test('the switch moves between the sent and the received files through the URL, and a user without links has none', async ({
    page,
    browser,
}) => {
    await page.goto('files');
    const toggle = page.getByRole('navigation', { name: 'Switch between sent and received files' });
    const sent = toggle.getByRole('link', { name: 'Sent', exact: true });
    const received = toggle.getByRole('link', { name: 'Received', exact: true });
    const sentSearch = page.getByLabel('Search by file name', { exact: true });
    const receivedSearch = page.getByLabel('Search received files', { exact: true });
    await expect(sent).toHaveAttribute('aria-current', 'page');
    await expect(received).not.toHaveAttribute('aria-current');
    await expect(sentSearch).toBeVisible();

    await received.click();
    await expect(page).toHaveURL(/\/files\?view=received$/);
    await expect(received).toHaveAttribute('aria-current', 'page');
    await expect(sent).not.toHaveAttribute('aria-current');
    await expect(receivedSearch).toBeVisible();
    await expect(sentSearch).toHaveCount(0);
    await expectAccessible(page);

    await page.goBack();
    await expect(page).toHaveURL(/\/files$/);
    await expect(sentSearch).toBeVisible();
    await page.goForward();
    await expect(received).toHaveAttribute('aria-current', 'page');
    await sent.click();
    await expect(page).toHaveURL(/\/files$/);
    await expect(sent).toHaveAttribute('aria-current', 'page');
    await expect(receivedSearch).toHaveCount(0);

    const user = await createUser(page.request, { prefix: 'no-requests', permissions: [] });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const p = await context.newPage();
    await logIn(p, user);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('Files');
    await expect(p.getByRole('navigation', { name: 'Switch between sent and received files' })).toHaveCount(0);
    await p.goto('files?view=received');
    await expect(p).toHaveURL(/\/files$/);
    await expect(p.getByLabel('Search by file name', { exact: true })).toBeVisible();
    await context.close();
});
