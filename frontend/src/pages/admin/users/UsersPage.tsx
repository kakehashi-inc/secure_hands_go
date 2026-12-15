import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet } from 'react-router';
import { api } from '../../../api/client';
import { useQuery } from '../../../api/query';
import type { AdminUser, AdminUserPage } from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { buttonClass } from '../../../components/Button';
import { DataList } from '../../../components/DataList';
import { EmptyState } from '../../../components/EmptyState';
import { ListFilter, type ListFilterValue } from '../../../components/ListFilter';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader } from '../../../components/PageHeader';
import { Pager, useCursorPages } from '../../../components/Pager';
import { TEXT_LINK } from '../../../components/styles';
import { UserLabel } from '../../../components/UserLabel';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { formatListDateTime, formatNumber } from '../../../i18n/format';
import { useMe } from '../../../session/session';

/** How many users a page of the list shows. */
const PAGE_SIZE = 50;

/** The state of a user account in the list. */
function UserState({ user }: { user: AdminUser }) {
    const { t } = useTranslation();
    if (user.deleted_at !== null) {
        return <Badge>{t('users.states.deleted')}</Badge>;
    }
    if (user.must_change_password) {
        return <Badge tone='warning'>{t('users.states.passwordChange')}</Badge>;
    }
    return <Badge tone='success'>{t('users.states.active')}</Badge>;
}

/** /admin/users: the users with search, the deleted users and the creation (/admin/users/new). */
export function UsersPage() {
    const { t, i18n } = useTranslation();
    useDocumentTitle(t('page.users'));
    const me = useMe();
    const [filter, setFilter] = useState<ListFilterValue>({ q: '', deleted: false });
    const pages = useCursorPages(`${filter.q}\n${filter.deleted}`);
    const key = `users?q=${encodeURIComponent(filter.q)}&deleted=${filter.deleted}&cursor=${pages.cursor ?? ''}`;
    const { data, error, refetch } = useQuery<AdminUserPage>(key, () =>
        api<AdminUserPage>('/users', {
            query: { q: filter.q.trim(), deleted: filter.deleted || undefined, cursor: pages.cursor, limit: PAGE_SIZE },
        })
    );
    const createLink = (
        <Link to='/admin/users/new' className={buttonClass('primary')}>
            {t('users.create')}
        </Link>
    );
    return (
        <>
            <PageHeader title={t('page.users')} actions={createLink} />
            <ListFilter value={filter} onChange={setFilter} searchLabel={t('users.search')} />
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined &&
                (data.items.length === 0 ? (
                    <EmptyState icon='person_search'>
                        {filter.q.trim() === '' ? t('users.empty') : t('users.noMatch')}
                    </EmptyState>
                ) : (
                    <>
                        <DataList
                            caption={t('page.users')}
                            rows={data.items}
                            rowKey={u => u.id}
                            columns={[
                                {
                                    key: 'name',
                                    header: t('users.user'),
                                    cell: u => (
                                        <Link to={`/admin/users/${u.id}`} className={TEXT_LINK}>
                                            <UserLabel
                                                user={{
                                                    id: u.id,
                                                    display_name: u.display_name,
                                                    email: u.email,
                                                    anonymized: u.anonymized,
                                                }}
                                            />
                                        </Link>
                                    ),
                                },
                                { key: 'role', header: t('settings.role'), cell: u => t(`roles.${u.role}`) },
                                {
                                    key: 'permissions',
                                    header: t('users.permissions'),
                                    cell: u =>
                                        u.role === 'admin'
                                            ? t('users.allPermissions')
                                            : u.permissions.length === 0
                                              ? t('common.none')
                                              : u.permissions.map(p => t(`permissions.${p}`)).join(', '),
                                },
                                {
                                    key: 'groups',
                                    header: t('users.groups'),
                                    cell: u =>
                                        u.groups.length === 0 ? t('common.none') : u.groups.map(g => g.name).join(', '),
                                },
                                {
                                    key: 'totp',
                                    header: t('users.totp'),
                                    cell: u => (u.totp_enabled ? t('users.totpOn') : t('users.totpOff')),
                                },
                                {
                                    key: 'login',
                                    header: t('users.lastLogin'),
                                    cell: u =>
                                        u.last_login_at === null
                                            ? t('users.neverLoggedIn')
                                            : formatListDateTime(u.last_login_at, me.timezone),
                                    className: 'whitespace-nowrap',
                                },
                                {
                                    key: 'files',
                                    header: t('users.files'),
                                    cell: u => formatNumber(u.file_count, i18n.language),
                                },
                                { key: 'state', header: t('users.state'), cell: u => <UserState user={u} /> },
                            ]}
                        />
                        <Pager pages={pages} nextCursor={data.next_cursor} />
                    </>
                ))}
            <Outlet />
        </>
    );
}
