// Calendar dates of the Gregorian calendar without a time or a time zone,
// for the date input and its calendar. Everything is integer arithmetic on
// day numbers, so no time zone of the browser takes part.

/** A calendar date; month is 1 to 12. */
export interface CalendarDate {
    year: number;
    month: number;
    day: number;
}

/** Reports whether year is a leap year. */
export function isLeapYear(year: number): boolean {
    return (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0;
}

/** Returns the number of days of the month of year. */
export function daysInMonth(year: number, month: number): number {
    return [31, isLeapYear(year) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1];
}

/** Reads "YYYY-MM-DD", or returns null when it is not a date that exists. */
export function parseIsoDate(s: string): CalendarDate | null {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
    if (m === null) {
        return null;
    }
    const d = { year: +m[1], month: +m[2], day: +m[3] };
    if (d.year < 1 || d.month < 1 || d.month > 12 || d.day < 1 || d.day > daysInMonth(d.year, d.month)) {
        return null;
    }
    return d;
}

/** Formats d as "YYYY-MM-DD". */
export function formatIsoDate(d: CalendarDate): string {
    const p = (n: number, len: number) => String(n).padStart(len, '0');
    return `${p(d.year, 4)}-${p(d.month, 2)}-${p(d.day, 2)}`;
}

/** Returns the number of days from 1970-01-01 to d. */
export function dayNumber(d: CalendarDate): number {
    const y = d.month <= 2 ? d.year - 1 : d.year;
    const era = Math.floor(y / 400);
    const yoe = y - era * 400;
    const mp = (d.month + 9) % 12;
    const doy = Math.floor((153 * mp + 2) / 5) + d.day - 1;
    const doe = yoe * 365 + Math.floor(yoe / 4) - Math.floor(yoe / 100) + doy;
    return era * 146097 + doe - 719468;
}

/** Returns the date of the day number n (days from 1970-01-01). */
export function fromDayNumber(n: number): CalendarDate {
    const z = n + 719468;
    const era = Math.floor(z / 146097);
    const doe = z - era * 146097;
    const yoe = Math.floor((doe - Math.floor(doe / 1460) + Math.floor(doe / 36524) - Math.floor(doe / 146096)) / 365);
    const doy = doe - (365 * yoe + Math.floor(yoe / 4) - Math.floor(yoe / 100));
    const mp = Math.floor((5 * doy + 2) / 153);
    const day = doy - Math.floor((153 * mp + 2) / 5) + 1;
    const month = mp < 10 ? mp + 3 : mp - 9;
    return { year: yoe + era * 400 + (month <= 2 ? 1 : 0), month, day };
}

/** Returns the day of the week of d: 0 Sunday to 6 Saturday. */
export function weekday(d: CalendarDate): number {
    // 1970-01-01 was a Thursday (4).
    return (((dayNumber(d) + 4) % 7) + 7) % 7;
}

/** Returns d moved by n days. */
export function addDays(d: CalendarDate, n: number): CalendarDate {
    return fromDayNumber(dayNumber(d) + n);
}

/** Returns d moved by n months; a day past the end of the new month becomes its last day. */
export function addMonths(d: CalendarDate, n: number): CalendarDate {
    const index = d.year * 12 + (d.month - 1) + n;
    const year = Math.floor(index / 12);
    const month = index - year * 12 + 1;
    return { year, month, day: Math.min(d.day, daysInMonth(year, month)) };
}

/** Compares two dates: negative when a is earlier, 0 when equal, positive when later. */
export function compareDates(a: CalendarDate, b: CalendarDate): number {
    return dayNumber(a) - dayNumber(b);
}

/** Returns the first day of the week of d, for weeks that start on firstDay (1 Monday, 7 Sunday). */
export function startOfWeek(d: CalendarDate, firstDay: 1 | 7): CalendarDate {
    const start = firstDay % 7;
    return addDays(d, -((weekday(d) - start + 7) % 7));
}

/** Returns the last day of the week of d. */
export function endOfWeek(d: CalendarDate, firstDay: 1 | 7): CalendarDate {
    return addDays(startOfWeek(d, firstDay), 6);
}

/**
 * Returns the weeks that show the month of year: whole weeks starting on
 * firstDay, from the week of the first day to the week of the last day.
 */
export function monthGrid(year: number, month: number, firstDay: 1 | 7): CalendarDate[][] {
    const first = startOfWeek({ year, month, day: 1 }, firstDay);
    const last = endOfWeek({ year, month, day: daysInMonth(year, month) }, firstDay);
    const weeks: CalendarDate[][] = [];
    for (let n = dayNumber(first); n <= dayNumber(last); n += 7) {
        weeks.push(Array.from({ length: 7 }, (_, i) => fromDayNumber(n + i)));
    }
    return weeks;
}

/** Returns the days of the week from firstDay: 0 Sunday to 6 Saturday. */
export function weekdayOrder(firstDay: 1 | 7): number[] {
    const start = firstDay % 7;
    return Array.from({ length: 7 }, (_, i) => (start + i) % 7);
}
