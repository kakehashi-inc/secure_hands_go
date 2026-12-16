// The ways of saving a decrypted end-to-end file that a browser may use, by
// the results of the verification of each environment (the table of the
// save methods in the system specification). This is the only place that
// reads the User-Agent for that decision.

/** What the decision reads from the browser. */
export interface BrowserTraits {
    userAgent: string;
    /** navigator.maxTouchPoints. */
    maxTouchPoints: number;
}

/** The ways of saving that the verification allows in a browser. */
export interface SaveSupport {
    /** File System Access may be used where window.showSaveFilePicker exists. */
    fileSystemAccess: boolean;
    /** The download Service Worker may be used. */
    serviceWorker: boolean;
    /** The browser runs on iOS or iPadOS. */
    appleMobile: boolean;
}

/** The first version of Firefox whose Service Worker downloads do not stop part way. */
export const FIREFOX_MIN_WORKER_VERSION = 136;

/** Returns the major version that pattern captures from userAgent, or null. */
function majorVersion(userAgent: string, pattern: RegExp): number | null {
    const m = pattern.exec(userAgent);
    return m === null ? null : Number(m[1]);
}

/**
 * Reports whether the browser runs on iOS or iPadOS: the User-Agent names
 * an iPhone or an iPad, or names a Macintosh on a device with more than one
 * touch point (iPadOS asks for the desktop site).
 */
export function isAppleMobile(traits: BrowserTraits): boolean {
    const ua = traits.userAgent;
    return /\b(?:iPhone|iPad)\b/.test(ua) || (/\bMacintosh\b/.test(ua) && traits.maxTouchPoints > 1);
}

/**
 * Returns the ways of saving that the browser of traits may use:
 * - File System Access everywhere but iOS and iPadOS (Chrome and Edge on
 *   the desktop and Chrome on Android have it; other browsers lack the
 *   picker, which the caller checks).
 * - The Service Worker in Chromium-based browsers outside iOS and iPadOS
 *   and in Firefox 136 or later on the desktop. Safari on macOS, iOS and
 *   iPadOS, Firefox before 136 and Firefox on Android save through a Blob.
 */
export function saveSupport(traits: BrowserTraits): SaveSupport {
    const ua = traits.userAgent;
    const appleMobile = isAppleMobile(traits);
    const firefox = majorVersion(ua, /\bFirefox\/(\d+)/);
    const chromium = !appleMobile && firefox === null && /\b(?:Chrome|Chromium|Edg)\/\d+/.test(ua);
    const desktopFirefox = firefox !== null && !/\bAndroid\b/.test(ua) && !appleMobile;
    return {
        fileSystemAccess: !appleMobile,
        serviceWorker: chromium || (desktopFirefox && firefox >= FIREFOX_MIN_WORKER_VERSION),
        appleMobile,
    };
}
