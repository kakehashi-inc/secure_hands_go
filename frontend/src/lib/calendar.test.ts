import { describe, expect, it } from 'vitest';
import {
    addDays,
    addMonths,
    dayNumber,
    endOfWeek,
    formatIsoDate,
    fromDayNumber,
    monthGrid,
    parseIsoDate,
    startOfWeek,
    weekday,
    weekdayOrder,
} from './calendar';

describe('calendar', () => {
    it('parses only dates that exist', () => {
        expect(parseIsoDate('2028-02-29')).toEqual({ year: 2028, month: 2, day: 29 });
        expect(parseIsoDate('2027-02-29')).toBeNull();
        expect(parseIsoDate('2100-02-29')).toBeNull();
        expect(parseIsoDate('2000-02-29')).not.toBeNull();
        expect(parseIsoDate('2026-13-01')).toBeNull();
        expect(parseIsoDate('2026-1-01')).toBeNull();
        expect(parseIsoDate('0000-01-01')).toBeNull();
    });

    it('converts day numbers both ways', () => {
        expect(dayNumber({ year: 1970, month: 1, day: 1 })).toBe(0);
        expect(dayNumber({ year: 2000, month: 3, day: 1 })).toBe(11017);
        for (const n of [-1000, -1, 0, 59, 365, 11017, 20000, 2932896]) {
            expect(dayNumber(fromDayNumber(n))).toBe(n);
        }
        expect(formatIsoDate(fromDayNumber(20802))).toBe('2026-12-15');
    });

    it('knows the day of the week', () => {
        expect(weekday({ year: 2026, month: 12, day: 15 })).toBe(2);
        expect(weekday({ year: 1970, month: 1, day: 1 })).toBe(4);
        expect(weekday({ year: 2000, month: 1, day: 1 })).toBe(6);
    });

    it('moves by days and months', () => {
        expect(addDays({ year: 2026, month: 12, day: 31 }, 1)).toEqual({ year: 2027, month: 1, day: 1 });
        expect(addMonths({ year: 2027, month: 1, day: 31 }, 1)).toEqual({ year: 2027, month: 2, day: 28 });
        expect(addMonths({ year: 2027, month: 1, day: 15 }, -1)).toEqual({ year: 2026, month: 12, day: 15 });
        expect(addMonths({ year: 2027, month: 3, day: 31 }, 12)).toEqual({ year: 2028, month: 3, day: 31 });
    });

    it('builds whole weeks for both first days', () => {
        const sunday = monthGrid(2026, 12, 7);
        expect(formatIsoDate(sunday[0][0])).toBe('2026-11-29');
        expect(formatIsoDate(sunday.at(-1)![6])).toBe('2027-01-02');
        const monday = monthGrid(2026, 12, 1);
        expect(formatIsoDate(monday[0][0])).toBe('2026-11-30');
        expect(formatIsoDate(monday.at(-1)![6])).toBe('2027-01-03');
        expect(monthGrid(2026, 2, 7)).toHaveLength(4);
        expect(weekdayOrder(1)).toEqual([1, 2, 3, 4, 5, 6, 0]);
        expect(weekdayOrder(7)).toEqual([0, 1, 2, 3, 4, 5, 6]);
        const d = { year: 2026, month: 12, day: 15 };
        expect(formatIsoDate(startOfWeek(d, 1))).toBe('2026-12-14');
        expect(formatIsoDate(endOfWeek(d, 7))).toBe('2026-12-19');
    });
});
