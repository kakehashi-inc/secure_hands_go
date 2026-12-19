import { describe, expect, it } from 'vitest';
import { groupTimezones } from './timezones';

describe('groupTimezones', () => {
    it('groups the zones by region, those without a region first', () => {
        expect(groupTimezones(['Asia/Tokyo', 'America/Argentina/Buenos_Aires', 'Asia/Ho_Chi_Minh', 'UTC'])).toEqual([
            { region: null, zones: [{ zone: 'UTC', city: 'UTC' }] },
            {
                region: 'Asia',
                zones: [
                    { zone: 'Asia/Tokyo', city: 'Tokyo' },
                    { zone: 'Asia/Ho_Chi_Minh', city: 'Ho Chi Minh' },
                ],
            },
            {
                region: 'America',
                zones: [{ zone: 'America/Argentina/Buenos_Aires', city: 'Argentina/Buenos Aires' }],
            },
        ]);
        expect(groupTimezones([])).toEqual([]);
    });
});
