// The user key of end-to-end encryption: a 32-byte random UMK wrapped with
// the passphrase (PBKDF2-HMAC-SHA256, 600,000 iterations) and with the
// recovery key, and an ECDH key pair whose private scalar is wrapped with
// the UMK. The server stores the wrapped values only.
import {
    type Bytes,
    bytesOf,
    codePointLength,
    equalBytes,
    fromBase64Url,
    isWellFormed,
    randomBytes,
    toBase64Url,
    utf8,
} from './bytes';
import { EcdhKeyPair } from './ecdh';
import { E2E_LABEL_PREFIX, E2EError, hkdf, openWrap, sealWrap, umkWrapKey } from './envelope';

/** The PBKDF2-HMAC-SHA256 iteration count of a passphrase; the only count that passphrase_kdf may hold. */
export const PASSPHRASE_ITERATIONS = 600_000;
/** The limits of a passphrase, in code points after NFKC. */
export const PASSPHRASE_MIN = 12;
export const PASSPHRASE_MAX = 256;
/** The prefix of a recovery key. */
export const RECOVERY_KEY_PREFIX = 'shr_';

const PASSPHRASE_ALG = 'pbkdf2-hmac-sha256';
const BASE32 = 'abcdefghijklmnopqrstuvwxyz234567';

/** The stored form of a user key: the values a client writes to user_e2e_keys. */
export interface UserKeyRecord {
    passphraseKdf: string;
    umkByPassphrase: Uint8Array;
    umkByRecovery: Uint8Array;
    ecdhPrivateWrapped: Uint8Array;
    ecdhPublicKey: Uint8Array;
}

/** An unlocked user key, kept in the memory of the tab only. */
export interface UserKey {
    readonly umk: Bytes;
    readonly keyPair: EcdhKeyPair;
}

/** Returns passphrase in NFKC, which must be 12 to 256 code points without a lone surrogate (invalid_passphrase). */
export function normalizePassphrase(passphrase: string): string {
    if (!isWellFormed(passphrase)) {
        throw new E2EError('invalid_passphrase');
    }
    const s = passphrase.normalize('NFKC');
    const n = codePointLength(s);
    if (n < PASSPHRASE_MIN || n > PASSPHRASE_MAX) {
        throw new E2EError('invalid_passphrase');
    }
    return s;
}

/** Returns the passphrase_kdf JSON of salt: {"alg":"pbkdf2-hmac-sha256","iterations":600000,"salt":"<base64url>"}. */
export function passphraseKdfJson(salt: Bytes): string {
    return JSON.stringify({ alg: PASSPHRASE_ALG, iterations: PASSPHRASE_ITERATIONS, salt: toBase64Url(salt) });
}

/**
 * Returns the salt of a passphrase_kdf JSON, which must hold exactly alg
 * pbkdf2-hmac-sha256, iterations 600,000 and a 16-byte salt
 * (unsupported_format).
 */
export function parsePassphraseKdf(text: string): Bytes {
    let obj: unknown;
    try {
        obj = JSON.parse(text);
    } catch {
        throw new E2EError('unsupported_format');
    }
    if (typeof obj !== 'object' || obj === null || Array.isArray(obj) || Object.keys(obj).length !== 3) {
        throw new E2EError('unsupported_format');
    }
    const { alg, iterations, salt } = obj as Record<string, unknown>;
    if (alg !== PASSPHRASE_ALG || iterations !== PASSPHRASE_ITERATIONS || typeof salt !== 'string') {
        throw new E2EError('unsupported_format');
    }
    try {
        const bytes = fromBase64Url(salt);
        if (bytes.length === 16) {
            return bytes;
        }
    } catch {
        // Not base64url: reported below.
    }
    throw new E2EError('unsupported_format');
}

