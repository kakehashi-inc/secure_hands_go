// The values of the form of a file request link and the bodies of its
// creation and of its change, which carry only the changed items.
import type { FileRequest, FileRequestCreate, FileRequestUpdate } from '../api/types';
import {
    destinationFields,
    expiryDateProblem,
    utcTime,
    type Destination,
    type ExpiryDateProblem,
    type UploadPolicy,
} from './uploadSettings';

/** Titles are 1 to this many characters. */
export const MAX_REQUEST_TITLE = 200;
/** Notes are at most this many characters. */
export const MAX_REQUEST_NOTE = 2_000;
/** Access passwords are at most this many characters. */
export const MAX_ACCESS_PASSWORD = 1_024;
/** A link has at most this many members, users and groups together. */
export const MAX_REQUEST_MEMBERS = 50;
/** The longest expiry of a link, in days. */
export const MAX_REQUEST_EXPIRY_DAYS = 3_650;
/** The most files a link accepts that the form takes. */
export const MAX_REQUEST_FILES = 1_000_000;

/**
 * Returns the expiry choices of a link as an upload policy: up to 3,650
 * days, and no expiry when allowNoExpiry is set.
 */
export function requestExpiryPolicy(allowNoExpiry: boolean): UploadPolicy {
    return {
        max_expiry_days: MAX_REQUEST_EXPIRY_DAYS,
        max_downloads: 1,
        allow_no_expiry: allowNoExpiry,
        allow_unlimited_downloads: false,
    };
}

/** The expiry of the form: the site default, unchanged, a duration, no expiry or a time. */
export type RequestExpiry =
    | { kind: 'default' }
    | { kind: 'keep' }
    | { kind: 'seconds'; seconds: number }
    | { kind: 'none' }
    | { kind: 'at'; at: Date };

/** A limit of the form (files, bytes per file): the site default, unchanged, a value or none. */
export type RequestLimit =
    { kind: 'default' } | { kind: 'keep' } | { kind: 'value'; value: number } | { kind: 'unlimited' };

/** The access password of the form. */
export type RequestPassword = { kind: 'keep' } | { kind: 'set'; value: string } | { kind: 'remove' };

/** The values of the form shared by the creation and the change. */
export interface RequestFormValues {
    title: string;
    note: string;
    expiry: RequestExpiry;
    maxFiles: RequestLimit;
    maxFileBytes: RequestLimit;
    /** The server-side encryption to send, or undefined to leave it to the site. */
    serverEncryption: boolean | undefined;
    password: RequestPassword;
}

/** The members chosen with the creation. */
export interface RequestMemberIds {
    users: readonly number[];
    groups: readonly number[];
}

/** Returns the number of characters (code points) of s without its spaces at both ends. */
export function textLength(s: string): number {
    return [...s.trim()].length;
}

/** Reports whether title has 1 to 200 characters. */
export function validTitle(title: string): boolean {
    const n = textLength(title);
    return n >= 1 && n <= MAX_REQUEST_TITLE;
}

/** Checks the expiry time at of a link at now: at least 60 seconds and at most 3,650 days ahead. */
export function requestExpiryProblem(at: Date, now: number): ExpiryDateProblem | null {
    return expiryDateProblem(at, requestExpiryPolicy(false), now);
}

/** A unit of the size limit of one file. */
export type ByteUnit = 'MiB' | 'GiB';

/** The bytes of each unit of the size limit. */
export const BYTE_UNITS: Readonly<Record<ByteUnit, number>> = { MiB: 1024 ** 2, GiB: 1024 ** 3 };

/** A limit as typed in the form: the mode, and the amount and unit of a value. */
export interface RequestLimitInput {
    mode: RequestLimit['kind'];
    amount: string;
    unit: ByteUnit;
}

/** Returns the form input of a limit of mode with nothing typed. */
export function limitInput(mode: RequestLimit['kind']): RequestLimitInput {
    return { mode, amount: '', unit: 'GiB' };
}

/**
 * Returns the limit of the number of files of input, or null when the typed
 * number is not a whole number from 1.
 */
export function filesLimit(input: RequestLimitInput): RequestLimit | null {
    if (input.mode !== 'value') {
        return { kind: input.mode };
    }
    if (!/^\d{1,7}$/.test(input.amount.trim())) {
        return null;
    }
    const value = Number(input.amount.trim());
    return value >= 1 && value <= MAX_REQUEST_FILES ? { kind: 'value', value } : null;
}

