// P-256 key pairs of end-to-end encryption (of a user, of a file request
// link, of a generation of a group key) and the 126-byte envelopes of a
// 32-byte key wrapped for a public key:
//   version 1 || ephemeral public key (65) || nonce (12) || ciphertext (32) || tag (16)
// The key is HKDF-SHA256(x-coordinate of the shared point, ephemeral public
// key || recipient public key, purpose) and the AAD is the purpose label.
import { type Bytes, bytesOf, concatBytes, equalBytes, fromBase64Url, randomBytes, toBase64Url, utf8 } from './bytes';
import { E2E_LABEL_PREFIX, E2E_VERSION, E2EError, hkdf } from './envelope';

/** The size of an uncompressed P-256 public key. */
export const E2E_PUBLIC_KEY_SIZE = 65;
/** The size of a P-256 private scalar. */
export const E2E_PRIVATE_KEY_SIZE = 32;
/** The size of a 32-byte key wrapped for a public key. */
export const E2E_ECDH_WRAP_SIZE = 1 + E2E_PUBLIC_KEY_SIZE + 12 + 32 + 16;

/** What a 126-byte envelope holds; "secure_hands/e2e/v1/<purpose>" is both its HKDF info and its AAD. */
export type EcdhPurpose =
    | 'request-file-key'
    | 'request-key-share'
    | 'request-key-group-share'
    | 'group-file-key'
    | 'group-key-share'
    | 'group-key-chain';

const ECDH = { name: 'ECDH', namedCurve: 'P-256' } as const;
const ECDSA = { name: 'ECDSA', namedCurve: 'P-256' } as const;
/** The message signed to check that a private scalar belongs to a public key. */
const PAIR_CHECK = utf8(`${E2E_LABEL_PREFIX}key-pair-check`);

/** Returns the ECDH public key of an uncompressed P-256 point; anything else throws invalid_public_key. */
async function importPublicKey(publicKey: Uint8Array): Promise<CryptoKey> {
    if (publicKey.length !== E2E_PUBLIC_KEY_SIZE || publicKey[0] !== 0x04) {
        throw new E2EError('invalid_public_key');
    }
    try {
        return await crypto.subtle.importKey('raw', publicKey.slice(), ECDH, true, []);
    } catch {
        throw new E2EError('invalid_public_key');
    }
}

/** Returns the JWK of a private scalar with the coordinates of its public key. */
function privateJwk(scalar: Bytes, publicKey: Bytes): JsonWebKey {
    return {
        kty: 'EC',
        crv: 'P-256',
        d: toBase64Url(scalar),
        x: toBase64Url(publicKey.subarray(1, 33)),
        y: toBase64Url(publicKey.subarray(33, 65)),
    };
}

/**
 * Reports whether a signature made with the private scalar verifies with
 * the public key, which holds only when the scalar belongs to that public
 * key; a scalar that does not import (0, the group order or more, or one
 * the browser finds inconsistent with the coordinates) is false.
 */
async function signsFor(scalar: Bytes, publicKey: Bytes): Promise<boolean> {
    try {
        const signer = await crypto.subtle.importKey('jwk', privateJwk(scalar, publicKey), ECDSA, false, ['sign']);
        const verifier = await crypto.subtle.importKey('raw', publicKey, ECDSA, false, ['verify']);
        const signature = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, signer, PAIR_CHECK);
        return await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, verifier, signature, PAIR_CHECK);
    } catch {
        return false;
    }
}

/** Returns the x-coordinate (32 bytes) of the point of the private key times the public key. */
async function sharedSecret(privateKey: CryptoKey, publicKey: CryptoKey): Promise<Bytes> {
    return bytesOf(await crypto.subtle.deriveBits({ name: 'ECDH', public: publicKey }, privateKey, 256));
}

/** Returns the key of a 126-byte envelope of purpose. */
async function wrapKey(purpose: EcdhPurpose, shared: Bytes, ephemeral: Bytes, recipient: Bytes): Promise<CryptoKey> {
    const raw = await hkdf(shared, concatBytes(ephemeral, recipient), E2E_LABEL_PREFIX + purpose);
    return crypto.subtle.importKey('raw', raw, 'AES-GCM', false, ['encrypt', 'decrypt']);
}

