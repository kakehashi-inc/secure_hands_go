import AxeBuilder from '@axe-core/playwright';
import {
    test as base,
    expect,
    type APIRequestContext,
    type Browser,
    type BrowserContext,
    type BrowserContextOptions,
    type Locator,
    type Page,
    type TestInfo,
} from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import accounts from './accounts.json' with { type: 'json' };

/** The base path of the site under test ("" at the root). */
export function basePath(info: TestInfo): string {
    return new URL(String(info.project.use.baseURL)).pathname.replace(/\/$/, '');
}

/** A Content-Security-Policy violation that the page reported. */
interface Violation {
    directive: string;
    blocked: string;
    sample: string;
}

/** Problems that a page reported while a test ran. */
export interface PageWatch {
    consoleErrors: string[];
    failedResponses: string[];
    /**
     * Expects no CSP violation, console error or 4xx and 5xx response. Console
     * errors that match ignoredErrors and responses ("<status> <URL>") that
     * match ignoredResponses do not count.
     */
    expectClean(ignoredErrors?: RegExp, ignoredResponses?: RegExp): Promise<void>;
}

/**
 * A share token that no file has (not even in the format of the tokens), and
 * what its download page reports: the page and the public API answer 404,
 * which the browsers may also log as console errors.
 */
export const UNKNOWN_SHARE = {
    token: '0123456789abcdef',
    errors: /status of 404/,
    responses: /^404 \S*\/(s|api\/v1\/public\/shares)\/0123456789abcdef$/,
};

/** The address of a site logo that is gone: a parallel test on the same server may delete it while a page loads. */
const DELETED_LOGO = /\/branding\/logo-[0-9a-f]+\.\w+$/;

/**
 * The console error of Firefox for a font download that leaving the page aborted (status NS_BINDING_ABORTED). A font
 * that fails to load for another reason reports another status.
 */
const ABORTED_FONT = /downloadable font: download failed .*status=2152398850 /;

/**
 * Starts recording the CSP violations (securitypolicyviolation events), the
 * console errors and the 4xx and 5xx responses of page. A logo that is gone
 * and a font download that leaving the page aborted do not count.
 */
export async function watchPage(page: Page): Promise<PageWatch> {
    await page.addInitScript(() => {
        const list: Violation[] = [];
        (window as unknown as { __shViolations: Violation[] }).__shViolations = list;
        document.addEventListener('securitypolicyviolation', e => {
            list.push({ directive: e.violatedDirective, blocked: e.blockedURI, sample: e.sample });
        });
    });
    const watch: PageWatch = {
        consoleErrors: [],
        failedResponses: [],
        async expectClean(ignoredErrors?: RegExp, ignoredResponses?: RegExp) {
            const violations = await page.evaluate(
                () => (window as unknown as { __shViolations?: Violation[] }).__shViolations ?? []
            );
            expect(violations, 'CSP violations').toEqual([]);
            const errors = watch.consoleErrors.filter(e => ignoredErrors === undefined || !ignoredErrors.test(e));
            expect(errors, 'console errors').toEqual([]);
            const responses = watch.failedResponses.filter(
                r => ignoredResponses === undefined || !ignoredResponses.test(r)
            );
            expect(responses, '4xx and 5xx responses').toEqual([]);
        },
    };
    page.on('console', msg => {
        if (msg.type() === 'error' && !DELETED_LOGO.test(msg.location().url) && !ABORTED_FONT.test(msg.text())) {
            watch.consoleErrors.push(msg.text());
        }
    });
    page.on('pageerror', err => watch.consoleErrors.push(String(err)));
    page.on('response', res => {
        if (res.status() >= 400 && !(res.status() === 404 && DELETED_LOGO.test(res.url()))) {
            watch.failedResponses.push(`${res.status()} ${res.url()}`);
        }
    });
    return watch;
}

/** Returns the text of the key (such as "page.files") in the web interface's locale file of the language code. */
export function localeText(code: string, key: string): string {
    const file = new URL(`../src/i18n/locales/${code}.json`, import.meta.url);
    let value: unknown = JSON.parse(readFileSync(file, 'utf8'));
    for (const part of key.split('.')) {
        value = (value as Record<string, unknown>)[part];
    }
    return String(value);
}

/** Returns the data directory of the server of the project (written by e2e/serve.mjs). */
export function dataDir(info: TestInfo): string {
    const port = new URL(String(info.project.use.baseURL)).port;
    return readFileSync(join(tmpdir(), `secure-hands-e2e-${port}.datadir`), 'utf8');
}

/**
 * Whether the server of the project sends mail: only the server at the root
 * has SMTP, with password resets enabled (e2e/serve.mjs --smtp).
 */
export function hasMail(info: TestInfo): boolean {
    return basePath(info) === '';
}

