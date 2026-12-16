// End-to-end encryption envelopes of a file key: the metadata and comment
// envelopes bound to the end-to-end layer header, and the 61-byte envelopes
// of a 32-byte key wrapped with a symmetric key. Every envelope starts with
// the version byte 1.
import {
    type Bytes,
    bytesOf,
    codePointLength,
    concatBytes,
    decodeUtf8,
    fromBase64Url,
    isWellFormed,
    randomBytes,
    toBase64Url,
    toWellFormed,
    utf8,
} from './bytes';
import { type FileKey, LAYER_E2E, SHC1_HEADER_SIZE, Shc1Cipher, Shc1Error } from './shc1';

/** The first byte of every envelope. */
export const E2E_VERSION = 1;
/** The size of a file key. */
export const E2E_FILE_KEY_SIZE = 32;
/** The padded plaintext of a metadata envelope. */
export const E2E_META_SIZE = 1024;
/** The size of a metadata envelope (files.e2e_meta). */
export const E2E_META_ENVELOPE_SIZE = 1 + 16 + 12 + E2E_META_SIZE + 16;
/** The padded plaintext of a comment envelope. */
export const E2E_COMMENT_SIZE = 4096;
/** The size of a comment envelope (files.e2e_comment). */
export const E2E_COMMENT_ENVELOPE_SIZE = 1 + 16 + 12 + E2E_COMMENT_SIZE + 16;
/** The size of a 32-byte key wrapped with a symmetric key. */
export const E2E_WRAP_SIZE = 1 + 12 + 32 + 16;
/** The limits of the name and the MIME type of a metadata envelope, in UTF-8 bytes. */
export const E2E_MAX_NAME_BYTES = 255;
export const E2E_MAX_TYPE_BYTES = 255;
/** The limit of a comment envelope, in code points. */
export const E2E_MAX_COMMENT_LENGTH = 1000;
/** The largest plaintext size a metadata envelope holds. */
export const E2E_MAX_SIZE = Number.MAX_SAFE_INTEGER;

/** The prefix of every HKDF purpose and AAD of end-to-end encryption. */
export const E2E_LABEL_PREFIX = 'secure_hands/e2e/v1/';

/** A failure kind of end-to-end encryption, named as in testdata/e2e_vectors.json. */
export type E2EErrorKind =
    | 'unsupported_format'
    | 'open_failed'
    | 'invalid_content'
    | 'too_long'
    | 'invalid_public_key'
    | 'key_mismatch'
    | 'invalid_passphrase'
    | 'invalid_recovery_key'
    | 'invalid_link_key';

/** An end-to-end encryption failure. Its message holds the kind only, never key material. */
export class E2EError extends Error {
    readonly kind: E2EErrorKind;

    constructor(kind: E2EErrorKind) {
        super(`end-to-end encryption: ${kind}`);
        this.name = 'E2EError';
        this.kind = kind;
    }
}

/** What a 61-byte envelope holds; the value is the HKDF purpose of its key. */
export type WrapKind = 'umk-file-key' | 'umk-ecdh-private' | 'umk-passphrase' | 'umk-recovery';

/** The AAD of each kind of 61-byte envelope. */
const WRAP_AAD: Record<WrapKind, string> = {
    'umk-file-key': `${E2E_LABEL_PREFIX}file-key`,
    'umk-ecdh-private': `${E2E_LABEL_PREFIX}ecdh-private`,
    'umk-passphrase': `${E2E_LABEL_PREFIX}umk-passphrase`,
    'umk-recovery': `${E2E_LABEL_PREFIX}umk-recovery`,
};

/** Returns the AAD of the 61-byte envelopes of kind. */
export function wrapAad(kind: WrapKind): string {
    return WRAP_AAD[kind];
}

/** Returns a new random file key. */
export function newFileKey(): Bytes {
    return randomBytes(E2E_FILE_KEY_SIZE);
}

/** Returns fileKey as a non-extractable HKDF CryptoKey with the deriveBits and deriveKey usages. */
export async function importFileKey(fileKey: Bytes): Promise<CryptoKey> {
    if (fileKey.length !== E2E_FILE_KEY_SIZE) {
        throw new E2EError('invalid_link_key');
    }
    return crypto.subtle.importKey('raw', fileKey, 'HKDF', false, ['deriveBits', 'deriveKey']);
}

