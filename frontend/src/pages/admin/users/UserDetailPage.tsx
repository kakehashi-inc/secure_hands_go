import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, NavLink, useNavigate, useParams } from 'react-router';
import { api, apiFetch, isApiError, type ApiResponse } from '../../../api/client';
import { invalidate, useQuery } from '../../../api/query';
import type { AdminUserDetail } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { LoadError, Skeleton } from '../../../components/Loading';
import { useE2ELossConfirm } from '../../../components/E2ELossConfirm';
import { Info, InfoList } from '../../../components/InfoList';
import { PageHeader, Section } from '../../../components/PageHeader';
import { TAB_LIST, TEXT_LINK, tabClass } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { UserLabel } from '../../../components/UserLabel';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { formatBytes, formatListDateTime, formatNumber } from '../../../i18n/format';
import { useMe } from '../../../session/session';
import { NotFoundPage } from '../../notfound/NotFoundPage';
import { DeleteOwnerDialog } from '../DeleteOwnerDialog';
import { UserAccessSection } from './UserAccessSection';
import { UserGroupsSection } from './UserGroupsSection';
import { UserLoginSections } from './UserLoginSections';
import { UserProfileSection, userKey } from './UserProfileSection';

/** The facts of a user that the page does not edit. */
function UserFacts({ user }: { user: AdminUserDetail }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const rows: [string, string][] = [
        [t('users.createdAt'), formatListDateTime(user.created_at, me.timezone)],
        [
            t('users.lastLogin'),
            user.last_login_at === null
                ? t('users.neverLoggedIn')
                : formatListDateTime(user.last_login_at, me.timezone),
        ],
        [t('users.totp'), user.totp_enabled ? t('users.totpOn') : t('users.totpOff')],
        [t('users.files'), formatNumber(user.file_count, i18n.language)],
        [
            t('preferences.storage'),
            user.quota.limit_bytes === null
                ? t('preferences.storageUnlimited', { used: formatBytes(user.quota.used_bytes, i18n.language) })
                : t('preferences.storageUsed', {
                      used: formatBytes(user.quota.used_bytes, i18n.language),
                      limit: formatBytes(user.quota.limit_bytes, i18n.language),
                  }),
        ],
    ];
    if (user.deleted_at !== null) {
        rows.unshift([t('users.deletedAt'), formatListDateTime(user.deleted_at, me.timezone)]);
    }
    return (
        <InfoList>
            {rows.map(([k, v]) => (
                <Info key={k} label={k}>
                    {v}
                </Info>
            ))}
        </InfoList>
    );
}

/** The parts of the page of a user, by the last part of their address. */
const TABS = ['', 'access', 'login'] as const;

type Tab = (typeof TABS)[number];

/**
 * /admin/users/:userId/:tab: one user in three tabs: the profile with the
 * deletion, the role with the permissions and the groups (access), and the
 * password with the sessions and the API keys (login).
 */
export function UserDetailPage() {
    const { userId, tab = '' } = useParams();
    const id = /^[1-9][0-9]*$/.test(userId ?? '') ? Number(userId) : null;
    const { data, error, refetch } = useQuery<ApiResponse<AdminUserDetail>>(id === null ? null : userKey(id), () =>
        apiFetch<AdminUserDetail>(`/users/${id}`)
    );
    if (id === null || !TABS.includes(tab as Tab) || isApiError(error, 'not_found')) {
        return <NotFoundPage />;
    }
    if (data === undefined) {
        return error !== undefined ? <LoadError error={error} retry={refetch} /> : <Skeleton />;
    }
    return <UserDetail user={data.data} etag={data.etag} tab={tab as Tab} />;
}

