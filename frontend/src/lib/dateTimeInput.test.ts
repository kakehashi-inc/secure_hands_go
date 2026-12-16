import { describe, expect, it } from 'vitest';
import { dateTimeValueOf, padTimePart, parseTimeOfDay, readDateTime, sameDateTime } from './dateTimeInput';

describe('readDateTime', () => {
    it('reads the wall time of the time zone', () => {
        expect(readDateTime({ date: '2026-12-28', hour: '23', minute: '59' }, 'Asia/Tokyo')).toEqual(
            new Date('2026-12-28T14:59:00Z')
        );
    });

    it('uses 23:59:59 without a time', () => {
        expect(readDateTime({ date: '2026-12-28', hour: '', minute: '' }, 'UTC')).toEqual(
            new Date('2026-12-28T23:59:59Z')
        );
        expect(readDateTime({ date: '2026-12-28', hour: '9', minute: '' }, 'UTC')).toEqual(
            new Date('2026-12-28T09:00:00Z')
        );
    });

    it('uses 00:00:00 without a time for the start of a period', () => {
        expect(readDateTime({ date: '2026-12-28', hour: '', minute: '' }, 'Asia/Tokyo', 'start')).toEqual(
            new Date('2026-12-27T15:00:00Z')
        );
        expect(readDateTime({ date: '2026-12-28', hour: '9', minute: '' }, 'UTC', 'start')).toEqual(
            new Date('2026-12-28T09:00:00Z')
        );
    });

    it('moves a skipped time forward and takes the earlier of a repeated one', () => {
        expect(readDateTime({ date: '2027-03-14', hour: '02', minute: '30' }, 'America/New_York')).toEqual(
            new Date('2027-03-14T07:30:00Z')
        );
        expect(readDateTime({ date: '2027-11-07', hour: '01', minute: '30' }, 'America/New_York')).toEqual(
            new Date('2027-11-07T05:30:00Z')
        );
    });

    it('names what is wrong', () => {
        expect(readDateTime({ date: '', hour: '', minute: '' }, 'UTC')).toBe('empty');
        expect(readDateTime({ date: '2027-02-29', hour: '', minute: '' }, 'UTC')).toBe('date');
        expect(readDateTime({ date: '2027/02/01', hour: '', minute: '' }, 'UTC')).toBe('date');
        expect(readDateTime({ date: '2027-02-01', hour: '24', minute: '00' }, 'UTC')).toBe('time');
        expect(readDateTime({ date: '2027-02-01', hour: '', minute: '30' }, 'UTC')).toBe('time');
        expect(parseTimeOfDay('12', '60')).toBeNull();
        expect(padTimePart('7')).toBe('07');
        expect(padTimePart('17')).toBe('17');
    });
});

describe('dateTimeValueOf', () => {
    it('shows an instant as the wall time of the time zone to the minute', () => {
        const v = dateTimeValueOf('2026-12-15T05:07:30Z', 'America/New_York');
        expect(v).toEqual({ date: '2026-12-15', hour: '00', minute: '07' });
        expect(readDateTime(v, 'America/New_York')).toEqual(new Date('2026-12-15T05:07:00Z'));
        expect(sameDateTime(v, { ...v })).toBe(true);
        expect(sameDateTime(v, { ...v, minute: '08' })).toBe(false);
    });
});
