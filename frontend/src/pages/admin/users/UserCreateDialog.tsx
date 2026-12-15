import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { api } from '../../../api/client';
import { invalidate } from '../../../api/query';
import type { Permission, Role, UserCreate, UserCreated } from '../../../api/types';
import { Button, buttonClass } from '../../../components/Button';
import { CopyField } from '../../../components/CopyField';
import { Dialog } from '../../../components/Dialog';
import { Checkbox, EMAIL_INPUT, RadioGroup, SelectField, TextField } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { PermissionChecks } from '../../../components/PermissionChecks';
import { QuotaField, quotaBytes, type QuotaValue } from '../../../components/QuotaField';
import { TimezonePicker } from '../../../components/TimezonePicker';
import { LANGUAGES } from '../../../i18n/languages';
import { errorMessage, fieldErrors } from '../../../lib/errors';
import { MAX_DISPLAY_NAME } from '../../../lib/names';

/** The list of the users, where the dialog returns. */
const LIST = '/admin/users';

/**
 * /admin/users/new: creates a user with the password, the role, the
 * permissions, the language, the time zone and the storage limit in one
 * request. Values left at "site default" are not sent. A generated password
 * is shown once.
 */
export function UserCreateDialog() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [email, setEmail] = useState('');
    const [displayName, setDisplayName] = useState('');
    const [passwordMode, setPasswordMode] = useState<'generate' | 'set'>('generate');
    const [password, setPassword] = useState('');
    const [mustChange, setMustChange] = useState(true);
    const [role, setRole] = useState<Role>('user');
    const [permissionMode, setPermissionMode] = useState<'default' | 'custom'>('default');
    const [permissions, setPermissions] = useState<Permission[]>([]);
    const [language, setLanguage] = useState('');
    const [timezone, setTimezone] = useState('');
    const [quota, setQuota] = useState<QuotaValue>({ mode: 'default' });
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [created, setCreated] = useState<UserCreated | null>(null);

    const close = () => void navigate(LIST);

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
        setErrors(local);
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
        if (role === 'user' && permissionMode === 'custom') {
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
                setErrors(fields);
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
                <p className='text-sm'>
                    {t('users.created', { name: created.display_name, email: created.email ?? '' })}
                </p>
                {created.password !== undefined && (
                    <>
                        <InlineAlert tone='warning'>{t('users.passwordShownOnce')}</InlineAlert>
                        <CopyField label={t('users.initialPassword')} value={created.password} />
                    </>
                )}
            </Dialog>
        );
    }
    return (
        <Dialog
            open
            title={t('users.create')}
            onClose={close}
            onSubmit={e => void submit(e)}
            wide
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('users.createSubmit')}
                    </Button>
                </>
            }
        >
            <TextField
                label={t('settings.loginId')}
                {...EMAIL_INPUT}
                autoComplete='email'
                value={email}
                onChange={e => setEmail(e.currentTarget.value)}
                error={errors.email}
                description={t('users.emailHelp')}
            />
            <TextField
                label={t('settings.displayName')}
                value={displayName}
                onChange={e => setDisplayName(e.currentTarget.value)}
                error={errors.display_name}
                description={t('users.displayNameHelp')}
                autoComplete='off'
            />
            <RadioGroup<'generate' | 'set'>
                legend={t('users.initialPassword')}
                name='password-mode'
                inline
                value={passwordMode}
                onChange={setPasswordMode}
                options={[
                    { value: 'generate', label: t('users.passwordGenerate') },
                    { value: 'set', label: t('users.passwordSet') },
                ]}
            />
            {passwordMode === 'set' && (
                <TextField
                    label={t('users.password')}
                    type='password'
                    autoComplete='new-password'
                    value={password}
                    onChange={e => setPassword(e.currentTarget.value)}
                    error={errors.password}
                    description={t('password.rule')}
                />
            )}
            <Checkbox
                label={t('users.mustChange')}
                checked={mustChange}
                onChange={e => setMustChange(e.currentTarget.checked)}
            />
            <RadioGroup<Role>
                legend={t('settings.role')}
                name='role'
                inline
                value={role}
                onChange={setRole}
                options={[
                    { value: 'user', label: t('roles.user') },
                    { value: 'admin', label: t('roles.admin'), description: t('users.adminHelp') },
                ]}
            />
            {role === 'user' && (
                <>
                    <RadioGroup<'default' | 'custom'>
                        legend={t('users.permissions')}
                        name='permission-mode'
                        inline
                        value={permissionMode}
                        onChange={setPermissionMode}
                        options={[
                            { value: 'default', label: t('users.permissionsDefault') },
                            { value: 'custom', label: t('users.permissionsCustom') },
                        ]}
                    />
                    {permissionMode === 'custom' && (
                        <PermissionChecks
                            legend={t('users.permissionsChoose')}
                            value={permissions}
                            onChange={setPermissions}
                        />
                    )}
                    {errors.permissions && <p className='text-xs font-medium text-danger'>{errors.permissions}</p>}
                </>
            )}
            <SelectField
                label={t('settings.language')}
                value={language}
                onChange={e => setLanguage(e.currentTarget.value)}
                error={errors.language}
            >
                <option value=''>{t('users.siteDefault')}</option>
                {LANGUAGES.map(l => (
                    <option key={l.code} value={l.code} lang={l.code}>
                        {l.name}
                    </option>
                ))}
            </SelectField>
            <TimezonePicker
                label={t('settings.timezone')}
                value={timezone}
                onChange={setTimezone}
                emptyOption={t('users.siteDefault')}
            />
            <QuotaField name='quota' value={quota} onChange={setQuota} error={errors.quota_bytes} />
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