/** Returns PBKDF2-HMAC-SHA256(passphrase in NFKC, salt, 600,000, 32 bytes). */
export async function passphraseKey(passphrase: string, salt: Bytes): Promise<Bytes> {
    const base = await crypto.subtle.importKey('raw', utf8(normalizePassphrase(passphrase)), 'PBKDF2', false, [
        'deriveBits',
    ]);
    return bytesOf(
        await crypto.subtle.deriveBits(
            { name: 'PBKDF2', hash: 'SHA-256', salt, iterations: PASSPHRASE_ITERATIONS },
            base,
            256
        )
    );
}

/** Returns the key of the random part of a recovery key: HKDF-SHA256(entropy, no salt, "secure_hands/e2e/v1/umk-recovery"). */
export async function recoveryWrapKey(entropy: Bytes): Promise<Bytes> {
    return hkdf(entropy, new Uint8Array(0), `${E2E_LABEL_PREFIX}umk-recovery`);
}

/** Returns lower-case base32 (RFC 4648) without padding. */
function base32(bytes: Uint8Array): string {
    let out = '';
    let bits = 0;
    let value = 0;
    for (const b of bytes) {
        value = ((value << 8) | b) & 0xffff;
        bits += 8;
        while (bits >= 5) {
            out += BASE32[(value >>> (bits - 5)) & 31];
            bits -= 5;
        }
    }
    if (bits > 0) {
        out += BASE32[(value << (5 - bits)) & 31];
    }
    return out;
}

/** Returns the SHA-256 of bytes. */
async function sha256(bytes: Bytes): Promise<Bytes> {
    return bytesOf(await crypto.subtle.digest('SHA-256', bytes));
}

/**
 * Returns the recovery key of 16 random bytes: "shr_" and the lower-case
 * base32 of the bytes followed by the first 4 bytes of their SHA-256 (32
 * characters).
 */
export async function formatRecoveryKey(entropy: Bytes): Promise<string> {
    const sum = await sha256(entropy);
    const raw = new Uint8Array(20);
    raw.set(entropy, 0);
    raw.set(sum.subarray(0, 4), 16);
    return RECOVERY_KEY_PREFIX + base32(raw);
}

/** Returns a recovery key in groups of 4 characters joined with hyphens ("shr_xxxx-xxxx-..."). */
export function displayRecoveryKey(key: string): string {
    const body = key.startsWith(RECOVERY_KEY_PREFIX) ? key.slice(RECOVERY_KEY_PREFIX.length) : key;
    return RECOVERY_KEY_PREFIX + (body.match(/.{1,4}/g) ?? []).join('-');
}

/**
 * Returns the 16 random bytes of a recovery key as a person types it: NFKC,
 * without ASCII white space and hyphens, in any case, with or without the
 * leading "shr_". The rest must be 32 base32 characters whose last 4 bytes
 * are the check bytes; anything else throws invalid_recovery_key.
 */
export async function parseRecoveryKey(input: string): Promise<Bytes> {
    if (!isWellFormed(input)) {
        throw new E2EError('invalid_recovery_key');
    }
    let s = input
        .normalize('NFKC')
        .replace(/[ \t\n\r\f\v-]/g, '')
        .toLowerCase();
    if (s.startsWith(RECOVERY_KEY_PREFIX)) {
        s = s.slice(RECOVERY_KEY_PREFIX.length);
    }
    if (!/^[a-z2-7]{32}$/.test(s)) {
        throw new E2EError('invalid_recovery_key');
    }
    const raw = new Uint8Array(20);
    let bits = 0;
    let value = 0;
    let at = 0;
    for (const c of s) {
        value = ((value << 5) | BASE32.indexOf(c)) & 0xfff;
        bits += 5;
        if (bits >= 8) {
            raw[at++] = (value >>> (bits - 8)) & 0xff;
            bits -= 8;
        }
    }
    const entropy = raw.slice(0, 16);
    if (!equalBytes((await sha256(entropy)).subarray(0, 4), raw.subarray(16))) {
        throw new E2EError('invalid_recovery_key');
    }
    return entropy;
}

