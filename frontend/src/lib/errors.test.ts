import type { TFunction } from 'i18next';
import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import { E2EError } from '../crypto/envelope';
import { Shc1Error } from '../crypto/shc1';
import { errorMessage, uploadErrorMessage } from './errors';

/** Returns the key of the text instead of the text. */
const t = ((key: string) => key) as unknown as TFunction;

describe('policy violations', () => {
    it.each([
        ['server_encryption_required', 'upload.error.serverEncryptionRequired'],
        ['server_encryption_unavailable', 'upload.error.serverEncryptionUnavailable'],
        ['unlimited_not_allowed', 'upload.error.unlimitedNotAllowed'],
        ['e2e_required', 'errors.e2eRequired'],
        ['e2e_unavailable', 'errors.e2eUnavailable'],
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

describe('end-to-end encryption', () => {
    it.each([
        ['e2e_requires_https', 'errors.e2eRequiresHttps'],
        ['e2e_key_required', 'errors.e2eKeyRequired'],
        ['e2e_key_changed', 'errors.e2eKeyChanged'],
        ['e2e_key_version_mismatch', 'errors.e2eKeyChanged'],
        ['group_key_changed', 'errors.e2eKeyChanged'],
        ['request_key_changed', 'errors.e2eKeyChanged'],
        ['e2e_loss_not_accepted', 'errors.e2eLoss'],
        ['last_key_holder', 'errors.lastKeyHolder'],
    ] as const)('names the conflict %s', (reason, key) => {
        expect(errorMessage(t, new ApiError(409, 'state_conflict', { reason }))).toBe(key);
    });

    it('names a key that the user does not hold', () => {
        expect(errorMessage(t, new ApiError(403, 'forbidden', { reason: 'e2e_key_unavailable' }))).toBe(
            'errors.e2eKeyUnavailable'
        );
    });

    it('names the failures of the encryption in the page', () => {
        expect(errorMessage(t, new E2EError('open_failed'))).toBe('e2e.error.openFailed');
        expect(errorMessage(t, new Shc1Error('wrong_key'))).toBe('e2e.error.wrongKey');
    });
});
