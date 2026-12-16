// The value of the date and time input: a date "YYYY-MM-DD" and the hour
// and minute of the 24-hour clock, read as the wall time of a time zone.
import { utcToZonedTime, zonedTimeToUtc, type DateInput } from '../i18n/format';
import { formatIsoDate, parseIsoDate } from './calendar';

/** What the date and time input holds, as typed. */
export interface DateTimeValue {
    date: string;
    hour: string;
    minute: string;
}

export const EMPTY_DATE_TIME: DateTimeValue = { date: '', hour: '', minute: '' };

/** Why a date and time cannot be read. */
export type DateTimeProblem = 'empty' | 'date' | 'time';

/** What a date without a time means: the end (23:59:59) or the start (00:00:00) of the day. */
export type MissingTime = 'end' | 'start';

/** Reads the hour and the minute; both empty is the end (or with missing "start", the start) of the day. */
export function parseTimeOfDay(
    hour: string,
    minute: string,
    missing: MissingTime = 'end'
): { hour: number; minute: number; second: number } | null {
    const h = hour.trim();
    const m = minute.trim();
    if (h === '' && m === '') {
        return missing === 'start' ? { hour: 0, minute: 0, second: 0 } : { hour: 23, minute: 59, second: 59 };
    }
    if (!/^\d{1,2}$/.test(h) || !/^(\d{1,2})?$/.test(m)) {
        return null;
    }
    const hh = Number(h);
    const mm = m === '' ? 0 : Number(m);
    return hh <= 23 && mm <= 59 ? { hour: hh, minute: mm, second: 0 } : null;
}

/**
 * Reads v as the wall time of timeZone and returns the instant, or why it
 * cannot; a date without a time is read as missing says. A time that
 * daylight saving time skips moves forward; a time that occurs twice is the
 * earlier one.
 */
export function readDateTime(v: DateTimeValue, timeZone: string, missing: MissingTime = 'end'): Date | DateTimeProblem {
    if (v.date.trim() === '') {
        return 'empty';
    }
    const d = parseIsoDate(v.date.trim());
    if (d === null) {
        return 'date';
    }
    const time = parseTimeOfDay(v.hour, v.minute, missing);
    if (time === null) {
        return 'time';
    }
    return zonedTimeToUtc({ year: d.year, month: d.month, day: d.day, ...time }, timeZone);
}

/** Returns the value that shows the time value at in timeZone, to the minute. */
export function dateTimeValueOf(at: DateInput, timeZone: string): DateTimeValue {
    const w = utcToZonedTime(at, timeZone);
    return { date: formatIsoDate(w), hour: String(w.hour).padStart(2, '0'), minute: String(w.minute).padStart(2, '0') };
}

/** Reports whether two values hold the same text. */
export function sameDateTime(a: DateTimeValue, b: DateTimeValue): boolean {
    return a.date === b.date && a.hour === b.hour && a.minute === b.minute;
}

/** Pads a typed hour or minute to two digits when it is a number. */
export function padTimePart(s: string): string {
    return /^\d$/.test(s.trim()) ? `0${s.trim()}` : s;
}
