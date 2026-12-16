import { describe, expect, it } from 'vitest';
import { type Bytes, randomBytes, toBase64Url, toHex } from './bytes';
import { E2E_ECDH_WRAP_SIZE, EcdhKeyPair, newGroupGeneration, sealForPublicKey, unwrapGroupGenerations } from './ecdh';
import {
    E2E_MAX_COMMENT_LENGTH,
    E2E_MAX_NAME_BYTES,
    E2E_MAX_SIZE,
    E2E_MAX_TYPE_BYTES,
    E2E_WRAP_SIZE,
    E2EError,
    encodeLinkKey,
    importFileKey,
    newFileKey,
    openComment,
    openFileMeta,
    parseLinkKey,
    sealComment,
    sealFileMeta,
    unwrapFileKey,
    verifyFileKey,
    wrapFileKey,
} from './envelope';
import { LAYER_E2E, LAYER_SERVER, newShc1Header } from './shc1';
import {
    RECOVERY_KEY_PREFIX,
    createUserKey,
    displayRecoveryKey,
    newRecoveryKey,
    unlockWithPassphrase,
    unlockWithRecoveryKey,
    wrapPassphrase,
} from './userKey';

/** Returns the failure kind of a promise, or '' when it resolves. */
async function failureOf(p: Promise<unknown>): Promise<string> {
    try {
        await p;
        return '';
    } catch (e) {
        return e instanceof E2EError ? e.kind : `other: ${String(e)}`;
    }
}

/**
 * Checks that open fails with every single byte of env changed (the version
 * byte as unsupported_format, any other byte as open_failed) and with a
 * wrong length.
 */
async function flipEach(env: Bytes, open: (b: Bytes) => Promise<unknown>): Promise<void> {
    for (let i = 0; i < env.length; i++) {
        const changed = env.slice();
        changed[i] ^= 0x01;
        expect(await failureOf(open(changed)), `byte ${i}`).toBe(i === 0 ? 'unsupported_format' : 'open_failed');
    }
    for (const n of [0, env.length - 1, env.length + 1]) {
        const resized = new Uint8Array(n);
        resized.set(env.subarray(0, n));
        expect(await failureOf(open(resized)), `${n} bytes`).toBe('unsupported_format');
    }
}

describe('user key', () => {
    it('unlocks with the passphrase and the recovery key, and replaces each of them', async () => {
        const passphrase = 'four words make a passphrase';
        const { userKey, record, recoveryKey } = await createUserKey(passphrase);
        expect(record.umkByPassphrase.length).toBe(E2E_WRAP_SIZE);
        expect(record.umkByRecovery.length).toBe(E2E_WRAP_SIZE);
        expect(record.ecdhPrivateWrapped.length).toBe(E2E_WRAP_SIZE);
        expect(record.ecdhPublicKey.length).toBe(65);
        expect(recoveryKey).toMatch(/^shr_[a-z2-7]{32}$/);
        const same = (u: { umk: Bytes; keyPair: EcdhKeyPair }) => {
            expect(toHex(u.umk)).toBe(toHex(userKey.umk));
            expect(toHex(u.keyPair.privateScalar)).toBe(toHex(userKey.keyPair.privateScalar));
        };
        same(await unlockWithPassphrase(record, passphrase));
        same(await unlockWithRecoveryKey(record, displayRecoveryKey(recoveryKey).toUpperCase()));

        const changed = { ...record };
        const next = await wrapPassphrase(userKey, 'another passphrase of mine');
        expect(next.passphraseKdf).not.toBe(record.passphraseKdf);
        changed.passphraseKdf = next.passphraseKdf;
        changed.umkByPassphrase = next.umkByPassphrase;
        same(await unlockWithPassphrase(changed, 'another passphrase of mine'));
        expect(await failureOf(unlockWithPassphrase(changed, passphrase))).toBe('open_failed');

        const rotated = await newRecoveryKey(userKey);
        expect(rotated.recoveryKey.startsWith(RECOVERY_KEY_PREFIX)).toBe(true);
        changed.umkByRecovery = rotated.umkByRecovery;
        same(await unlockWithRecoveryKey(changed, rotated.recoveryKey));
        expect(await failureOf(unlockWithRecoveryKey(changed, recoveryKey))).toBe('open_failed');

        for (const p of ['short', 'x'.repeat(257), `\ud800${'x'.repeat(12)}`]) {
            expect(await failureOf(createUserKey(p)), p.slice(0, 12)).toBe('invalid_passphrase');
        }
        for (const kdf of [
            '{"alg":"pbkdf2-hmac-sha256","iterations":100000,"salt":"AAAAAAAAAAAAAAAAAAAAAA"}',
            '{"alg":"pbkdf2-hmac-sha256","iterations":600000,"salt":"AAAA"}',
            '{"alg":"pbkdf2-hmac-sha256","iterations":600000,"salt":"AAAAAAAAAAAAAAAAAAAAAA","x":1}',
            '[]',
        ]) {
            expect(await failureOf(unlockWithPassphrase({ ...record, passphraseKdf: kdf }, passphrase)), kdf).toBe(
                'unsupported_format'
            );
        }
    });
});

