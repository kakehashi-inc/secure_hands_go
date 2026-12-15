import { describe, expect, it } from 'vitest';
import { describeUserAgent } from './userAgent';

describe('describeUserAgent', () => {
    it.each([
        [
            'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36',
            'Chrome',
            'Windows',
        ],
        [
            'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0',
            'Edge',
            'Windows',
        ],
        ['Mozilla/5.0 (X11; Linux x86_64; rv:148.0) Gecko/20100101 Firefox/148.0', 'Firefox', 'Linux'],
        [
            'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15',
            'Safari',
            'macOS',
        ],
        [
            'Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1',
            'Safari',
            'iOS',
        ],
        [
            'Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/140.0 Mobile/15E148 Safari/604.1',
            'Chrome',
            'iOS',
        ],
        [
            'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36',
            'Chrome',
            'Android',
        ],
    ])('reads %s', (ua, browser, os) => {
        expect(describeUserAgent(ua)).toEqual({ browser, os, raw: null });
    });

    it('keeps the first 60 characters of an unknown agent', () => {
        const ua = `curl/8.0 ${'x'.repeat(80)}`;
        expect(describeUserAgent(ua)).toEqual({ browser: null, os: null, raw: ua.slice(0, 60) });
        expect(describeUserAgent(null)).toEqual({ browser: null, os: null, raw: null });
    });
});