/** A message that the SMTP sink of the server of the project received. */
export interface SinkMail {
    /** The recipients of the envelope. */
    to: string[];
    subject: string;
    /** The text, decoded. */
    body: string;
}

/**
 * Returns the messages that the SMTP sink of the server of the project
 * received (tools/smtpsink, started by e2e/serve.mjs), the oldest first.
 * Only the server at the root has one; the server under /share has no SMTP.
 */
export function sinkMails(info: TestInfo): SinkMail[] {
    const port = new URL(String(info.project.use.baseURL)).port;
    const dir = readFileSync(join(tmpdir(), `secure-hands-e2e-${port}.maildir`), 'utf8');
    return readdirSync(dir)
        .filter(name => name.endsWith('.eml'))
        .sort()
        .map(name => {
            const raw = readFileSync(join(dir, name), 'utf8');
            const split = raw.indexOf('\r\n\r\n');
            const head = raw.slice(0, split).replace(/\r\n[ \t]+/g, ' ');
            const header = (key: string) =>
                head
                    .split('\r\n')
                    .find(line => line.toLowerCase().startsWith(`${key.toLowerCase()}:`))
                    ?.slice(key.length + 1)
                    .trim() ?? '';
            const subject = header('Subject').replace(/=\?utf-8\?b\?([^?]*)\?=\s*/gi, (_, b64: string) =>
                Buffer.from(b64, 'base64').toString('utf8')
            );
            return {
                to: header('X-Smtpsink-Envelope-To')
                    .split(',')
                    .map(addr => addr.trim().replace(/^<|>$/g, '')),
                subject,
                body: Buffer.from(raw.slice(split + 4).replace(/\r\n/g, ''), 'base64').toString('utf8'),
            };
        });
}

/** Returns the login page that returns to path (without the base path) after login. */
export function loginReturningTo(info: TestInfo, path: string): string {
    return `login?next=${encodeURIComponent(`${basePath(info)}/${path}`)}`;
}

/** The administrator of the test servers (e2e/serve.mjs). */
export const ADMIN = accounts.admin;

/** The file of the signed-in browser state of the administrator for project (without "-setup"). */
export function adminStateFile(info: TestInfo, project: string = info.project.name): string {
    return join(info.project.outputDir, '.auth', `${project}.json`);
}

/** The test with the browser signed in as the administrator (e2e/auth.setup.ts). */
export const adminTest = base.extend({
    // Playwright reads which fixtures a fixture needs from the destructuring
    // of its first argument; this one needs none.
    // eslint-disable-next-line no-empty-pattern
    storageState: async ({}, use, info) => {
        await use(adminStateFile(info));
    },
});

/**
 * Opens a browser context with the project settings and options in which no
 * one is signed in.
 */
export async function signedOutContext(browser: Browser, options: BrowserContextOptions = {}): Promise<BrowserContext> {
    return browser.newContext({ reducedMotion: 'reduce', ...options, storageState: { cookies: [], origins: [] } });
}

/** Expects no axe violation of WCAG 2.2 A and AA on page, once its colors have stopped changing. */
export async function expectAccessible(page: Page): Promise<void> {
    await page.evaluate(() =>
        Promise.allSettled(
            document
                .getAnimations()
                .filter(a => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)))
                .map(a => a.finished)
        )
    );
    const result = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
    expect(result.violations.map(v => ({ id: v.id, nodes: v.nodes.map(n => n.target.join(' ')) }))).toEqual([]);
}

/** Expects page to need no horizontal scrolling; a failure names the elements that reach past the screen. */
export async function expectNoSideScroll(page: Page): Promise<void> {
    const wide = await page.evaluate(() => {
        const width = document.documentElement.clientWidth;
        if (document.documentElement.scrollWidth <= width) {
            return [];
        }
        return Array.from(document.body.querySelectorAll('*'))
            .filter(el => el.getBoundingClientRect().right > width + 0.5)
            .slice(0, 5)
            .map(
                el =>
                    `<${el.tagName.toLowerCase()} class="${el.getAttribute('class') ?? ''}">: ${el.textContent?.slice(0, 60) ?? ''}`
            );
    });
    expect(wide, 'elements wider than the screen').toEqual([]);
}

/** The widths of phones, tablets and computers, with both sides of every width at which the layout changes. */
const WIDTHS = [320, 390, 639, 640, 767, 768, 820, 1023, 1024, 1279, 1280, 1920];

/** Expects page to need no horizontal scrolling at any width from a small phone to a large screen. */
export async function expectFitsEveryWidth(page: Page): Promise<void> {
    for (const width of WIDTHS) {
        await base.step(`${width} px wide`, async () => {
            await page.setViewportSize({ width, height: 800 });
            await expectNoSideScroll(page);
        });
    }
}

let serial = 0;