function UserDetail({ user, etag, tab }: { user: AdminUserDetail; etag: string | null; tab: Tab }) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const navigate = useNavigate();
    const [deleting, setDeleting] = useState(false);
    const [anonymizing, setAnonymizing] = useState(false);
    useDocumentTitle(user.display_name);
    const self = user.id === me.id;
    const deleted = user.deleted_at !== null;
    const formKey = `${etag ?? ''}|${user.role}|${user.permissions.join()}`;
    const tabs: Record<Tab, string> = {
        '': t('users.tabs.basic'),
        access: t('users.tabs.access'),
        login: t('users.tabs.login'),
    };
    const summary = (
        <Section title={t('users.summary')}>
            <UserFacts user={user} />
        </Section>
    );
    return (
        <>
            <p className='mb-2 text-sm'>
                <Link to='/admin/users' className={TEXT_LINK}>
                    {t('users.backToList')}
                </Link>
            </p>
            <PageHeader
                title={
                    <UserLabel
                        user={{ id: user.id, display_name: user.display_name, deleted, anonymized: user.anonymized }}
                    />
                }
                description={
                    <span className='flex flex-wrap items-center gap-x-3 gap-y-1'>
                        {user.email !== null && <span className='wrap-anywhere'>{user.email}</span>}
                        <Badge>{t(`roles.${user.role}`)}</Badge>
                        {self && <Badge tone='info'>{t('users.you')}</Badge>}
                        {user.must_change_password && !deleted && (
                            <Badge tone='warning'>{t('users.states.passwordChange')}</Badge>
                        )}
                        {deleted && <Badge>{t('users.states.deleted')}</Badge>}
                    </span>
                }
            />
            {deleted ? (
                <div className='space-y-6'>
                    <p className='text-muted'>{t('users.deletedReadOnly')}</p>
                    {summary}
                    {!user.anonymized && (
                        <Section
                            title={t('users.anonymizeTitle')}
                            description={t('users.anonymizeHelp')}
                            actions={
                                <Button variant='danger' onClick={() => setAnonymizing(true)}>
                                    {t('users.anonymize')}
                                </Button>
                            }
                            danger
                        />
                    )}
                </div>
            ) : (
                <>
                    <nav aria-label={t('users.tabsLabel')} className='mb-6'>
                        <ul className={TAB_LIST}>
                            {TABS.map(v => (
                                <li key={v} className='flex'>
                                    <NavLink
                                        to={`/admin/users/${user.id}${v === '' ? '' : `/${v}`}`}
                                        end
                                        className={({ isActive }) => tabClass(isActive)}
                                    >
                                        {tabs[v]}
                                    </NavLink>
                                </li>
                            ))}
                        </ul>
                    </nav>
                    {tab === '' && (
                        <div className='grid items-start gap-6 xl:grid-cols-3'>
                            <div className='min-w-0 xl:col-span-2'>
                                <UserProfileSection key={formKey} user={user} etag={etag} self={self} />
                            </div>
                            {summary}
                            {!self && (
                                <div className='xl:col-span-3'>
                                    <Section
                                        title={t('users.delete')}
                                        description={t('users.deleteHelp')}
                                        actions={
                                            <Button variant='danger' onClick={() => setDeleting(true)}>
                                                {t('common.delete')}
                                            </Button>
                                        }
                                        danger
                                    />
                                </div>
                            )}
                        </div>
                    )}
                    {tab === 'access' && (
                        <div className='space-y-6'>
                            <UserAccessSection key={formKey} user={user} etag={etag} self={self} />
                            <UserGroupsSection user={user} />
                        </div>
                    )}
                    {tab === 'login' && <UserLoginSections user={user} self={self} />}
                </>
            )}
            <DeleteOwnerDialog
                open={deleting}
                title={t('users.deleteTitle', { name: user.display_name })}
                confirmText={user.email ?? ''}
                confirmLabel={t('users.delete')}
                handlingParam='files'
                onClose={() => setDeleting(false)}
                onDelete={async query => {
                    const done = await loss.run(accept =>
                        api(`/users/${user.id}`, {
                            method: 'DELETE',
                            query: { ...query, accept_e2e_loss: accept || undefined },
                            ifMatch: etag,
                        })
                    );
                    if (!done) {
                        return;
                    }
                    invalidate('users');
                    toast.success(t('users.deletedToast', { name: user.display_name }));
                    void navigate('/admin/users');
                }}
            >
                {t('users.deleteWarning')}
            </DeleteOwnerDialog>
            <ConfirmDialog
                open={anonymizing}
                title={t('users.anonymizeTitle')}
                confirmLabel={t('users.anonymize')}
                danger
                onClose={() => setAnonymizing(false)}
                onConfirm={async () => {
                    await api(`/users/${user.id}/anonymize`, { method: 'POST' });
                    invalidate('users');
                    toast.success(t('users.anonymizedToast'));
                }}
            >
                {t('users.anonymizeConfirm')}
            </ConfirmDialog>
            {loss.dialog}
        </>
    );
}