/** Returns the #k= value of a file key: base64url without padding, 43 characters. */
export function encodeLinkKey(fileKey: Bytes): string {
    return toBase64Url(fileKey);
}

/** Returns the file key of a #k= value, which must be 43 characters of base64url for 32 bytes. */
export function parseLinkKey(text: string): Bytes {
    if (text.length !== 43) {
        throw new E2EError('invalid_link_key');
    }
    try {
        return fromBase64Url(text);
    } catch {
        throw new E2EError('invalid_link_key');
    }
}

/**
 * Checks that fileKey is the key of an end-to-end layer header: an SHC1
 * header of that layer (unsupported_format) whose key commitment is the one
 * of fileKey (wrong_key). Throws a Shc1Error otherwise.
 */
export async function verifyFileKey(header: Bytes, fileKey: FileKey): Promise<void> {
    const cipher = await Shc1Cipher.create(header, fileKey);
    if (cipher.header.layer !== LAYER_E2E) {
        throw new Shc1Error('unsupported_format');
    }
}

/** Returns HKDF-SHA256(ikm, salt, info, 32 bytes); an empty salt is HashLen zero bytes. */
export async function hkdf(ikm: Bytes | CryptoKey, salt: Bytes, info: string): Promise<Bytes> {
    const base =
        ikm instanceof CryptoKey ? ikm : await crypto.subtle.importKey('raw', ikm, 'HKDF', false, ['deriveBits']);
    return bytesOf(
        await crypto.subtle.deriveBits({ name: 'HKDF', hash: 'SHA-256', salt, info: utf8(info) }, base, 256)
    );
}

/** Returns an AES-256-GCM key of raw bytes. */
async function aesKey(raw: Bytes): Promise<CryptoKey> {
    return crypto.subtle.importKey('raw', raw, 'AES-GCM', false, ['encrypt', 'decrypt']);
}

// --- 61-byte envelopes

/** Returns the key of kind derived from the UMK: HKDF-SHA256(umk, no salt, "secure_hands/e2e/v1/<kind>"). */
export async function umkWrapKey(umk: Bytes, kind: WrapKind): Promise<Bytes> {
    if (umk.length !== 32) {
        throw new E2EError('open_failed');
    }
    return hkdf(umk, new Uint8Array(0), E2E_LABEL_PREFIX + kind);
}

/**
 * Returns the 61-byte envelope of a 32-byte secret sealed with key under
 * the AAD of kind: version || nonce || ciphertext || tag. The nonce is new
 * unless one is given.
 */
export async function sealWrap(
    key: Bytes,
    kind: WrapKind,
    secret: Bytes,
    nonce: Bytes = randomBytes(12)
): Promise<Bytes> {
    if (secret.length !== 32 || nonce.length !== 12) {
        throw new E2EError('invalid_content');
    }
    const sealed = await crypto.subtle.encrypt(
        { name: 'AES-GCM', iv: nonce, additionalData: utf8(WRAP_AAD[kind]) },
        await aesKey(key),
        secret
    );
    return concatBytes(Uint8Array.of(E2E_VERSION), nonce, bytesOf(sealed));
}

/** Returns the 32-byte secret of a 61-byte envelope of kind sealed with key. */
export async function openWrap(key: Bytes, kind: WrapKind, envelope: Uint8Array): Promise<Bytes> {
    if (envelope.length !== E2E_WRAP_SIZE || envelope[0] !== E2E_VERSION) {
        throw new E2EError('unsupported_format');
    }
    try {
        return bytesOf(
            await crypto.subtle.decrypt(
                { name: 'AES-GCM', iv: envelope.slice(1, 13), additionalData: utf8(WRAP_AAD[kind]) },
                await aesKey(key),
                envelope.slice(13)
            )
        );
    } catch {
        throw new E2EError('open_failed');
    }
}

