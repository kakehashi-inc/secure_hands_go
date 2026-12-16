import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../../api/client';
import type { MailTestResult } from '../../../api/types';
import { Button } from '../../../components/Button';
import { EMAIL_INPUT, TextField } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { Section } from '../../../components/PageHeader';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { useMe } from '../../../session/session';

/**
 * The test mail of the mail settings (POST /system/mail/test): the
 * recipient, the signed-in administrator unless changed, and the result
 * with the step that failed, the reply code and the reply of the mail
 * server. It sends with the saved settings, so it is unavailable while no
 * mail server is saved and says so while the form has unsaved changes.
 */
export function TestMailPanel({ configured, unsaved }: { configured: boolean; unsaved: boolean }) {
    const { t } = useTranslation();
    const me = useMe();
    const [to, setTo] = useState(me.email);
    const [result, setResult] = useState<MailTestResult | null>(null);
    const [toError, setToError] = useState<string | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const send = async (e: FormEvent) => {
        e.preventDefault();
        setResult(null);
        setError(null);
        setToError(null);
        if (to.trim() === '') {
            setToError(t('validation.required'));
            return;
        }
        setBusy(true);
        try {
            setResult(await api<MailTestResult>('/system/mail/test', { method: 'POST', body: { to } }));
        } catch (err) {
            const fields = fieldErrors(t, err, { to: 'email' });
            if (fields.to !== undefined) {
                setToError(fields.to);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <Section title={t('adminSettings.testMail.title')} description={t('adminSettings.testMail.description')}>
            {!configured ? (
                <p className='text-sm text-muted'>{t('adminSettings.testMail.notConfigured')}</p>
            ) : (
                <form noValidate onSubmit={e => void send(e)} className='space-y-4'>
                    {unsaved && <InlineAlert tone='warning'>{t('adminSettings.testMail.unsaved')}</InlineAlert>}
                    <TextField
                        label={t('adminSettings.testMail.to')}
                        {...EMAIL_INPUT}
                        autoComplete='email'
                        fieldClassName='max-w-xl'
                        value={to}
                        onChange={e => setTo(e.currentTarget.value)}
                        error={toError}
                    />
                    <Button type='submit' icon='send' busy={busy}>
                        {t('adminSettings.testMail.send')}
                    </Button>
                    {result?.ok === true && (
                        <InlineAlert tone='success' live>
                            {t('adminSettings.testMail.sent')}
                        </InlineAlert>
                    )}
                    {result?.ok === false && (
                        <InlineAlert tone='danger' live>
                            <p>
                                {t('adminSettings.testMail.failed', {
                                    step: result.failed_step
                                        ? t(`adminSettings.testMail.steps.${result.failed_step}`)
                                        : '-',
                                })}
                            </p>
                            {result.smtp_code !== undefined && (
                                <p>{t('adminSettings.testMail.code', { code: result.smtp_code })}</p>
                            )}
                            {result.message !== undefined && result.message !== '' && (
                                <p dir='auto' className='mt-1 font-mono text-xs break-words'>
                                    {result.message}
                                </p>
                            )}
                        </InlineAlert>
                    )}
                    {error !== null && (
                        <InlineAlert tone='danger' live>
                            {error}
                        </InlineAlert>
                    )}
                </form>
            )}
        </Section>
    );
}
