// Every date, time, duration and number shown by the web interface is formatted
// here; ESLint forbids the Date getters and the Intl date formats elsewhere.
// All languages use the Gregorian calendar, Latin digits and the 24-hour clock.
import type { Lang } from './languages';

/** A point in time: a Date, milliseconds since the epoch, or an RFC 3339 string. */
export type DateInput = Date | number | string;

/** The time zone used when the given one is unknown to the browser. */
const UTC = 'UTC';

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

function toDate(value: DateInput): Date {
    return value instanceof Date ? value : new Date(value);
}

/** Date.UTC for any year, including 0 to 99 (which Date.UTC moves to 19xx). */
function utcMillis(year: number, month: number, day: number, hour: number, minute: number, second: number): number {
    const d = new Date(0);
    d.setUTCFullYear(year, month - 1, day);
    d.setUTCHours(hour, minute, second, 0);
    return d.getTime();
}

/** Fixed options of every date format: Gregorian, Latin digits, 24 hours. */
const COMMON_OPTIONS = { calendar: 'gregory', numberingSystem: 'latn', hourCycle: 'h23' } as const;

/** The numeric fields of a time in a time zone, zero-padded. */
interface NumericFields {
    year: string;
    month: string;
    day: string;
    hour: string;
    minute: string;
    second: string;
}

const numericFormats = new Map<string, Intl.DateTimeFormat>();

/**
 * Returns the format of the numeric fields in timeZone, or null when the
 * browser does not know timeZone.
 */
function numericFormat(timeZone: string): Intl.DateTimeFormat | null {
    let f = numericFormats.get(timeZone);
    if (f === undefined) {
        try {
            f = new Intl.DateTimeFormat('en-US', {
                ...COMMON_OPTIONS,
                timeZone,
                year: 'numeric',
                month: '2-digit',
                day: '2-digit',
                hour: '2-digit',
                minute: '2-digit',
                second: '2-digit',
            });
        } catch (e) {
            if (e instanceof RangeError) {
                return null;
            }
            throw e;
        }
        numericFormats.set(timeZone, f);
    }
    return f;
}

/**
 * Returns the numeric fields of date in timeZone. A time zone that the browser
 * does not know is replaced by UTC, and fallback is true.
 */
function numericFields(date: Date, timeZone: string): { fields: NumericFields; fallback: boolean } {
    let format = numericFormat(timeZone);
    const fallback = format === null;
    format ??= numericFormat(UTC) as Intl.DateTimeFormat;
    const fields: NumericFields = { year: '', month: '', day: '', hour: '', minute: '', second: '' };
    for (const part of format.formatToParts(date)) {
        if (part.type in fields) {
            fields[part.type as keyof NumericFields] = part.value;
        }
    }
    fields.year = fields.year.padStart(4, '0');
    return { fields, fallback };
}

/** Reports whether the browser knows the IANA time zone name. */
export function isKnownTimeZone(timeZone: string): boolean {
    return numericFormat(timeZone) !== null;
}

/**
 * Returns the time zone of the browser, or null when the browser does not
 * tell it.
 */
export function browserTimeZone(): string | null {
    const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
    return zone && isKnownTimeZone(zone) ? zone : null;
}

/**
 * Formats a time for tables and lists: "YYYY-MM-DD HH:mm" in timeZone. A time
 * zone that the browser does not know is replaced by UTC, and " UTC" is
 * appended.
 */
export function formatListDateTime(value: DateInput, timeZone: string): string {
    const { fields: f, fallback } = numericFields(toDate(value), timeZone);
    return `${f.year}-${f.month}-${f.day} ${f.hour}:${f.minute}${fallback ? ' UTC' : ''}`;
}

/**
 * Formats a time for log tables: "YYYY-MM-DD HH:mm:ss" in timeZone, with the
 * same replacement as formatListDateTime.
 */
export function formatLogDateTime(value: DateInput, timeZone: string): string {
    const { fields: f, fallback } = numericFields(toDate(value), timeZone);
    return `${f.year}-${f.month}-${f.day} ${f.hour}:${f.minute}:${f.second}${fallback ? ' UTC' : ''}`;
}

/**
 * Formats the time of day "HH:mm" of a time in timeZone (UTC when the
 * browser does not know timeZone).
 */
