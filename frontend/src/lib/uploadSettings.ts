// The expiry, download limit, owner and server-side encryption of new
// files: the choices that the policy of the site allows, the values of the
// last upload adjusted to them, and the fields of the API body.
import type { SystemConfig, UploadCreate, UploadLastValues } from '../api/types';

/** Seconds in a day; a day is always 86,400 seconds. */
export const DAY_SECONDS = 86_400;
/** The longest expiry while the site sets no maximum: 3,650 days. */
export const MAX_EXPIRY_SECONDS = 3_650 * DAY_SECONDS;
/** The shortest expiry: 60 seconds from now. */
export const MIN_EXPIRY_SECONDS = 60;
/** The highest download limit while the site sets no maximum. */
export const MAX_DOWNLOADS = 1_000_000;

/** The preset expiries in days. */
export const EXPIRY_PRESET_DAYS: readonly number[] = [1, 7, 14, 30, 90];
/** The preset download limits. */
export const DOWNLOAD_PRESETS: readonly number[] = [1, 5, 10];

/** The upload limits of the site (GET /system/config limits). */
export interface UploadPolicy {
    max_expiry_days: number;
    max_downloads: number;
    allow_no_expiry: boolean;
    allow_unlimited_downloads: boolean;
}

/** The server-side encryption policy of the site (GET /system/config encryption.server). */
export type ServerEncryptionPolicy = SystemConfig['encryption']['server'];

/** The expiry of a new file: a duration, none, or a date to enter. */
export type ExpiryChoice = { kind: 'seconds'; seconds: number } | { kind: 'none' } | { kind: 'custom' };

/** The download limit of a new file: a count or unlimited. */
export type DownloadsChoice = { kind: 'count'; count: number } | { kind: 'unlimited' };

/** Where a new file belongs. */
export type Destination = { kind: 'mine' } | { kind: 'group'; groupId: number } | { kind: 'shared' };

/** A value of the last upload that the policy no longer allows, and what it became. */
export type Adjustment =
    | { kind: 'expiryCapped'; fromSeconds: number; toSeconds: number }
    | { kind: 'noExpiryNotAllowed' }
    | { kind: 'downloadsCapped'; from: number; to: number }
    | { kind: 'unlimitedNotAllowed' }
    | { kind: 'sharedNotAllowed' }
    | { kind: 'groupNotAllowed' }
    | { kind: 'serverEncryptionRequired' }
    | { kind: 'serverEncryptionUnavailable' };

/** The upload settings that the upload panel starts with. */
export interface InitialSettings {
    expiry: ExpiryChoice | null;
    downloads: DownloadsChoice | null;
    passwordEnabled: boolean;
    destination: Destination;
    serverEncryption: boolean;
    adjustments: Adjustment[];
}

/** Returns the longest expiry in seconds that the policy allows. */
export function maxExpirySeconds(policy: UploadPolicy): number {
    return policy.max_expiry_days > 0 ? policy.max_expiry_days * DAY_SECONDS : MAX_EXPIRY_SECONDS;
}

/** Returns the highest download limit that the policy allows. */
export function maxDownloads(policy: UploadPolicy): number {
    return policy.max_downloads > 0 ? Math.min(policy.max_downloads, MAX_DOWNLOADS) : MAX_DOWNLOADS;
}

/**
 * Returns the expiry durations in seconds that the policy allows: the
 * presets within the maximum, and extra when it is another allowed value
 * (the duration of the last upload), in ascending order.
 */
export function expiryDurations(policy: UploadPolicy, extra?: number): number[] {
    const max = maxExpirySeconds(policy);
    const list = EXPIRY_PRESET_DAYS.map(d => d * DAY_SECONDS).filter(s => s <= max);
    if (extra !== undefined && extra >= MIN_EXPIRY_SECONDS && extra <= max && !list.includes(extra)) {
        list.push(extra);
    }
    return list.sort((a, b) => a - b);
}

/** Returns the preset download limits that the policy allows. */
export function downloadPresets(policy: UploadPolicy): number[] {
    return DOWNLOAD_PRESETS.filter(n => n <= maxDownloads(policy));
}

/** What the uploader may choose as the owner of a new file. */
export interface DestinationAccess {
    /** The user holds shared.manage. */
    canShared: boolean;
    /** The groups that the user may choose. */
    groupIds: ReadonlySet<number>;
}

/** Reports whether the uploader chooses the server-side encryption under policy (optional_off and optional_on). */
export function serverEncryptionChoosable(policy: ServerEncryptionPolicy): boolean {
    return policy === 'optional_off' || policy === 'optional_on';
}

/** Returns the server-side encryption that policy gives when nothing is chosen: on under optional_on and required. */
export function serverEncryptionDefault(policy: ServerEncryptionPolicy): boolean {
    return policy === 'optional_on' || policy === 'required';
}

/**
 * Returns whether new content is encrypted on the server under policy when
 * the uploader chose chosen: always under required, never while
 * unavailable, and as chosen otherwise.
 */
export function serverEncryptionValue(policy: ServerEncryptionPolicy, chosen: boolean): boolean {
    if (policy === 'required') {
        return true;
    }
    return policy === 'unavailable' ? false : chosen;
}

/**
 * Returns the server_encryption field of an upload body: the value that the
 * screen shows, or none while the encryption is unavailable, so that the
 * server applies its policy.
 */
export function serverEncryptionFields(
    policy: ServerEncryptionPolicy,
    chosen: boolean
): Pick<UploadCreate, 'server_encryption'> {
    return policy === 'unavailable' ? {} : { server_encryption: serverEncryptionValue(policy, chosen) };
}

/**
 * Returns the server-side encryption that the replacement of the content of
 * a file starts with: on when its current content (current) or the default
 * of policy is encrypted, so that a replacement keeps the protection unless
 * the uploader turns it off.
 */
