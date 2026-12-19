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

/** The days that an expiry starts with when it is turned on. */
const START_EXPIRY_DAYS = 14;
/** The count that a download limit starts with when it is turned on. */
const START_DOWNLOADS = 5;

/** The upload limits of the site (GET /system/config limits). */
export interface UploadPolicy {
    max_expiry_days: number;
    max_downloads: number;
    allow_no_expiry: boolean;
    allow_unlimited_downloads: boolean;
}

/** The server-side encryption policy of the site (GET /system/config encryption.server). */
export type ServerEncryptionPolicy = SystemConfig['encryption']['server'];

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
    /** The expiry in days; null is no expiry. */
    expiryDays: number | null;
    /** The download limit; null is unlimited. */
    downloads: number | null;
    passwordEnabled: boolean;
    destination: Destination;
    serverEncryption: boolean;
    adjustments: Adjustment[];
}

/** Returns the longest expiry in seconds that the policy allows. */
export function maxExpirySeconds(policy: UploadPolicy): number {
    return policy.max_expiry_days > 0 ? policy.max_expiry_days * DAY_SECONDS : MAX_EXPIRY_SECONDS;
}

/** Returns the longest expiry in days that the policy allows. */
export function maxExpiryDays(policy: UploadPolicy): number {
    return Math.floor(maxExpirySeconds(policy) / DAY_SECONDS);
}

/** Returns the highest download limit that the policy allows. */
export function maxDownloads(policy: UploadPolicy): number {
    return policy.max_downloads > 0 ? Math.min(policy.max_downloads, MAX_DOWNLOADS) : MAX_DOWNLOADS;
}

/** Returns the days that an expiry starts with: 14, or the maximum of the policy when it is shorter. */
export function startExpiryDays(policy: UploadPolicy): number {
    return Math.min(START_EXPIRY_DAYS, maxExpiryDays(policy));
}

/** Returns the count that a download limit starts with: 5, or the maximum of the policy when it is lower. */
export function startDownloads(policy: UploadPolicy): number {
    return Math.min(START_DOWNLOADS, maxDownloads(policy));
}

/** What the uploader may choose as the owner of a new file. */
export interface DestinationAccess {
    /** The user holds shared.manage. */
    canShared: boolean;
    /** The groups that the user may choose. */
    groupIds: ReadonlySet<number>;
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
 * Returns the settings that an upload starts with: the last values adjusted
 * to the policies and to what the user may choose. Without a last value
 * there is no expiry and no download limit, or the starting value of each
 * where the policy requires one. A last expiry is in whole days, rounded
 * up; a last expiry at an entered date starts with the starting value. The
 * server-side encryption is the last choice while server allows a choice,
 * and what server gives otherwise or without a last value.
 */
export function initialSettings(
    last: UploadLastValues,
    policy: UploadPolicy,
    access: DestinationAccess,
    server: ServerEncryptionPolicy
): InitialSettings {
    const adjustments: Adjustment[] = [];
    let expiryDays = policy.allow_no_expiry ? null : startExpiryDays(policy);
    if (typeof last.expiry === 'number') {
        const max = maxExpirySeconds(policy);
        if (last.expiry > max) {
            adjustments.push({ kind: 'expiryCapped', fromSeconds: last.expiry, toSeconds: max });
        }
        expiryDays = Math.min(Math.max(1, Math.ceil(last.expiry / DAY_SECONDS)), maxExpiryDays(policy));
    } else if (last.expiry === 'custom') {
        expiryDays = startExpiryDays(policy);
    } else if (last.expiry === 'none' && !policy.allow_no_expiry) {
        adjustments.push({ kind: 'noExpiryNotAllowed' });
    }

    let downloads = policy.allow_unlimited_downloads ? null : startDownloads(policy);
    if (typeof last.downloads === 'number') {
        const max = maxDownloads(policy);
        if (last.downloads > max) {
            adjustments.push({ kind: 'downloadsCapped', from: last.downloads, to: max });
        }
        downloads = Math.min(Math.max(1, last.downloads), max);
    } else if (last.downloads === 'unlimited' && !policy.allow_unlimited_downloads) {
        adjustments.push({ kind: 'unlimitedNotAllowed' });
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
        expiryDays,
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

/** The expiry fields of a create, duplicate or upload body. */
export type ExpiryFields = Pick<UploadCreate, 'expires_at' | 'expires_in' | 'no_expiry'>;

/** Returns the owner fields of an upload, duplicate or file request body. */
export function destinationFields(d: Destination): Pick<UploadCreate, 'shared' | 'owner_group_id'> {
    if (d.kind === 'group') {
        return { owner_group_id: d.groupId };
    }
    return d.kind === 'shared' ? { shared: true } : {};
}
