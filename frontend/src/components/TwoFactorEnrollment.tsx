import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../api/client';
import type { RecoveryCodes, TotpSetup } from '../api/types';
import { errorMessage } from '../lib/errors';
import { codeDigits, groupSecret, isTotpCode, TOTP_DIGITS } from '../lib/twoFactor';
import { useMe } from '../session/session';
import { Button } from './Button';
import { CopyField } from './CopyField';
import { TextField } from './Field';
import { InlineAlert } from './InlineAlert';
import { QrCode } from './QrCode';
import { DetailTime } from './TimeText';

/**
 * The enrollment of two-factor authentication of the signed-in user. It
 * starts on request (POST /me/totp/setup), shows the QR code and the key
 * for the authenticator app, and turns it on with one code of the app
 * (POST /me/totp/enable), then passes the new recovery codes to onEnabled.
 * onCancel, when given, offers to leave before it is on.
 */
export function TwoFactorEnrollment({
    onEnabled,
    onCancel,
}: {
    onEnabled: (recoveryCodes: string[]) => void;
    onCancel?: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const [setup, setSetup] = useState<TotpSetup | null>(null);
    const [code, setCode] = useState('');
    const [codeError, setCodeError] = useState<string | undefined>();
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const start = async () => {
        setBusy(true);
        setError(null);
        setCodeError(undefined);
        setCode('');
        try {
            setSetup(await api<TotpSetup>('/me/totp/setup', { method: 'POST', body: {} }));
        } catch (err) {
            setError(errorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };

    const enable = async (e: FormEvent) => {
        e.preventDefault();
        if (!isTotpCode(code)) {
            setCodeError(t('reauth.codeFormat'));
            return;
        }
        setCodeError(undefined);
        setBusy(true);
        setError(null);
        try {
            const res = await api<RecoveryCodes>('/me/totp/enable', { method: 'POST', body: { code } });
            onEnabled(res.recovery_codes);
        } catch (err) {
            if (isApiError(err, 'totp_failed')) {
                setCodeError(t('twoFactor.codeWrong'));
            } else if (isApiError(err, 'state_conflict') && err.params.reason === 'verification_expired') {
                setSetup(null);
                setError(t('twoFactor.expired'));
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    const alert = error !== null && (
        <InlineAlert tone='danger' live>
            {error}
        </InlineAlert>
    );
    if (setup === null) {
        return (
            <div className='space-y-4'>
                <p className='text-sm text-muted'>{t('twoFactor.intro')}</p>
                {alert}
                <div className='flex flex-wrap gap-2'>
                    <Button variant='primary' icon='qr_code_2' busy={busy} onClick={() => void start()}>
                        {t('twoFactor.start')}
                    </Button>
                    {onCancel !== undefined && <Button onClick={onCancel}>{t('common.cancel')}</Button>}
                </div>
            </div>
        );
    }
    return (
        <form noValidate onSubmit={e => void enable(e)} className='space-y-4'>
            <p className='text-sm'>{t('twoFactor.scan')}</p>
            <div className='flex justify-center sm:justify-start'>
                <QrCode text={setup.otpauth_uri} label={t('twoFactor.qrLabel')} />
            </div>
            <div className='max-w-md'>
                <p className='mb-2 text-sm text-muted'>{t('twoFactor.manual')}</p>
                <CopyField label={t('twoFactor.secret')} value={groupSecret(setup.secret)} />
            </div>
            <p className='text-sm'>{t('twoFactor.enterCode')}</p>
            <div className='max-w-xs'>
                <TextField
                    label={t('twoFactor.code')}
                    inputMode='numeric'
                    autoComplete='one-time-code'
                    maxLength={TOTP_DIGITS}
                    value={code}
                    onChange={e => setCode(codeDigits(e.currentTarget.value))}
                    error={codeError}
                    description={
                        <>
                            {t('twoFactor.expiresAt')} <DetailTime value={setup.expires_at} timeZone={me.timezone} />
                        </>
                    }
                />
            </div>
            {alert}
            <div className='flex flex-wrap gap-2'>
                <Button type='submit' variant='primary' busy={busy}>
                    {t('twoFactor.enable')}
                </Button>
                {onCancel !== undefined && <Button onClick={onCancel}>{t('common.cancel')}</Button>}
            </div>
        </form>
    );
}
