import { expect, type Page, type TestInfo } from '@playwright/test';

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
     * errors that match ignoredErrors do not count.
     */
    expectClean(ignoredErrors?: RegExp): Promise<void>;
}

/**
 * Starts recording the CSP violations (securitypolicyviolation events), the
 * console errors and the 4xx and 5xx responses of page.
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
        async expectClean(ignoredErrors?: RegExp) {
            const violations = await page.evaluate(
                () => (window as unknown as { __shViolations?: Violation[] }).__shViolations ?? []
            );
            expect(violations, 'CSP violations').toEqual([]);
            const errors = watch.consoleErrors.filter(e => ignoredErrors === undefined || !ignoredErrors.test(e));
            expect(errors, 'console errors').toEqual([]);
            expect(watch.failedResponses, '4xx and 5xx responses').toEqual([]);
        },
    };
    page.on('console', msg => {
        if (msg.type() === 'error') {
            watch.consoleErrors.push(msg.text());
        }
    });
    page.on('pageerror', err => watch.consoleErrors.push(String(err)));
    page.on('response', res => {
        if (res.status() >= 400) {
            watch.failedResponses.push(`${res.status()} ${res.url()}`);
        }
    });
    return watch;
}
