import { describe, expect, it } from 'vitest';
import rawVectors from '../../../testdata/shc1_vectors.json';
import { type Bytes, bytesOf, concatBytes, fromHex, randomBytes, toHex } from './bytes';
import {
    LAYER_E2E,
    LAYER_SERVER,
    SHC1_CHUNK_SIZE,
    SHC1_DOUBLE_CHUNK_SIZE,
    SHC1_TAG_SIZE,
    Shc1Cipher,
    Shc1Error,
    buildShc1Header,
    newShc1Header,
    parseShc1Header,
    shc1StoredSize,
} from './shc1';

interface ValidVector {
    name: string;
    file_key_hex: string;
    salt_hex: string;
    nonce_prefix_hex: string;
    chunk_size: number;
    flags: number;
    plaintext: { hex?: string; pattern?: string; length?: number; ciphertext_of?: string };
    header_hex: string;
    ciphertext_length: number;
    ciphertext_sha256_hex: string;
    ciphertext_hex?: string;
}

interface Vectors {
    valid: ValidVector[];
    double: { name: string; e2e: string; server: string }[];
    invalid: { name: string; base: string; mutation: string; expect_error: string }[];
}

const vectors = rawVectors as Vectors;

interface Stream {
    key: Bytes;
    header: Bytes;
    plaintext: Bytes;
    ciphertext: Bytes;
}

/** Returns length bytes where byte i is i mod 251. */
function pattern(length: number): Bytes {
    const b = new Uint8Array(length);
    for (let i = 0; i < length; i++) {
        b[i] = i % 251;
    }
    return b;
}

/** Returns the SHA-256 of bytes as hexadecimal. */
async function sha256Hex(bytes: Bytes): Promise<string> {
    return toHex(bytesOf(await crypto.subtle.digest('SHA-256', bytes)));
}

/** Encrypts every valid vector and checks its header and ciphertext. */
async function buildStreams(): Promise<Map<string, Stream>> {
    const streams = new Map<string, Stream>();
    for (const v of vectors.valid) {
        let plaintext: Bytes;
        if (v.plaintext.hex !== undefined) {
            plaintext = fromHex(v.plaintext.hex);
        } else if (v.plaintext.pattern === 'i%251') {
            plaintext = pattern(v.plaintext.length ?? 0);
        } else {
            const base = streams.get(v.plaintext.ciphertext_of ?? '');
            if (base === undefined) {
                throw new Error(`${v.name}: unknown plaintext`);
            }
            plaintext = base.ciphertext;
        }
        const key = fromHex(v.file_key_hex);
        const header = await buildShc1Header(
            key,
            v.flags,
            v.chunk_size,
            fromHex(v.salt_hex),
            fromHex(v.nonce_prefix_hex)
        );
        expect(toHex(header), v.name).toBe(v.header_hex);
        const cipher = await Shc1Cipher.create(header, key);
        const ciphertext = await cipher.encrypt(plaintext);
        expect(ciphertext.length, v.name).toBe(v.ciphertext_length);
        expect(await sha256Hex(ciphertext), v.name).toBe(v.ciphertext_sha256_hex);
        if (v.ciphertext_hex !== undefined) {
            expect(toHex(ciphertext), v.name).toBe(v.ciphertext_hex);
        }
        expect(shc1StoredSize(plaintext.length, v.chunk_size), v.name).toBe(v.ciphertext_length);
        streams.set(v.name, { key, header, plaintext, ciphertext });
    }
    return streams;
}

/** Applies a vector mutation to a copy of s. */
function mutate(s: Stream, mutation: string): Stream {
    const key = s.key.slice();
    const header = s.header.slice();
    let ciphertext = s.ciphertext.slice();
    const [kind, ...rest] = mutation.split(':');
    const arg = rest.join(':');
    switch (kind) {
        case 'flip':
            ciphertext[Number(arg)] ^= 0x01;
            break;
        case 'truncate':
            ciphertext = ciphertext.slice(0, Number(arg));
            break;
        case 'append':
            ciphertext = concatBytes(ciphertext, fromHex(arg));
            break;
        case 'swap': {
            const [i, j] = arg.split(',').map(Number);
            const size = parseShc1Header(header).chunkSize + SHC1_TAG_SIZE;
            const a = ciphertext.slice(i * size, (i + 1) * size);
            ciphertext.set(ciphertext.slice(j * size, (j + 1) * size), i * size);
            ciphertext.set(a, j * size);
            break;
        }
        case 'wrong_key':
            key[0] ^= 0x01;
            break;
        case 'header_set': {
            const [offset, value] = arg.split(':');
            header[Number(offset)] = fromHex(value)[0];
            break;
        }
        default:
            throw new Error(`unknown mutation ${mutation}`);
    }
    return { key, header, plaintext: s.plaintext, ciphertext };
}

/** Returns the failure kind of decrypting s by its length alone, or '' when it decrypts. */
async function failureOf(s: Stream): Promise<string> {
    try {
        const cipher = await Shc1Cipher.create(s.header, s.key);
        await cipher.decrypt(s.ciphertext);
        return '';
    } catch (e) {
        return e instanceof Shc1Error ? e.kind : `other: ${String(e)}`;
    }
}