/** Returns an email address that no other test uses. */
export function uniqueEmail(prefix: string): string {
    serial++;
    return `${prefix}-${Date.now().toString(36)}-${process.pid}-${serial}@example.com`;
}

/** Returns text with its printable ASCII characters in their full-width forms (U+FF01 to U+FF5E). */
export function fullWidth(text: string): string {
    return text.replace(/[!-~]/g, c => String.fromCharCode(c.charCodeAt(0) + 0xfee0));
}

/** Calls the API in the session of request: reads the CSRF token and re-authenticates for important operations. */
export async function apiSession(request: APIRequestContext, password: string) {
    const me = await request.get('api/v1/me');
    expect(me.status()).toBe(200);
    const { csrf_token: csrf } = (await me.json()) as { csrf_token: string };
    const headers = { 'X-CSRF-Token': csrf };
    return {
        async reauth(): Promise<void> {
            const res = await request.post('api/v1/auth/reauth', { headers, data: { password } });
            expect(res.status()).toBe(204);
        },
        async get<T>(path: string): Promise<T> {
            const res = await request.get(`api/v1/${path}`);
            expect(res.status(), await res.text()).toBe(200);
            return (await res.json()) as T;
        },
        async post<T>(path: string, data: unknown, status = 200): Promise<T> {
            const res = await request.post(`api/v1/${path}`, { headers, data });
            expect(res.status(), await res.text()).toBe(status);
            return (await res.json()) as T;
        },
        async put(path: string, body: Buffer, status = 204): Promise<void> {
            const res = await request.put(`api/v1/${path}`, {
                headers: { ...headers, 'Content-Type': 'application/octet-stream' },
                data: body,
            });
            expect(res.status(), await res.text()).toBe(status);
        },
        async delete(path: string, status = 204): Promise<void> {
            const res = await request.delete(`api/v1/${path}`, { headers });
            expect(res.status(), await res.text()).toBe(status);
        },
    };
}

/** A user that a test created. */
export interface TestUser {
    id: number;
    email: string;
    password: string;
}

/**
 * Creates a user through the API in the administrator session of request;
 * the user must change the password at the first login when mustChange. The
 * language is English and the time zone is the site default unless given.
 */
export async function createUser(
    request: APIRequestContext,
    opts: {
        prefix: string;
        role?: 'admin' | 'user';
        mustChange?: boolean;
        permissions?: string[];
        language?: string;
        timezone?: string;
    }
): Promise<TestUser> {
    const email = uniqueEmail(opts.prefix);
    const password = `T3st-${randomUUID()}`;
    const session = await apiSession(request, ADMIN.password);
    await session.reauth();
    const body: Record<string, unknown> = {
        email,
        password,
        role: opts.role ?? 'user',
        must_change_password: opts.mustChange ?? false,
        language: opts.language ?? 'en',
    };
    if (opts.permissions !== undefined) {
        body.permissions = opts.permissions;
    }
    if (opts.timezone !== undefined) {
        body.timezone = opts.timezone;
    }
    const user = await session.post<{ id: number }>('users', body, 201);
    return { id: user.id, email, password };
}

/** Logs in through the login page as user and waits for the page after login. */
export async function logIn(page: Page, user: { email: string; password: string }, path = 'login'): Promise<void> {
    await page.goto(path);
    await page.getByLabel('Login ID', { exact: true }).fill(user.email);
    await page.getByLabel('Password', { exact: true }).fill(user.password);
    await page.getByRole('button', { name: 'Log in' }).click();
}

/** A file that a test chooses in a file input. */
export interface TestFile {
    name: string;
    mimeType: string;
    buffer: Buffer;
}

/** The upload panel of /files. */
export function uploadPanel(page: Page): Locator {
    return page.getByRole('region', { name: 'Upload', exact: true });
}

/** Sends the files chosen in the upload panel. */
export async function sendChosen(page: Page): Promise<void> {
    await uploadPanel(page).getByRole('button', { name: 'Upload', exact: true }).click();
}

/** Chooses file in the upload panel and sends it with the settings on display. */
export async function sendFile(page: Page, file: TestFile): Promise<void> {
    await page.getByTestId('upload-input').setInputFiles(file);
    await sendChosen(page);
}

/** Waits until the upload queue shows name as done. */
export async function expectUploaded(page: Page, name: string): Promise<void> {
    const queue = page.getByRole('region', { name: 'Uploads', exact: true });
    await expect(queue.getByRole('listitem').filter({ hasText: name })).toContainText('Done', { timeout: 30_000 });
}

/**
 * Dispatches a paste of text on the document. Firefox builds the clipboard
 * data of a constructed paste event from its own dataType and data members
 * and ignores clipboardData, so both are given.
 */
export async function pasteText(page: Page, text: string): Promise<void> {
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
