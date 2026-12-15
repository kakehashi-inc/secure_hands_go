import { describe, expect, it } from 'vitest';
import { shortenedExpiry } from './expiry';

const current = '2027-01-31T10:30:45Z';
const now = Date.parse('2026-12-15T12:00:00Z');

describe('shortenedExpiry', () => {
    it('accepts a time after now up to the current expiry', () => {
        expect(shortenedExpiry({ date: '2027-01-31', hour: '10', minute: '30' }, 'UTC', current, now)).toEqual(
            new Date('2027-01-31T10:30:00Z')
        );
        expect(shortenedExpiry({ date: '2026-12-20', hour: '', minute: '' }, 'Asia/Tokyo', current, now)).toEqual(
            new Date('2026-12-20T14:59:59Z')
        );
    });

    it('refuses a later expiry and one that is not after now', () => {
        expect(shortenedExpiry({ date: '2027-01-31', hour: '10', minute: '31' }, 'UTC', current, now)).toBe('tooLate');
        expect(shortenedExpiry({ date: '2027-01-31', hour: '', minute: '' }, 'UTC', current, now)).toBe('tooLate');
        expect(shortenedExpiry({ date: '2026-12-15', hour: '12', minute: '00' }, 'UTC', current, now)).toBe('tooSoon');
    });

    it('passes on what cannot be read', () => {
        expect(shortenedExpiry({ date: '', hour: '', minute: '' }, 'UTC', current, now)).toBe('empty');
        expect(shortenedExpiry({ date: '2027-02-30', hour: '', minute: '' }, 'UTC', current, now)).toBe('date');
        expect(shortenedExpiry({ date: '2027-01-02', hour: '24', minute: '' }, 'UTC', current, now)).toBe('time');
    });
});
