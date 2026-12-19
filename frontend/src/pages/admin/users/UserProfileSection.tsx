import { useId, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { apiFetch } from '../../../api/client';
import { setQueryData } from '../../../api/query';
import type { AdminUserDetail, UserUpdate } from '../../../api/types';
import { Button } from '../../../components/Button';
import { EMAIL_INPUT } from '../../../components/Field';
import { FieldRow } from '../../../components/FieldRow';
import { FormRows } from '../../../components/FormRows';
import { InlineAlert } from '../../../components/InlineAlert';
import { LanguageOption } from '../../../components/LanguageOption';
import { Section } from '../../../components/PageHeader';
import { QuotaRow, quotaBytes, quotaValue, type QuotaValue } from '../../../components/QuotaRow';
import { CONTROL_HEIGHT, INPUT, TEXT_LINK } from '../../../components/styles';
import { TextRow } from '../../../components/TextRow';
import { TimezoneSelect } from '../../../components/TimezonePicker';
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
    const id = useId();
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
            <form noValidate onSubmit={e => void submit(e)} className='space-y-5'>
                <FormRows>
                    {self ? (
                        <FieldRow label={t('security.email')}>
                            <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center gap-x-4`}>
                                <span className='wrap-anywhere'>{user.email}</span>
                                <Link to='/account' className={TEXT_LINK}>
                                    {t('users.ownSettings')}
                                </Link>
                            </div>
                        </FieldRow>
                    ) : (
                        <TextRow
                            label={t('security.email')}
                            {...EMAIL_INPUT}
                            autoComplete='email'
                            value={email}
                            onChange={e => setEmail(e.currentTarget.value)}
                            error={errors.email}
                            description={t('users.emailChangeHelp')}
                        />
                    )}
                    <TextRow
                        label={t('settings.displayName')}
                        value={displayName}
                        onChange={e => setDisplayName(e.currentTarget.value)}
                        error={errors.display_name}
                        autoComplete='off'
                    />
                    <FieldRow label={t('settings.language')} htmlFor={`${id}-language`}>
                        <select
                            id={`${id}-language`}
                            className={INPUT}
                            value={language}
                            onChange={e => setLanguage(e.currentTarget.value)}
                        >
                            {LANGUAGES.map(l => (
                                <LanguageOption key={l.code} language={l} />
                            ))}
                        </select>
                    </FieldRow>
                    <FieldRow label={t('settings.timezone')} htmlFor={`${id}-timezone`}>
                        <TimezoneSelect id={`${id}-timezone`} value={timezone} onChange={setTimezone} />
                    </FieldRow>
                    <QuotaRow value={quota} onChange={setQuota} error={errors.quota_bytes} />
                </FormRows>
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {error}
                    </InlineAlert>
                )}
                <div className='flex justify-end'>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('common.save')}
                    </Button>
                </div>
            </form>
        </Section>
    );
}
