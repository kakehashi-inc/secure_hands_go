import { useState, type FormEvent } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import { invalidate } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { EmailChangePending, Me } from '../../api/types';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { EMAIL_INPUT, TextField } from '../../components/Field';
import { FieldRow } from '../../components/FieldRow';
import { InlineAlert } from '../../components/InlineAlert';
import { DetailTime } from '../../components/TimeText';
import { useToast } from '../../components/Toast';
import { CONTROL_HEIGHT } from '../../components/styles';
import { errorMessage, fieldErrors } from '../../lib/errors';
import { isAdmin, useMe } from '../../session/session';
import { emailCodeDigits } from './emailCode';

/** Returns the message of an error of a request of a new address, by field ('email' or '' for the form). */
function requestProblem(t: TFunction, err: unknown): { field: string; text: string } {
    if (isApiError(err, 'validation_failed')) {
        const rule = err.params.errors?.find(e => e.field === 'email')?.rule;
        if (rule === 'not_allowed') {
            return { field: 'email', text: t('security.emailSame') };
        }
        const fields = fieldErrors(t, err, { email: 'email' });
        return { field: 'email', text: fields.email ?? t('errors.validation') };
    }
    if (isApiError(err, 'email_taken')) {
        return { field: 'email', text: t('errors.emailTaken') };
    }
    return { field: '', text: errorMessage(t, err) };
}

/** The form of a new address, which a code is sent to. */
function RequestForm({ onCancel }: { onCancel: () => void }) {
    const { t } = useTranslation();
    const [email, setEmail] = useState('');
    const [fieldError, setFieldError] = useState<string | undefined>();
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        if (email.trim() === '') {
            setFieldError(t('validation.required'));
            return;
        }
        setFieldError(undefined);
        setError(null);
        setBusy(true);
        try {
            await api<EmailChangePending>('/me/email-change', { method: 'POST', body: { email: email.trim() } });
            invalidate('me');
        } catch (err) {
            const problem = requestProblem(t, err);
            if (problem.field === 'email') {
                setFieldError(problem.text);
            } else {
                setError(problem.text);
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <form noValidate onSubmit={e => void submit(e)} className='space-y-4'>
            <TextField
                label={t('security.newEmail')}
                {...EMAIL_INPUT}
                autoComplete='email'
                value={email}
                onChange={e => setEmail(e.currentTarget.value)}
                error={fieldError}
                description={t('security.newEmailHelp')}
            />
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
            <div className='flex flex-wrap gap-2'>
                <Button type='submit' variant='primary' busy={busy}>
                    {t('security.sendCode')}
                </Button>
                <Button onClick={onCancel} disabled={busy}>
                    {t('common.cancel')}
                </Button>
            </div>
        </form>
    );
}

/**
 * The confirmation of a pending change by the code that was sent to the new
 * address, with its resend and cancel. onDone runs once nothing is pending.
 */
function VerifyForm({
    pendingEmail,
    expiresAt,
    onDone,
}: {
    pendingEmail: string;
    expiresAt: string;
    onDone: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const [code, setCode] = useState('');
    const [fieldError, setFieldError] = useState<string | undefined>();
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState<'verify' | 'resend' | 'cancel' | null>(null);

    const run = async (kind: 'verify' | 'resend' | 'cancel', op: () => Promise<void>) => {
        setError(null);
        setFieldError(undefined);
        setBusy(kind);
        try {
            await op();
        } catch (err) {
            if (isApiError(err, 'verification_failed') || isApiError(err, 'validation_failed')) {
                setFieldError(isApiError(err, 'verification_failed') ? errorMessage(t, err) : t('security.codeFormat'));
            } else {
                if (isApiError(err, 'state_conflict')) {
                    invalidate('me');
                }
                setError(kind === 'resend' ? requestProblem(t, err).text : errorMessage(t, err));
            }
        } finally {
            setBusy(null);
        }
    };

    const verify = (e: FormEvent) => {
        e.preventDefault();
        const digits = emailCodeDigits(code);
        if (digits === null) {
            setFieldError(t('security.codeFormat'));
            return;
        }
        void run('verify', async () => {
            await api<Me>('/me/email-change/verify', { method: 'POST', body: { code: digits } });
            invalidate('me');
            toast.success(t('security.emailChanged'));
            onDone();
        });
    };

    return (
        <div className='space-y-4'>
            <InlineAlert>
                {t('security.codeSent', { email: pendingEmail })}{' '}
                <span className='text-muted'>
                    {t('security.codeExpires')} <DetailTime value={expiresAt} timeZone={me.timezone} />
                </span>
            </InlineAlert>
            <form noValidate onSubmit={verify} className='space-y-4'>
                <TextField
                    label={t('security.code')}
                    inputMode='numeric'
                    autoComplete='one-time-code'
                    maxLength={32}
                    value={code}
                    onChange={e => setCode(e.currentTarget.value)}
                    error={fieldError}
                />
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {error}
                    </InlineAlert>
                )}
                <div className='flex flex-wrap gap-2'>
                    <Button type='submit' variant='primary' busy={busy === 'verify'} disabled={busy !== null}>
                        {t('security.verify')}
                    </Button>
                    <Button
                        busy={busy === 'resend'}
                        disabled={busy !== null}
                        onClick={() =>
                            void run('resend', async () => {
                                await api<EmailChangePending>('/me/email-change', {
                                    method: 'POST',
                                    body: { email: pendingEmail },
                                });
                                invalidate('me');
                                setCode('');
                                toast.success(t('security.codeResent'));
                            })
                        }
                    >
                        {t('security.resendCode')}
                    </Button>
                    <Button
                        variant='ghost'
                        busy={busy === 'cancel'}
                        disabled={busy !== null}
                        onClick={() =>
                            void run('cancel', async () => {
                                await api('/me/email-change', { method: 'DELETE' });
                                invalidate('me');
                                onDone();
                            })
                        }
                    >
                        {t('security.cancelChange')}
                    </Button>
                </div>
            </form>
        </div>
    );
}

