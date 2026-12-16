// The SHC1 format of file content: a 64-byte header and AES-256-GCM chunks
// whose nonce is the chunk number and whose AAD marks the final chunk.
//
// Header (integers big-endian):
//   offset 0  length 4   magic "SHC1"
//   offset 4  length 1   version (1)
//   offset 5  length 1   alg (1: AES-256-GCM with a 16-byte tag)
//   offset 6  length 1   flags (bit 0: layer, 0 server and 1 end-to-end)
//   offset 7  length 1   reserved (0)
//   offset 8  length 4   chunk_size (65,536 or 65,552)
//   offset 12 length 16  salt
//   offset 28 length 4   nonce_prefix
//   offset 32 length 32  key_commitment
import { type Bytes, bytesOf, concatBytes, equalBytes, randomBytes, utf8 } from './bytes';

/** The size of an SHC1 header. */
export const SHC1_HEADER_SIZE = 64;
/** The plaintext chunk of the end-to-end layer. */
export const SHC1_CHUNK_SIZE = 65_536;
/** The plaintext chunk of the server layer over end-to-end ciphertext. */
export const SHC1_DOUBLE_CHUNK_SIZE = 65_552;
/** The size of the tag of every chunk. */
export const SHC1_TAG_SIZE = 16;
/** The largest number of chunks of a stream. */
export const SHC1_MAX_CHUNKS = 2 ** 32 - 1;
/** The layer of flags bit 0. */
export const LAYER_SERVER = 0;
export const LAYER_E2E = 1;

const MAGIC = [0x53, 0x48, 0x43, 0x31];
const VERSION = 1;
const ALG_AES_256_GCM = 1;
const INFO_CONTENT = utf8('secure_hands/shc1/v1/content');
const INFO_COMMIT = utf8('secure_hands/shc1/v1/commit');

/** A failure kind of an SHC1 stream, named as in testdata/shc1_vectors.json. */
export type Shc1ErrorKind =
    'unsupported_format' | 'wrong_key' | 'chunk_auth_failed' | 'truncated' | 'trailing_data' | 'size_mismatch';

/** An SHC1 failure, with the chunk where it was found when there is one. */
export class Shc1Error extends Error {
    readonly kind: Shc1ErrorKind;
    readonly chunk: number | null;

    constructor(kind: Shc1ErrorKind, chunk: number | null = null) {
        super(chunk === null ? `SHC1 stream: ${kind}` : `SHC1 stream: ${kind} at chunk ${chunk}`);
        this.name = 'Shc1Error';
        this.kind = kind;
        this.chunk = chunk;
    }
}

/**
 * A file key: the 32 bytes, or a non-extractable HKDF CryptoKey of them
 * with the deriveBits and deriveKey usages.
 */
export type FileKey = Bytes | CryptoKey;

/** Returns fileKey as an HKDF CryptoKey for deriveBits and deriveKey. */
async function hkdfBase(fileKey: FileKey): Promise<CryptoKey> {
    if (fileKey instanceof CryptoKey) {
        return fileKey;
    }
    return crypto.subtle.importKey('raw', fileKey, 'HKDF', false, ['deriveBits', 'deriveKey']);
}

/** Returns HKDF-SHA256(fileKey, salt, info, 32 bytes). */
async function hkdfBits(fileKey: FileKey, salt: Bytes, info: Bytes): Promise<Bytes> {
    const base = await hkdfBase(fileKey);
    return bytesOf(await crypto.subtle.deriveBits({ name: 'HKDF', hash: 'SHA-256', salt, info }, base, 256));
}

/** A parsed SHC1 header. */
export interface Shc1Header {
    readonly bytes: Bytes;
    readonly layer: number;
    readonly chunkSize: number;
    readonly salt: Bytes;
    readonly noncePrefix: Bytes;
    readonly commitment: Bytes;
}

