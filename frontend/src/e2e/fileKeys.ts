// The file keys of end-to-end files that the signed-in user can open: the
// owner envelope of a file is wrapped with the UMK of its uploader, with a
// generation of the key of its owner group, or with the key of the link
// that received it.
import type { E2EEnvelope } from '../api/types';
import { fromBase64Url, toBase64Url, type Bytes } from '../crypto/bytes';
import { E2EError, unwrapFileKey, verifyFileKey, wrapFileKey } from '../crypto/envelope';
import { sealForPublicKey } from '../crypto/ecdh';
import { groupKeyPair } from './groupKeys';
import { getUnlocked } from './keyState';
import { detachedRequestKeyPair, requestKeyPair } from './requestKeys';

/** What the opening of a file key needs from a file. */
export interface E2EFileRef {
    id: number;
    e2e_header: string | null;
    e2e_envelope: E2EEnvelope | null;
    owner_group?: { id: number } | null;
    file_request_id?: number | null;
}

/** Why a file key cannot be opened. */
export type FileKeyProblem =
    /** The file has no owner envelope that the user may use: only the link with #k= opens it. */
    | 'noEnvelope'
    /** The user key is locked. */
    | 'locked'
    /** The envelope belongs to a user key revoked since. */
    | 'oldKey'
    /** The group or link key that wraps it is not available to the user. */
    | 'unavailable';

/** A file key, or why there is none. */
export type FileKeyResult = { key: Bytes } | { problem: FileKeyProblem };

/** Returns the file key of the owner envelope of f, checked against its end-to-end header. */
export async function openFileKey(f: E2EFileRef): Promise<FileKeyResult> {
    const env = f.e2e_envelope;
    if (env === null || f.e2e_header === null) {
        return { problem: 'noEnvelope' };
    }
    const u = getUnlocked();
    if (u === null) {
        return { problem: 'locked' };
    }
    const wrapped = fromBase64Url(env.wrapped_key);
    let key: Bytes | null = null;
    try {
        if (env.user_key_id !== undefined) {
            if (env.user_key_id !== u.userKeyId) {
                return { problem: 'oldKey' };
            }
            key = await unwrapFileKey(u.key.umk, wrapped);
        } else if (env.group_key_id !== undefined) {
            const groupId = f.owner_group?.id;
            const pair = groupId === undefined ? null : await groupKeyPair(groupId, env.group_key_id);
            key = pair === null ? null : await pair.open('group-file-key', wrapped);
        } else if (env.request_key_id !== undefined) {
            const requestId = f.file_request_id ?? null;
            const pair =
                requestId === null
                    ? await detachedRequestKeyPair(f.id, env.request_key_id)
                    : await requestKeyPair(requestId, env.request_key_id);
            key = pair === null ? null : await pair.open('request-file-key', wrapped);
        }
    } catch (e) {
        if (e instanceof E2EError) {
            return { problem: 'unavailable' };
        }
        throw e;
    }
    if (key === null) {
        return { problem: 'unavailable' };
    }
    await verifyFileKey(fromBase64Url(f.e2e_header), key);
    return { key };
}

/** Where an owner envelope is made for. */
export type EnvelopeTarget =
    | { kind: 'user' }
    | { kind: 'group'; groupKeyId: number; publicKey: string }
    | { kind: 'request'; requestKeyId: number; publicKey: string };

/**
 * Returns the owner envelope of fileKey for target: the unlocked UMK of the
 * user (61 bytes) or the public key of a group generation or link (126
 * bytes).
 */
export async function sealEnvelope(fileKey: Bytes, target: EnvelopeTarget): Promise<E2EEnvelope> {
    if (target.kind === 'user') {
        const u = getUnlocked();
        if (u === null) {
            throw new Error('the user key is not unlocked');
        }
        return { wrapped_key: toBase64Url(await wrapFileKey(u.key.umk, fileKey)), user_key_id: u.userKeyId };
    }
    const purpose = target.kind === 'group' ? 'group-file-key' : 'request-file-key';
    const wrapped = toBase64Url(await sealForPublicKey(purpose, fromBase64Url(target.publicKey), fileKey));
    return target.kind === 'group'
        ? { wrapped_key: wrapped, group_key_id: target.groupKeyId }
        : { wrapped_key: wrapped, request_key_id: target.requestKeyId };
}
