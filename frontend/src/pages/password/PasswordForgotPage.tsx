import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api, isApiError } from '../../api/client';
import { Button } from '../../components/Button';
import { EMAIL_INPUT, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { TEXT_LINK } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { errorMessage } from '../../lib/errors';
import { usePasswordResetAvailable } from './passwordReset';

/** The view of a page of password resets while they cannot be used, with the way back to the login. */
export function PasswordResetUnavailable() {
    const { t } = useTranslation();
    return (
        <div className='mt-6 space-y-4 rounded-lg border border-line bg-surface p-6'>
            <InlineAlert>{t('passwordReset.unavailable')}</InlineAlert>
            <Link to='/login' className={`text-sm ${TEXT_LINK}`}>
                {t('passwordReset.backToLogin')}
            </Link>
        </div>
    );
}

/**
 * /password/forgot: the request of a link that sets a new password, by the
 * login ID. The login ID is sent as entered (the server normalizes and checks
 * it, so full-width characters are accepted). The same message follows every
 * accepted request, whether or not the login ID is registered. The page
 * offers the form only while password resets can be used.
 */
export function PasswordForgotPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.passwordForgot'));
    const available = usePasswordResetAvailable();
    const [loginId, setLoginId] = useState('');
    const [fieldError, setFieldError] = useState<string | undefined>();
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [sent, setSent] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        if (loginId.trim() === '') {
            setFieldError(t('validation.required'));
            return;
        }
        setFieldError(undefined);
        setBusy(true);
        setError(null);
        try {
            await api('/auth/password-reset', { method: 'POST', body: { email: loginId }, anonymous: true });
            setSent(true);
        } catch (err) {
            if (isApiError(err, 'validation_failed')) {
                setFieldError(t('passwordReset.loginIdFormat'));
            } else if (isApiError(err, 'forbidden')) {
                setError(t('passwordReset.unavailable'));
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <>
            <h1 className='text-2xl font-semibold tracking-tight'>{t('page.passwordForgot')}</h1>
            {available === undefined && (
                <div className='mt-6'>
                    <Skeleton />
                </div>
            )}
            {available === false && <PasswordResetUnavailable />}
            {available === true && sent && (
                <div className='mt-6 space-y-4 rounded-lg border border-line bg-surface p-6'>
                    <InlineAlert tone='success' live>
                        {t('passwordReset.sent')}
                    </InlineAlert>
                    <Link to='/login' className={`text-sm ${TEXT_LINK}`}>
                        {t('passwordReset.backToLogin')}
                    </Link>
                </div>
            )}
            {available === true && !sent && (
                <>
                    <p className='mt-2 text-sm text-muted'>{t('passwordReset.forgotDescription')}</p>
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
                            error={fieldError}
                        />
                        {error !== null && (
                            <InlineAlert tone='danger' live>
                                {error}
                            </InlineAlert>
                        )}
                        <Button type='submit' variant='primary' busy={busy} className='w-full'>
                            {t('passwordReset.send')}
                        </Button>
                        <p className='text-center text-sm'>
                            <Link to='/login' className={TEXT_LINK}>
                                {t('passwordReset.backToLogin')}
                            </Link>
                        </p>
                    </form>
                </>
            )}
        </>
    );
}
