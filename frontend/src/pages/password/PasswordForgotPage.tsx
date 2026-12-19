import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api, isApiError } from '../../api/client';
import { Button } from '../../components/Button';
import { EMAIL_INPUT, TextField } from '../../components/Field';
import { FocusCard } from '../../components/FocusCard';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { FOCUS_FORM, TEXT_LINK } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { errorMessage } from '../../lib/errors';
import { usePasswordResetAvailable } from './passwordReset';

/** The way back to the login page. */
function BackToLogin() {
    const { t } = useTranslation();
    return (
        <Link to='/login' className={`text-base ${TEXT_LINK}`}>
            {t('passwordReset.backToLogin')}
        </Link>
    );
}

/** What a page of password resets shows while they cannot be used. */
export function PasswordResetUnavailable() {
    const { t } = useTranslation();
    return (
        <>
            <InlineAlert>{t('passwordReset.unavailable')}</InlineAlert>
            <BackToLogin />
        </>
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
        <FocusCard
            title={t('page.passwordForgot')}
            subtitle={available === true && !sent ? t('passwordReset.forgotDescription') : undefined}
        >
            {available === undefined && <Skeleton />}
            {available === false && <PasswordResetUnavailable />}
            {available === true && sent && (
                <>
                    <InlineAlert tone='success' live>
                        {t('passwordReset.sent')}
                    </InlineAlert>
                    <BackToLogin />
                </>
            )}
            {available === true && !sent && (
                <form noValidate onSubmit={e => void submit(e)} className={FOCUS_FORM}>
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
                    <Button type='submit' variant='primary' size='lg' busy={busy} className='w-full'>
                        {t('passwordReset.send')}
                    </Button>
                    <p className='text-center'>
                        <BackToLogin />
                    </p>
                </form>
            )}
        </FocusCard>
    );
}
