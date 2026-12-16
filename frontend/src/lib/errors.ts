// The messages of API errors in the language of the page.
import i18next, { type TFunction } from 'i18next';
import { ApiError, isApiError } from '../api/client';
import type { ValidationError } from '../api/types';
import { E2EError } from '../crypto/envelope';
import { Shc1Error } from '../crypto/shc1';
import { PASSPHRASE_MAX, PASSPHRASE_MIN } from '../crypto/userKey';
import { formatBytes, formatDuration } from '../i18n/format';
import type { RowError } from '../uploads/queue';

/** Returns the message of a validation rule of field. */
export function ruleMessage(
    t: TFunction,
    e: ValidationError,
    kind: 'text' | 'email' | 'password' | 'list' = 'text'
): string {
    const limit = e.limit ?? 0;
    switch (e.rule) {
        case 'required':
        case 'not_nullable':
            return kind === 'list' ? t('validation.selectOne') : t('validation.required');
        case 'too_short':
            return kind === 'list' ? t('validation.selectOne') : t('validation.tooShort', { limit });
        case 'too_long':
            return kind === 'list' ? t('validation.tooMany', { limit }) : t('validation.tooLong', { limit });
        case 'out_of_range':
            return t('validation.outOfRange');
        case 'invalid_format':
            if (kind === 'email') {
                return t('validation.emailFormat');
            }
            return kind === 'password' ? t('validation.passwordFormat') : t('validation.invalidFormat');
        case 'not_allowed':
            return kind === 'password' ? t('validation.passwordNotAllowed') : t('validation.notAllowed');
    }
    return t('validation.invalidFormat');
}

/** How the field of an API body is checked, for the wording of its errors. */
export type FieldKinds = Record<string, 'text' | 'email' | 'password' | 'list'>;

/**
 * Returns the messages of a validation_failed error by field (the first
 * rule of each field), or {} for any other error.
 */
export function fieldErrors(t: TFunction, err: unknown, kinds: FieldKinds = {}): Record<string, string> {
    const out: Record<string, string> = {};
    if (!isApiError(err, 'validation_failed')) {
        return out;
    }
    for (const e of err.params.errors ?? []) {
        if (!(e.field in out)) {
            out[e.field] = ruleMessage(t, e, kinds[e.field] ?? 'text');
        }
    }
    return out;
}

/** Returns the message of a policy_violation error by the policy that it names. */
function policyMessage(t: TFunction, err: ApiError): string {
    switch (err.params.policy) {
        case 'server_encryption_required':
            return t('upload.error.serverEncryptionRequired');
        case 'server_encryption_unavailable':
            return t('upload.error.serverEncryptionUnavailable');
        case 'unlimited_not_allowed':
            return t('upload.error.unlimitedNotAllowed');
        case 'password_required':
            return t('errors.requestPasswordRequired');
        case 'e2e_unavailable':
            return t('errors.e2eUnavailable');
        case 'e2e_required':
            return t('errors.e2eRequired');
    }
    return t('upload.error.policy');
}

