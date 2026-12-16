import { describe, expect, it } from 'vitest';
import notice from '../../../NOTICE?raw';
import thirdPartyLicenses from '../../../THIRD_PARTY_LICENSES.txt?raw';
import { parseNoticeHeading, parseThirdPartyLicenses } from './legal';

const SEPARATOR = '='.repeat(80);

describe('legal', () => {
    it('reads the product name and the copyright lines of NOTICE', () => {
        expect(parseNoticeHeading('Product\nCopyright 2026 Holder\n\nThis product includes...\n')).toEqual({
            product: 'Product',
            copyright: ['Copyright 2026 Holder'],
        });
        expect(parseNoticeHeading('\r\nProduct\r\nCopyright A\r\nCopyright B\r\n')).toEqual({
            product: 'Product',
            copyright: ['Copyright A', 'Copyright B'],
        });
        expect(parseNoticeHeading('')).toBeNull();
    });

    it('splits the third-party licenses into components', () => {
        const text = [
            'Heading',
            '',
            'Intro.',
            '',
            SEPARATOR,
            'first/module',
            'License: MIT',
            '',
            'File: LICENSE',
            '',
            'MIT text',
            '',
            SEPARATOR,
            'second',
            'License: Apache-2.0 AND BSD-3-Clause',
            '',
            'File: LICENSE',
            '',
            'Apache text',
            '',
            'File: NOTICE',
            '',
            'Notice text',
            '',
        ].join('\n');
        expect(parseThirdPartyLicenses(text)).toEqual([
            { name: 'first/module', license: 'MIT', text: 'File: LICENSE\n\nMIT text' },
            {
                name: 'second',
                license: 'Apache-2.0 AND BSD-3-Clause',
                text: 'File: LICENSE\n\nApache text\n\nFile: NOTICE\n\nNotice text',
            },
        ]);
        expect(parseThirdPartyLicenses(text.replace(/\n/g, '\r\n'))).toHaveLength(2);
    });

    it('rejects a text without components or with a malformed one', () => {
        expect(parseThirdPartyLicenses('Heading only\n')).toBeNull();
        expect(parseThirdPartyLicenses(`Heading\n${SEPARATOR}\nname\nno license line\n`)).toBeNull();
        expect(parseThirdPartyLicenses(`Heading\n${SEPARATOR}\n\nLicense: MIT\n`)).toBeNull();
    });

    it('reads the THIRD_PARTY_LICENSES.txt and NOTICE of the repository', () => {
        const components = parseThirdPartyLicenses(thirdPartyLicenses);
        expect(components).not.toBeNull();
        expect(components?.[0]?.name).toBe('Go (runtime and standard library)');
        for (const c of components ?? []) {
            expect(c.license).not.toBe('');
            expect(c.text.startsWith('File: ')).toBe(true);
        }
        expect(parseNoticeHeading(notice)?.product).toBe('SecureHands');
    });
});
