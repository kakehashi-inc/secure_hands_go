import { useState } from 'react';
import { flushSync } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams } from 'react-router';
import { api, apiFetch, isApiError, type ApiResponse } from '../../../api/client';
import { invalidate, useQuery } from '../../../api/query';
import type { AdminUserDetail } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { LoadError, Skeleton } from '../../../components/Loading';
import { useE2ELossConfirm } from '../../../components/E2ELossConfirm';
import { PageHeader, Section } from '../../../components/PageHeader';
import { TEXT_LINK } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { UserLabel } from '../../../components/UserLabel';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { formatBytes, formatListDateTime, formatNumber } from '../../../i18n/format';
import { useMe } from '../../../session/session';
import { NotFoundPage } from '../../notfound/NotFoundPage';
import { DeleteOwnerDialog } from '../DeleteOwnerDialog';
import { UserAccessSection } from './UserAccessSection';
import { UserGroupsSection } from './UserGroupsSection';
import { UserProfileSection, userKey } from './UserProfileSection';
import { UserSecuritySection } from './UserSecuritySection';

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
        <dl className='grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[auto_minmax(0,1fr)]'>
            {rows.map(([k, v]) => (
                <div key={k} className='contents'>
                    <dt className='text-muted'>{k}</dt>
                    <dd className='break-words'>{v}</dd>
                </div>
            ))}
        </dl>
    );
}

/** /admin/users/:userId: one user with its profile, access, groups, security and deletion. */
export function UserDetailPage() {
    const { userId } = useParams();
    const id = /^[1-9][0-9]*$/.test(userId ?? '') ? Number(userId) : null;
    const { data, error, refetch } = useQuery<ApiResponse<AdminUserDetail>>(id === null ? null : userKey(id), () =>
        apiFetch<AdminUserDetail>(`/users/${id}`)
    );
    if (id === null || isApiError(error, 'not_found')) {
        return <NotFoundPage />;
    }
    if (data === undefined) {
        return error !== undefined ? <LoadError error={error} retry={refetch} /> : <Skeleton />;
    }
    return <UserDetail user={data.data} etag={data.etag} />;
}

function UserDetail({ user, etag }: { user: AdminUserDetail; etag: string | null }) {
    const { t } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const navigate = useNavigate();
    const [deleting, setDeleting] = useState(false);
    const [anonymizing, setAnonymizing] = useState(false);
    // True from the start of the deletion: the sessions of a deleted user
    // cannot be read, so their section stops reading them.
    const [removing, setRemoving] = useState(false);
    useDocumentTitle(user.display_name);
    const self = user.id === me.id;
    const deleted = user.deleted_at !== null;
    const formKey = `${etag ?? ''}|${user.role}|${user.permissions.join()}`;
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
                description={user.email ?? undefined}
            />
            <div className='mb-6 flex flex-wrap gap-2'>
                <Badge tone={user.role === 'admin' ? 'accent' : 'neutral'}>{t(`roles.${user.role}`)}</Badge>
                {self && <Badge tone='info'>{t('users.you')}</Badge>}
                {user.must_change_password && !deleted && (
                    <Badge tone='warning'>{t('users.states.passwordChange')}</Badge>
                )}
                {deleted && <Badge>{t('users.states.deleted')}</Badge>}
            </div>
            <div className='space-y-6'>
                <Section title={t('users.summary')}>
                    <UserFacts user={user} />
                </Section>
                {deleted ? (
                    <>
                        <p className='text-sm text-muted'>{t('users.deletedReadOnly')}</p>
                        {!user.anonymized && (
                            <Section title={t('users.anonymizeTitle')} danger>
                                <div className='flex flex-wrap items-center justify-between gap-3'>
                                    <p className='text-sm text-muted'>{t('users.anonymizeHelp')}</p>
                                    <Button variant='danger' icon='person_off' onClick={() => setAnonymizing(true)}>
                                        {t('users.anonymize')}
                                    </Button>
                                </div>
                            </Section>
                        )}
                    </>
                ) : (
                    <>
                        <UserProfileSection key={`p${formKey}`} user={user} etag={etag} self={self} />
                        <UserAccessSection key={`a${formKey}`} user={user} etag={etag} self={self} />
                        <UserGroupsSection user={user} />
                        {!removing && <UserSecuritySection user={user} self={self} />}
                        {!self && (
                            <Section title={t('users.danger')} danger>
                                <div className='flex flex-wrap items-center justify-between gap-3'>
                                    <p className='text-sm text-muted'>{t('users.deleteHelp')}</p>
                                    <Button variant='danger' icon='person_remove' onClick={() => setDeleting(true)}>
                                        {t('users.delete')}
                                    </Button>
                                </div>
                            </Section>
                        )}
                    </>
                )}
            </div>
            <DeleteOwnerDialog
                open={deleting}
                title={t('users.deleteTitle', { name: user.display_name })}
                confirmText={user.email ?? ''}
                confirmLabel={t('users.delete')}
                handlingParam='files'
                onClose={() => setDeleting(false)}
                onDelete={async query => {
                    flushSync(() => setRemoving(true));
                    try {
                        const done = await loss.run(accept =>
                            api(`/users/${user.id}`, {
                                method: 'DELETE',
                                query: { ...query, accept_e2e_loss: accept || undefined },
                                ifMatch: etag,
                            })
                        );
                        if (!done) {
                            setRemoving(false);
                            return;
                        }
                    } catch (e) {
                        setRemoving(false);
                        throw e;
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
