import { expect, type Browser, type Locator, type Page } from '@playwright/test';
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
    type TestUser,
} from './support';

const HOUR = 3_600_000;

/** The year after the current one, so that every time below is in the future. */
const YEAR = new Date().getUTCFullYear() + 1;

/** The browser locale that asks for each language of the site. */
const BROWSER_LOCALES: Record<string, string> = {
    ja: 'ja-JP',
    en: 'en-US',
    'zh-Hans': 'zh-CN',
    'zh-Hant': 'zh-TW',
    ko: 'ko-KR',
    vi: 'vi-VN',
    fil: 'fil-PH',
    ne: 'ne-NP',
    id: 'id-ID',
    my: 'my-MM',
    'pt-BR': 'pt-BR',
    es: 'es-ES',
    th: 'th-TH',
    de: 'de-DE',
    fr: 'fr-FR',
};

/** Returns the day of the month of the nth Sunday (1-based) of month (1-based) in YEAR. */
function nthSunday(month: number, nth: number): number {
    const first = new Date(Date.UTC(YEAR, month - 1, 1)).getUTCDay();
    return 1 + ((7 - first) % 7) + 7 * (nth - 1);
}

/** The UTC value of a time as the <time> elements give it: RFC 3339 without fractions. */
function iso(utc: number): string {
    return new Date(utc).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

/** The wall clock "YYYY-MM-DD HH:mm" of a time at a UTC offset in hours. */
function wallClock(utc: number, offset: number): string {
    return new Date(utc + offset * HOUR).toISOString().slice(0, 16).replace('T', ' ');
}

/** A file that the API returned. */
interface ApiFile {
    id: string;
    name: string;
    created_at: string;
    share_url: string;
}

/**
 * Creates a user with the language and the time zone, logs the user in
 * through the English login page of a new browser context and returns the
 * page, which then shows the language of the user.
 */
async function userPage(admin: Page, browser: Browser, language: string, timezone: string) {
    const user = await createUser(admin.request, { prefix: `datetime-${language}`, language, timezone });
    const context = await signedOutContext(browser, { locale: 'en-US' });
    const page = await context.newPage();
    await logIn(page, user);
    await expect(page).toHaveURL(/\/files$/);
    await expect(page.locator('html')).toHaveAttribute('lang', language);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(localeText(language, 'page.files'));
    await fontsLoaded(page);
    return { page, user };
}

/** Uploads a small text file through the API in the session of page and returns it. */
async function uploadFile(page: Page, user: TestUser, name: string, expiresAt: number): Promise<ApiFile> {
    const session = await apiSession(page.request, user.password);
    const content = Buffer.from(name);
    const upload = await session.post<{ id: string }>(
        'uploads',
        {
            name,
            size: content.length,
            content_type: 'text/plain',
            expires_at: iso(expiresAt),
            downloads_remaining: 5,
        },
        201
    );
    await session.put(`uploads/${upload.id}/chunks/0`, content);
    return session.post<ApiFile>(`uploads/${upload.id}/complete`, undefined, 201);
}

/** Expects the <time> elements of locator to give utc in the list format "YYYY-MM-DD HH:mm" at the offset. */
async function expectListTimes(locator: Locator, utc: number, offset: number): Promise<void> {
    const times = locator.locator(`time[datetime="${iso(utc)}"]`);
    await expect(times.first()).toBeVisible();
    for (const time of await times.all()) {
        await expect(time).toHaveText(wallClock(utc, offset));
    }
}

/**
 * Expects time to give utc in the long format of a language at the offset in
 * hours: Gregorian year, day of the month, 24-hour "HH:mm" (with ":" or ".",
 * as Indonesian writes it) and the UTC offset, all in Latin digits. The words
 * and the spaces between the parts differ between the ICU versions of the
 * browsers, so the text is not compared whole.
 */
async function expectDetailTime(time: Locator, utc: number, offset: number): Promise<void> {
    await expect(time).toHaveAttribute('datetime', iso(utc));
    const text = (await time.textContent()) ?? '';
    expect(text.match(/\p{Nd}/gu)?.filter(d => !/[0-9]/.test(d)) ?? [], `digits in "${text}"`).toEqual([]);
    const wall = wallClock(utc, offset);
    const numbers = text.match(/\d+/g) ?? [];
    expect(numbers, `year in "${text}"`).toContain(wall.slice(0, 4));
    expect(numbers.map(Number), `day in "${text}"`).toContain(Number(wall.slice(8, 10)));
    expect(text, 'the 24-hour time').toMatch(
        new RegExp(`(^|\\D)${wall.slice(11, 13)}[:.]${wall.slice(14, 16)}(\\D|$)`)
    );
    const sign = offset < 0 ? '[-\\u2212]' : '\\+';
    expect(text, 'the UTC offset').toMatch(
        offset === 0 ? /(GMT|UTC)(?![+\-\u2212]?0*[1-9])/ : new RegExp(`${sign}0?${Math.abs(offset)}(\\D|$)`)
    );
}

/** Expects page to carry the note of the machine translation exactly when the language is machine-translated. */
async function expectMachineTranslationNote(page: Page, code: string, machine: boolean): Promise<void> {
    if (machine) {
        await expect(page.getByText(localeText(code, 'machineTranslation.notice'), { exact: true })).toBeVisible();
    } else {
        await expect(page.getByText(localeText('ja', 'machineTranslation.notice'), { exact: true })).toHaveCount(0);
        await expect(page.getByText(localeText('en', 'machineTranslation.notice'), { exact: true })).toHaveCount(0);
    }
}

// 15:45 in Tokyo: a 12-hour clock would show 3:45.
const TOKYO_AFTERNOON = Date.UTC(YEAR, 5, 30, 6, 45);

for (const { code, status } of languages) {
    const machine = status === 'machine';

    test(`${code}: the list, the detail and the download page show Gregorian dates, Latin digits and 24-hour times`, async ({
        page,
        browser,
    }) => {
        const { page: p, user } = await userPage(page, browser, code, 'Asia/Tokyo');
        const watch = await watchPage(p);
        const name = `e2e-datetime-${code}-${Date.now()}.txt`;
        const file = await uploadFile(p, user, name, TOKYO_AFTERNOON);
        const created = Date.parse(file.created_at);

        await p.reload();
        const row = p.getByRole('row').filter({ hasText: name });
        await expectListTimes(row, TOKYO_AFTERNOON, 9);
        await expectListTimes(row, created, 9);
        await expectMachineTranslationNote(p, code, machine);

        await p.getByRole('link', { name }).click();
        const dialog = p.getByRole('dialog', { name });
        await expectListTimes(dialog, TOKYO_AFTERNOON, 9);
        await expectDetailTime(dialog.locator(`time[datetime="${iso(created)}"]`).first(), created, 9);
        await watch.expectClean();
        await p.context().close();

        const context = await signedOutContext(browser, { locale: BROWSER_LOCALES[code], timezoneId: 'Asia/Tokyo' });
        const pub = await context.newPage();
        const pubWatch = await watchPage(pub);
        await pub.goto(file.share_url);
        await expect(pub.locator('html')).toHaveAttribute('lang', code);
        const times = pub.locator(`time[datetime="${iso(TOKYO_AFTERNOON)}"]`);
        await expect(times).toHaveCount(2);
        await expect(times.first()).toHaveText(wallClock(TOKYO_AFTERNOON, 9));
        await expectDetailTime(times.last(), TOKYO_AFTERNOON, 9);
        await expectMachineTranslationNote(pub, code, machine);
        await fontsLoaded(pub);
        await pub.goto('login');
        await expect(pub.locator('html')).toHaveAttribute('lang', code);
        await expectMachineTranslationNote(pub, code, machine);
        await pubWatch.expectClean();
        await context.close();
    });
}

/**
 * Times around the two changes of daylight saving time in New York in YEAR,
 * with the UTC offset of New York at each: the clock moves from 02:00 to 03:00
 * on the second Sunday of March and from 02:00 back to 01:00 on the first
 * Sunday of November.
 */
const DST_TIMES = [
    { label: 'dst-start-before', utc: Date.UTC(YEAR, 2, nthSunday(3, 2), 6, 30), newYork: -5 },
    { label: 'dst-start-after', utc: Date.UTC(YEAR, 2, nthSunday(3, 2), 7, 30), newYork: -4 },
    { label: 'dst-end-before', utc: Date.UTC(YEAR, 10, nthSunday(11, 1), 5, 30), newYork: -4 },
    { label: 'dst-end-after', utc: Date.UTC(YEAR, 10, nthSunday(11, 1), 6, 30), newYork: -5 },
];

const ZONES: { zone: string; offset: (newYork: number) => number }[] = [
    { zone: 'Asia/Tokyo', offset: () => 9 },
    { zone: 'America/New_York', offset: newYork => newYork },
    { zone: 'UTC', offset: () => 0 },
];

for (const { zone, offset } of ZONES) {
    test(`${zone}: times around the daylight saving time changes are shown in the time zone`, async ({
        page,
        browser,
    }) => {
        const { page: p, user } = await userPage(page, browser, 'en', zone);
        const watch = await watchPage(p);
        const stamp = Date.now();
        const files: ((typeof DST_TIMES)[number] & { file: ApiFile })[] = [];
        for (const t of DST_TIMES) {
            files.push({ ...t, file: await uploadFile(p, user, `e2e-${t.label}-${stamp}.txt`, t.utc) });
        }
        await p.reload();
        for (const f of files) {
            await expectListTimes(p.getByRole('row').filter({ hasText: f.file.name }), f.utc, offset(f.newYork));
        }
        await watch.expectClean();
        await p.context().close();

        const context = await signedOutContext(browser, { locale: 'en-US', timezoneId: zone });
        const pub = await context.newPage();
        const pubWatch = await watchPage(pub);
        for (const f of files) {
            await pub.goto(f.file.share_url);
            const times = pub.locator(`time[datetime="${iso(f.utc)}"]`);
            await expect(times).toHaveCount(2);
            await expect(times.first()).toHaveText(wallClock(f.utc, offset(f.newYork)));
            await expectDetailTime(times.last(), f.utc, offset(f.newYork));
            await fontsLoaded(pub);
        }
        await pubWatch.expectClean();
        await context.close();
    });
}
