import { describe, expect, it } from 'vitest';
import rawVectors from '../../../testdata/e2e_vectors.json';
import { type Bytes, concatBytes, fromBase64Url, fromHex, toHex } from './bytes';
import { EcdhKeyPair, type EcdhPurpose, type GroupGeneration, sealForPublicKey, unwrapGroupGenerations } from './ecdh';
import {
    E2E_COMMENT_ENVELOPE_SIZE,
    E2E_META_ENVELOPE_SIZE,
    E2E_WRAP_SIZE,
    E2EError,
    type WrapKind,
    fileMetaJson,
    openComment,
    openFileMeta,
    openWrap,
    sealComment,
    sealFileMeta,
    sealWrap,
    umkWrapKey,
    verifyFileKey,
    wrapAad,
} from './envelope';
import {
    type UserKeyRecord,
    displayRecoveryKey,
    formatRecoveryKey,
    normalizePassphrase,
    parsePassphraseKdf,
    parseRecoveryKey,
    passphraseKdfJson,
    passphraseKey,
    recoveryWrapKey,
    unlockWithPassphrase,
    unlockWithRecoveryKey,
} from './userKey';

interface MetaVector {
    name: string;
    file_key_hex: string;
    header_hex: string;
    salt_hex: string;
    nonce_hex: string;
    meta: { name: string; type: string; size: number };
    json: string;
    envelope_hex: string;
}

interface CommentVector {
    name: string;
    file_key_hex: string;
    header_hex: string;
    salt_hex: string;
    nonce_hex: string;
    comment: string;
    envelope_hex: string;
}

interface WrapVector {
    name: string;
    kind: string;
    nonce_hex: string;
    wrap_key_hex: string;
    aad: string;
    plaintext_hex: string;
    envelope_hex: string;
}

interface EcdhVector {
    name: string;
    purpose: string;
    recipient: string;
    ephemeral_private_hex: string;
    ephemeral_public_hex: string;
    nonce_hex: string;
    plaintext_hex: string;
    private_of?: string;
    envelope_hex: string;
}

interface Vectors {
    keys: Record<string, { private_hex: string; public_hex: string }>;
    user_key: {
        umk_hex: string;
        passphrase: string;
        passphrase_normalized: string;
        passphrase_kdf: string;
        passphrase_key_hex: string;
        recovery_entropy_hex: string;
        recovery_key: string;
        recovery_key_display: string;
        recovery_wrap_key_hex: string;
        ecdh: string;
        record: {
            passphrase_kdf: string;
            umk_by_passphrase: string;
            umk_by_recovery: string;
            ecdh_private_wrapped: string;
            ecdh_public_key: string;
        };
    };
    meta: MetaVector[];
    comment: CommentVector[];
    wrap: WrapVector[];
    ecdh_wrap: EcdhVector[];
    group_chain: {
        generations: {
            group_key_id: number;
            key: string;
            prev_group_key_id: number | null;
            prev_private_wrapped: string | null;
        }[];
        share: string;
        share_group_key_id: number;
        file: string;
        file_group_key_id: number;
        file_meta: string;
    };
    invalid: { name: string; target: string; mutation: string; expect_error: string }[];
    invalid_content: {
        name: string;
        section: string;
        file_key_hex?: string;
        header_hex?: string;
        purpose?: string;
        recipient?: string;
        private_of?: string;
        envelope_hex: string;
        expect_error: string;
    }[];
    recovery_inputs: { input: string; valid: boolean }[];
    passphrases: { input: string; valid: boolean; normalized?: string }[];
}

const v = rawVectors as Vectors;

/** Returns the vector key pair name. */
function keyPair(name: string): Promise<EcdhKeyPair> {
    const k = v.keys[name];
    return EcdhKeyPair.of(fromHex(k.private_hex), fromHex(k.public_hex));
}

/** Returns the stored user key of the vectors. */
function record(): UserKeyRecord {
    const r = v.user_key.record;
    return {
        passphraseKdf: r.passphrase_kdf,
        umkByPassphrase: fromBase64Url(r.umk_by_passphrase),
        umkByRecovery: fromBase64Url(r.umk_by_recovery),
        ecdhPrivateWrapped: fromBase64Url(r.ecdh_private_wrapped),
        ecdhPublicKey: fromBase64Url(r.ecdh_public_key),
    };
}

/** Returns the envelope of the ecdh_wrap vector name. */
function ecdhEnvelope(name: string): Bytes {
    const e = v.ecdh_wrap.find(x => x.name === name);
    if (e === undefined) {
        throw new Error(`no ecdh_wrap ${name}`);
    }
    return fromHex(e.envelope_hex);
}

