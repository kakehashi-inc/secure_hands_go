import { describe, expect, it } from 'vitest';
import { quotaBytes, quotaValue } from './QuotaField';

describe('quotaValue and quotaBytes', () => {
    it('maps null to the site setting and 0 to no limit', () => {
        expect(quotaValue(null)).toEqual({ mode: 'default' });
        expect(quotaValue(0)).toEqual({ mode: 'unlimited' });
        expect(quotaBytes({ mode: 'default' })).toBeNull();
        expect(quotaBytes({ mode: 'unlimited' })).toBe(0);
    });

    it('chooses the largest whole unit', () => {
        expect(quotaValue(5 * 1024 ** 3)).toEqual({ mode: 'custom', amount: '5', unit: 'GiB' });
        expect(quotaValue(1536 * 1024 ** 2)).toEqual({ mode: 'custom', amount: '1.5', unit: 'GiB' });
        expect(quotaValue(300 * 1024 ** 2)).toEqual({ mode: 'custom', amount: '300', unit: 'MiB' });
        expect(quotaValue(2 * 1024 ** 4)).toEqual({ mode: 'custom', amount: '2', unit: 'TiB' });
    });

    it('converts an amount to bytes', () => {
        expect(quotaBytes({ mode: 'custom', amount: '1.5', unit: 'GiB' })).toBe(1536 * 1024 ** 2);
        expect(quotaBytes({ mode: 'custom', amount: '10', unit: 'MiB' })).toBe(10 * 1024 ** 2);
    });

    it('refuses an amount that is not a positive number', () => {
        for (const amount of ['', ' ', '0', '-1', 'abc', 'Infinity']) {
            expect(quotaBytes({ mode: 'custom', amount, unit: 'GiB' })).toBeUndefined();
        }
    });
});
