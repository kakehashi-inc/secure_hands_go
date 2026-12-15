import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api } from '../../api/client';
import { setQueryData, useQuery } from '../../api/query';
import type { Me, MeUpdate, MyGroupList, Permission, Theme } from '../../api/types';
import { Badge } from '../../components/Badge';
import { RadioGroup, SelectField, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { Section } from '../../components/PageHeader';
import { TEXT_LINK } from '../../components/styles';
import { TimezonePicker } from '../../components/TimezonePicker';
import { UserLabel } from '../../components/UserLabel';
import { useDebouncedSave } from '../../hooks/useDebouncedSave';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatBytes } from '../../i18n/format';
import { LANGUAGES } from '../../i18n/languages';
import { errorMessage, fieldErrors } from '../../lib/errors';
import { MAX_DISPLAY_NAME, validDisplayName } from '../../lib/names';
import { applyTheme, isAdmin, useMe } from '../../session/session';

type SaveState = { kind: 'idle' } | { kind: 'saved' } | { kind: 'error'; message: string };

/** Saves changes of the signed-in user (PATCH /me) and reports the result. */
function useMeSaver() {
    const { t } = useTranslation();
    const [state, setState] = useState<SaveState>({ kind: 'idle' });
    const save = async (patch: MeUpdate): Promise<boolean> => {
        try {
            setQueryData('me', await api<Me>('/me', { method: 'PATCH', body: patch }));
            setState({ kind: 'saved' });
            return true;
        } catch (e) {
            const fields = fieldErrors(t, e);
            const first = Object.values(fields)[0];
            setState({ kind: 'error', message: first ?? errorMessage(t, e) });
            return false;
        }
    };
    return { state, save };
}

/** The permissions of me with where each one comes from. */
function PermissionList({ me }: { me: Me }) {
    const { t } = useTranslation();
    if (isAdmin(me)) {
        return <p className='text-sm'>{t('preferences.adminHasAll')}</p>;
    }
    if (me.effective_permissions.length === 0) {
        return <p className='text-sm text-muted'>{t('preferences.noPermissions')}</p>;
    }
    const groupName = new Map(me.groups.map(g => [g.id, g.name]));
    const sources = (p: Permission): string[] => {
        const list = me.permissions.includes(p) ? [t('preferences.direct')] : [];
        for (const gp of me.group_permissions) {
            if (gp.permissions.includes(p)) {
                list.push(groupName.get(gp.group_id) ?? `#${gp.group_id}`);
            }
        }
        return list;
    };
    return (
        <ul className='space-y-2'>
            {me.effective_permissions.map(p => (
                <li key={p} className='text-sm'>
                    <span className='font-medium'>{t(`permissions.${p}`)}</span>
                    <span className='block text-xs text-muted'>
                        {t('preferences.grantedBy', { sources: sources(p).join(', ') })}
                    </span>
                </li>
            ))}
        </ul>
    );
}

/** The groups of the signed-in user, read only. */
function MyGroups() {
    const { t } = useTranslation();
    const { data, error, refetch } = useQuery<MyGroupList>('me/groups', () => api<MyGroupList>('/me/groups'));
    if (error !== undefined && data === undefined) {
        return <LoadError error={error} retry={refetch} />;
    }
    if (data === undefined) {
        return <Skeleton />;
    }
    if (data.items.length === 0) {
        return <p className='text-sm text-muted'>{t('preferences.noGroups')}</p>;
    }
    return (
        <ul className='space-y-4'>
            {data.items.map(g => (
                <li key={g.id} className='rounded-md border border-line p-4'>
                    <p className='font-medium break-words'>{g.name}</p>
                    {g.description !== '' && (
                        <p className='mt-1 text-sm whitespace-pre-line text-muted'>{g.description}</p>
                    )}
                    <div className='mt-2 flex flex-wrap gap-1.5'>
                        {g.permissions.length === 0 ? (
                            <span className='text-xs text-muted'>{t('preferences.groupNoPermissions')}</span>
                        ) : (
                            g.permissions.map(p => (
                                <Badge key={p} tone='accent'>
                                    {t(`permissions.${p}`)}
                                </Badge>
                            ))
                        )}
                    </div>
                    <p className='mt-2 text-xs text-muted'>{t('preferences.members')}</p>
                    <ul className='mt-1 flex flex-wrap gap-x-3 gap-y-1 text-sm'>
                        {g.members.map(m => (
                            <li key={m.id}>
                                <UserLabel user={{ id: m.id, display_name: m.display_name, deleted: m.deleted }} />
                            </li>
                        ))}
                    </ul>
                </li>
            ))}
        </ul>
    );
}