/** Returns the meta vector name. */
function metaVector(name: string): MetaVector {
    const m = v.meta.find(x => x.name === name);
    if (m === undefined) {
        throw new Error(`no meta ${name}`);
    }
    return m;
}

/** Derives the key of a wrap vector of kind from the user key of the vectors. */
async function wrapKeyOf(kind: WrapKind): Promise<Bytes> {
    switch (kind) {
        case 'umk-file-key':
        case 'umk-ecdh-private':
            return umkWrapKey(fromHex(v.user_key.umk_hex), kind);
        case 'umk-passphrase':
            return passphraseKey(v.user_key.passphrase, parsePassphraseKdf(v.user_key.passphrase_kdf));
        case 'umk-recovery':
            return recoveryWrapKey(await parseRecoveryKey(v.user_key.recovery_key));
    }
}

/** Returns the failure kind of a promise, or '' when it resolves. */
async function failureOf(p: Promise<unknown>): Promise<string> {
    try {
        await p;
        return '';
    } catch (e) {
        return e instanceof E2EError ? e.kind : `other: ${String(e)}`;
    }
}

describe('end-to-end envelopes with testdata/e2e_vectors.json', () => {
    it('seals and opens the metadata envelopes as the vectors do', async () => {
        for (const e of v.meta) {
            expect(fileMetaJson(e.meta), e.name).toBe(e.json);
            const key = fromHex(e.file_key_hex);
            const header = fromHex(e.header_hex);
            const env = await sealFileMeta(key, header, e.meta, fromHex(e.salt_hex), fromHex(e.nonce_hex));
            expect(env.length).toBe(E2E_META_ENVELOPE_SIZE);
            expect(toHex(env) === e.envelope_hex, e.name).toBe(true);
            expect(await openFileMeta(key, header, fromHex(e.envelope_hex)), e.name).toEqual(e.meta);
            await verifyFileKey(header, key);
        }
    });

    it('seals and opens the comment envelopes as the vectors do', async () => {
        for (const e of v.comment) {
            const key = fromHex(e.file_key_hex);
            const header = fromHex(e.header_hex);
            const env = await sealComment(key, header, e.comment, fromHex(e.salt_hex), fromHex(e.nonce_hex));
            expect(env.length).toBe(E2E_COMMENT_ENVELOPE_SIZE);
            expect(toHex(env) === e.envelope_hex, e.name).toBe(true);
            expect(await openComment(key, header, fromHex(e.envelope_hex)), e.name).toBe(e.comment);
        }
    });

    it('derives the wrap keys and seals the 61-byte envelopes as the vectors do', async () => {
        const kinds = new Set<string>();
        for (const e of v.wrap) {
            const kind = e.kind as WrapKind;
            kinds.add(kind);
            const key = await wrapKeyOf(kind);
            expect(toHex(key), e.name).toBe(e.wrap_key_hex);
            expect(wrapAad(kind), e.name).toBe(e.aad);
            const env = await sealWrap(key, kind, fromHex(e.plaintext_hex), fromHex(e.nonce_hex));
            expect(env.length).toBe(E2E_WRAP_SIZE);
            expect(toHex(env), e.name).toBe(e.envelope_hex);
            expect(toHex(await openWrap(key, kind, fromHex(e.envelope_hex))), e.name).toBe(e.plaintext_hex);
        }
        expect(kinds.size).toBe(4);
        expect(normalizePassphrase(v.user_key.passphrase)).toBe(v.user_key.passphrase_normalized);
        expect(toHex(await wrapKeyOf('umk-passphrase'))).toBe(v.user_key.passphrase_key_hex);
        expect(passphraseKdfJson(parsePassphraseKdf(v.user_key.passphrase_kdf))).toBe(v.user_key.passphrase_kdf);
    });

    it('seals and opens the 126-byte envelopes as the vectors do', async () => {
        const purposes = new Set<string>();
        for (const e of v.ecdh_wrap) {
            const purpose = e.purpose as EcdhPurpose;
            purposes.add(purpose);
            const recipient = await keyPair(e.recipient);
            const ephemeral = await EcdhKeyPair.of(fromHex(e.ephemeral_private_hex), fromHex(e.ephemeral_public_hex));
            const env = await sealForPublicKey(
                purpose,
                recipient.publicKey,
                fromHex(e.plaintext_hex),
                ephemeral,
                fromHex(e.nonce_hex)
            );
            expect(toHex(env), e.name).toBe(e.envelope_hex);
            expect(toHex(await recipient.open(purpose, fromHex(e.envelope_hex))), e.name).toBe(e.plaintext_hex);
            if (e.private_of !== undefined) {
                const want = await keyPair(e.private_of);
                const pair = await recipient.openKeyPair(purpose, fromHex(e.envelope_hex), want.publicKey);
                expect(toHex(pair.privateScalar), e.name).toBe(toHex(want.privateScalar));
            }
        }
        expect(purposes.size).toBe(6);
    });

    it('unlocks the stored user key with the passphrase and with the recovery key', async () => {
        const rec = record();
        const want = await keyPair(v.user_key.ecdh);
        for (const unlocked of [
            await unlockWithPassphrase(rec, v.user_key.passphrase),
            await unlockWithRecoveryKey(rec, v.user_key.recovery_key_display),
        ]) {
            expect(toHex(unlocked.umk)).toBe(v.user_key.umk_hex);
            expect(toHex(unlocked.keyPair.privateScalar)).toBe(toHex(want.privateScalar));
        }
        const entropy = fromHex(v.user_key.recovery_entropy_hex);
        expect(await formatRecoveryKey(entropy)).toBe(v.user_key.recovery_key);
        expect(displayRecoveryKey(v.user_key.recovery_key)).toBe(v.user_key.recovery_key_display);
        expect(toHex(await recoveryWrapKey(entropy))).toBe(v.user_key.recovery_wrap_key_hex);
        expect(await failureOf(unlockWithPassphrase(rec, `${v.user_key.passphrase}x`))).toBe('open_failed');
        const replaced = { ...rec, ecdhPublicKey: (await keyPair('link')).publicKey };
        expect(await failureOf(unlockWithRecoveryKey(replaced, v.user_key.recovery_key))).toBe('key_mismatch');
    });

    it('walks from the stored user key to the link and group file keys', async () => {
        const user = await unlockWithPassphrase(record(), v.user_key.passphrase);
        const linkPublic = (await keyPair('link')).publicKey;
        const link = await user.keyPair.openKeyPair('request-key-share', ecdhEnvelope('request_key_share'), linkPublic);
        const short = metaVector('short');
        const fileKey = await link.open('request-file-key', ecdhEnvelope('request_file_key'));
        expect(toHex(fileKey)).toBe(short.file_key_hex);
        expect((await openFileMeta(fileKey, fromHex(short.header_hex), fromHex(short.envelope_hex))).name).toBe(
            short.meta.name
        );

        const gc = v.group_chain;
        const generations: GroupGeneration[] = [];
        for (const g of gc.generations) {
            generations.push({
                id: g.group_key_id,
                publicKey: (await keyPair(g.key)).publicKey,
                prevId: g.prev_group_key_id,
                prevPrivateWrapped: g.prev_private_wrapped === null ? null : ecdhEnvelope(g.prev_private_wrapped),
            });
        }
        const newest = await user.keyPair.openKeyPair(
            'group-key-share',
            ecdhEnvelope(gc.share),
            generations[0].publicKey
        );
        const { keys, error } = await unwrapGroupGenerations(generations, gc.share_group_key_id, newest);
        expect(error).toBeNull();
        expect(keys.size).toBe(generations.length);
        for (const g of gc.generations) {
            expect(toHex(keys.get(g.group_key_id)?.privateScalar ?? new Uint8Array(0))).toBe(v.keys[g.key].private_hex);
        }
        const oldest = keys.get(gc.file_group_key_id) as EcdhKeyPair;
        const groupFileKey = await oldest.open('group-file-key', ecdhEnvelope(gc.file));
        const long = metaVector(gc.file_meta);
        expect(toHex(groupFileKey)).toBe(long.file_key_hex);
        expect((await openFileMeta(groupFileKey, fromHex(long.header_hex), fromHex(long.envelope_hex))).name).toBe(
            long.meta.name
        );
        const viaGroup = await newest.openKeyPair(
            'request-key-group-share',
            ecdhEnvelope('request_key_group_share'),
            linkPublic
        );
        expect(toHex(viaGroup.privateScalar)).toBe(toHex(link.privateScalar));
        expect(await failureOf(unwrapGroupGenerations(generations, gc.share_group_key_id, oldest))).toBe(
            'key_mismatch'
        );
    });

    it('fails every invalid vector with its failure kind', async () => {
        for (const e of v.invalid) {
            const [section, name] = e.target.split('/');
            const [op, ...rest] = e.mutation.split(':');
            const arg = rest.join(':');
            const base =
                section === 'meta'
                    ? v.meta.find(x => x.name === name)
                    : section === 'comment'
                      ? v.comment.find(x => x.name === name)
                      : section === 'wrap'
                        ? v.wrap.find(x => x.name === name)
                        : v.ecdh_wrap.find(x => x.name === name);
            expect(base, e.name).toBeDefined();
            let env = fromHex((base as { envelope_hex: string }).envelope_hex);
            const fileKey = 'file_key_hex' in (base as object) ? fromHex((base as MetaVector).file_key_hex) : null;
            const header = 'header_hex' in (base as object) ? fromHex((base as MetaVector).header_hex) : null;
            let wrapKey = section === 'wrap' ? fromHex((base as WrapVector).wrap_key_hex) : null;
            let kind = section === 'wrap' ? (base as WrapVector).kind : '';
            let purpose = section === 'ecdh_wrap' ? (base as EcdhVector).purpose : '';
            let recipient = section === 'ecdh_wrap' ? (base as EcdhVector).recipient : '';
            let target = section;
            switch (op) {
                case 'flip':
                    env[Number(arg)] ^= 0x01;
                    break;
                case 'truncate':
                    env = env.slice(0, Number(arg));
                    break;
                case 'append':
                    env = concatBytes(env, fromHex(arg));
                    break;
                case 'version':
                    env[0] = fromHex(arg)[0];
                    break;
                case 'wrong_key':
                    if (fileKey !== null) {
                        fileKey[0] ^= 0x01;
                    }
                    if (wrapKey !== null) {
                        wrapKey[0] ^= 0x01;
                    }
                    break;
                case 'header_flip':
                    (header as Bytes)[Number(arg)] ^= 0x01;
                    break;
                case 'as':
                    kind = arg;
                    purpose = arg;
                    if (arg === 'comment') {
                        target = 'comment';
                    }
                    if (arg.startsWith('umk-')) {
                        wrapKey = await wrapKeyOf(arg as WrapKind);
                    }
                    break;
                case 'recipient':
                    recipient = arg;
                    break;
                case 'private_of':
                    break;
                default:
                    throw new Error(`unknown mutation ${e.mutation}`);
            }
            let result: Promise<unknown>;
            if (target === 'meta') {
                result = openFileMeta(fileKey as Bytes, header as Bytes, env);
            } else if (target === 'comment') {
                result = openComment(fileKey as Bytes, header as Bytes, env);
            } else if (target === 'wrap') {
                result = openWrap(wrapKey as Bytes, kind as WrapKind, env);
            } else {
                const pair = await keyPair(recipient);
                result =
                    op === 'private_of'
                        ? pair.openKeyPair(purpose as EcdhPurpose, env, (await keyPair(arg)).publicKey)
                        : pair.open(purpose as EcdhPurpose, env);
            }
            expect(await failureOf(result), `${e.name} (${e.mutation})`).toBe(e.expect_error);
        }
    });

    it('fails every envelope that opens to content that is not allowed', async () => {
        for (const e of v.invalid_content) {
            const env = fromHex(e.envelope_hex);
            let result: Promise<unknown>;
            if (e.section === 'meta') {
                result = openFileMeta(fromHex(e.file_key_hex ?? ''), fromHex(e.header_hex ?? ''), env);
            } else if (e.section === 'comment') {
                result = openComment(fromHex(e.file_key_hex ?? ''), fromHex(e.header_hex ?? ''), env);
            } else {
                const pair = await keyPair(e.recipient ?? '');
                const want = await keyPair(e.private_of ?? '');
                result = pair.openKeyPair(e.purpose as EcdhPurpose, env, want.publicKey);
            }
            expect(await failureOf(result), e.name).toBe(e.expect_error);
        }
    });

    it('accepts the recovery keys and passphrases that the vectors accept', async () => {
        for (const e of v.recovery_inputs) {
            const got = await failureOf(parseRecoveryKey(e.input));
            expect(got, JSON.stringify(e.input)).toBe(e.valid ? '' : 'invalid_recovery_key');
            if (e.valid) {
                expect(toHex(await parseRecoveryKey(e.input))).toBe(v.user_key.recovery_entropy_hex);
            }
        }
        for (const e of v.passphrases) {
            if (e.valid) {
                expect(normalizePassphrase(e.input), JSON.stringify(e.input)).toBe(e.normalized);
            } else {
                expect(() => normalizePassphrase(e.input), JSON.stringify(e.input)).toThrow(
                    expect.objectContaining({ kind: 'invalid_passphrase' })
                );
            }
        }
    });
});