describe('61-byte envelopes', () => {
    it('wraps a file key with the UMK and detects any change and another UMK', async () => {
        const umk = randomBytes(32);
        const fileKey = newFileKey();
        const env = await wrapFileKey(umk, fileKey);
        expect(env.length).toBe(E2E_WRAP_SIZE);
        expect(toHex(await unwrapFileKey(umk, env))).toBe(toHex(fileKey));
        await flipEach(env, b => unwrapFileKey(umk, b));
        expect(await failureOf(unwrapFileKey(randomBytes(32), env))).toBe('open_failed');
    });
});

describe('126-byte envelopes', () => {
    it('opens only for the recipient and the purpose, and detects any change', async () => {
        const recipient = await EcdhKeyPair.generate();
        const secret = newFileKey();
        const env = await sealForPublicKey('group-file-key', recipient.publicKey, secret);
        expect(env.length).toBe(E2E_ECDH_WRAP_SIZE);
        expect(toHex(await recipient.open('group-file-key', env))).toBe(toHex(secret));
        const again = await sealForPublicKey('group-file-key', recipient.publicKey, secret);
        expect(toHex(again.subarray(1, 78))).not.toBe(toHex(env.subarray(1, 78)));
        await flipEach(env, b => recipient.open('group-file-key', b));
        for (const p of ['request-file-key', 'group-key-share', 'group-key-chain'] as const) {
            expect(await failureOf(recipient.open(p, env)), p).toBe('open_failed');
        }
        const other = await EcdhKeyPair.generate();
        expect(await failureOf(other.open('group-file-key', env))).toBe('open_failed');
    });

    it('refuses public keys that are not uncompressed P-256 points', async () => {
        const pub = (await EcdhKeyPair.generate()).publicKey;
        const offCurve = pub.slice();
        offCurve[64] ^= 0x01;
        const compressed = Uint8Array.of(0x02 | (pub[64] & 1), ...pub.subarray(1, 33));
        const zero = new Uint8Array(65);
        zero[0] = 0x04;
        for (const [name, key] of [
            ['empty', new Uint8Array(0)],
            ['short', pub.slice(0, 64)],
            ['compressed', compressed],
            ['off the curve', offCurve],
            ['zero point', zero],
        ] as const) {
            expect(await failureOf(sealForPublicKey('group-file-key', key, newFileKey())), name).toBe(
                'invalid_public_key'
            );
        }
        expect(await failureOf(sealForPublicKey('group-file-key', pub, randomBytes(31)))).toBe('invalid_content');
    });

    it('checks that a private scalar belongs to its public key', async () => {
        const a = await EcdhKeyPair.generate();
        const b = await EcdhKeyPair.generate();
        const shared = await b.sealFor('request-key-share', a.publicKey);
        const opened = await a.openKeyPair('request-key-share', shared, b.publicKey);
        expect(toHex(opened.privateScalar)).toBe(toHex(b.privateScalar));
        expect(await failureOf(a.openKeyPair('request-key-share', shared, a.publicKey))).toBe('key_mismatch');
        expect(await failureOf(EcdhKeyPair.of(a.privateScalar, b.publicKey))).toBe('key_mismatch');
        expect(await failureOf(EcdhKeyPair.of(new Uint8Array(32), a.publicKey))).toBe('key_mismatch');
        expect(await failureOf(EcdhKeyPair.of(a.privateScalar.slice(1), a.publicKey))).toBe('key_mismatch');
    });
});