export function replaceServerEncryption(policy: ServerEncryptionPolicy, current: boolean): boolean {
    return serverEncryptionValue(policy, current || serverEncryptionDefault(policy));
}

/**
 * Returns the settings that the upload panel starts with: the last values
 * adjusted to the policies and to what the user may choose. An expiry or
 * download limit without a last value, or one that the policy no longer
 * allows at all, is not chosen. The server-side encryption is the last
 * choice while server allows a choice, and what server gives otherwise or
 * without a last value.
 */
export function initialSettings(
    last: UploadLastValues,
    policy: UploadPolicy,
    access: DestinationAccess,
    server: ServerEncryptionPolicy
): InitialSettings {
    const adjustments: Adjustment[] = [];
    let expiry: ExpiryChoice | null = null;
    if (typeof last.expiry === 'number') {
        const max = maxExpirySeconds(policy);
        if (last.expiry > max) {
            adjustments.push({ kind: 'expiryCapped', fromSeconds: last.expiry, toSeconds: max });
            expiry = { kind: 'seconds', seconds: max };
        } else if (last.expiry >= MIN_EXPIRY_SECONDS) {
            expiry = { kind: 'seconds', seconds: last.expiry };
        }
    } else if (last.expiry === 'none') {
        if (policy.allow_no_expiry) {
            expiry = { kind: 'none' };
        } else {
            adjustments.push({ kind: 'noExpiryNotAllowed' });
        }
    } else if (last.expiry === 'custom') {
        expiry = { kind: 'custom' };
    }

    let downloads: DownloadsChoice | null = null;
    if (typeof last.downloads === 'number') {
        const max = maxDownloads(policy);
        if (last.downloads > max) {
            adjustments.push({ kind: 'downloadsCapped', from: last.downloads, to: max });
            downloads = { kind: 'count', count: max };
        } else if (last.downloads >= 1) {
            downloads = { kind: 'count', count: last.downloads };
        }
    } else if (last.downloads === 'unlimited') {
        if (policy.allow_unlimited_downloads) {
            downloads = { kind: 'unlimited' };
        } else {
            adjustments.push({ kind: 'unlimitedNotAllowed' });
        }
    }

    let destination: Destination = { kind: 'mine' };
    if (typeof last.owner_group_id === 'number') {
        if (access.groupIds.has(last.owner_group_id)) {
            destination = { kind: 'group', groupId: last.owner_group_id };
        } else {
            adjustments.push({ kind: 'groupNotAllowed' });
        }
    } else if (last.shared === true) {
        if (access.canShared) {
            destination = { kind: 'shared' };
        } else {
            adjustments.push({ kind: 'sharedNotAllowed' });
        }
    }

    let serverEncryption = serverEncryptionDefault(server);
    if (typeof last.server_encryption === 'boolean') {
        serverEncryption = serverEncryptionValue(server, last.server_encryption);
        if (serverEncryption !== last.server_encryption) {
            adjustments.push({
                kind: server === 'required' ? 'serverEncryptionRequired' : 'serverEncryptionUnavailable',
            });
        }
    }

    return {
        expiry,
        downloads,
        passwordEnabled: last.password_enabled === true,
        destination,
        serverEncryption,
        adjustments,
    };
}

/** Why an entered expiry date cannot be used. */
export type ExpiryDateProblem = 'tooSoon' | 'tooLate';

/** Checks an expiry time against the policy at now (milliseconds). */
export function expiryDateProblem(at: Date, policy: UploadPolicy, now: number): ExpiryDateProblem | null {
    const seconds = (at.getTime() - now) / 1000;
    if (seconds < MIN_EXPIRY_SECONDS) {
        return 'tooSoon';
    }
    if (seconds > maxExpirySeconds(policy)) {
        return 'tooLate';
    }
    return null;
}

/** Formats an instant as the UTC time of the API, to the second ("2026-12-14T00:00:00Z"). */
export function utcTime(at: Date): string {
    return at.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

/** The expiry and download limit fields of a create, duplicate or upload body. */
export type LimitFields = Pick<
    UploadCreate,
    'expires_at' | 'expires_in' | 'no_expiry' | 'downloads_remaining' | 'unlimited_downloads'
>;

/** Returns the API fields of an expiry (customAt for a custom one). */
export function expiryFields(expiry: ExpiryChoice, customAt: Date | null): LimitFields {
    if (expiry.kind === 'seconds') {
        return { expires_in: expiry.seconds };
    }
    if (expiry.kind === 'none') {
        return { no_expiry: true };
    }
    return customAt !== null ? { expires_at: utcTime(customAt) } : {};
}

/** Returns the API fields of a download limit. */
export function downloadsFields(downloads: DownloadsChoice): LimitFields {
    return downloads.kind === 'count' ? { downloads_remaining: downloads.count } : { unlimited_downloads: true };
}

/** Returns the API fields of an expiry (customAt for a custom one) and a download limit. */
export function limitFields(expiry: ExpiryChoice, customAt: Date | null, downloads: DownloadsChoice): LimitFields {
    return { ...expiryFields(expiry, customAt), ...downloadsFields(downloads) };
}

/** Returns the owner fields of an upload, duplicate or file request body. */
export function destinationFields(d: Destination): Pick<UploadCreate, 'shared' | 'owner_group_id'> {
    if (d.kind === 'group') {
        return { owner_group_id: d.groupId };
    }
    return d.kind === 'shared' ? { shared: true } : {};
}

/** Reports whether count is a download limit that the policy allows. */
export function validDownloadCount(count: number, policy: UploadPolicy): boolean {
    return Number.isInteger(count) && count >= 1 && count <= maxDownloads(policy);
}
