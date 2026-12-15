import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { apiFetch } from '../../../api/client';
import { setQueryData } from '../../../api/query';
import type { AdminUserDetail, UserUpdate } from '../../../api/types';
import { Button } from '../../../components/Button';
import { EMAIL_INPUT, SelectField, TextField } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { Section } from '../../../components/PageHeader';
import { QuotaField, quotaBytes, quotaValue, type QuotaValue } from '../../../components/QuotaField';
import { TEXT_LINK } from '../../../components/styles';
import { TimezonePicker } from '../../../components/TimezonePicker';
import { useToast } from '../../../components/Toast';
import { LANGUAGES } from '../../../i18n/languages';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { MAX_DISPLAY_NAME, validDisplayName } from '../../../lib/names';

/** The query key of the user with id. */
export function userKey(id: number): string {
    return `users/${id}`;
}

/**
 * The profile of a user: the email address (read only for the signed-in
 * administrator, who changes it in the personal settings), the display
 * name, the language, the time zone and the storage limit.
 */
export function UserProfileSection({
    user,
    etag,
    self,
}: {
    user: AdminUserDetail;
    etag: string | null;
    self: boolean;
}) {
    const { t } = useTranslation();
    const toast = useToast();
    const [email, setEmail] = useState(user.email ?? '');
    const [displayName, setDisplayName] = useState(user.display_name);
    const [language, setLanguage] = useState<string>(user.language);
    const [timezone, setTimezone] = useState(user.timezone);
    const [quota, setQuota] = useState<QuotaValue>(quotaValue(user.quota_bytes));
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const bytes = quotaBytes(quota);
        const local = {
            email: !self && email.trim() === '' ? t('validation.required') : undefined,
            display_name: validDisplayName(displayName)
                ? undefined
                : t('validation.displayName', { limit: MAX_DISPLAY_NAME }),
            quota_bytes: bytes === undefined ? t('validation.positiveNumber') : undefined,
        };
        setErrors(local);
        if (Object.values(local).some(Boolean) || bytes === undefined) {
            return;
        }
        const patch: UserUpdate = {};
        if (!self && email !== (user.email ?? '')) {
            patch.email = email;
        }
        if (displayName !== user.display_name) {
            patch.display_name = displayName;
        }
        if (language !== user.language) {
            patch.language = language as UserUpdate['language'];
        }
        if (timezone !== user.timezone) {
            patch.timezone = timezone;
        }
        if (bytes !== user.quota_bytes) {
            patch.quota_bytes = bytes;
        }
        if (Object.keys(patch).length === 0) {
            toast.success(t('common.noChanges'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const res = await apiFetch<AdminUserDetail>(`/users/${user.id}`, {
                method: 'PATCH',
                body: patch,
                ifMatch: etag,
            });
            setQueryData(userKey(user.id), res);
            toast.success(t('common.saved'));
        } catch (err) {
            const fields = fieldErrors(t, err, { email: 'email' });
            if (Object.keys(fields).length > 0) {
                setErrors(fields);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <Section title={t('users.profile')}>
            <form noValidate onSubmit={e => void submit(e)} className='space-y-4'>
                {self ? (
                    <div className='text-sm'>
                        <p className='font-medium'>{t('settings.loginId')}</p>
                        <p className='mt-1 break-all'>{user.email}</p>
                        <Link to='/account/security' className={`${TEXT_LINK} mt-1 inline-block text-xs`}>
                            {t('users.selfEmail')}
                        </Link>
                    </div>
                ) : (
                    <TextField
                        label={t('settings.loginId')}
                        {...EMAIL_INPUT}
                        autoComplete='email'
                        value={email}
                        onChange={e => setEmail(e.currentTarget.value)}
                        error={errors.email}
                        description={t('users.emailChangeHelp')}
                    />
                )}
                <TextField
                    label={t('settings.displayName')}
                    value={displayName}
                    onChange={e => setDisplayName(e.currentTarget.value)}
                    error={errors.display_name}
                    autoComplete='off'
                />
                <SelectField
                    label={t('settings.language')}
                    value={language}
                    onChange={e => setLanguage(e.currentTarget.value)}
                >
                    {LANGUAGES.map(l => (
                        <option key={l.code} value={l.code} lang={l.code}>
                            {l.name}
                        </option>
                    ))}
                </SelectField>
                <TimezonePicker label={t('settings.timezone')} value={timezone} onChange={setTimezone} />
                <QuotaField name={`quota-${user.id}`} value={quota} onChange={setQuota} error={errors.quota_bytes} />
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {error}
                    </InlineAlert>
                )}
                <Button type='submit' variant='primary' busy={busy}>
                    {t('common.save')}
                </Button>
            </form>
        </Section>
    );
}
