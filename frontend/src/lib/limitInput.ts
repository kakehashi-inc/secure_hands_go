// What the limit fields of the screens hold as typed (an expiry and a
// count, each with its check box), and how they are read.
import type { FileUpdate } from '../api/types';
import { formatIsoDate, parseIsoDate, addDays } from './calendar';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeProblem, type DateTimeValue } from './dateTimeInput';
import {
    DAY_SECONDS,
    expiryDateProblem,
    maxExpiryDays,
    startExpiryDays,
    utcTime,
    type ExpiryDateProblem,
    type ExpiryFields,
    type UploadPolicy,
} from './uploadSettings';
import { utcToZonedTime } from '../i18n/format';

/** How an expiry is entered: as a number of days or as a date and time. */
export type ExpiryUnit = 'days' | 'date';

/** An expiry as typed; off is no expiry. */
export interface ExpiryInput {
    on: boolean;
    unit: ExpiryUnit;
    days: string;
    date: DateTimeValue;
}

/** A count as typed; off is unlimited. */
export interface CountInput {
    on: boolean;
    count: string;
}

/** Why an expiry cannot be used. */
export type ExpiryInputProblem = 'days' | DateTimeProblem | ExpiryDateProblem;

/** Returns the input of an expiry of days (null is none). */
export function expiryInputOf(days: number | null, policy: UploadPolicy): ExpiryInput {
    return {
        on: days !== null,
        unit: 'days',
        days: String(days ?? startExpiryDays(policy)),
        date: EMPTY_DATE_TIME,
    };
}

/** Returns the input that shows an expiry of the API (null is none) as a date and time in timeZone. */
export function expiryInputAt(at: string | null, policy: UploadPolicy, timeZone: string): ExpiryInput {
    const input = expiryInputOf(null, policy);
    if (at === null) {
        return input;
    }
    const z = utcToZonedTime(at, timeZone);
    const two = (n: number) => String(n).padStart(2, '0');
    return {
        ...input,
        on: true,
        unit: 'date',
        date: { date: formatIsoDate(z), hour: two(z.hour), minute: two(z.minute) },
    };
}

/** Reports whether a and b are the same expiry as typed. */
export function sameExpiry(a: ExpiryInput, b: ExpiryInput): boolean {
    if (!a.on || !b.on) {
        return a.on === b.on;
    }
    if (a.unit !== b.unit) {
        return false;
    }
    return a.unit === 'days'
        ? a.days === b.days
        : a.date.date === b.date.date && a.date.hour === b.date.hour && a.date.minute === b.date.minute;
}

/** Reports whether a and b are the same count as typed. */
export function sameCount(a: CountInput, b: CountInput): boolean {
    return a.on === b.on && (!a.on || a.count === b.count);
}

/** Returns the input of a count (null is unlimited), which starts with start when it is turned on. */
export function countInputOf(count: number | null, start: number): CountInput {
    return { on: count !== null, count: String(count ?? start) };
}

/** Reads a whole number from min to max, or returns null. */
export function wholeNumber(text: string, min: number, max: number): number | null {
    const s = text.trim();
    if (!/^\d{1,9}$/.test(s)) {
        return null;
    }
    const n = Number(s);
    return n >= min && n <= max ? n : null;
}

/** Reads v as the expiry fields of the API at now (milliseconds), or returns why it cannot. */
export function readExpiry(
    v: ExpiryInput,
    policy: UploadPolicy,
    timeZone: string,
    now: number
): ExpiryFields | ExpiryInputProblem {
    if (!v.on) {
        return { no_expiry: true };
    }
    if (v.unit === 'days') {
        const days = wholeNumber(v.days, 1, maxExpiryDays(policy));
        return days === null ? 'days' : { expires_in: days * DAY_SECONDS };
    }
    const at = readDateTime(v.date, timeZone);
    if (!(at instanceof Date)) {
        return at;
    }
    return expiryDateProblem(at, policy, now) ?? { expires_at: utcTime(at) };
}

/** Returns the expiry fields of a change, in which no expiry is a time of null. */
export function expiryChange(limit: ExpiryFields): Pick<FileUpdate, 'expires_at' | 'expires_in'> {
    const { no_expiry: none, expires_at, expires_in } = limit;
    if (none === true) {
        return { expires_at: null };
    }
    return expires_in !== undefined ? { expires_in } : { expires_at };
}

/**
 * Returns the last minute of the day that is days after now in timeZone,
 * or of the day before while that is over the maximum of the policy.
 */
export function expiryDateAfter(days: number, policy: UploadPolicy, timeZone: string, now: number): DateTimeValue {
    const today = utcToZonedTime(now, timeZone);
    const value = (n: number): DateTimeValue => ({
        date: formatIsoDate(addDays({ year: today.year, month: today.month, day: today.day }, n)),
        hour: '23',
        minute: '59',
    });
    const at = readDateTime(value(days), timeZone);
    return at instanceof Date && expiryDateProblem(at, policy, now) === 'tooLate' ? value(days - 1) : value(days);
}

/**
 * Returns v entered in unit. A date starts with the day that the typed days
 * reach; the days of a date are kept as they were.
 */
export function withExpiryUnit(
    v: ExpiryInput,
    unit: ExpiryUnit,
    policy: UploadPolicy,
    timeZone: string,
    now: number
): ExpiryInput {
    if (unit !== 'date' || parseIsoDate(v.date.date.trim()) !== null) {
        return { ...v, unit };
    }
    const days = wholeNumber(v.days, 1, maxExpiryDays(policy)) ?? startExpiryDays(policy);
    return { ...v, unit, date: expiryDateAfter(days, policy, timeZone, now) };
}
