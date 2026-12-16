import { useEffect, useState, type FormEvent } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useNavigate } from 'react-router';
import { api, isApiError } from '../../api/client';
import type { PasswordResetCheck, PasswordResetComplete } from '../../api/types';
import { Button } from '../../components/Button';
import { TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { TEXT_LINK } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { useManualQuery } from '../../hooks/useManualQuery';
import { errorMessage } from '../../lib/errors';
import { PasswordResetUnavailable } from './PasswordForgotPage';
import { tokenFromHash, usePasswordResetAvailable } from './passwordReset';

/** The state that the login page reads after a completed reset. */
export interface PasswordResetDone {
    passwordReset: true;
}

/** The view of a link that is malformed, unknown, expired or used, with the way to a new one. */
function InvalidLink() {
    const { t } = useTranslation();
    return (
        <div className='mt-6 space-y-4 rounded-lg border border-line bg-surface p-6'>
            <InlineAlert tone='warning'>{t('passwordReset.invalidLink')}</InlineAlert>
            <Link to='/password/forgot' className={`text-sm ${TEXT_LINK}`}>
                {t('passwordReset.requestAgain')}
            </Link>
        </div>
    );
}

/** Returns the message of a validation error of the new password. */
function passwordProblem(t: TFunction, err: unknown): string | null {
    if (!isApiError(err, 'validation_failed')) {
        return null;
    }
    const e = (err.params.errors ?? []).find(x => x.field === 'password');
    switch (e?.rule) {
        case undefined:
            return null;
        case 'required':
        case 'not_nullable':
            return t('validation.required');
        case 'too_short':
            return t('validation.tooShort', { limit: e.limit ?? 0 });
        case 'too_long':
            return t('validation.tooLong', { limit: e.limit ?? 0 });
        case 'not_allowed':
            return t('passwordReset.passwordNotAllowed');
    }
    return t('validation.passwordFormat');
}

/**
 * The new password of the link token: the password twice and, for a user
 * with two-factor authentication, the code or a recovery code. A completed
 * reset opens the login page.
 */
function ResetForm({ token, check }: { token: string; check: PasswordResetCheck }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [password, setPassword] = useState('');
    const [confirm, setConfirm] = useState('');
    const [useRecovery, setUseRecovery] = useState(false);
    const [code, setCode] = useState('');
    const [recovery, setRecovery] = useState('');
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [gone, setGone] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const local = {
            password: password === '' ? t('validation.required') : undefined,
            confirm: confirm !== password ? t('password.mismatch') : undefined,
            code: check.totp_required && !useRecovery && !/^\d{6}$/.test(code) ? t('reauth.codeFormat') : undefined,
            recovery:
                check.totp_required && useRecovery && recovery.trim() === '' ? t('validation.required') : undefined,
        };
        setErrors(local);
        if (Object.values(local).some(Boolean)) {
            return;
        }
        const body: PasswordResetComplete = { token, password };
        if (check.totp_required) {
            if (useRecovery) {
                body.recovery_code = recovery.trim();
            } else {
                body.totp_code = code;
            }
        }
        setBusy(true);
        setError(null);
        try {
            await api('/auth/password-reset/complete', { method: 'POST', body, anonymous: true });
            const state: PasswordResetDone = { passwordReset: true };
            void navigate('/login', { replace: true, state });
        } catch (err) {
            const problem = passwordProblem(t, err);
            if (problem !== null) {
                setErrors({ password: problem });
            } else if (isApiError(err, 'not_found')) {
                setGone(true);
            } else if (isApiError(err, 'totp_failed')) {
                setErrors(useRecovery ? { recovery: t('errors.totpFailed') } : { code: t('errors.totpFailed') });
            } else if (isApiError(err, 'forbidden')) {
                setError(t('passwordReset.unavailable'));
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    if (gone) {
        return <InvalidLink />;
    }
    return (
        <form
            noValidate
            onSubmit={e => void submit(e)}
            className='mt-6 space-y-4 rounded-lg border border-line bg-surface p-6'
        >
            <TextField
                label={t('password.new')}
                type='password'
                autoComplete='new-password'
                value={password}
                onChange={e => setPassword(e.currentTarget.value)}
                error={errors.password}
                description={t('passwordReset.rule')}
            />
            <TextField
                label={t('password.confirm')}
                type='password'
                autoComplete='new-password'
                value={confirm}
                onChange={e => setConfirm(e.currentTarget.value)}
                error={errors.confirm}
            />
            {check.totp_required &&
                (useRecovery ? (
                    <TextField
                        key='recovery'
                        label={t('passwordReset.recoveryCode')}
                        autoComplete='off'
                        spellCheck={false}
                        autoCapitalize='none'
                        maxLength={64}
                        value={recovery}
                        onChange={e => setRecovery(e.currentTarget.value)}
                        error={errors.recovery}
                    />
                ) : (
                    <TextField
                        key='code'
                        label={t('reauth.code')}
                        inputMode='numeric'
                        autoComplete='one-time-code'
                        maxLength={6}
                        value={code}
                        onChange={e => setCode(e.currentTarget.value.replace(/\D/g, ''))}
                        error={errors.code}
                    />
                ))}
            {check.totp_required && (
                <Button
                    size='sm'
                    variant='ghost'
                    onClick={() => {
                        setUseRecovery(!useRecovery);
                        setErrors({});
                    }}
                >
                    {useRecovery ? t('passwordReset.useCode') : t('passwordReset.useRecoveryCode')}
                </Button>
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
            <Button type='submit' variant='primary' busy={busy} className='w-full'>
                {t('passwordReset.submit')}
            </Button>
        </form>
    );
}

/** The check of the link token (POST /auth/password-reset/check, which does not use it), then its form. */
function CheckedReset({ token }: { token: string }) {
    const { data, error, loading, reload } = useManualQuery(token, signal =>
        api<PasswordResetCheck>('/auth/password-reset/check', {
            method: 'POST',
            body: { token },
            anonymous: true,
            signal,
        })
    );
    if (isApiError(error, 'not_found')) {
        return <InvalidLink />;
    }
    if (error !== undefined && !loading) {
        return (
            <div className='mt-6'>
                <LoadError error={error} retry={reload} />
            </div>
        );
    }
    if (data === undefined) {
        return (
            <div className='mt-6'>
                <Skeleton />
            </div>
        );
    }
    return <ResetForm token={token} check={data} />;
}

/**
 * /password/reset: the page of the link of a password reset mail
 * (#token=...). The token leaves the address bar and the history at once
 * and stays in the state of the page; the page checks it and offers the
 * new password while password resets can be used.
 */
export function PasswordResetPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.passwordReset'));
    const location = useLocation();
    const navigate = useNavigate();
    const available = usePasswordResetAvailable();
    const hashToken = tokenFromHash(location.hash);
    const stateToken = (location.state as { token?: unknown } | null)?.token;
    const token = hashToken ?? (typeof stateToken === 'string' ? stateToken : null);

    useEffect(() => {
        if (hashToken !== null) {
            void navigate(
                { pathname: location.pathname, search: location.search, hash: '' },
                {
                    replace: true,
                    state: { token: hashToken },
                }
            );
        }
    }, [hashToken, location.pathname, location.search, navigate]);

    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.passwordReset')}</h1>
            {available === undefined && (
                <div className='mt-6'>
                    <Skeleton />
                </div>
            )}
            {available === false && <PasswordResetUnavailable />}
            {available === true && (token === null ? <InvalidLink /> : <CheckedReset token={token} />)}
        </>
    );
}
