// The browser and the operating system of a session from its User-Agent.

/** A browser session as shown in the session lists. */
export interface DeviceName {
    browser: string | null;
    os: string | null;
    /** The first 60 characters of the User-Agent when neither is known. */
    raw: string | null;
}

const BROWSERS: [RegExp, string][] = [
    [/\bEdg(?:e|A|iOS)?\//, 'Edge'],
    [/\b(?:Firefox|FxiOS)\//, 'Firefox'],
    [/\b(?:Chrome|CriOS|Chromium)\//, 'Chrome'],
    [/\bVersion\/[\d.]+.*\bSafari\//, 'Safari'],
];

const SYSTEMS: [RegExp, string][] = [
    [/\b(?:iPhone|iPad|iPod)\b/, 'iOS'],
    [/\bAndroid\b/, 'Android'],
    [/\bWindows\b/, 'Windows'],
    [/\bMac OS X\b|\bMacintosh\b/, 'macOS'],
    [/\bLinux\b|\bX11\b/, 'Linux'],
];

/**
 * Returns the browser (Chrome, Edge, Firefox or Safari) and the operating
 * system (Windows, macOS, iOS, Android or Linux) of userAgent, and its first
 * 60 characters when neither is known.
 */
export function describeUserAgent(userAgent: string | null): DeviceName {
    if (userAgent === null || userAgent === '') {
        return { browser: null, os: null, raw: null };
    }
    const browser = BROWSERS.find(([re]) => re.test(userAgent))?.[1] ?? null;
    const os = SYSTEMS.find(([re]) => re.test(userAgent))?.[1] ?? null;
    return { browser, os, raw: browser === null && os === null ? [...userAgent].slice(0, 60).join('') : null };
}
