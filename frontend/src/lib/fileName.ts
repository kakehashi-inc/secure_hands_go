// The file name rules of the server for names that the browser opens from
// end-to-end envelopes (testdata/sanitize_vectors.json holds the cases).
import { toWellFormed } from '../crypto/bytes';

/** The longest file name, in UTF-8 bytes. */
export const MAX_FILE_NAME_BYTES = 255;

/** The longest extension (after the last dot) that the truncation of a long name keeps, in UTF-8 bytes. */
const MAX_KEPT_EXTENSION_BYTES = 16;

/** The name of a file whose name sanitizes to nothing. */
const FALLBACK_FILE_NAME = 'file';

/**
 * The characters dropped besides the C0 and C1 controls and DEL: the
 * bidirectional controls, the zero width space, the line and paragraph
 * separators and the byte order mark.
 */
const REMOVED = new Set([
    0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069, 0x200b, 0x2028,
    0x2029, 0xfeff,
]);

/** The device names of Windows, in upper case. */
const WINDOWS_RESERVED = new Set([
    'CON',
    'PRN',
    'AUX',
    'NUL',
    ...['0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '\u00b9', '\u00b2', '\u00b3'].flatMap(d => [
        `COM${d}`,
        `LPT${d}`,
    ]),
]);

const encoder = new TextEncoder();

/** Returns the number of UTF-8 bytes of text. */
function byteLength(text: string): number {
    return encoder.encode(text).length;
}

/** Returns the longest prefix of text of at most n UTF-8 bytes that ends at a character boundary. */
function cutToBytes(text: string, n: number): string {
    let out = '';
    let used = 0;
    for (const ch of text) {
        const size = byteLength(ch);
        if (used + size > n) {
            break;
        }
        out += ch;
        used += size;
    }
    return out;
}

/** Returns text cut to 255 UTF-8 bytes, keeping an extension of 1 to 16 bytes after the last dot. */
function truncateName(text: string): string {
    if (byteLength(text) <= MAX_FILE_NAME_BYTES) {
        return text;
    }
    let ext = '';
    let base = text;
    const dot = text.lastIndexOf('.');
    if (dot > 0) {
        const extBytes = byteLength(text.slice(dot + 1));
        if (extBytes >= 1 && extBytes <= MAX_KEPT_EXTENSION_BYTES) {
            ext = text.slice(dot);
            base = text.slice(0, dot);
        }
    }
    return cutToBytes(base, MAX_FILE_NAME_BYTES - byteLength(ext)) + ext;
}

/**
 * Returns name made safe to show and to save, in the order of the server:
 * a lone surrogate becomes U+FFFD; control, bidirectional and invisible
 * separator characters are dropped; "/" and "\" become "_"; the result is
 * put in NFC; leading and trailing white space and trailing dots are
 * removed; a Windows device name before the first dot gets a leading "_"; a
 * name over 255 bytes is cut at a character boundary, keeping an extension
 * of up to 16 bytes; an empty result becomes "file".
 */
export function sanitizeFileName(name: string): string {
    let out = '';
    for (const ch of toWellFormed(name)) {
        const c = ch.codePointAt(0) ?? 0;
        if (c <= 0x1f || (c >= 0x7f && c <= 0x9f) || REMOVED.has(c)) {
            continue;
        }
        out += ch === '/' || ch === '\\' ? '_' : ch;
    }
    let s = out
        .normalize('NFC')
        .replace(/^\p{White_Space}+/u, '')
        .replace(/[.\p{White_Space}]+$/u, '');
    const base = s.split('.')[0];
    if (WINDOWS_RESERVED.has(base.toUpperCase())) {
        s = `_${s}`;
    }
    s = truncateName(s);
    return s === '' ? FALLBACK_FILE_NAME : s;
}
