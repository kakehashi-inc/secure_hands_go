import { describe, expect, it } from 'vitest';
import {
    countInputOf,
    expiryDateAfter,
    expiryInputAt,
    expiryInputOf,
    readExpiry,
    sameCount,
    sameExpiry,
    wholeNumber,
    withExpiryUnit,
} from './limitInput';
import type { UploadPolicy } from './uploadSettings';

const OPEN: UploadPolicy = {
    max_expiry_days: 0,
    max_downloads: 0,
    allow_no_expiry: true,
    allow_unlimited_downloads: true,
};
const STRICT: UploadPolicy = { ...OPEN, max_expiry_days: 14, max_downloads: 5, allow_no_expiry: false };
const TOKYO = 'Asia/Tokyo';
// 2026-12-19 10:30 in Tokyo.
const NOW = Date.UTC(2026, 11, 19, 1, 30);

describe('limit inputs', () => {
    it('start off with the value that turning them on gives', () => {
        expect(expiryInputOf(null, OPEN)).toMatchObject({ on: false, unit: 'days', days: '14' });
        expect(expiryInputOf(3, OPEN)).toMatchObject({ on: true, unit: 'days', days: '3' });
        expect(countInputOf(null, 5)).toEqual({ on: false, count: '5' });
        expect(countInputOf(2, 5)).toEqual({ on: true, count: '2' });
    });

    it('show an expiry of the API in the time zone, and tell whether it was changed', () => {
        const at = expiryInputAt('2026-12-31T14:59:00Z', OPEN, TOKYO);
        expect(at).toMatchObject({
            on: true,
            unit: 'date',
            date: { date: '2026-12-31', hour: '23', minute: '59' },
        });
        expect(expiryInputAt(null, OPEN, TOKYO)).toEqual(expiryInputOf(null, OPEN));
        expect(sameExpiry(at, { ...at, days: '3' })).toBe(true);
        expect(sameExpiry(at, { ...at, on: false })).toBe(false);
        expect(sameExpiry(at, { ...at, unit: 'days' })).toBe(false);
        expect(sameExpiry(at, { ...at, date: { ...at.date, minute: '00' } })).toBe(false);
        expect(sameExpiry({ ...at, on: false }, { ...at, on: false, unit: 'days' })).toBe(true);
    });

    it('tell whether a count was changed', () => {
        const five = countInputOf(5, 5);
        expect(sameCount(five, { on: true, count: '5' })).toBe(true);
        expect(sameCount(five, { on: true, count: '4' })).toBe(false);
        expect(sameCount(five, { on: false, count: '5' })).toBe(false);
        expect(sameCount({ on: false, count: '5' }, { on: false, count: '4' })).toBe(true);
    });

    it('read whole numbers within a range', () => {
        expect(wholeNumber(' 12 ', 1, 100)).toBe(12);
        for (const s of ['', '0', '101', '1.5', '-1', 'x', '9999999999']) {
            expect(wholeNumber(s, 1, 100), s).toBeNull();
        }
    });
});

describe('readExpiry', () => {
    it('reads no expiry and days', () => {
        expect(readExpiry(expiryInputOf(null, OPEN), OPEN, TOKYO, NOW)).toEqual({ no_expiry: true });
        expect(readExpiry(expiryInputOf(2, OPEN), OPEN, TOKYO, NOW)).toEqual({ expires_in: 172_800 });
        expect(readExpiry({ ...expiryInputOf(2, OPEN), days: '' }, OPEN, TOKYO, NOW)).toBe('days');
        expect(readExpiry({ ...expiryInputOf(2, STRICT), days: '15' }, STRICT, TOKYO, NOW)).toBe('days');
    });

    it('reads a date in the time zone and checks it against the policy', () => {
        const on = (date: string, hour: string, minute: string) => ({
            ...expiryInputOf(1, STRICT),
            unit: 'date' as const,
            date: { date, hour, minute },
        });
        expect(readExpiry(on('2026-12-20', '09', '00'), STRICT, TOKYO, NOW)).toEqual({
            expires_at: '2026-12-20T00:00:00Z',
        });
        expect(readExpiry(on('', '', ''), STRICT, TOKYO, NOW)).toBe('empty');
        expect(readExpiry(on('2026-13-40', '', ''), STRICT, TOKYO, NOW)).toBe('date');
        expect(readExpiry(on('2026-12-20', '25', ''), STRICT, TOKYO, NOW)).toBe('time');
        expect(readExpiry(on('2026-12-19', '10', '30'), STRICT, TOKYO, NOW)).toBe('tooSoon');
        expect(readExpiry(on('2027-03-01', '', ''), STRICT, TOKYO, NOW)).toBe('tooLate');
    });
});

describe('the date of an expiry', () => {
    it('is the end of the day that the days reach, within the maximum', () => {
        expect(expiryDateAfter(14, OPEN, TOKYO, NOW)).toEqual({ date: '2027-01-02', hour: '23', minute: '59' });
        expect(expiryDateAfter(14, STRICT, TOKYO, NOW)).toEqual({ date: '2027-01-01', hour: '23', minute: '59' });
    });

    it('fills in when the unit changes to a date and stays when there is one', () => {
        const days = expiryInputOf(3, OPEN);
        const date = withExpiryUnit(days, 'date', OPEN, TOKYO, NOW);
        expect(date).toMatchObject({ unit: 'date', date: { date: '2026-12-22', hour: '23', minute: '59' } });
        const typed = { ...date, unit: 'days' as const, days: '9', date: { date: '2027-02-01', hour: '', minute: '' } };
        expect(withExpiryUnit(typed, 'date', OPEN, TOKYO, NOW).date.date).toBe('2027-02-01');
        expect(withExpiryUnit(date, 'days', OPEN, TOKYO, NOW)).toMatchObject({ unit: 'days', days: '3' });
    });
});
