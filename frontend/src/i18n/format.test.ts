import { describe, expect, it } from 'vitest';
import {
    detailDateTimeParts,
    firstDayOfWeek,
    formatDetailDateTime,
    formatDuration,
    formatFileStamp,
    formatListDateTime,
    formatLogDateTime,
    formatRelative,
    formatUtcOffset,
    isKnownTimeZone,
    relativeTime,
    timeZoneDisplayName,
    zonedTimeToUtc,
    formatBytes,
    formatTimeOfDay,
    formatWallTimeInput,
    parseWallTimeInput,
    utcToZonedTime,
    formatCalendarDate,
    formatMonthYear,
    weekdayNames,
    type WallTime,
} from './format';
import { LANGUAGES } from './languages';

const AT = '2026-12-14T06:30:45Z';

function partValues(parts: Intl.DateTimeFormatPart[]): Record<string, string> {
    const out: Record<string, string> = {};
    for (const p of parts) {
        if (p.type !== 'literal') {
            out[p.type] = p.value;
        }
    }
    return out;
}

describe('numeric formats', () => {
    it('formats lists, logs and file names in the time zone', () => {
        expect(formatListDateTime(AT, 'Asia/Tokyo')).toBe('2026-12-14 15:30');
        expect(formatLogDateTime(AT, 'Asia/Tokyo')).toBe('2026-12-14 15:30:45');
        expect(formatFileStamp(AT, 'Asia/Tokyo')).toBe('20261214-153045');
        expect(formatListDateTime(AT, 'UTC')).toBe('2026-12-14 06:30');
        expect(formatListDateTime(new Date(AT).getTime(), 'America/New_York')).toBe('2026-12-14 01:30');
    });

    it('writes midnight as 00 and pads the fields', () => {
        expect(formatLogDateTime('2026-12-14T15:00:00Z', 'Asia/Tokyo')).toBe('2026-12-15 00:00:00');
        expect(formatLogDateTime('2026-01-02T03:04:05Z', 'UTC')).toBe('2026-01-02 03:04:05');
    });

    it('falls back to UTC for an unknown time zone', () => {
        expect(isKnownTimeZone('Mars/Olympus_Mons')).toBe(false);
        expect(formatListDateTime(AT, 'Mars/Olympus_Mons')).toBe('2026-12-14 06:30 UTC');
        expect(formatLogDateTime(AT, 'Mars/Olympus_Mons')).toBe('2026-12-14 06:30:45 UTC');
        expect(formatFileStamp(AT, 'Mars/Olympus_Mons')).toBe('20261214-063045');
    });
});

describe('detailDateTimeParts', () => {
    it('uses the Gregorian calendar, Latin digits and 24 hours in every language', () => {
        for (const { code } of LANGUAGES) {
            const { parts, fallback } = detailDateTimeParts('2026-12-28T14:59:00Z', code, 'Asia/Tokyo');
            const v = partValues(parts);
            expect(fallback).toBe(false);
            expect(v.year, code).toBe('2026');
            expect(v.day, code).toBe('28');
            expect(v.hour, code).toBe('23');
            expect(v.minute, code).toBe('59');
            expect(v.weekday, code).toBeTruthy();
            expect(v.month, code).toBeTruthy();
            expect(v.timeZoneName, code).toMatch(/^(GMT|UTC)\+9$/);
        }
    });

    it('shows both offsets around a daylight saving change', () => {
        const before = partValues(detailDateTimeParts('2026-03-08T06:59:00Z', 'en', 'America/New_York').parts);
        const after = partValues(detailDateTimeParts('2026-03-08T07:00:00Z', 'en', 'America/New_York').parts);
        expect([before.hour, before.minute, before.timeZoneName]).toEqual(['01', '59', 'GMT-5']);
        expect([after.hour, after.minute, after.timeZoneName]).toEqual(['03', '00', 'GMT-4']);
    });

    it('appends UTC for an unknown time zone', () => {
        const { parts, fallback } = detailDateTimeParts(AT, 'en', 'Mars/Olympus_Mons');
        expect(fallback).toBe(true);
        expect(partValues(parts).timeZoneName).toBeUndefined();
        expect(formatDetailDateTime(AT, 'en', 'Mars/Olympus_Mons')).toMatch(/06:30 UTC$/);
    });
});

describe('relativeTime', () => {
    const now = Date.parse('2026-12-14T00:00:00Z');
    const cases: [number, ReturnType<typeof relativeTime>][] = [
        [0, { value: 0, unit: 'second' }],
        [-59_999, { value: 0, unit: 'second' }],
        [1, { value: 1, unit: 'minute' }],
        [59_999, { value: 1, unit: 'minute' }],
        [-60_000, { value: -1, unit: 'minute' }],
        [-(59 * 60_000 + 59_999), { value: -59, unit: 'minute' }],
        [90 * 60_000, { value: 1, unit: 'hour' }],
        [-(23 * 3_600_000 + 3_599_999), { value: -23, unit: 'hour' }],
        [24 * 3_600_000, { value: 1, unit: 'day' }],
        [-(29 * 86_400_000 + 86_399_999), { value: -29, unit: 'day' }],
        [30 * 86_400_000, null],
        [-30 * 86_400_000, null],
    ];
    it.each(cases)('at %d ms', (diff, want) => {
        expect(relativeTime(now + diff, now)).toEqual(want);
    });

    it('formats 30 days or more as the list format', () => {
        expect(formatRelative(now - 31 * 86_400_000, 'en', 'UTC', now)).toBe('2026-11-13 00:00');
        expect(formatRelative(now - 3 * 3_600_000, 'en', 'UTC', now)).toMatch(/3/);
    });
});