/**
 * The email address of the signed-in user, which is the login ID, with its
 * change in a dialog. A new address gets a confirmation code, and the
 * change takes effect when the code is entered; until then the row says
 * where the code went. Without mail the row says whom to ask.
 */
export function EmailRow() {
    const { t } = useTranslation();
    const me = useMe();
    const { data: config } = useSystemConfig();
    const [open, setOpen] = useState(false);
    const pending =
        me.pending_email !== null && me.pending_email_expires_at !== null
            ? { email: me.pending_email, expiresAt: me.pending_email_expires_at }
            : null;
    const available = pending !== null || config?.mail_available === true;
    return (
        <FieldRow label={t('security.email')}>
            <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center justify-between gap-x-4 gap-y-1`}>
                <span className='min-w-0 wrap-anywhere'>{me.email}</span>
                {available && (
                    <Button size='sm' onClick={() => setOpen(true)}>
                        {t('security.change')}
                    </Button>
                )}
            </div>
            {pending !== null && (
                <p className='text-sm text-muted'>{t('security.codeSent', { email: pending.email })}</p>
            )}
            {config !== undefined && !available && (
                <p className='text-sm text-muted'>
                    {isAdmin(me) ? t('security.emailChangeAdmin') : t('security.emailChangeAsk')}
                </p>
            )}
            <Dialog open={open && available} title={t('security.changeEmail')} onClose={() => setOpen(false)}>
                {pending !== null ? (
                    <VerifyForm
                        key={`${pending.email}|${pending.expiresAt}`}
                        pendingEmail={pending.email}
                        expiresAt={pending.expiresAt}
                        onDone={() => setOpen(false)}
                    />
                ) : (
                    <RequestForm onCancel={() => setOpen(false)} />
                )}
            </Dialog>
        </FieldRow>
    );
}
