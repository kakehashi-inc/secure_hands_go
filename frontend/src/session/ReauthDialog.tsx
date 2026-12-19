import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../api/client';
import { Button } from '../components/Button';
import { Dialog } from '../components/Dialog';
import { TextField } from '../components/Field';
import { InlineAlert } from '../components/InlineAlert';
import { errorMessage } from '../lib/errors';

/**
 * Asks for the password (and the two-factor code when totp) before an
 * important operation and sends POST /auth/reauth. onDone receives true
 * after a success and false when the user gives up.
 */
export function ReauthDialog({ open, totp, onDone }: { open: boolean; totp: boolean; onDone: (ok: boolean) => void }) {
    const { t } = useTranslation();
    const [password, setPassword] = useState('');
    const [code, setCode] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [fieldError, setFieldError] = useState<{ password?: string; code?: string }>({});

    const finish = (ok: boolean) => {
        setPassword('');
        setCode('');
        setError(null);
        setFieldError({});
        onDone(ok);
    };

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const missing = {
            password: password === '' ? t('validation.required') : undefined,
            code: totp && !/^[0-9]{6}$/.test(code) ? t('reauth.codeFormat') : undefined,
        };
        setFieldError(missing);
        if (missing.password || missing.code) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await api('/auth/reauth', { method: 'POST', body: totp ? { password, totp_code: code } : { password } });
            finish(true);
        } catch (err) {
            setError(isApiError(err, 'reauth_failed') ? t('reauth.failed') : errorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open={open}
            title={t('reauth.title')}
            onClose={() => finish(false)}
            onSubmit={e => void submit(e)}
            footer={
                <>
                    <Button onClick={() => finish(false)}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('reauth.confirm')}
                    </Button>
                </>
            }
        >
            <p className='text-sm text-muted'>{t('reauth.description')}</p>
            <TextField
                label={t('reauth.password')}
                type='password'
                autoComplete='current-password'
                value={password}
                onChange={e => setPassword(e.currentTarget.value)}
                error={fieldError.password}
                data-autofocus
            />
            {totp && (
                <TextField
                    label={t('reauth.code')}
                    inputMode='numeric'
                    autoComplete='one-time-code'
                    maxLength={6}
                    value={code}
                    onChange={e => setCode(e.currentTarget.value.trim())}
                    error={fieldError.code}
                />
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
