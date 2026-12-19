// The values of the form of a file request link and the bodies of its
// creation and of its change, which carry only the changed items.
import type { FileRequest, FileRequestCreate, FileRequestUpdate } from '../api/types';
import { expiryChange } from './limitInput';
import { destinationFields, type Destination, type ExpiryFields, type UploadPolicy } from './uploadSettings';

/** Titles are 1 to this many characters. */
export const MAX_REQUEST_TITLE = 200;
/** Notes are at most this many characters. */
export const MAX_REQUEST_NOTE = 2_000;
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

/**
 * The values of the form shared by the creation and the change. undefined
 * is a value that was not changed: the server then takes its default, or
 * leaves the link as it is.
 */
export interface RequestFormValues {
    title: string;
    note: string;
    /** The expiry fields of the API. */
    expiry: ExpiryFields | undefined;
    /** The most files; null is no limit. */
    maxFiles: number | null | undefined;
    /** The largest file in bytes; null is no limit. */
    maxFileBytes: number | null | undefined;
    serverEncryption: boolean | undefined;
    /** The new access password; null is none. */
    password: string | null | undefined;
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

/** A unit of the size limit of one file. */
export type ByteUnit = 'MiB' | 'GiB';

/** The bytes of each unit of the size limit. */
export const BYTE_UNITS: Readonly<Record<ByteUnit, number>> = { MiB: 1024 ** 2, GiB: 1024 ** 3 };

/** A size limit as typed in the form; off is no limit. */
export interface BytesInput {
    on: boolean;
    amount: string;
    unit: ByteUnit;
}

/** Reads a size limit in bytes from 1 to max, or returns null. */
export function readBytes(input: BytesInput, max = Number.MAX_SAFE_INTEGER): number | null {
    const amount = input.amount.trim();
    if (!/^\d+(\.\d+)?$/.test(amount)) {
        return null;
    }
    const value = Math.round(Number(amount) * BYTE_UNITS[input.unit]);
    return value >= 1 && value <= max ? value : null;
}

/**
 * Returns the form input of a size limit (null is none), which starts with
 * start when it is turned on, in the largest unit that keeps it a short
 * number.
 */
export function bytesInput(bytes: number | null, start: number): BytesInput {
    const value = bytes ?? start;
    const unit: ByteUnit = value >= BYTE_UNITS.GiB ? 'GiB' : 'MiB';
    return { on: bytes !== null, amount: String(Math.round((value / BYTE_UNITS[unit]) * 100) / 100), unit };
}

/** Reports whether a and b are the same size limit as typed. */
export function sameBytes(a: BytesInput, b: BytesInput): boolean {
    return a.on === b.on && (!a.on || (a.amount === b.amount && a.unit === b.unit));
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
    Object.assign(body, v.expiry);
    if (v.maxFiles === null) {
        body.unlimited_files = true;
    } else if (v.maxFiles !== undefined) {
        body.max_files = v.maxFiles;
    }
    if (v.maxFileBytes === null) {
        body.unlimited_file_bytes = true;
    } else if (v.maxFileBytes !== undefined) {
        body.max_file_bytes = v.maxFileBytes;
    }
    if (v.serverEncryption !== undefined) {
        body.server_encryption = v.serverEncryption;
    }
    if (typeof v.password === 'string') {
        body.password = v.password;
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

/** Returns the body of a change of link with only the items that differ from it. */
export function requestUpdateBody(
    v: RequestFormValues,
    link: Pick<FileRequest, 'title' | 'note' | 'server_encryption'>
): FileRequestUpdate {
    const body: FileRequestUpdate = {};
    if (v.title.trim() !== link.title) {
        body.title = v.title.trim();
    }
    if (v.note !== link.note) {
        body.note = v.note;
    }
    if (v.expiry !== undefined) {
        Object.assign(body, expiryChange(v.expiry));
    }
    if (v.maxFiles !== undefined) {
        body.max_files = v.maxFiles;
    }
    if (v.maxFileBytes !== undefined) {
        body.max_file_bytes = v.maxFileBytes;
    }
    if (v.serverEncryption !== undefined && v.serverEncryption !== link.server_encryption) {
        body.server_encryption = v.serverEncryption;
    }
    if (v.password !== undefined) {
        body.password = v.password;
    }
    return body;
}