describe('group key generations', () => {
    it('walks back through every earlier generation and stops at a broken link', async () => {
        const first = await newGroupGeneration(null);
        expect(first.prevPrivateWrapped).toBeNull();
        const pairs = [first.keyPair];
        const generations = [
            { id: 10, publicKey: first.keyPair.publicKey, prevId: null, prevPrivateWrapped: null },
        ] as {
            id: number;
            publicKey: Bytes;
            prevId: number | null;
            prevPrivateWrapped: Bytes | null;
        }[];
        for (let id = 11; id <= 13; id++) {
            const next = await newGroupGeneration(pairs[pairs.length - 1]);
            pairs.push(next.keyPair);
            generations.unshift({
                id,
                publicKey: next.keyPair.publicKey,
                prevId: id - 1,
                prevPrivateWrapped: next.prevPrivateWrapped,
            });
        }
        const { keys, error } = await unwrapGroupGenerations(generations, 13, pairs[3]);
        expect(error).toBeNull();
        expect([...keys.keys()].sort()).toEqual([10, 11, 12, 13]);
        pairs.forEach((p, i) =>
            expect(toHex(keys.get(10 + i)?.privateScalar ?? new Uint8Array(0))).toBe(toHex(p.privateScalar))
        );

        const broken = generations.map(g => ({ ...g }));
        broken[1].prevPrivateWrapped = (broken[1].prevPrivateWrapped as Bytes).slice();
        (broken[1].prevPrivateWrapped as Bytes)[100] ^= 0x01;
        const partial = await unwrapGroupGenerations(broken, 13, pairs[3]);
        expect(partial.error?.kind).toBe('open_failed');
        expect(partial.keys.size).toBe(2);

        const missing = await unwrapGroupGenerations(generations.slice(0, 2), 13, pairs[3]);
        expect(missing.error).toBeNull();
        expect(missing.keys.size).toBe(2);
        expect(await failureOf(unwrapGroupGenerations(generations, 13, pairs[2]))).toBe('key_mismatch');
    });
});

describe('metadata and comment envelopes', () => {
    it('round-trips within the limits and binds the envelope to the header', async () => {
        const fileKey = newFileKey();
        const header = await newShc1Header(fileKey, LAYER_E2E);
        const meta = { name: '\u3042'.repeat(85), type: 'text/plain', size: E2E_MAX_SIZE };
        const env = await sealFileMeta(fileKey, header, meta);
        expect(await openFileMeta(fileKey, header, env)).toEqual(meta);
        // The non-extractable key opens it as well.
        expect(await openFileMeta(await importFileKey(fileKey), header, env)).toEqual(meta);
        await flipEach(env, b => openFileMeta(fileKey, header, b));
        expect(await failureOf(openFileMeta(fileKey, await newShc1Header(fileKey, LAYER_E2E), env))).toBe(
            'open_failed'
        );
        expect(
            await failureOf(sealFileMeta(fileKey, header, { ...meta, name: 'n'.repeat(E2E_MAX_NAME_BYTES + 1) }))
        ).toBe('too_long');
        expect(await failureOf(sealFileMeta(fileKey, header, { ...meta, name: 'a\ud800' }))).toBe('invalid_content');
        for (const size of [-1, E2E_MAX_SIZE + 1, 1.5]) {
            expect(await failureOf(sealFileMeta(fileKey, header, { ...meta, size })), String(size)).toBe(
                'invalid_content'
            );
        }
        const escaped = { name: '\u0001'.repeat(E2E_MAX_NAME_BYTES), type: '"'.repeat(E2E_MAX_TYPE_BYTES), size: 0 };
        expect(await failureOf(sealFileMeta(fileKey, header, escaped))).toBe('too_long');

        const long = '\u{20bb7}'.repeat(E2E_MAX_COMMENT_LENGTH);
        for (const c of ['', 'line\nline', long]) {
            expect(await openComment(fileKey, header, await sealComment(fileKey, header, c))).toBe(c);
        }
        expect(await failureOf(sealComment(fileKey, header, `${long}x`))).toBe('too_long');
        expect(await failureOf(sealComment(fileKey, header, 'a\u0000b'))).toBe('invalid_content');
        expect(await failureOf(openComment(fileKey, header, env))).toBe('unsupported_format');
    });

    it('checks the file key against the end-to-end layer header', async () => {
        const fileKey = newFileKey();
        await verifyFileKey(await newShc1Header(fileKey, LAYER_E2E), fileKey);
        await expect(verifyFileKey(await newShc1Header(fileKey, LAYER_E2E), newFileKey())).rejects.toMatchObject({
            kind: 'wrong_key',
        });
        await expect(verifyFileKey(await newShc1Header(fileKey, LAYER_SERVER), fileKey)).rejects.toMatchObject({
            kind: 'unsupported_format',
        });
    });
});

describe('link key', () => {
    it('reads back only the 43 characters written for a file key', () => {
        const fileKey = newFileKey();
        const s = encodeLinkKey(fileKey);
        expect(s).toHaveLength(43);
        expect(toHex(parseLinkKey(s))).toBe(toHex(fileKey));
        const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
        const nonCanonical = s.slice(0, 42) + alphabet[alphabet.indexOf(s[42]) ^ 1];
        for (const bad of ['', s.slice(0, 42), `${s}A`, `${s}=`, `+${s.slice(1)}`, nonCanonical]) {
            expect(() => parseLinkKey(bad), bad).toThrow(expect.objectContaining({ kind: 'invalid_link_key' }));
        }
        expect(toBase64Url(parseLinkKey(s))).toBe(s);
    });
});