/**
 * A P-256 key pair: the private scalar and the uncompressed public key. The
 * scalar stays in the memory of the page only.
 */
export class EcdhKeyPair {
    readonly privateScalar: Bytes;
    readonly publicKey: Bytes;
    private imported: Promise<CryptoKey> | null = null;

    private constructor(privateScalar: Bytes, publicKey: Bytes) {
        this.privateScalar = privateScalar;
        this.publicKey = publicKey;
    }

    /** Returns a new random key pair. */
    static async generate(): Promise<EcdhKeyPair> {
        const pair = await crypto.subtle.generateKey(ECDH, true, ['deriveBits']);
        const jwk = await crypto.subtle.exportKey('jwk', pair.privateKey);
        const publicKey = bytesOf(await crypto.subtle.exportKey('raw', pair.publicKey));
        return new EcdhKeyPair(fromBase64Url(jwk.d ?? ''), publicKey);
    }

    /**
     * Returns the key pair of a private scalar and the public key it must
     * belong to. A public key that is not an uncompressed P-256 point throws
     * invalid_public_key; a scalar that is not valid or belongs to another
     * public key throws key_mismatch. The check signs a fixed message with
     * the scalar and verifies it with the public key.
     */
    static async of(privateScalar: Uint8Array, publicKey: Uint8Array): Promise<EcdhKeyPair> {
        await importPublicKey(publicKey);
        const scalar = privateScalar.slice();
        const pub = publicKey.slice();
        if (scalar.length !== E2E_PRIVATE_KEY_SIZE) {
            throw new E2EError('key_mismatch');
        }
        if (!(await signsFor(scalar, pub))) {
            throw new E2EError('key_mismatch');
        }
        return new EcdhKeyPair(scalar, pub);
    }

    /** Returns the private key as a non-extractable ECDH CryptoKey. */
    private privateKey(): Promise<CryptoKey> {
        this.imported ??= crypto.subtle.importKey('jwk', privateJwk(this.privateScalar, this.publicKey), ECDH, false, [
            'deriveBits',
        ]);
        return this.imported;
    }

    /**
     * Returns the 32-byte secret of a 126-byte envelope of purpose sealed for
     * this public key. A wrong size or version throws unsupported_format;
     * anything that does not open (an ephemeral key that is not a point,
     * another key, another purpose, a changed byte) throws open_failed.
     */
    async open(purpose: EcdhPurpose, envelope: Uint8Array): Promise<Bytes> {
        if (envelope.length !== E2E_ECDH_WRAP_SIZE || envelope[0] !== E2E_VERSION) {
            throw new E2EError('unsupported_format');
        }
        const ephemeral = envelope.slice(1, 66);
        try {
            const shared = await sharedSecret(await this.privateKey(), await importPublicKey(ephemeral));
            const key = await wrapKey(purpose, shared, ephemeral, this.publicKey);
            return bytesOf(
                await crypto.subtle.decrypt(
                    {
                        name: 'AES-GCM',
                        iv: envelope.slice(66, 78),
                        additionalData: utf8(E2E_LABEL_PREFIX + purpose),
                    },
                    key,
                    envelope.slice(78)
                )
            );
        } catch {
            throw new E2EError('open_failed');
        }
    }

    /**
     * Opens a 126-byte envelope of purpose that holds a private scalar and
     * returns the key pair of that scalar, which must belong to publicKey
     * (EcdhKeyPair.of).
     */
    async openKeyPair(purpose: EcdhPurpose, envelope: Uint8Array, publicKey: Uint8Array): Promise<EcdhKeyPair> {
        return EcdhKeyPair.of(await this.open(purpose, envelope), publicKey);
    }

    /** Returns the 126-byte envelope of purpose of this private scalar for the public key recipient. */
    async sealFor(purpose: EcdhPurpose, recipient: Uint8Array): Promise<Bytes> {
        return sealForPublicKey(purpose, recipient, this.privateScalar);
    }
}

