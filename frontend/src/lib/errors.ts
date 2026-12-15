// The messages of API errors in the language of the page.
import i18next, { type TFunction } from 'i18next';
import { ApiError, isApiError } from '../api/client';
import type { ValidationError } from '../api/types';
import { formatDuration } from '../i18n/format';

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

/** Returns the message of an API error for the page. */
export function errorMessage(t: TFunction, err: unknown): string {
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
        case 'state_conflict':
            return t('errors.stateConflict');
    }
    return t('errors.generic', { code: err.code });
}