export function formatTimeOfDay(value: DateInput, timeZone: string): string {
    const { fields: f } = numericFields(toDate(value), timeZone);
    return `${f.hour}:${f.minute}`;
}

/**
 * Formats a time for file names: "YYYYMMDD-HHmmss" in timeZone (UTC when the
 * browser does not know timeZone).
 */
export function formatFileStamp(value: DateInput, timeZone: string): string {
    const { fields: f } = numericFields(toDate(value), timeZone);
    return `${f.year}${f.month}${f.day}-${f.hour}${f.minute}${f.second}`;
}

const detailFormats = new Map<string, Intl.DateTimeFormat>();

/**
 * Returns the format of detail pages in the language for timeZone; for UTC
 * as a replacement, without the time zone name.
 */
function detailFormat(lang: Lang, timeZone: string, withZoneName: boolean): Intl.DateTimeFormat {
    const key = `${lang}\n${timeZone}\n${withZoneName}`;
    let f = detailFormats.get(key);
    if (f === undefined) {
        f = new Intl.DateTimeFormat(lang, {
            ...COMMON_OPTIONS,
            timeZone,
            year: 'numeric',
            month: 'long',
            day: 'numeric',
            weekday: 'short',
            hour: '2-digit',
            minute: '2-digit',
            ...(withZoneName ? { timeZoneName: 'shortOffset' } : {}),
        });
        detailFormats.set(key, f);
    }
    return f;
}

/**
 * Returns the parts of formatDetailDateTime: the language's own long format
 * with the weekday and the UTC offset (such as "GMT+9"). A time zone that the
 * browser does not know is replaced by UTC, without the offset part.
 */
export function detailDateTimeParts(
    value: DateInput,
    lang: Lang,
    timeZone: string
): { parts: Intl.DateTimeFormatPart[]; fallback: boolean } {
    const fallback = !isKnownTimeZone(timeZone);
    const f = detailFormat(lang, fallback ? UTC : timeZone, !fallback);
    return { parts: f.formatToParts(toDate(value)), fallback };
}

/**
 * Formats a time for detail pages and public pages in the language's own long
 * format, with the weekday and the UTC offset. A time zone that the browser
 * does not know is replaced by UTC, and " UTC" is appended.
 */
export function formatDetailDateTime(value: DateInput, lang: Lang, timeZone: string): string {
    const { parts, fallback } = detailDateTimeParts(value, lang, timeZone);
    return parts.map(p => p.value).join('') + (fallback ? ' UTC' : '');
}

/**
 * Returns the generic long name of timeZone in the language (such as "Japan
 * Standard Time"), or the name itself when the browser does not know it.
 */
export function timeZoneDisplayName(timeZone: string, lang: Lang, at: DateInput = Date.now()): string {
    if (!isKnownTimeZone(timeZone)) {
        return timeZone;
    }
    const parts = new Intl.DateTimeFormat(lang, { timeZone, timeZoneName: 'longGeneric' }).formatToParts(toDate(at));
    return parts.find(p => p.type === 'timeZoneName')?.value ?? timeZone;
}

/**
 * Returns the UTC offset of timeZone at the time in the language's short form
 * (such as "GMT+9"), or null when the browser does not know timeZone.
 */
export function formatUtcOffset(timeZone: string, lang: Lang, at: DateInput = Date.now()): string | null {
    if (!isKnownTimeZone(timeZone)) {
        return null;
    }
    const parts = new Intl.DateTimeFormat(lang, { timeZone, timeZoneName: 'shortOffset' }).formatToParts(toDate(at));
    return parts.find(p => p.type === 'timeZoneName')?.value ?? null;
}

/** A relative time as the value and unit of Intl.RelativeTimeFormat. */
export interface RelativeTime {
    value: number;
    unit: 'second' | 'minute' | 'hour' | 'day';
}

/**
 * Returns how far value is from now as a relative time, or null when it is
 * 30 days or more away.
 *
 * Under 60 seconds is "now" (0 seconds) in the past and 1 minute in the
 * future. Otherwise the largest of minutes (under 60 minutes), hours (under
 * 24 hours) and days, rounded toward zero; in the future at least 1.
 */
