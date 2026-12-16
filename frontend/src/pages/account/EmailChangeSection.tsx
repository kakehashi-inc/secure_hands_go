import { useState, type FormEvent } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import { invalidate } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { EmailChangePending, Me } from '../../api/types';
import { Button } from '../../components/Button';
import { EMAIL_INPUT, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { Section } from '../../components/PageHeader';
import { DetailTime } from '../../components/TimeText';
import { useToast } from '../../components/Toast';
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

/** The form of a new address; onSent runs after the code was sent to it. */
function RequestForm({ onSent, onCancel }: { onSent: () => void; onCancel: () => void }) {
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
            onSent();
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
        <form noValidate onSubmit={e => void submit(e)} className='max-w-md space-y-4'>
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

/** The confirmation of a pending change by the code that was sent to the new address, with its resend and cancel. */
function VerifyForm({ pendingEmail, expiresAt }: { pendingEmail: string; expiresAt: string }) {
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
        });
    };

    return (
        <div className='max-w-md space-y-4'>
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
 * The email address (the login ID) and its change. With mail, a new address
 * gets a confirmation code and the change takes effect when the code is
 * entered; without mail, the section says whom to ask. A pending change
 * offers its code, resend and cancel.
 */
export function EmailChangeSection() {
    const { t } = useTranslation();
    const me = useMe();
    const { data: config } = useSystemConfig();
    const [editing, setEditing] = useState(false);
    const pending = me.pending_email !== null && me.pending_email_expires_at !== null;
    return (
        <Section
            title={t('security.email')}
            actions={
                config?.mail_available && !pending && !editing ? (
                    <Button size='sm' icon='edit' onClick={() => setEditing(true)}>
                        {t('security.changeEmail')}
                    </Button>
                ) : undefined
            }
        >
            <p className='text-sm break-all'>{me.email}</p>
            {config !== undefined && !config.mail_available && !pending && (
                <InlineAlert>{isAdmin(me) ? t('security.emailChangeAdmin') : t('security.emailChangeAsk')}</InlineAlert>
            )}
            {pending && (
                <VerifyForm
                    key={`${me.pending_email}|${me.pending_email_expires_at}`}
                    pendingEmail={me.pending_email ?? ''}
                    expiresAt={me.pending_email_expires_at ?? ''}
                />
            )}
            {config?.mail_available && !pending && editing && (
                <RequestForm onSent={() => setEditing(false)} onCancel={() => setEditing(false)} />
            )}
        </Section>
    );
}
