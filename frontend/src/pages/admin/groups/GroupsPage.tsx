import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet } from 'react-router';
import { api } from '../../../api/client';
import { useQuery } from '../../../api/query';
import type { GroupPage } from '../../../api/types';
import { buttonClass } from '../../../components/Button';
import { DataList } from '../../../components/DataList';
import { EmptyState } from '../../../components/EmptyState';
import { ListFilter, type ListFilterValue } from '../../../components/ListFilter';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader } from '../../../components/PageHeader';
import { Pager, useCursorPages } from '../../../components/Pager';
import { TEXT_LINK } from '../../../components/styles';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { formatNumber } from '../../../i18n/format';

/** How many groups a page of the list shows. */
const PAGE_SIZE = 50;

/** /admin/groups: the groups with search, the deleted groups and the creation (/admin/groups/new). */
export function GroupsPage() {
    const { t, i18n } = useTranslation();
    useDocumentTitle(t('page.groups'));
    const [filter, setFilter] = useState<ListFilterValue>({ q: '', deleted: false });
    const pages = useCursorPages(`${filter.q}\n${filter.deleted}`);
    const key = `groups?q=${encodeURIComponent(filter.q)}&deleted=${filter.deleted}&cursor=${pages.cursor ?? ''}`;
    const { data, error, refetch } = useQuery<GroupPage>(key, () =>
        api<GroupPage>('/groups', {
            query: { q: filter.q.trim(), deleted: filter.deleted || undefined, cursor: pages.cursor, limit: PAGE_SIZE },
        })
    );
    const createLink = (
        <Link to='/admin/groups/new' className={buttonClass('primary')}>
            {t('groups.create')}
        </Link>
    );
    const n = (v: number) => formatNumber(v, i18n.language);
    return (
        <>
            <PageHeader title={t('page.groups')} description={t('groups.description')} />
            <ListFilter value={filter} onChange={setFilter} searchLabel={t('groups.search')} action={createLink} />
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined &&
                (data.items.length === 0 ? (
                    <EmptyState>{filter.q.trim() === '' ? t('groups.empty') : t('groups.noMatch')}</EmptyState>
                ) : (
                    <>
                        <DataList
                            caption={t('page.groups')}
                            tableFrom='wide'
                            rows={data.items}
                            rowKey={g => g.id}
                            columns={[
                                {
                                    key: 'name',
                                    header: t('groups.name'),
                                    cell: g => (
                                        <>
                                            <Link to={`/admin/groups/${g.id}`} className={`${TEXT_LINK} wrap-anywhere`}>
                                                {g.deleted_at === null
                                                    ? g.name
                                                    : t('groups.deletedName', { name: g.name })}
                                            </Link>
                                            {g.description !== '' && (
                                                <span className='line-clamp-2 text-sm font-normal wrap-anywhere text-muted'>
                                                    {g.description}
                                                </span>
                                            )}
                                        </>
                                    ),
                                    className: 'min-w-52',
                                },
                                { key: 'members', header: t('groups.memberCount'), cell: g => n(g.member_count) },
                                {
                                    key: 'permissions',
                                    header: t('groups.permissions'),
                                    cell: g =>
                                        g.permissions.length === 0
                                            ? t('common.none')
                                            : g.permissions.map(p => t(`permissions.${p}`)).join(', '),
                                    className: 'min-w-28',
                                },
                                { key: 'files', header: t('groups.files'), cell: g => n(g.file_count) },
                                { key: 'requests', header: t('groups.requests'), cell: g => n(g.request_count) },
                            ]}
                        />
                        <Pager pages={pages} nextCursor={data.next_cursor} />
                    </>
                ))}
            <Outlet />
        </>
    );
}