export function relativeTime(value: DateInput, now: DateInput = Date.now()): RelativeTime | null {
    const diff = toDate(value).getTime() - toDate(now).getTime();
    const abs = Math.abs(diff);
    const signed = (n: number): number => (diff > 0 ? Math.max(1, n) : -n);
    if (abs < MINUTE) {
        return diff > 0 ? { value: 1, unit: 'minute' } : { value: 0, unit: 'second' };
    }
    if (abs < HOUR) {
        return { value: signed(Math.trunc(abs / MINUTE)), unit: 'minute' };
    }
    if (abs < DAY) {
        return { value: signed(Math.trunc(abs / HOUR)), unit: 'hour' };
    }
    if (abs < 30 * DAY) {
        return { value: signed(Math.trunc(abs / DAY)), unit: 'day' };
    }
    return null;
}

/**
 * Formats how far value is from now in the language (such as "3 hours ago"),
 * or as formatListDateTime in timeZone when it is 30 days or more away.
 */
export function formatRelative(value: DateInput, lang: Lang, timeZone: string, now: DateInput = Date.now()): string {
    const rel = relativeTime(value, now);
    if (rel === null) {
        return formatListDateTime(value, timeZone);
    }
    // The -u-nu-latn extension selects Latin digits; the options of
    // RelativeTimeFormat in the TypeScript library lack numberingSystem.
    return new Intl.RelativeTimeFormat(`${lang}-u-nu-latn`, { numeric: 'auto' }).format(rel.value, rel.unit);
}

/** The binary units of formatBytes, from the smallest. */
const BYTE_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'] as const;

/**
 * Formats a size in bytes with a binary unit (such as "1.5 GiB"): bytes
 * as a whole number, larger units with up to one decimal.
 */
export function formatBytes(bytes: number, lang: Lang): string {
    let value = bytes;
    let unit = 0;
    while (Math.abs(value) >= 1024 && unit < BYTE_UNITS.length - 1) {
        value /= 1024;
        unit++;
    }
    const n = new Intl.NumberFormat(lang, {
        numberingSystem: 'latn',
        maximumFractionDigits: unit === 0 ? 0 : 1,
    }).format(value);
    return `${n} ${BYTE_UNITS[unit]}`;
}

/** Formats a number in the language, with Latin digits. */
export function formatNumber(n: number, lang: Lang): string {
    return new Intl.NumberFormat(lang, { numberingSystem: 'latn' }).format(n);
}

/**
 * Formats a duration in seconds as its two largest non-zero units of days,
 * hours and minutes (such as "3 days, 5 minutes"), or returns null when it is
 * under one minute.
 */
export function formatDuration(seconds: number, lang: Lang): string | null {
    const minutes = Math.trunc(seconds / 60);
    if (minutes < 1) {
        return null;
    }
    const units: [number, 'day' | 'hour' | 'minute'][] = [
        [Math.trunc(minutes / 1440), 'day'],
        [Math.trunc(minutes / 60) % 24, 'hour'],
        [minutes % 60, 'minute'],
    ];
    const items = units
        .filter(([n]) => n > 0)
        .slice(0, 2)
        .map(([n, unit]) =>
            new Intl.NumberFormat(lang, { style: 'unit', unit, unitDisplay: 'long', numberingSystem: 'latn' }).format(n)
        );
    return new Intl.ListFormat(lang, { type: 'unit', style: 'long' }).format(items);
}

/**
 * The first day of the week in the calendars of each language (1 Monday, 7
 * Sunday), from the CLDR week data of the language's main region. Browsers
 * differ in whether they expose the week data, so it is kept here.
 */
const FIRST_DAY_OF_WEEK: Readonly<Record<string, 1 | 7>> = {
    ja: 7,
    en: 7,
    'zh-Hans': 1,
    'zh-Hant': 7,
    ko: 7,
    vi: 1,
    fil: 7,
    ne: 7,
    id: 7,
    my: 7,
    'pt-BR': 7,
    es: 1,
    th: 7,
    de: 1,
    fr: 1,
};

/** Returns the first day of the week in the language: 1 Monday or 7 Sunday. */
export function firstDayOfWeek(lang: Lang): 1 | 7 {
    return Object.hasOwn(FIRST_DAY_OF_WEEK, lang) ? FIRST_DAY_OF_WEEK[lang] : 7;
}