/**
 * Returns the 126-byte envelope of purpose of a 32-byte secret (a file key
 * or a private scalar) for the holder of the public key recipient, with a
 * new ephemeral key pair and nonce unless they are given. A recipient that
 * is not an uncompressed P-256 point throws invalid_public_key.
 */
export async function sealForPublicKey(
    purpose: EcdhPurpose,
    recipient: Uint8Array,
    secret: Uint8Array,
    ephemeral?: EcdhKeyPair,
    nonce: Bytes = randomBytes(12)
): Promise<Bytes> {
    if (secret.length !== 32 || nonce.length !== 12) {
        throw new E2EError('invalid_content');
    }
    const recipientKey = await importPublicKey(recipient);
    const eph = ephemeral ?? (await EcdhKeyPair.generate());
    const ephemeralKey = await crypto.subtle.importKey(
        'jwk',
        privateJwk(eph.privateScalar, eph.publicKey),
        ECDH,
        false,
        ['deriveBits']
    );
    const shared = await sharedSecret(ephemeralKey, recipientKey);
    const key = await wrapKey(purpose, shared, eph.publicKey, recipient.slice());
    const sealed = await crypto.subtle.encrypt(
        { name: 'AES-GCM', iv: nonce, additionalData: utf8(E2E_LABEL_PREFIX + purpose) },
        key,
        secret.slice()
    );
    return concatBytes(Uint8Array.of(E2E_VERSION), eph.publicKey, nonce, bytesOf(sealed));
}

// --- group keys

/**
 * A generation of a group key as the server lists it: its ID, its public
 * key, and the previous generation with its private scalar wrapped for this
 * generation (both null when there is none).
 */
export interface GroupGeneration {
    id: number;
    publicKey: Uint8Array;
    prevId: number | null;
    prevPrivateWrapped: Uint8Array | null;
}

/**
 * Returns the key pair of a new generation of a group key and, when prev is
 * the key pair of the current generation, the private scalar of prev
 * wrapped for the new public key (prev_private_wrapped; null without prev).
 */
export async function newGroupGeneration(
    prev: EcdhKeyPair | null
): Promise<{ keyPair: EcdhKeyPair; prevPrivateWrapped: Bytes | null }> {
    const keyPair = await EcdhKeyPair.generate();
    const prevPrivateWrapped = prev === null ? null : await prev.sealFor('group-key-chain', keyPair.publicKey);
    return { keyPair, prevPrivateWrapped };
}

/**
 * Returns the key pairs of the generations that key, the key pair of the
 * generation id, opens: that generation and every earlier one reached
 * through prevId and prevPrivateWrapped. The key pair must belong to the
 * public key of the generation id (key_mismatch is thrown). The walk stops
 * at a generation without a previous one or whose previous one is not
 * listed; a link that does not open ends the walk with its error in error.
 */
export async function unwrapGroupGenerations(
    generations: readonly GroupGeneration[],
    id: number,
    key: EcdhKeyPair
): Promise<{ keys: Map<number, EcdhKeyPair>; error: E2EError | null }> {
    const byId = new Map(generations.map(g => [g.id, g]));
    let g = byId.get(id);
    if (g === undefined || !equalBytes(g.publicKey, key.publicKey)) {
        throw new E2EError('key_mismatch');
    }
    const keys = new Map<number, EcdhKeyPair>([[id, key]]);
    while (g.prevId !== null && g.prevPrivateWrapped !== null) {
        const prev = byId.get(g.prevId);
        const current = keys.get(g.id);
        if (prev === undefined || keys.has(prev.id) || current === undefined) {
            break;
        }
        try {
            keys.set(prev.id, await current.openKeyPair('group-key-chain', g.prevPrivateWrapped, prev.publicKey));
        } catch (e) {
            if (e instanceof E2EError) {
                return { keys, error: e };
            }
            throw e;
        }
        g = prev;
    }
    return { keys, error: null };
}
