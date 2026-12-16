// Byte helpers of the cryptography modules: encodings, comparison and
// random values. Keys and plaintexts are Uint8Array over an ArrayBuffer so
// that Web Crypto takes them as they are.

/** Bytes that Web Crypto accepts as a BufferSource. */
export type Bytes = Uint8Array<ArrayBuffer>;

const encoder = new TextEncoder();
const strictDecoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });

/** A lone surrogate code unit: a string with one has no UTF-8 form. */
const LONE_SURROGATE = /[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/;
const LONE_SURROGATES = new RegExp(LONE_SURROGATE.source, 'g');

/** Returns the UTF-8 bytes of text. */
export function utf8(text: string): Bytes {
    return encoder.encode(text);
}

/** Returns bytes as UTF-8 text, or null when they are not valid UTF-8 (a byte order mark is kept). */
export function decodeUtf8(bytes: Uint8Array): string | null {
    try {
        return strictDecoder.decode(bytes);
    } catch {
        return null;
    }
}

/** Reports whether text has no lone surrogate, so that its UTF-8 form keeps every character. */
export function isWellFormed(text: string): boolean {
    return !LONE_SURROGATE.test(text);
}

/** Returns text with every lone surrogate replaced with U+FFFD. */
export function toWellFormed(text: string): string {
    return text.replace(LONE_SURROGATES, '\ufffd');
}

/** Returns the number of code points of text. */
export function codePointLength(text: string): number {
    return [...text].length;
}

/** Returns the bytes of an even-length hexadecimal string. */
export function fromHex(hex: string): Bytes {
    if (hex.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(hex)) {
        throw new TypeError('not a hexadecimal string');
    }
    const out = new Uint8Array(hex.length / 2);
    for (let i = 0; i < out.length; i++) {
        out[i] = parseInt(hex.slice(2 * i, 2 * i + 2), 16);
    }
    return out;
}

/** Returns bytes as lower-case hexadecimal. */
export function toHex(bytes: Uint8Array): string {
    let s = '';
    for (const b of bytes) {
        s += b.toString(16).padStart(2, '0');
    }
    return s;
}

/** Returns bytes as base64url without padding. */
export function toBase64Url(bytes: Uint8Array): string {
    let binary = '';
    for (const b of bytes) {
        binary += String.fromCharCode(b);
    }
    return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/**
 * Returns the bytes of base64url without padding. Anything else, including
 * a last character with unused bits set, throws a TypeError.
 */
export function fromBase64Url(text: string): Bytes {
    if (!/^[A-Za-z0-9_-]*$/.test(text) || text.length % 4 === 1) {
        throw new TypeError('not base64url');
    }
    const binary = atob(text.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (text.length % 4)) % 4));
    const out = Uint8Array.from(binary, c => c.charCodeAt(0));
    if (toBase64Url(out) !== text) {
        throw new TypeError('not canonical base64url');
    }
    return out;
}

/** Returns the parts joined into new bytes. */
export function concatBytes(...parts: Uint8Array[]): Bytes {
    const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
    let at = 0;
    for (const p of parts) {
        out.set(p, at);
        at += p.length;
    }
    return out;
}

/** Reports whether a and b are equal, in time that depends only on their length. */
export function equalBytes(a: Uint8Array, b: Uint8Array): boolean {
    if (a.length !== b.length) {
        return false;
    }
    let diff = 0;
    for (let i = 0; i < a.length; i++) {
        diff |= a[i] ^ b[i];
    }
    return diff === 0;
}

/** Returns n random bytes from the browser's secure generator, which fills at most 65,536 bytes a call. */
export function randomBytes(n: number): Bytes {
    const out = new Uint8Array(n);
    for (let at = 0; at < n; at += 65_536) {
        crypto.getRandomValues(out.subarray(at, Math.min(n, at + 65_536)));
    }
    return out;
}

/** Returns the bytes of the result of a Web Crypto operation. */
export function bytesOf(buffer: ArrayBuffer): Bytes {
    return new Uint8Array(buffer);
}
