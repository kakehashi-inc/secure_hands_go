import { describe, expect, it } from 'vitest';
import { qrMatrix, qrPath, qrSize } from './qr';
import { joinLinks, mailtoHref } from './share';

describe('share', () => {
    it('builds a mailto URL without a recipient', () => {
        expect(mailtoHref('Site: a&b.txt', ['Line 1', 'https://example.org/s/x?y=1'])).toBe(
            'mailto:?subject=Site%3A%20a%26b.txt&body=Line%201%0D%0Ahttps%3A%2F%2Fexample.org%2Fs%2Fx%3Fy%3D1'
        );
    });

    it('joins links and counts the missing ones', () => {
        expect(joinLinks(['a', null, 'b', ''])).toEqual({ text: 'a\nb', skipped: 2 });
    });
});

describe('qr', () => {
    it('draws runs of dark modules inside the quiet zone', () => {
        const m = { count: 3, isDark: (r: number, c: number) => r === c || (r === 0 && c === 1) };
        expect(qrPath(m)).toBe('M4 4h2v1h-2zM5 5h1v1h-1zM6 6h1v1h-1z');
        expect(qrSize(m)).toBe(11);
    });

    it('encodes a URL with the smallest version that fits', () => {
        const m = qrMatrix('https://example.org/s/abcdefghijklmnopqrstuvwxyz0123456789');
        expect(m.count).toBe(33);
        expect(m.isDark(0, 0)).toBe(true);
        expect(qrPath(m).startsWith('M4 4h7v1h-7z')).toBe(true);
    });
});