/** Returns the message of an API error for the page. */
export function errorMessage(t: TFunction, err: unknown): string {
    if (err instanceof E2EError || err instanceof Shc1Error) {
        return e2eErrorMessage(t, err);
    }
    if (!(err instanceof ApiError)) {
        return t('errors.generic', { code: 'unknown' });
    }
    switch (err.code) {
        case 'network':
            return t('errors.network');
        case 'server_busy':
            return t('errors.serverBusy');
        case 'rate_limited': {
            const seconds = err.params.retry_after ?? err.retryAfter ?? 0;
            const wait = formatDuration(Math.max(Math.ceil(seconds / 60), 1) * 60, i18next.language || 'en');
            return t('errors.rateLimited', { duration: wait ?? '' });
        }
        case 'concurrency_limited':
            return t('errors.serverBusy');
        case 'forbidden':
            if (err.params.reason === 'self_service_required') {
                return t('errors.selfService');
            }
            if (err.params.reason === 'cannot_delete_self') {
                return t('errors.cannotDeleteSelf');
            }
            if (err.params.reason === 'not_group_member') {
                return t('errors.notGroupMember');
            }
            if (err.params.reason === 'feature_disabled') {
                return t('errors.featureDisabled');
            }
            if (err.params.reason === 'e2e_key_unavailable') {
                return t('errors.e2eKeyUnavailable');
            }
            if (err.params.reason === 'totp_required') {
                return t('errors.totpRequired');
            }
            return t('errors.forbidden');
        case 'insufficient_scope':
        case 'session_required':
            return t('errors.forbidden');
        case 'not_found':
            return t('errors.notFound');
        case 'precondition_failed':
            return t('errors.conflict');
        case 'last_admin':
            return t('errors.lastAdmin');
        case 'email_taken':
            return t('errors.emailTaken');
        case 'group_name_taken':
            return t('errors.groupNameTaken');
        case 'reauth_failed':
            return t('errors.reauthFailed');
        case 'reauth_required':
            return t('errors.reauthRequired');
        case 'csrf_failed':
            return t('errors.reload');
        case 'validation_failed':
            return t('errors.validation');
        case 'invalid_cursor':
            return t('errors.listChanged');
        case 'mail_unavailable':
            return t('errors.mailUnavailable');
        case 'verification_failed':
            return t('errors.verificationFailed', { remaining: err.params.remaining_attempts ?? 0 });
        case 'totp_failed':
            return t('errors.totpFailed');
        case 'unsupported_media_type':
            return t('errors.unsupportedMediaType');
        case 'state_conflict':
            switch (err.params.reason) {
                case 'owner_deleted':
                    return t('errors.ownerDeleted');
                case 'parent_deleted':
                    return t('errors.parentDeleted');
                case 'hotlink_not_allowed':
                    return t('errors.hotlinkNotAllowed');
                case 'owner_cannot_be_member':
                    return t('errors.ownerCannotBeMember');
                case 'upload_finalizing':
                    return t('errors.uploadFinalizing');
                case 'e2e_requires_https':
                    return t('errors.e2eRequiresHttps');
                case 'e2e_key_required':
                    return t('errors.e2eKeyRequired');
                case 'e2e_key_changed':
                case 'e2e_key_version_mismatch':
                case 'group_key_changed':
                case 'request_key_changed':
                    return t('errors.e2eKeyChanged');
                case 'e2e_loss_not_accepted':
                    return t('errors.e2eLoss');
                case 'last_key_holder':
                    return t('errors.lastKeyHolder');
                case 'verification_expired':
                    return t('errors.verificationExpired');
                case 'user_not_deleted':
                    return t('errors.userNotDeleted');
                case 'totp_enabled':
                    return t('errors.totpEnabled');
                case 'totp_not_enabled':
                    return t('errors.totpNotEnabled');
            }
            return t('errors.stateConflict');
        case 'request_full':
            return t('errors.requestFull');
        case 'password_incorrect':
            return t('errors.passwordIncorrect');
        case 'policy_violation':
            return policyMessage(t, err);
        case 'quota_exceeded':
            return t('upload.error.quota');
        case 'payload_too_large':
            return t('upload.error.tooLarge', { limit: formatBytes(err.params.limit ?? 0, i18next.language || 'en') });
        case 'insufficient_storage':
            return t('upload.error.storage');
        case 'storage_unavailable':
            return t('errors.storageUnavailable');
    }
    return t('errors.generic', { code: err.code });
}

/** Returns the message of an error of an upload for the queue and the upload panel. */
export function uploadErrorMessage(t: TFunction, error: RowError, admin: boolean): string {
    switch (error.kind) {
        case 'network':
            return t('upload.error.network');
        case 'unreadable':
            return t('upload.error.unreadable');
        case 'proxyTooLarge':
            return admin
                ? `${t('upload.error.proxyTooLarge')} ${t('upload.error.proxyTooLargeAdmin')}`
                : t('upload.error.proxyTooLarge');
        case 'gone':
            return error.error.code === 'upload_revoked' ? t('upload.error.revoked') : t('upload.error.expired');
        case 'e2e':
            return e2eErrorMessage(t, error.error);
    }
    const err = error.error;
    switch (err.code) {
        case 'payload_too_large':
            return t('upload.error.tooLarge', { limit: formatBytes(err.params.limit ?? 0, i18next.language || 'en') });
        case 'quota_exceeded':
            return t('upload.error.quota');
        case 'insufficient_storage':
            return t('upload.error.storage');
        case 'concurrency_limited':
            return t('upload.error.concurrency', { limit: err.params.limit ?? 0 });
        case 'state_conflict':
            if (err.params.reason === 'upload_target_changed') {
                return t('upload.error.targetChanged');
            }
            break;
        case 'policy_violation':
            return policyMessage(t, err);
    }
    return errorMessage(t, err);
}

/**
 * Returns the message of a failure of end-to-end encryption by its kind:
 * an E2EError of an envelope or a key, or a Shc1Error of the content.
 */
export function e2eErrorMessage(t: TFunction, err: unknown): string {
    if (err instanceof Shc1Error) {
        return err.kind === 'wrong_key' ? t('e2e.error.wrongKey') : t('e2e.error.damaged');
    }
    if (err instanceof E2EError) {
        switch (err.kind) {
            case 'invalid_passphrase':
                return t('e2e.error.passphraseLength', { min: PASSPHRASE_MIN, max: PASSPHRASE_MAX });
            case 'invalid_recovery_key':
                return t('e2e.error.recoveryKeyTypo');
            case 'invalid_link_key':
                return t('e2e.error.linkKey');
            case 'too_long':
                return t('e2e.error.tooLong');
            case 'open_failed':
            case 'key_mismatch':
                return t('e2e.error.openFailed');
        }
        return t('e2e.error.generic', { kind: err.kind });
    }
    return errorMessage(t, err);
}