/** Returns the owner envelope of fileKey for the user whose UMK is umk (61 bytes). */
export async function wrapFileKey(umk: Bytes, fileKey: Bytes): Promise<Bytes> {
    return sealWrap(await umkWrapKey(umk, 'umk-file-key'), 'umk-file-key', fileKey);
}

/** Returns the file key of an owner envelope wrapped with the UMK umk. */
export async function unwrapFileKey(umk: Bytes, envelope: Uint8Array): Promise<Bytes> {
    return openWrap(await umkWrapKey(umk, 'umk-file-key'), 'umk-file-key', envelope);
}

// --- metadata and comment envelopes

/**
 * The content of a metadata envelope: the file name, its MIME type and the
 * plaintext size. The name is the one the uploader gave; sanitize it like
 * any file name before showing or saving it.
 */
export interface FileMeta {
    name: string;
    type: string;
    size: number;
}

/**
 * Returns the JSON of a metadata envelope: {"v":1,"name":...,"type":...,"size":...}.
 * A name or type with a lone surrogate, or a size that is not an integer
 * from 0 to E2E_MAX_SIZE, throws invalid_content; a name or type over 255
 * bytes, or JSON over 1,024 bytes, throws too_long.
 */
export function fileMetaJson(meta: FileMeta): string {
    if (!isWellFormed(meta.name) || !isWellFormed(meta.type) || !Number.isSafeInteger(meta.size) || meta.size < 0) {
        throw new E2EError('invalid_content');
    }
    if (utf8(meta.name).length > E2E_MAX_NAME_BYTES || utf8(meta.type).length > E2E_MAX_TYPE_BYTES) {
        throw new E2EError('too_long');
    }
    const json = JSON.stringify({ v: 1, name: meta.name, type: meta.type, size: meta.size + 0 });
    if (utf8(json).length > E2E_META_SIZE) {
        throw new E2EError('too_long');
    }
    return json;
}

/**
 * Returns the envelope of content padded with 0x00 to size bytes: version ||
 * salt || nonce || ciphertext || tag, with the key HKDF-SHA256(fileKey,
 * salt, "secure_hands/e2e/v1/<label>") and the AAD
 * "secure_hands/e2e/v1/<label>" || header.
 */
async function sealPadded(
    label: string,
    size: number,
    fileKey: FileKey,
    header: Bytes,
    content: Bytes,
    salt: Bytes,
    nonce: Bytes
): Promise<Bytes> {
    if (header.length !== SHC1_HEADER_SIZE || salt.length !== 16 || nonce.length !== 12) {
        throw new E2EError('unsupported_format');
    }
    if (content.length > size) {
        throw new E2EError('too_long');
    }
    const plain = new Uint8Array(size);
    plain.set(content);
    const info = E2E_LABEL_PREFIX + label;
    const key = await aesKey(await hkdf(fileKey, salt, info));
    const sealed = await crypto.subtle.encrypt(
        { name: 'AES-GCM', iv: nonce, additionalData: concatBytes(utf8(info), header) },
        key,
        plain
    );
    return concatBytes(Uint8Array.of(E2E_VERSION), salt, nonce, bytesOf(sealed));
}

/**
 * Returns the content of an envelope of label: the plaintext up to its first
 * 0x00, every byte after which must be 0x00, as valid UTF-8
 * (invalid_content).
 */
async function openPadded(
    label: string,
    size: number,
    fileKey: FileKey,
    header: Uint8Array,
    envelope: Uint8Array
): Promise<string> {
    if (
        envelope.length !== 1 + 16 + 12 + size + 16 ||
        envelope[0] !== E2E_VERSION ||
        header.length !== SHC1_HEADER_SIZE
    ) {
        throw new E2EError('unsupported_format');
    }
    if (!(fileKey instanceof CryptoKey) && fileKey.length !== E2E_FILE_KEY_SIZE) {
        throw new E2EError('open_failed');
    }
    const info = E2E_LABEL_PREFIX + label;
    let plain: Bytes;
    try {
        const key = await aesKey(await hkdf(fileKey, envelope.slice(1, 17), info));
        plain = bytesOf(
            await crypto.subtle.decrypt(
                { name: 'AES-GCM', iv: envelope.slice(17, 29), additionalData: concatBytes(utf8(info), header) },
                key,
                envelope.slice(29)
            )
        );
    } catch {
        throw new E2EError('open_failed');
    }
    let end = plain.indexOf(0);
    if (end < 0) {
        end = plain.length;
    }
    if (plain.subarray(end).some(b => b !== 0)) {
        throw new E2EError('invalid_content');
    }
    const text = decodeUtf8(plain.subarray(0, end));
    if (text === null) {
        throw new E2EError('invalid_content');
    }
    return text;
}

