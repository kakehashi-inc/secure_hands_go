// The state of a file as the list and the detail show it: active, expired
// or used up, when an inactive file is removed, and whether its expiry is
// near.
import type { FileItem } from '../api/types';

/** How long an inactive file stays before it is removed, in milliseconds (6 hours). */
export const PURGE_DELAY_MS = 6 * 3_600_000;
/** An expiry closer than this is shown as near, in milliseconds (24 hours). */
export const EXPIRING_SOON_MS = 24 * 3_600_000;

export type FileStatus = 'active' | 'expired' | 'exhausted';

type Limits = Pick<FileItem, 'expires_at' | 'downloads_remaining' | 'created_at' | 'received'>;

/**
 * Returns the state of f at now (milliseconds): expired from the second of
 * its expiry on, used up when no downloads are left. Received files have no
 * expiry or limit and are always active.
 */
export function fileStatus(f: Limits, now: number): FileStatus {
    if (f.received) {
        return 'active';
    }
    if (f.expires_at !== null && Date.parse(f.expires_at) <= now) {
        return 'expired';
    }
    return f.downloads_remaining === 0 ? 'exhausted' : 'active';
}

/**
 * Returns when an expired file is removed (6 hours after the later of its
 * expiry and its upload), or null when f is not expired. The removal of a
 * used-up file counts from its last download, which the list does not
 * know.
 */
export function purgeAt(f: Limits, now: number): number | null {
    if (fileStatus(f, now) !== 'expired' || f.expires_at === null) {
        return null;
    }
    return Math.max(Date.parse(f.expires_at), Date.parse(f.created_at)) + PURGE_DELAY_MS;
}

/** Reports whether the active file f expires within 24 hours of now. */
export function expiringSoon(f: Limits, now: number): boolean {
    if (f.expires_at === null || fileStatus(f, now) !== 'active') {
        return false;
    }
    return Date.parse(f.expires_at) - now <= EXPIRING_SOON_MS;
}

/** Returns name without its last extension ("report.final.pdf" gives "report.final"). */
export function fileStem(name: string): string {
    const dot = name.lastIndexOf('.');
    return dot > 0 ? name.slice(0, dot) : name;
}

/** Returns the extension of name in lower case without the dot, or "". */
export function fileExtension(name: string): string {
    const dot = name.lastIndexOf('.');
    return dot > 0 ? name.slice(dot + 1).toLowerCase() : '';
}

/**
 * The media types that a hotlink serves, with the extensions that a file
 * name may have and whether the type is a video.
 */
const HOTLINK_TYPES: Readonly<Record<string, { names: readonly string[]; video: boolean }>> = {
    'image/png': { names: ['png', 'apng'], video: false },
    'image/jpeg': { names: ['jpg', 'jpeg', 'jpe', 'jfif'], video: false },
    'image/gif': { names: ['gif'], video: false },
    'image/webp': { names: ['webp'], video: false },
    'image/bmp': { names: ['bmp'], video: false },
    'image/x-icon': { names: ['ico'], video: false },
    'image/avif': { names: ['avif'], video: false },
    'video/mp4': { names: ['mp4', 'm4v'], video: true },
    'video/webm': { names: ['webm'], video: true },
};

/** Why a file cannot have a hotlink, as the server names it (params.cause). */
export type HotlinkCause = 'not_media' | 'unsupported_format' | 'password' | 'e2e' | 'received' | 'limited_video';

/**
 * Returns why a file with these values could not have a hotlink, or null
 * when it could, by the rules of the server. The screens use it to warn
 * before a change removes a hotlink.
 */
export function hotlinkCause(f: {
    name: string;
    content_type: string;
    has_password: boolean;
    e2e: boolean;
    received: boolean;
    downloads_remaining: number | null;
}): HotlinkCause | null {
    if (f.received) {
        return 'received';
    }
    if (f.e2e) {
        return 'e2e';
    }
    if (f.has_password) {
        return 'password';
    }
    const major = f.content_type.split('/')[0];
    if (major !== 'image' && major !== 'video') {
        return 'not_media';
    }
    const format = HOTLINK_TYPES[f.content_type];
    if (format === undefined || !format.names.includes(fileExtension(f.name))) {
        return 'unsupported_format';
    }
    return format.video && f.downloads_remaining !== null ? 'limited_video' : null;
}

/** The Material Icons name of each kind of file. */
const TYPE_ICONS: Readonly<Record<string, string>> = {
    image: 'image',
    video: 'movie',
    audio: 'audio_file',
    document: 'description',
    archive: 'folder_zip',
    other: 'draft',
};

/** Returns the icon of a kind of file (files.type_category). */
export function typeIcon(category: string): string {
    return TYPE_ICONS[category] ?? TYPE_ICONS.other;
}

/** Returns the kind of a file of a media type, roughly as the server decides it. */
export function mimeCategory(type: string): string {
    const major = type.split('/')[0];
    if (major === 'image' || major === 'video' || major === 'audio') {
        return major;
    }
    if (type === 'application/pdf' || major === 'text') {
        return 'document';
    }
    return /zip|gzip|rar|7z|tar|bzip|xz|zstd/.test(type) ? 'archive' : 'other';
}
