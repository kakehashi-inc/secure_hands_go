import { describe, expect, it } from 'vitest';
import { parseFooterLinks } from './site';

describe('parseFooterLinks', () => {
    it('reads the links of the meta', () => {
        expect(parseFooterLinks('[{"label":"Terms","url":"https://example.com/terms"}]')).toEqual([
            { label: 'Terms', url: 'https://example.com/terms' },
        ]);
    });

    it('drops entries that are not links', () => {
        expect(parseFooterLinks('[{"label":"A"},{"label":1,"url":"x"},null,{"label":"B","url":"/b"}]')).toEqual([
            { label: 'B', url: '/b' },
        ]);
    });

    it('returns no links without the meta or with broken JSON', () => {
        expect(parseFooterLinks(null)).toEqual([]);
        expect(parseFooterLinks('{')).toEqual([]);
        expect(parseFooterLinks('{"label":"A","url":"/a"}')).toEqual([]);
    });
});
