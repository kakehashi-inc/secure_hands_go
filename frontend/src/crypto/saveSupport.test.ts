import { describe, expect, it } from 'vitest';
import { isAppleMobile, saveSupport } from './saveSupport';

const UA = {
    chromeWindows:
        'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36',
    edge: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0',
    chromeAndroid:
        'Mozilla/5.0 (Linux; Android 14; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Mobile Safari/537.36',
    firefox136: 'Mozilla/5.0 (X11; Linux x86_64; rv:136.0) Gecko/20100101 Firefox/136.0',
    firefox135: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:135.0) Gecko/20100101 Firefox/135.0',
    firefoxAndroid: 'Mozilla/5.0 (Android 14; Mobile; rv:146.0) Gecko/146.0 Firefox/146.0',
    safariMac:
        'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15',
    iphone: 'Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1',
    chromeIos:
        'Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/143.0 Mobile/15E148 Safari/604.1',
};

describe('saveSupport', () => {
    it('lets Chromium-based browsers use File System Access and the worker', () => {
        for (const ua of [UA.chromeWindows, UA.edge, UA.chromeAndroid]) {
            expect(saveSupport({ userAgent: ua, maxTouchPoints: 0 })).toEqual({
                fileSystemAccess: true,
                serviceWorker: true,
                appleMobile: false,
            });
        }
    });

    it('lets Firefox use the worker from version 136 on the desktop only', () => {
        expect(saveSupport({ userAgent: UA.firefox136, maxTouchPoints: 0 }).serviceWorker).toBe(true);
        expect(saveSupport({ userAgent: UA.firefox135, maxTouchPoints: 0 }).serviceWorker).toBe(false);
        expect(saveSupport({ userAgent: UA.firefoxAndroid, maxTouchPoints: 5 }).serviceWorker).toBe(false);
    });

    it('keeps Safari and every browser on iOS and iPadOS on the Blob', () => {
        expect(saveSupport({ userAgent: UA.safariMac, maxTouchPoints: 0 })).toEqual({
            fileSystemAccess: true,
            serviceWorker: false,
            appleMobile: false,
        });
        for (const ua of [UA.iphone, UA.chromeIos]) {
            expect(saveSupport({ userAgent: ua, maxTouchPoints: 5 })).toEqual({
                fileSystemAccess: false,
                serviceWorker: false,
                appleMobile: true,
            });
        }
    });

    it('tells iPadOS asking for the desktop site by its touch points', () => {
        expect(isAppleMobile({ userAgent: UA.safariMac, maxTouchPoints: 5 })).toBe(true);
        expect(isAppleMobile({ userAgent: UA.safariMac, maxTouchPoints: 1 })).toBe(false);
        expect(saveSupport({ userAgent: UA.safariMac, maxTouchPoints: 5 }).fileSystemAccess).toBe(false);
    });
});