describe('formatDuration', () => {
    it('shows the two largest non-zero units', () => {
        expect(formatDuration(59, 'en')).toBeNull();
        const days = new Intl.NumberFormat('en', { style: 'unit', unit: 'day', unitDisplay: 'long' }).format(3);
        const minutes = new Intl.NumberFormat('en', { style: 'unit', unit: 'minute', unitDisplay: 'long' }).format(5);
        const text = formatDuration(3 * 86_400 + 5 * 60 + 59, 'en') ?? '';
        expect(text).toContain(days);
        expect(text).toContain(minutes);
        expect(formatDuration(2 * 86_400 + 4 * 3_600 + 7 * 60, 'en')).not.toMatch(/minute/);
    });
});

describe('time zone names', () => {
    it('names the zone and its offset', () => {
        expect(formatUtcOffset('Asia/Tokyo', 'en', AT)).toBe('GMT+9');
        expect(formatUtcOffset('Mars/Olympus_Mons', 'en', AT)).toBeNull();
        expect(timeZoneDisplayName('Asia/Tokyo', 'en', AT)).toMatch(/Japan/);
        expect(timeZoneDisplayName('Mars/Olympus_Mons', 'en', AT)).toBe('Mars/Olympus_Mons');
    });
});

describe('firstDayOfWeek', () => {
    it('knows every language', () => {
        expect(firstDayOfWeek('ja')).toBe(7);
        expect(firstDayOfWeek('de')).toBe(1);
        expect(firstDayOfWeek('zh-Hans')).toBe(1);
        expect(firstDayOfWeek('zh-Hant')).toBe(7);
        for (const { code } of LANGUAGES) {
            expect([1, 7]).toContain(firstDayOfWeek(code));
        }
    });
});

describe('zonedTimeToUtc', () => {
    const wall = (year: number, month: number, day: number, hour: number, minute: number) => ({
        year,
        month,
        day,
        hour,
        minute,
        second: 0,
    });

    it('converts a wall time of the time zone', () => {
        expect(zonedTimeToUtc(wall(2026, 12, 14, 15, 30), 'Asia/Tokyo').toISOString()).toBe('2026-12-14T06:30:00.000Z');
        expect(zonedTimeToUtc({ ...wall(2026, 12, 31, 23, 59), second: 59 }, 'UTC').toISOString()).toBe(
            '2026-12-31T23:59:59.000Z'
        );
    });

    it('moves a skipped time forward and takes the earlier of a repeated time', () => {
        expect(zonedTimeToUtc(wall(2026, 3, 8, 2, 30), 'America/New_York').toISOString()).toBe(
            '2026-03-08T07:30:00.000Z'
        );
        expect(zonedTimeToUtc(wall(2026, 11, 1, 1, 30), 'America/New_York').toISOString()).toBe(
            '2026-11-01T05:30:00.000Z'
        );
    });

    it('uses UTC for an unknown time zone and keeps years below 100', () => {
        expect(zonedTimeToUtc(wall(2026, 6, 1, 12, 0), 'Mars/Olympus_Mons').toISOString()).toBe(
            '2026-06-01T12:00:00.000Z'
        );
        expect(zonedTimeToUtc(wall(50, 1, 1, 0, 0), 'UTC').toISOString()).toBe('0050-01-01T00:00:00.000Z');
    });
});

describe('formatBytes', () => {
    it.each([
        [0, 'en', '0 B'],
        [1023, 'en', '1,023 B'],
        [1536, 'en', '1.5 KiB'],
        [10 * 1024 ** 3, 'en', '10 GiB'],
        [1.25 * 1024 ** 4, 'de', '1,3 TiB'],
    ])('formats %d in %s', (bytes, lang, want) => {
        expect(formatBytes(bytes, lang)).toBe(want);
    });
});

describe('wall time of inputs', () => {
    it('formats the time of day and the datetime-local value in the time zone', () => {
        const at = '2026-12-15T05:07:30Z';
        expect(formatTimeOfDay(at, 'Asia/Tokyo')).toBe('14:07');
        const wall = utcToZonedTime(at, 'America/New_York');
        expect(formatWallTimeInput(wall)).toBe('2026-12-15T00:07');
        expect(
            zonedTimeToUtc(parseWallTimeInput('2026-12-15T00:07') as WallTime, 'America/New_York').toISOString()
        ).toBe('2026-12-15T05:07:00.000Z');
        expect(parseWallTimeInput('2026-12-15')).toBeNull();
    });
});

describe('calendar labels', () => {
    it('names the days of the week from Sunday', () => {
        expect(weekdayNames('en', 'short')).toEqual(['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']);
        expect(weekdayNames('ja', 'narrow')[0]).toBe('日');
    });

    it('names a month and a date with Latin digits', () => {
        expect(formatMonthYear(2026, 12, 'en')).toBe('December 2026');
        expect(formatMonthYear(2026, 12, 'ja')).toBe('2026年12月');
        expect(formatCalendarDate({ year: 2026, month: 12, day: 15 }, 'en')).toBe('Tuesday, December 15, 2026');
        expect(formatMonthYear(2026, 1, 'th')).toMatch(/2026/);
    });
});
