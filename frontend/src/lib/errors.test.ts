import type { TFunction } from 'i18next';
import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import { errorMessage, uploadErrorMessage } from './errors';

/** Returns the key of the text instead of the text. */
const t = ((key: string) => key) as unknown as TFunction;

describe('policy violations', () => {
    it.each([
        ['server_encryption_required', 'upload.error.serverEncryptionRequired'],
        ['server_encryption_unavailable', 'upload.error.serverEncryptionUnavailable'],
        ['unlimited_not_allowed', 'upload.error.unlimitedNotAllowed'],
        ['e2e_required', 'upload.error.policy'],
        ['password_required', 'errors.requestPasswordRequired'],
    ] as const)('names the policy %s', (policy, key) => {
        const err = new ApiError(400, 'policy_violation', { policy });
        expect(errorMessage(t, err)).toBe(key);
        expect(uploadErrorMessage(t, { kind: 'api', error: err }, false)).toBe(key);
    });
});

describe('file request links', () => {
    it.each([
        [new ApiError(409, 'state_conflict', { reason: 'owner_cannot_be_member' }), 'errors.ownerCannotBeMember'],
        [new ApiError(409, 'state_conflict', { reason: 'upload_finalizing' }), 'errors.uploadFinalizing'],
        [new ApiError(409, 'request_full', {}), 'errors.requestFull'],
        [new ApiError(403, 'forbidden', { reason: 'feature_disabled' }), 'errors.featureDisabled'],
    ])('names %s', (err, key) => {
        expect(errorMessage(t, err)).toBe(key);
    });
});
