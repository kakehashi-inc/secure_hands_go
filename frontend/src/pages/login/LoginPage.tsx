import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useSearchParams } from 'react-router';
import { api, isApiError, setCsrfToken } from '../../api/client';
import type { LoginResult } from '../../api/types';
import { Button } from '../../components/Button';
import { Checkbox, EMAIL_INPUT, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { TEXT_LINK } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { errorMessage } from '../../lib/errors';
import { codeDigits, isTotpCode, RECOVERY_CODE_MAX_LENGTH, TOTP_DIGITS } from '../../lib/twoFactor';
import { defaultAfterLogin, safeNextPath } from '../../session/nextPath';
import { usePasswordResetAvailable } from '../password/passwordReset';
import { PAGE_BRANDING, SIGNED_IN } from '../../site';

/** The page to open after login: next when it is safe, or the files. */
function afterLogin(next: string | null): string {
    return safeNextPath(next, window.location.origin) ?? defaultAfterLogin();
}

/**
 * The second step of the login of a user with two-factor authentication:
 * a code of the authenticator app or a recovery code (POST /auth/totp with
 * the CSRF token of the first step, which only this page holds). onDone
 * runs after the login completed; onRestart, with a message, when the
 * session of the first step ended (expired, too many wrong codes, or its
 * CSRF token is no longer accepted), so that the password is entered again.
 */
function SecondFactorForm({ onDone, onRestart }: { onDone: () => void; onRestart: (message: string) => void }) {
    const { t } = useTranslation();
    const [useRecovery, setUseRecovery] = useState(false);
    const [code, setCode] = useState('');
    const [recovery, setRecovery] = useState('');
    const [fieldError, setFieldError] = useState<string | undefined>();
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const missing = useRecovery
            ? recovery.trim() === ''
                ? t('validation.required')
                : undefined
            : isTotpCode(code)
              ? undefined
              : t('reauth.codeFormat');
        setFieldError(missing);
        if (missing !== undefined) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await api<LoginResult>('/auth/totp', {
                method: 'POST',
                body: useRecovery ? { recovery_code: recovery } : { code },
                anonymous: true,
            });
            onDone();
        } catch (err) {
            if (isApiError(err, 'totp_failed')) {
                setFieldError(t('errors.totpFailed'));
            } else if (
                isApiError(err, 'unauthenticated') ||
                isApiError(err, 'csrf_failed') ||
                isApiError(err, 'state_conflict')
            ) {
                onRestart(t('login.restart'));
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <form
            noValidate
            onSubmit={e => void submit(e)}
            className='mt-6 space-y-4 rounded-lg border border-line bg-surface p-6'
        >
            <h2 className='text-base font-semibold'>{t('twoFactor.title')}</h2>
            <p className='text-sm text-muted'>
                {useRecovery ? t('login.recoveryDescription') : t('login.codeDescription')}
            </p>
            {useRecovery ? (
                <TextField
                    key='recovery'
                    label={t('passwordReset.recoveryCode')}
                    autoComplete='off'
                    spellCheck={false}
                    autoCapitalize='none'
                    maxLength={RECOVERY_CODE_MAX_LENGTH}
                    value={recovery}
                    onChange={e => setRecovery(e.currentTarget.value)}
                    error={fieldError}
                    autoFocus
                />
            ) : (
                <TextField
                    key='code'
                    label={t('reauth.code')}
                    inputMode='numeric'
                    autoComplete='one-time-code'
                    maxLength={TOTP_DIGITS}
                    value={code}
                    onChange={e => setCode(codeDigits(e.currentTarget.value))}
                    error={fieldError}
                    autoFocus
                />
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
            <Button type='submit' variant='primary' busy={busy} className='w-full'>
                {t('login.verify')}
            </Button>
            <div className='flex flex-wrap justify-between gap-2'>
                <Button
                    size='sm'
                    variant='ghost'
                    onClick={() => {
                        setUseRecovery(!useRecovery);
                        setFieldError(undefined);
                        setError(null);
                    }}
                >
                    {useRecovery ? t('passwordReset.useCode') : t('passwordReset.useRecoveryCode')}
                </Button>
                <Button size='sm' variant='ghost' onClick={() => onRestart('')}>
                    {t('login.back')}
                </Button>
            </div>
        </form>
    );
}

/**
 * /login: signing in with the login ID (the email address) and the
 * password, then, for a user with two-factor authentication, a code or a
 * recovery code. The login ends with the browser unless the user chooses
 * to stay logged in. A page served with a session goes on to next or the
 * files. While password resets can be used, the page links to their
 * request; after a completed reset it says so.
 */
export function LoginPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.login'));
    const [params] = useSearchParams();
    const { state } = useLocation();
    const resetDone = (state as { passwordReset?: unknown } | null)?.passwordReset === true;
    const resetAvailable = usePasswordResetAvailable();
    const next = params.get('next');
    const [loginId, setLoginId] = useState('');
    const [password, setPassword] = useState('');
    const [remember, setRemember] = useState(false);
    const [fieldError, setFieldError] = useState<{ loginId?: string; password?: string }>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [secondFactor, setSecondFactor] = useState(false);

    useEffect(() => {
        if (SIGNED_IN === true) {
            location.replace(afterLogin(next));
        }
    }, [next]);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const missing = {
            loginId: loginId.trim() === '' ? t('validation.required') : undefined,
            password: password === '' ? t('validation.required') : undefined,
        };
        setFieldError(missing);
        if (missing.loginId || missing.password) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const result = await api<LoginResult>('/auth/login', {
                method: 'POST',
                body: { email: loginId, password, remember },
                anonymous: true,
            });
            if (result.state === 'mfa_pending') {
                setCsrfToken(result.csrf_token);
                setPassword('');
                setSecondFactor(true);
                return;
            }
            location.replace(afterLogin(next));
        } catch (err) {
            setError(isApiError(err, 'login_failed') ? t('login.failed') : errorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };

    if (SIGNED_IN === true) {
        return null;
    }
    if (secondFactor) {
        return (
            <>
                <h1 className='text-2xl font-semibold tracking-tight'>{t('page.login')}</h1>
                <SecondFactorForm
                    onDone={() => location.replace(afterLogin(next))}
                    onRestart={message => {
                        setCsrfToken(null);
                        setSecondFactor(false);
                        setError(message === '' ? null : message);
                    }}
                />
            </>
        );
    }
    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.login')}</h1>
            {resetDone && (
                <InlineAlert tone='success' live className='mt-6'>
                    {t('passwordReset.done')}
                </InlineAlert>
            )}
            {PAGE_BRANDING.loginNotice !== null && (
                <InlineAlert className='mt-6'>
                    <p className='whitespace-pre-line'>{PAGE_BRANDING.loginNotice}</p>
                </InlineAlert>
            )}
            <form
                noValidate
                onSubmit={e => void submit(e)}
                className='mt-6 space-y-4 rounded-lg border border-line bg-surface p-6'
            >
                <TextField
                    label={t('login.loginId')}
                    {...EMAIL_INPUT}
                    autoComplete='username'
                    value={loginId}
                    onChange={e => setLoginId(e.currentTarget.value)}
                    error={fieldError.loginId}
                />
                <TextField
                    label={t('login.password')}
                    type='password'
                    autoComplete='current-password'
                    value={password}
                    onChange={e => setPassword(e.currentTarget.value)}
                    error={fieldError.password}
                />
                <Checkbox
                    label={t('login.remember')}
                    description={t('login.rememberDescription')}
                    checked={remember}
                    onChange={e => setRemember(e.currentTarget.checked)}
                />
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {error}
                    </InlineAlert>
                )}
                <Button type='submit' variant='primary' busy={busy} className='w-full'>
                    {t('login.submit')}
                </Button>
                {resetAvailable === true && (
                    <p className='text-center text-sm'>
                        <Link to='/password/forgot' className={TEXT_LINK}>
                            {t('login.forgot')}
                        </Link>
                    </p>
                )}
            </form>
        </>
    );
}