/** Reports whether n is an allowed chunk size. */
function validChunkSize(n: number): boolean {
    return n === SHC1_CHUNK_SIZE || n === SHC1_DOUBLE_CHUNK_SIZE;
}

/**
 * Parses an SHC1 header. Anything but 64 bytes of version 1 with alg 1, a
 * reserved byte 0, flags with bit 0 only and an allowed chunk size throws
 * unsupported_format.
 */
export function parseShc1Header(bytes: Uint8Array): Shc1Header {
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    if (
        bytes.length !== SHC1_HEADER_SIZE ||
        MAGIC.some((b, i) => bytes[i] !== b) ||
        bytes[4] !== VERSION ||
        bytes[5] !== ALG_AES_256_GCM ||
        (bytes[6] & ~1) !== 0 ||
        bytes[7] !== 0 ||
        !validChunkSize(view.getUint32(8))
    ) {
        throw new Shc1Error('unsupported_format');
    }
    const copy = bytes.slice();
    return {
        bytes: copy,
        layer: copy[6] & 1,
        chunkSize: view.getUint32(8),
        salt: copy.slice(12, 28),
        noncePrefix: copy.slice(28, 32),
        commitment: copy.slice(32, 64),
    };
}

/** Returns the header of layer and chunkSize with salt and noncePrefix for fileKey. */
export async function buildShc1Header(
    fileKey: FileKey,
    layer: number,
    chunkSize: number,
    salt: Bytes,
    noncePrefix: Bytes
): Promise<Bytes> {
    if (salt.length !== 16 || noncePrefix.length !== 4) {
        throw new TypeError('SHC1: invalid salt or nonce prefix size');
    }
    if ((layer !== LAYER_SERVER && layer !== LAYER_E2E) || !validChunkSize(chunkSize)) {
        throw new Shc1Error('unsupported_format');
    }
    const out = new Uint8Array(SHC1_HEADER_SIZE);
    out.set(MAGIC, 0);
    out[4] = VERSION;
    out[5] = ALG_AES_256_GCM;
    out[6] = layer;
    new DataView(out.buffer).setUint32(8, chunkSize);
    out.set(salt, 12);
    out.set(noncePrefix, 28);
    out.set(await hkdfBits(fileKey, salt, INFO_COMMIT), 32);
    return out;
}

/** Returns a header of layer and chunkSize for fileKey with a new random salt and nonce prefix. */
export async function newShc1Header(fileKey: FileKey, layer: number, chunkSize = SHC1_CHUNK_SIZE): Promise<Bytes> {
    return buildShc1Header(fileKey, layer, chunkSize, randomBytes(16), randomBytes(4));
}

/** Returns the number of chunks of plainSize plaintext bytes: max(1, ceil(plainSize / chunkSize)). */
export function shc1ChunkCount(plainSize: number, chunkSize: number): number {
    return Math.max(1, Math.ceil(plainSize / chunkSize));
}

/** Returns the ciphertext size of plainSize plaintext bytes: a tag per chunk added. */
export function shc1StoredSize(plainSize: number, chunkSize: number): number {
    return plainSize + SHC1_TAG_SIZE * shc1ChunkCount(plainSize, chunkSize);
}

/** The cipher of one SHC1 stream: its header and the content key. */
export class Shc1Cipher {
    readonly header: Shc1Header;
    private readonly key: CryptoKey;

    private constructor(header: Shc1Header, key: CryptoKey) {
        this.header = header;
        this.key = key;
    }

    /**
     * Returns the cipher of the stream with header for fileKey. The header
     * must parse (unsupported_format) and its key commitment must be the one
     * of fileKey (wrong_key).
     */
    static async create(header: Uint8Array, fileKey: FileKey): Promise<Shc1Cipher> {
        const h = parseShc1Header(header);
        if (!(fileKey instanceof CryptoKey) && fileKey.length !== 32) {
            throw new Shc1Error('wrong_key');
        }
        const base = await hkdfBase(fileKey);
        if (!equalBytes(await hkdfBits(base, h.salt, INFO_COMMIT), h.commitment)) {
            throw new Shc1Error('wrong_key');
        }
        const key = await crypto.subtle.deriveKey(
            { name: 'HKDF', hash: 'SHA-256', salt: h.salt, info: INFO_CONTENT },
            base,
            { name: 'AES-GCM', length: 256 },
            false,
            ['encrypt', 'decrypt']
        );
        return new Shc1Cipher(h, key);
    }