describe('SHC1 with testdata/shc1_vectors.json', () => {
    it('encrypts every valid vector as the vector does and decrypts it back', async () => {
        const streams = await buildStreams();
        const lengths = new Set<number>();
        for (const [name, s] of streams) {
            lengths.add(s.plaintext.length);
            const cipher = await Shc1Cipher.create(s.header, s.key);
            expect(toHex(await cipher.decrypt(s.ciphertext)) === toHex(s.plaintext), name).toBe(true);
        }
        for (const n of [0, 1, 65_535, 65_536, 65_537, 131_072, 3 * 65_536 + 5]) {
            expect(lengths.has(n), `plaintext of ${n} bytes`).toBe(true);
        }
    });

    it('detects every invalid vector with its failure kind', async () => {
        const streams = await buildStreams();
        expect(vectors.invalid.length).toBeGreaterThan(0);
        for (const v of vectors.invalid) {
            const base = streams.get(v.base);
            expect(base, v.name).toBeDefined();
            expect(await failureOf(mutate(base as Stream, v.mutation)), `${v.name} (${v.mutation})`).toBe(
                v.expect_error
            );
        }
    });

    it('decrypts the double encryption pairs layer by layer', async () => {
        const streams = await buildStreams();
        for (const d of vectors.double) {
            const e2e = streams.get(d.e2e) as Stream;
            const server = streams.get(d.server) as Stream;
            expect(parseShc1Header(e2e.header).layer).toBe(LAYER_E2E);
            expect(parseShc1Header(server.header).chunkSize).toBe(SHC1_DOUBLE_CHUNK_SIZE);
            const outer = await (await Shc1Cipher.create(server.header, server.key)).decrypt(server.ciphertext);
            const inner = await (await Shc1Cipher.create(e2e.header, e2e.key)).decrypt(outer);
            expect(toHex(inner) === toHex(e2e.plaintext), d.name).toBe(true);
        }
    });
});

describe('Shc1Cipher', () => {
    it('round-trips random sizes and decrypts streamed pieces of any size', async () => {
        const key = randomBytes(32);
        const header = await newShc1Header(key, LAYER_E2E);
        const cipher = await Shc1Cipher.create(header, key);
        for (const size of [0, 1, 4_095, SHC1_CHUNK_SIZE - 1, SHC1_CHUNK_SIZE, 2 * SHC1_CHUNK_SIZE + 17]) {
            const full = randomBytes(size);
            const ct = await cipher.encrypt(full);
            expect(ct.length).toBe(shc1StoredSize(size, SHC1_CHUNK_SIZE));
            // Pieces of 1,000 bytes through the stream.
            const pieces: Bytes[] = [];
            for (let at = 0; at < ct.length; at += 1_000) {
                pieces.push(ct.slice(at, at + 1_000));
            }
            const body = new ReadableStream<Uint8Array>({
                start(controller) {
                    pieces.forEach(p => controller.enqueue(p));
                    controller.close();
                },
            }).pipeThrough(cipher.decryptStream(ct.length));
            const out: Bytes[] = [];
            const reader = body.getReader();
            for (let r = await reader.read(); !r.done; r = await reader.read()) {
                out.push(r.value);
            }
            expect(toHex(concatBytes(...out)) === toHex(full), `size ${size}`).toBe(true);
        }
    });

    it('encrypts parts that start at chunk boundaries like the whole', async () => {
        const key = randomBytes(32);
        const cipher = await Shc1Cipher.create(await newShc1Header(key, LAYER_SERVER), key);
        const plain = randomBytes(3 * SHC1_CHUNK_SIZE + 10);
        const whole = await cipher.encrypt(plain);
        const first = await cipher.encryptPart(plain.slice(0, 2 * SHC1_CHUNK_SIZE), 0, plain.length);
        const rest = await cipher.encryptPart(plain.slice(2 * SHC1_CHUNK_SIZE), 2, plain.length);
        expect(toHex(concatBytes(first, rest)) === toHex(whole)).toBe(true);
        await expect(cipher.encryptPart(plain.slice(0, 100), 0, plain.length)).rejects.toThrow(RangeError);
        await expect(cipher.encryptPart(plain.slice(0, 100), 4, plain.length)).rejects.toThrow(RangeError);
    });

    it('reports a stream that ends early or runs past its size', async () => {
        const key = randomBytes(32);
        const cipher = await Shc1Cipher.create(await newShc1Header(key, LAYER_E2E), key);
        const ct = await cipher.encrypt(randomBytes(SHC1_CHUNK_SIZE + 5));
        const early = cipher.decryptor(ct.length);
        await early.push(ct.slice(0, ct.length - 1));
        expect(() => early.finish()).toThrow(expect.objectContaining({ kind: 'truncated' }));
        const late = cipher.decryptor(ct.length);
        await late.push(ct);
        await expect(late.push(Uint8Array.of(0))).rejects.toMatchObject({ kind: 'trailing_data' });
        // After a failure the decryptor keeps failing.
        await expect(late.push(Uint8Array.of(0))).rejects.toMatchObject({ kind: 'trailing_data' });
    });

    it('refuses a wrong key and a header it does not support', async () => {
        const key = randomBytes(32);
        const header = await newShc1Header(key, LAYER_E2E);
        await expect(Shc1Cipher.create(header, randomBytes(32))).rejects.toMatchObject({ kind: 'wrong_key' });
        await expect(Shc1Cipher.create(header, randomBytes(31))).rejects.toMatchObject({ kind: 'wrong_key' });
        await expect(Shc1Cipher.create(header.slice(0, 63), key)).rejects.toMatchObject({
            kind: 'unsupported_format',
        });
        const hkdfKey = await crypto.subtle.importKey('raw', key, 'HKDF', false, ['deriveBits', 'deriveKey']);
        const viaCryptoKey = await Shc1Cipher.create(header, hkdfKey);
        const plain = randomBytes(100);
        const direct = await Shc1Cipher.create(header, key);
        expect(toHex(await direct.decrypt(await viaCryptoKey.encrypt(plain)))).toBe(toHex(plain));
    });
});