/** /account/preferences: the display name, language, time zone and theme, the permissions, the storage and the groups. */
export function PreferencesPage() {
    const { t, i18n } = useTranslation();
    useDocumentTitle(t('page.preferences'));
    const me = useMe();
    const { state, save } = useMeSaver();
    const [name, setName] = useDebouncedSave(me.display_name, v => save({ display_name: v }), validDisplayName);
    const [zone, setZone] = useDebouncedSave(me.timezone, v => save({ timezone: v }));
    const nameError = validDisplayName(name) ? null : t('validation.displayName', { limit: MAX_DISPLAY_NAME });

    // The language and the theme being saved, shown as chosen until the
    // saved user replaces them.
    const [pendingLanguage, setPendingLanguage] = useState<Me['language'] | null>(null);
    const [pendingTheme, setPendingTheme] = useState<Theme | null>(null);

    const chooseLanguage = async (language: Me['language']) => {
        setPendingLanguage(language);
        await save({ language });
        setPendingLanguage(null);
    };

    const chooseTheme = async (theme: Theme) => {
        setPendingTheme(theme);
        applyTheme(theme);
        if (!(await save({ theme }))) {
            applyTheme(me.theme);
        }
        setPendingTheme(null);
    };

    return (
        <div className='space-y-6'>
            <p role='status' className='-mt-2 min-h-5 text-sm text-success'>
                {state.kind === 'saved' ? t('preferences.saved') : ''}
            </p>
            {state.kind === 'error' && (
                <InlineAlert tone='danger' live>
                    {state.message}
                </InlineAlert>
            )}
            <Section title={t('preferences.profile')} description={t('preferences.autoSave')}>
                <TextField
                    label={t('settings.displayName')}
                    value={name}
                    maxLength={MAX_DISPLAY_NAME * 2}
                    autoComplete='name'
                    onChange={e => setName(e.currentTarget.value)}
                    error={nameError}
                />
                <div className='text-sm'>
                    <p className='font-medium'>{t('settings.loginId')}</p>
                    <p className='mt-1 break-all'>{me.email}</p>
                    <Link to='/account/security' className={`${TEXT_LINK} mt-1 inline-block text-xs`}>
                        {t('preferences.emailOnSecurity')}
                    </Link>
                </div>
            </Section>
            <Section title={t('preferences.display')}>
                <SelectField
                    label={t('settings.language')}
                    value={pendingLanguage ?? me.language}
                    onChange={e => void chooseLanguage(e.currentTarget.value as Me['language'])}
                >
                    {LANGUAGES.map(l => (
                        <option key={l.code} value={l.code} lang={l.code}>
                            {l.name}
                        </option>
                    ))}
                </SelectField>
                <TimezonePicker label={t('settings.timezone')} value={zone} onChange={setZone} />
                <RadioGroup<Theme>
                    legend={t('settings.theme')}
                    name='theme'
                    inline
                    value={pendingTheme ?? me.theme}
                    onChange={v => void chooseTheme(v)}
                    options={(['auto', 'light', 'dark'] as const).map(v => ({
                        value: v,
                        label: t(`settings.themes.${v}`),
                    }))}
                />
            </Section>
            <Section title={t('preferences.access')}>
                <dl className='grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[auto_minmax(0,1fr)]'>
                    <dt className='text-muted'>{t('settings.role')}</dt>
                    <dd>{t(`roles.${me.role}`)}</dd>
                    <dt className='text-muted'>{t('preferences.storage')}</dt>
                    <dd>
                        {me.quota.limit_bytes === null
                            ? t('preferences.storageUnlimited', {
                                  used: formatBytes(me.quota.used_bytes, i18n.language),
                              })
                            : t('preferences.storageUsed', {
                                  used: formatBytes(me.quota.used_bytes, i18n.language),
                                  limit: formatBytes(me.quota.limit_bytes, i18n.language),
                              })}
                    </dd>
                </dl>
                <div>
                    <p className='mb-2 text-sm font-medium'>{t('preferences.permissions')}</p>
                    <PermissionList me={me} />
                </div>
            </Section>
            <Section title={t('preferences.groups')} description={t('preferences.groupsDescription')}>
                <MyGroups />
            </Section>
        </div>
    );
}