    /** The plaintext chunk size. */
    get chunkSize(): number {
        return this.header.chunkSize;
    }

    /** Returns the AES-GCM parameters of the chunk index: nonce_prefix || uint64_be(index), AAD header || final. */
    private params(index: number, final: boolean): AesGcmParams {
        const iv = new Uint8Array(12);
        iv.set(this.header.noncePrefix, 0);
        const view = new DataView(iv.buffer);
        view.setUint32(4, Math.floor(index / 2 ** 32));
        view.setUint32(8, index >>> 0);
        return { name: 'AES-GCM', iv, additionalData: concatBytes(this.header.bytes, Uint8Array.of(final ? 1 : 0)) };
    }

    /** Returns the ciphertext and tag of plain as the chunk index, final or not. */
    async sealChunk(plain: Bytes, index: number, final: boolean): Promise<Bytes> {
        return bytesOf(await crypto.subtle.encrypt(this.params(index, final), this.key, plain));
    }

    /** Returns the plaintext of the chunk index, final or not; a failed authentication throws chunk_auth_failed. */
    async openChunk(sealed: Bytes, index: number, final: boolean): Promise<Bytes> {
        try {
            return bytesOf(await crypto.subtle.decrypt(this.params(index, final), this.key, sealed));
        } catch {
            throw new Shc1Error('chunk_auth_failed', index);
        }
    }

    /**
     * Returns the ciphertext of plain, the plaintext from the chunk first of
     * a stream of plainSize plaintext bytes. The part starts at a chunk
     * boundary and ends at one or at the end of the plaintext; the chunk
     * that ends the plaintext is sealed as final.
     */
    async encryptPart(plain: Bytes, first: number, plainSize: number): Promise<Bytes> {
        const cs = this.chunkSize;
        const n = shc1ChunkCount(plainSize, cs);
        const start = first * cs;
        if (
            n > SHC1_MAX_CHUNKS ||
            !Number.isSafeInteger(first) ||
            first < 0 ||
            start + plain.length > plainSize ||
            (start >= plainSize && plainSize > 0) ||
            (start + plain.length < plainSize && plain.length % cs !== 0)
        ) {
            throw new RangeError('SHC1: the part is outside the plaintext or not at chunk boundaries');
        }
        const last = start + plain.length === plainSize ? n : first + plain.length / cs;
        const parts: Bytes[] = [];
        for (let i = first; i < last; i++) {
            const from = (i - first) * cs;
            parts.push(await this.sealChunk(plain.slice(from, from + cs), i, i === n - 1));
        }
        return concatBytes(...parts);
    }

    /** Returns the whole ciphertext of plain. */
    async encrypt(plain: Bytes): Promise<Bytes> {
        return this.encryptPart(plain, 0, plain.length);
    }

    /** Returns a decryptor of a ciphertext of size bytes. */
    decryptor(size: number): Shc1Decryptor {
        return new Shc1Decryptor(this, size);
    }

    /** Returns the plaintext of a whole ciphertext, decrypted by its length alone (Shc1Decryptor). */
    async decrypt(ciphertext: Bytes): Promise<Bytes> {
        const d = this.decryptor(ciphertext.length);
        const parts = await d.push(ciphertext);
        d.finish();
        return concatBytes(...parts);
    }

