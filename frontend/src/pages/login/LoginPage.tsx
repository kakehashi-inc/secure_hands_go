import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useSearchParams } from 'react-router';
import { api, isApiError } from '../../api/client';
import type { LoginResult } from '../../api/types';
import { Button } from '../../components/Button';
import { EMAIL_INPUT, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { TEXT_LINK } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { errorMessage } from '../../lib/errors';
import { defaultAfterLogin, safeNextPath } from '../../session/nextPath';
import { usePasswordResetAvailable } from '../password/passwordReset';
import { PAGE_BRANDING, SIGNED_IN } from '../../site';

/** The page to open after login: next when it is safe, or the files. */
function afterLogin(next: string | null): string {
    return safeNextPath(next, window.location.origin) ?? defaultAfterLogin();
}

/**
 * /login: signing in with the login ID (the email address) and the
 * password. A page served with a session goes on to next or the files.
 * While password resets can be used, the page links to their request; after
 * a completed reset it says so.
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
    const [fieldError, setFieldError] = useState<{ loginId?: string; password?: string }>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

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
                body: { email: loginId, password },
                anonymous: true,
            });
            if (result.state === 'active' || result.state === 'password_change_required') {
                location.replace(afterLogin(next));
                return;
            }
            setError(t('login.secondFactorUnavailable'));
        } catch (err) {
            setError(isApiError(err, 'login_failed') ? t('login.failed') : errorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };

    if (SIGNED_IN === true) {
        return null;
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