/** A wall-clock date and time; month is 1 to 12. */
export interface WallTime {
    year: number;
    month: number;
    day: number;
    hour: number;
    minute: number;
    second: number;
}

/** Returns the offset of timeZone from UTC at the instant, in milliseconds. */
function offsetAt(instant: number, timeZone: string): number {
    const { fields: f } = numericFields(new Date(instant), timeZone);
    const wall = utcMillis(+f.year, +f.month, +f.day, +f.hour, +f.minute, +f.second);
    return wall - Math.floor(instant / 1000) * 1000;
}

/**
 * Returns the wall time of the clocks of timeZone at the time value (UTC
 * when the browser does not know timeZone), to the minute.
 */
export function utcToZonedTime(value: DateInput, timeZone: string): WallTime {
    const { fields: f } = numericFields(toDate(value), timeZone);
    return { year: +f.year, month: +f.month, day: +f.day, hour: +f.hour, minute: +f.minute, second: 0 };
}

/** Formats a wall time as the value of <input type="datetime-local"> ("YYYY-MM-DDTHH:mm"). */
export function formatWallTimeInput(w: WallTime): string {
    const p = (n: number, len = 2) => String(n).padStart(len, '0');
    return `${p(w.year, 4)}-${p(w.month)}-${p(w.day)}T${p(w.hour)}:${p(w.minute)}`;
}

/** Reads the value of <input type="datetime-local">, or returns null when it is not one. */
export function parseWallTimeInput(value: string): WallTime | null {
    const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(value);
    if (m === null) {
        return null;
    }
    return {
        year: +m[1],
        month: +m[2],
        day: +m[3],
        hour: +m[4],
        minute: +m[5],
        second: m[6] === undefined ? 0 : +m[6],
    };
}

/**
 * Returns the instant at which the clocks of timeZone show the wall time. A
 * time that a daylight saving change skips is moved forward by the length of
 * the change; a time that occurs twice is the earlier one. A time zone that
 * the browser does not know is replaced by UTC.
 */
export function zonedTimeToUtc(wall: WallTime, timeZone: string): Date {
    const zone = isKnownTimeZone(timeZone) ? timeZone : UTC;
    const local = utcMillis(wall.year, wall.month, wall.day, wall.hour, wall.minute, wall.second);
    const before = offsetAt(local - DAY, zone);
    const after = offsetAt(local + DAY, zone);
    // A larger offset gives an earlier instant; try it first.
    for (const offset of before >= after ? [before, after] : [after, before]) {
        if (offsetAt(local - offset, zone) === offset) {
            return new Date(local - offset);
        }
    }
    // Skipped: the offset before the change moves the time forward.
    return new Date(local - before);
}

/** A calendar date of the date input; month is 1 to 12. */
export interface DateParts {
    year: number;
    month: number;
    day: number;
}

/**
 * Returns the names of the days of the week in the language, from Sunday
 * (index 0) to Saturday.
 */
export function weekdayNames(lang: Lang, width: 'long' | 'short' | 'narrow'): string[] {
    const f = new Intl.DateTimeFormat(lang, { ...COMMON_OPTIONS, timeZone: UTC, weekday: width });
    // 2023-01-01 was a Sunday.
    return Array.from({ length: 7 }, (_, i) => f.format(utcMillis(2023, 1, 1 + i, 12, 0, 0)));
}

/** Formats the month of a calendar in the language (such as "December 2026"). */
export function formatMonthYear(year: number, month: number, lang: Lang): string {
    return new Intl.DateTimeFormat(lang, { ...COMMON_OPTIONS, timeZone: UTC, year: 'numeric', month: 'long' }).format(
        utcMillis(year, month, 1, 12, 0, 0)
    );
}

/** Formats a calendar date in the language's long form with the weekday. */
export function formatCalendarDate(d: DateParts, lang: Lang): string {
    return new Intl.DateTimeFormat(lang, {
        ...COMMON_OPTIONS,
        timeZone: UTC,
        year: 'numeric',
        month: 'long',
        day: 'numeric',
        weekday: 'long',
    }).format(utcMillis(d.year, d.month, d.day, 12, 0, 0));
}