    /**
     * Returns a TransformStream that decrypts a ciphertext of size bytes as
     * it arrives. A failure errors the stream with the Shc1Error.
     */
    decryptStream(size: number): TransformStream<Uint8Array, Bytes> {
        const d = this.decryptor(size);
        return new TransformStream<Uint8Array, Bytes>({
            async transform(piece, controller) {
                for (const part of await d.push(piece)) {
                    controller.enqueue(part);
                }
            },
            flush() {
                d.finish();
            },
        });
    }
}

/**
 * Decrypts a ciphertext of a known size in pieces. The number of chunks
 * follows from the size alone: ceil(size / (chunk_size + 16)). Every chunk
 * but the last must open as not final and the last one as final. A chunk
 * that fails is classified by opening it with the other final mark: a chunk
 * before the last that opens as final is trailing_data, a last chunk that
 * opens as not final is truncated, and anything else is chunk_auth_failed.
 * A size below 16 or a last chunk shorter than a tag is truncated, fewer
 * bytes than the size are truncated and more are trailing_data.
 */
export class Shc1Decryptor {
    private readonly cipher: Shc1Cipher;
    private readonly size: number;
    private readonly sealedChunk: number;
    private readonly count: number;
    private readonly buffer: Bytes;
    private filled = 0;
    private index = 0;
    private received = 0;
    private failure: Shc1Error | null = null;

    constructor(cipher: Shc1Cipher, size: number) {
        this.cipher = cipher;
        this.size = size;
        this.sealedChunk = cipher.chunkSize + SHC1_TAG_SIZE;
        this.count = Math.ceil(size / this.sealedChunk);
        this.buffer = new Uint8Array(this.sealedChunk);
        if (size < SHC1_TAG_SIZE) {
            this.failure = new Shc1Error('truncated', 0);
        } else if (this.count > SHC1_MAX_CHUNKS) {
            this.failure = new Shc1Error('chunk_auth_failed', 0);
        }
    }

    /** Returns the length of the sealed chunk index. */
    private chunkLength(index: number): number {
        return index === this.count - 1 ? this.size - index * this.sealedChunk : this.sealedChunk;
    }

    /** Throws the first failure again. */
    private check(): void {
        if (this.failure !== null) {
            throw this.failure;
        }
    }

    /** Takes the next ciphertext bytes and returns the plaintext of the chunks they complete. */
    async push(piece: Uint8Array): Promise<Bytes[]> {
        this.check();
        const out: Bytes[] = [];
        let at = 0;
        while (at < piece.length) {
            if (this.index >= this.count) {
                this.failure = new Shc1Error('trailing_data', this.count);
                throw this.failure;
            }
            const want = this.chunkLength(this.index);
            const take = Math.min(want - this.filled, piece.length - at);
            this.buffer.set(piece.subarray(at, at + take), this.filled);
            this.filled += take;
            this.received += take;
            at += take;
            if (this.filled === want) {
                out.push(await this.openNext(want));
            }
        }
        return out;
    }

    /** Opens the buffered chunk of length bytes and moves to the next chunk. */
    private async openNext(length: number): Promise<Bytes> {
        const i = this.index;
        const last = i === this.count - 1;
        if (length < SHC1_TAG_SIZE) {
            this.failure = new Shc1Error('truncated', i);
            throw this.failure;
        }
        const sealed = this.buffer.slice(0, length);
        try {
            const plain = await this.cipher.openChunk(sealed, i, last);
            this.index++;
            this.filled = 0;
            return plain;
        } catch {
            let kind: Shc1ErrorKind = 'chunk_auth_failed';
            try {
                await this.cipher.openChunk(sealed, i, !last);
                kind = last ? 'truncated' : 'trailing_data';
            } catch {
                // Neither final mark opens the chunk.
            }
            this.failure = new Shc1Error(kind, i);
            throw this.failure;
        }
    }

    /** Checks that the whole ciphertext arrived; fewer bytes than the size throw truncated. */
    finish(): void {
        this.check();
        if (this.received < this.size || this.index < this.count) {
            this.failure = new Shc1Error('truncated', this.index);
            throw this.failure;
        }
    }
}
