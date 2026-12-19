import { useId, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { api, apiFetch, type ApiResponse } from '../../../api/client';
import { invalidate, useQuery } from '../../../api/query';
import type { Permission, Role, Settings, UserCreate, UserCreated } from '../../../api/types';
import { Button, buttonClass } from '../../../components/Button';
import { CopyField } from '../../../components/CopyField';
import { Dialog } from '../../../components/Dialog';
import { Disclosure } from '../../../components/Disclosure';
import { Checkbox, EMAIL_INPUT } from '../../../components/Field';
import { FieldRow } from '../../../components/FieldRow';
import { FormRows } from '../../../components/FormRows';
import { InlineAlert } from '../../../components/InlineAlert';
import { LanguageOption } from '../../../components/LanguageOption';
import { PermissionChecks } from '../../../components/PermissionChecks';
import { QuotaRow, quotaBytes, type QuotaValue } from '../../../components/QuotaRow';
import { RadioRow } from '../../../components/RadioRow';
import { INPUT, INPUT_INLINE } from '../../../components/styles';
import { TextRow } from '../../../components/TextRow';
import { TimezoneSelect } from '../../../components/TimezonePicker';
import { LANGUAGES } from '../../../i18n/languages';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { MAX_DISPLAY_NAME } from '../../../lib/names';
import { DEFAULT_PERMISSIONS_KEY } from '../../../lib/settingsForm';

/** The fields of the folded settings that can be wrong. */
const FOLDED = ['permissions', 'language', 'quota_bytes'];

/** The list of the users, where the dialog returns. */
const LIST = '/admin/users';

/** The permissions that the site gives to a new user, or undefined until they are read. */
function useDefaultPermissions(): Permission[] | undefined {
    const { data } = useQuery<ApiResponse<Settings>>('settings', () => apiFetch<Settings>('/settings'));
    const value = (data?.data.values as Record<string, unknown> | undefined)?.[DEFAULT_PERMISSIONS_KEY];
    return Array.isArray(value) ? (value as Permission[]) : undefined;
}

/**
 * /admin/users/new: creates a user with the address, the name, the role and
 * the password; the permissions, the language, the time zone and the
 * storage limit start with the values of the site and are folded. Values
 * that stay those of the site are not sent. A generated password is shown
 * once.
 */
export function UserCreateDialog() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const id = useId();
    const [email, setEmail] = useState('');
    const [displayName, setDisplayName] = useState('');
    const [passwordMode, setPasswordMode] = useState<'generate' | 'set'>('generate');
    const [password, setPassword] = useState('');
    const [mustChange, setMustChange] = useState(true);
    const [role, setRole] = useState<Role>('user');
    // Null while the permissions are the ones that the site gives.
    const [permissions, setPermissions] = useState<Permission[] | null>(null);
    const defaults = useDefaultPermissions();
    const [language, setLanguage] = useState('');
    const [timezone, setTimezone] = useState('');
    const [quota, setQuota] = useState<QuotaValue>({ mode: 'default' });
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    // How often a submission found errors in the folded settings, which unfolds them.
    const [unfolds, setUnfolds] = useState(0);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [created, setCreated] = useState<UserCreated | null>(null);

    const close = () => void navigate(LIST);

    const markErrors = (next: Record<string, string | undefined>) => {
        setErrors(next);
        if (FOLDED.some(f => next[f] !== undefined)) {
            setUnfolds(n => n + 1);
        }
    };

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const bytes = quotaBytes(quota);
        const local = {
            email: email.trim() === '' ? t('validation.required') : undefined,
            display_name:
                displayName.trim().length > MAX_DISPLAY_NAME
                    ? t('validation.tooLong', { limit: MAX_DISPLAY_NAME })
                    : undefined,
            password: passwordMode === 'set' && password === '' ? t('validation.required') : undefined,
            quota_bytes: bytes === undefined ? t('validation.positiveNumber') : undefined,
        };
        markErrors(local);
        if (Object.values(local).some(Boolean)) {
            return;
        }
        const body: UserCreate = { email, role, must_change_password: mustChange };
        if (displayName.trim() !== '') {
            body.display_name = displayName;
        }
        if (passwordMode === 'generate') {
            body.generate_password = true;
        } else {
            body.password = password;
        }
        if (role === 'user' && permissions !== null) {
            body.permissions = permissions;
        }
        if (language !== '') {
            body.language = language as UserCreate['language'];
        }
        if (timezone !== '') {
            body.timezone = timezone;
        }
        if (bytes !== null && bytes !== undefined) {
            body.quota_bytes = bytes;
        }
        setBusy(true);
        setError(null);
        try {
            const user = await api<UserCreated>('/users', { method: 'POST', body });
            invalidate('users');
            setCreated(user);
        } catch (err) {
            const fields = fieldErrors(t, err, { email: 'email', password: 'password', permissions: 'list' });
            if (Object.keys(fields).length > 0) {
                markErrors(fields);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    if (created !== null) {
        return (
            <Dialog
                open
                title={t('users.createdTitle')}
                onClose={close}
                footer={
                    <>
                        <Button onClick={close}>{t('common.close')}</Button>
                        <Link to={`/admin/users/${created.id}`} className={buttonClass('primary')}>
                            {t('users.openDetail')}
                        </Link>
                    </>
                }
            >
                <p>{t('users.created', { name: created.display_name, email: created.email ?? '' })}</p>
                {created.password !== undefined && (
                    <>
                        <InlineAlert tone='warning'>{t('users.passwordShownOnce')}</InlineAlert>
                        <CopyField label={t('users.initialPassword')} value={created.password} />
                    </>
                )}
            </Dialog>
        );
    }
    const changed = [
        role === 'user' && permissions !== null ? t('users.permissions') : null,
        language !== '' ? t('settings.language') : null,
        timezone !== '' ? t('settings.timezone') : null,
        quota.mode !== 'default' ? t('users.quota') : null,
    ].filter(v => v !== null);
    return (
        <Dialog
            open
            title={t('users.create')}
            onClose={close}
            onSubmit={e => void submit(e)}
            size='lg'
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('users.createSubmit')}
                    </Button>
                </>
            }
        >
            <FormRows>
                <TextRow
                    label={t('security.email')}
                    {...EMAIL_INPUT}
                    data-autofocus
                    autoComplete='email'
                    value={email}
                    onChange={e => setEmail(e.currentTarget.value)}
                    error={errors.email}
                    description={t('users.emailHelp')}
                />
                <TextRow
                    label={t('settings.displayName')}
                    optional
                    value={displayName}
                    onChange={e => setDisplayName(e.currentTarget.value)}
                    error={errors.display_name}
                    description={t('users.displayNameHelp')}
                    autoComplete='off'
                />
                <RadioRow<Role>
                    label={t('settings.role')}
                    value={role}
                    onChange={setRole}
                    options={[
                        { value: 'user', label: t('roles.user') },
                        { value: 'admin', label: t('roles.admin'), note: t('users.adminHelp') },
                    ]}
                />
                <RadioRow<'generate' | 'set'>
                    label={t('users.initialPassword')}
                    value={passwordMode}
                    onChange={setPasswordMode}
                    error={errors.password ?? null}
                    options={[
                        { value: 'generate', label: t('users.passwordGenerate') },
                        {
                            value: 'set',
                            label: t('users.passwordSet'),
                            note: t('password.rule'),
                            control: (_, errorId) => (
                                <input
                                    type='password'
                                    autoComplete='new-password'
                                    aria-label={t('users.password')}
                                    aria-invalid={errors.password !== undefined || undefined}
                                    aria-describedby={errorId}
                                    className={`${INPUT_INLINE} w-72`}
                                    value={password}
                                    onChange={e => {
                                        setPassword(e.currentTarget.value);
                                        setPasswordMode('set');
                                    }}
                                />
                            ),
                        },
                    ]}
                />
                <Checkbox
                    className='sm:pl-48'
                    label={t('users.mustChange')}
                    checked={mustChange}
                    onChange={e => setMustChange(e.currentTarget.checked)}
                />
            </FormRows>
            <Disclosure
                key={unfolds}
                defaultOpen={unfolds > 0}
                title={t('common.advanced')}
                note={changed.length === 0 ? t('users.siteDefault') : changed.join(', ')}
            >
                <FormRows>
                    {role === 'user' && (
                        <FieldRow label={t('users.permissions')}>
                            <PermissionChecks
                                value={permissions ?? defaults ?? []}
                                onChange={setPermissions}
                                disabled={permissions === null && defaults === undefined}
                            />
                            {errors.permissions && (
                                <p className='mt-1 text-sm font-medium text-danger'>{errors.permissions}</p>
                            )}
                        </FieldRow>
                    )}
                    <FieldRow label={t('settings.language')} htmlFor={`${id}-language`}>
                        <select
                            id={`${id}-language`}
                            className={INPUT}
                            value={language}
                            onChange={e => setLanguage(e.currentTarget.value)}
                        >
                            <option value=''>{t('users.siteDefault')}</option>
                            {LANGUAGES.map(l => (
                                <LanguageOption key={l.code} language={l} />
                            ))}
                        </select>
                        {errors.language && <p className='mt-1 text-sm font-medium text-danger'>{errors.language}</p>}
                    </FieldRow>
                    <FieldRow label={t('settings.timezone')} htmlFor={`${id}-timezone`}>
                        <TimezoneSelect
                            id={`${id}-timezone`}
                            value={timezone}
                            onChange={setTimezone}
                            emptyOption={t('users.siteDefault')}
                        />
                    </FieldRow>
                    <QuotaRow value={quota} onChange={setQuota} error={errors.quota_bytes} />
                </FormRows>
            </Disclosure>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