/** Returns the metadata envelope (1,069 bytes) of meta for the file key and its end-to-end layer header. */
export async function sealFileMeta(
    fileKey: FileKey,
    header: Bytes,
    meta: FileMeta,
    salt: Bytes = randomBytes(16),
    nonce: Bytes = randomBytes(12)
): Promise<Bytes> {
    return sealPadded('meta', E2E_META_SIZE, fileKey, header, utf8(fileMetaJson(meta)), salt, nonce);
}

/** Reports whether value is a JSON number that is an integer from 0 to E2E_MAX_SIZE. */
function isSize(value: unknown): value is number {
    return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;
}

/**
 * Returns the content of a metadata envelope sealed for the file key and
 * header. The JSON must be an object of exactly the members v (1), name and
 * type (strings of at most 255 bytes, lone surrogates read as U+FFFD) and
 * size (an integer from 0 to E2E_MAX_SIZE); anything else throws
 * invalid_content.
 */
export async function openFileMeta(fileKey: FileKey, header: Uint8Array, envelope: Uint8Array): Promise<FileMeta> {
    const text = await openPadded('meta', E2E_META_SIZE, fileKey, header, envelope);
    let obj: unknown;
    try {
        obj = JSON.parse(text);
    } catch {
        throw new E2EError('invalid_content');
    }
    if (typeof obj !== 'object' || obj === null || Array.isArray(obj)) {
        throw new E2EError('invalid_content');
    }
    const members = obj as Record<string, unknown>;
    const keys = Object.keys(members);
    if (keys.length !== 4 || !['v', 'name', 'type', 'size'].every(k => keys.includes(k))) {
        throw new E2EError('invalid_content');
    }
    const { v, name, type, size } = members;
    if (v !== 1 || typeof name !== 'string' || typeof type !== 'string' || !isSize(size)) {
        throw new E2EError('invalid_content');
    }
    const meta = { name: toWellFormed(name), type: toWellFormed(type), size: size + 0 };
    if (utf8(meta.name).length > E2E_MAX_NAME_BYTES || utf8(meta.type).length > E2E_MAX_TYPE_BYTES) {
        throw new E2EError('invalid_content');
    }
    return meta;
}

/**
 * Returns the comment envelope (4,141 bytes) of comment, in the stored form
 * of a comment, for the file key and header. A lone surrogate or U+0000
 * throws invalid_content and more than 1,000 code points too_long. An empty
 * comment has an envelope of the same size.
 */
export async function sealComment(
    fileKey: FileKey,
    header: Bytes,
    comment: string,
    salt: Bytes = randomBytes(16),
    nonce: Bytes = randomBytes(12)
): Promise<Bytes> {
    if (!isWellFormed(comment) || comment.includes('\0')) {
        throw new E2EError('invalid_content');
    }
    if (codePointLength(comment) > E2E_MAX_COMMENT_LENGTH) {
        throw new E2EError('too_long');
    }
    return sealPadded('comment', E2E_COMMENT_SIZE, fileKey, header, utf8(comment), salt, nonce);
}

/**
 * Returns the comment of a comment envelope sealed for the file key and
 * header; more than 1,000 code points throws invalid_content. Normalize the
 * comment again like any comment before using it.
 */
export async function openComment(fileKey: FileKey, header: Uint8Array, envelope: Uint8Array): Promise<string> {
    const text = await openPadded('comment', E2E_COMMENT_SIZE, fileKey, header, envelope);
    if (codePointLength(text) > E2E_MAX_COMMENT_LENGTH) {
        throw new E2EError('invalid_content');
    }
    return text;
}