/**
 * Returns the limit of the size of one file of input in bytes, or null when
 * the typed amount is not a positive number.
 */
export function bytesLimit(input: RequestLimitInput): RequestLimit | null {
    if (input.mode !== 'value') {
        return { kind: input.mode };
    }
    const amount = input.amount.trim();
    const n = Number(amount);
    if (!/^\d+(\.\d+)?$/.test(amount) || !Number.isFinite(n) || n <= 0) {
        return null;
    }
    const value = Math.round(n * BYTE_UNITS[input.unit]);
    return value >= 1 && Number.isSafeInteger(value) ? { kind: 'value', value } : null;
}

/** Returns the form input of a size limit of bytes, in the largest unit that keeps it a short number. */
export function bytesInput(bytes: number): RequestLimitInput {
    const unit: ByteUnit = bytes >= BYTE_UNITS.GiB ? 'GiB' : 'MiB';
    return { mode: 'value', amount: String(Math.round((bytes / BYTE_UNITS[unit]) * 100) / 100), unit };
}

/** Returns the body of the creation of a link. */
export function requestCreateBody(
    v: RequestFormValues,
    destination: Destination,
    members: RequestMemberIds
): FileRequestCreate {
    const body: FileRequestCreate = { title: v.title.trim() };
    if (v.note.trim() !== '') {
        body.note = v.note;
    }
    switch (v.expiry.kind) {
        case 'seconds':
            body.expires_in = v.expiry.seconds;
            break;
        case 'none':
            body.no_expiry = true;
            break;
        case 'at':
            body.expires_at = utcTime(v.expiry.at);
            break;
    }
    if (v.maxFiles.kind === 'value') {
        body.max_files = v.maxFiles.value;
    } else if (v.maxFiles.kind === 'unlimited') {
        body.unlimited_files = true;
    }
    if (v.maxFileBytes.kind === 'value') {
        body.max_file_bytes = v.maxFileBytes.value;
    } else if (v.maxFileBytes.kind === 'unlimited') {
        body.unlimited_file_bytes = true;
    }
    if (v.serverEncryption !== undefined) {
        body.server_encryption = v.serverEncryption;
    }
    if (v.password.kind === 'set') {
        body.password = v.password.value;
    }
    Object.assign(body, destinationFields(destination));
    if (members.users.length > 0) {
        body.member_user_ids = [...members.users];
    }
    if (members.groups.length > 0) {
        body.member_group_ids = [...members.groups];
    }
    return body;
}

/** Returns the limit of a change: unchanged, a value or none (null). */
function limitChange(limit: RequestLimit, current: number | null): number | null | undefined {
    if (limit.kind === 'value') {
        return limit.value === current ? undefined : limit.value;
    }
    if (limit.kind === 'unlimited') {
        return current === null ? undefined : null;
    }
    return undefined;
}

/** Returns the body of a change of link with only the items that differ from it. */
export function requestUpdateBody(
    v: RequestFormValues,
    link: Pick<FileRequest, 'title' | 'note' | 'max_files' | 'max_file_bytes' | 'server_encryption' | 'has_password'>
): FileRequestUpdate {
    const body: FileRequestUpdate = {};
    if (v.title.trim() !== link.title) {
        body.title = v.title.trim();
    }
    if (v.note !== link.note) {
        body.note = v.note;
    }
    switch (v.expiry.kind) {
        case 'seconds':
            body.expires_in = v.expiry.seconds;
            break;
        case 'none':
            body.expires_at = null;
            break;
        case 'at':
            body.expires_at = utcTime(v.expiry.at);
            break;
    }
    const files = limitChange(v.maxFiles, link.max_files);
    if (files !== undefined) {
        body.max_files = files;
    }
    const bytes = limitChange(v.maxFileBytes, link.max_file_bytes);
    if (bytes !== undefined) {
        body.max_file_bytes = bytes;
    }
    if (v.serverEncryption !== undefined && v.serverEncryption !== link.server_encryption) {
        body.server_encryption = v.serverEncryption;
    }
    if (v.password.kind === 'set') {
        body.password = v.password.value;
    } else if (v.password.kind === 'remove' && link.has_password) {
        body.password = null;
    }
    return body;
}