/** Returns a new passphrase_kdf (with a new salt) and the UMK wrapped with passphrase under it. */
export async function wrapPassphrase(
    userKey: UserKey,
    passphrase: string
): Promise<{ passphraseKdf: string; umkByPassphrase: Bytes }> {
    const salt = randomBytes(16);
    const key = await passphraseKey(passphrase, salt);
    return {
        passphraseKdf: passphraseKdfJson(salt),
        umkByPassphrase: await sealWrap(key, 'umk-passphrase', userKey.umk),
    };
}

/** Returns a new recovery key and the UMK wrapped with it. */
export async function newRecoveryKey(userKey: UserKey): Promise<{ recoveryKey: string; umkByRecovery: Bytes }> {
    const entropy = randomBytes(16);
    return {
        recoveryKey: await formatRecoveryKey(entropy),
        umkByRecovery: await sealWrap(await recoveryWrapKey(entropy), 'umk-recovery', userKey.umk),
    };
}

/**
 * Returns a new user key for passphrase: a random UMK and ECDH key pair, its
 * stored form wrapped with the passphrase and a new recovery key, and that
 * recovery key.
 */
export async function createUserKey(
    passphrase: string
): Promise<{ userKey: UserKey; record: UserKeyRecord; recoveryKey: string }> {
    normalizePassphrase(passphrase);
    const userKey: UserKey = { umk: randomBytes(32), keyPair: await EcdhKeyPair.generate() };
    const { passphraseKdf, umkByPassphrase } = await wrapPassphrase(userKey, passphrase);
    const { recoveryKey, umkByRecovery } = await newRecoveryKey(userKey);
    const ecdhPrivateWrapped = await sealWrap(
        await umkWrapKey(userKey.umk, 'umk-ecdh-private'),
        'umk-ecdh-private',
        userKey.keyPair.privateScalar
    );
    return {
        userKey,
        record: {
            passphraseKdf,
            umkByPassphrase,
            umkByRecovery,
            ecdhPrivateWrapped,
            ecdhPublicKey: userKey.keyPair.publicKey,
        },
        recoveryKey,
    };
}

/** Returns the user key of record whose UMK is umk; its private scalar must belong to the stored public key (key_mismatch). */
async function unlock(record: UserKeyRecord, umk: Bytes): Promise<UserKey> {
    const scalar = await openWrap(
        await umkWrapKey(umk, 'umk-ecdh-private'),
        'umk-ecdh-private',
        record.ecdhPrivateWrapped
    );
    return { umk, keyPair: await EcdhKeyPair.of(scalar, record.ecdhPublicKey) };
}

/**
 * Returns the user key of record unlocked with passphrase. A passphrase that
 * is not 12 to 256 code points throws invalid_passphrase, unknown
 * passphrase_kdf parameters unsupported_format, and a passphrase that does
 * not open the UMK open_failed. Deriving the key takes a few seconds on slow
 * devices.
 */
export async function unlockWithPassphrase(record: UserKeyRecord, passphrase: string): Promise<UserKey> {
    normalizePassphrase(passphrase);
    const key = await passphraseKey(passphrase, parsePassphraseKdf(record.passphraseKdf));
    return unlock(record, await openWrap(key, 'umk-passphrase', record.umkByPassphrase));
}

/**
 * Returns the user key of record unlocked with a recovery key as typed. A
 * key whose form or check bytes are wrong throws invalid_recovery_key; a
 * valid key that does not open the UMK throws open_failed.
 */
export async function unlockWithRecoveryKey(record: UserKeyRecord, recoveryKey: string): Promise<UserKey> {
    const key = await recoveryWrapKey(await parseRecoveryKey(recoveryKey));
    return unlock(record, await openWrap(key, 'umk-recovery', record.umkByRecovery));
}
