import { useTranslation } from 'react-i18next';
import { Link, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router';
import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { FileRequest, FileRequestPage } from '../../api/types';
import { Button } from '../../components/Button';
import { DataList, type Column } from '../../components/DataList';
import { EmptyState } from '../../components/EmptyState';
import { Icon } from '../../components/Icon';
import { LoadError, Skeleton, useDelayedFlag } from '../../components/Loading';
import { OwnerLabel } from '../../components/OwnerLabel';
import { PageHeader } from '../../components/PageHeader';
import { Pager, useCursorPages } from '../../components/Pager';
import { INPUT_INLINE, TAB_LIST, TEXT_LINK, chipClass, tabClass } from '../../components/styles';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatNumber } from '../../i18n/format';
import {
    defaultRequestOrder,
    parseRequestFilters,
    requestFiltersToQuery,
    requestOrder,
    REQUEST_SORTS,
    type RequestFilters,
    type RequestOrder,
    type RequestScope,
    type RequestSort,
} from '../../lib/requestQuery';
import { canCreateRequests } from '../../session/access';
import { hasPermission, useMe } from '../../session/session';
import { useHiddenRequests, useRequestActions } from './requestActions';
import { RequestExpiry, RequestStatusBadges } from './RequestStatus';

/** How many links a page of the list shows. */
const PAGE_SIZE = 50;
/** The query key of the check whether the user is a member of any link. */
const MEMBER_PROBE = 'requests?probe=member';

/** The links of a page with their state, received count, expiry and owner. */
function RequestList({ requests, onCopy }: { requests: readonly FileRequest[]; onCopy: (r: FileRequest) => void }) {
    const { t, i18n } = useTranslation();
    const columns: Column<FileRequest>[] = [
        {
            key: 'title',
            header: t('requests.columns.title'),
            className: 'w-full min-w-32',
            cell: r => (
                <div className='space-y-1'>
                    <Link to={`/requests/${r.id}`} className={`${TEXT_LINK} font-medium wrap-anywhere`} dir='auto'>
                        {r.title}
                    </Link>
                    <div>
                        <RequestStatusBadges request={r} />
                    </div>
                </div>
            ),
        },
        {
            key: 'received',
            header: t('requests.columns.received'),
            className: 'whitespace-nowrap',
            cell: r => formatNumber(r.received_count, i18n.language),
        },
        {
            key: 'expiry',
            header: t('files.columns.expiry'),
            cell: r => (
                <div className='md:min-w-28 xl:min-w-36'>
                    <RequestExpiry request={r} />
                </div>
            ),
        },
        {
            key: 'owner',
            header: t('files.columns.owner'),
            cell: r => (
                <div className='md:min-w-28 xl:min-w-32'>
                    <OwnerLabel file={r} />
                </div>
            ),
        },
    ];
    return (
        <DataList
            caption={t('requests.caption')}
            tableFrom='wide'
            rows={requests}
            rowKey={r => r.id}
            columns={columns}
            actionsHeader={<span className='sr-only'>{t('common.actions')}</span>}
            actions={r => (
                <Button size='xs' variant='ghost' onClick={() => onCopy(r)}>
                    {t('requests.copyUrl')}
                    <span className='sr-only'> {r.title}</span>
                </Button>
            )}
        />
    );
}

/**
 * /requests: the file request links the user may see, with the scope tabs,
 * the group chips, the chip of the links whose key should be made again,
 * sorting and paging. The conditions live in the query of the URL.
 * /requests/new shows the creation over the list.
 */
export function RequestsPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.requests'));
    const me = useMe();
    const navigate = useNavigate();
    const location = useLocation();
    const config = useSystemConfig();
    const canCreate = canCreateRequests(me, config.data);
    const actions = useRequestActions();
    const [params, setParams] = useSearchParams();
    const filters = parseRequestFilters(params);
    const qs = requestFiltersToQuery(filters);
    const pages = useCursorPages(qs);
    const { data, error, refetch, loading } = useQuery<FileRequestPage>(
        `requests?${qs}&cursor=${pages.cursor ?? ''}`,
        () =>
            api<FileRequestPage>('/file-requests', {
                query: { ...Object.fromEntries(new URLSearchParams(qs)), cursor: pages.cursor, limit: PAGE_SIZE },
            })
    );
    const { data: memberProbe } = useQuery<FileRequestPage>(MEMBER_PROBE, () =>
        api<FileRequestPage>('/file-requests', { query: { scope: 'member', limit: 1 } })
    );
    const slow = useDelayedFlag(loading && data === undefined);
    const hidden = useHiddenRequests();
    const requests = (data?.items ?? []).filter(r => !hidden.has(r.id));

    const apply = (next: RequestFilters) => setParams(new URLSearchParams(requestFiltersToQuery(next)));

    const scopes: RequestScope[] = ['all', 'mine'];
    if (me.groups.length > 0) {
        scopes.push('group');
    }
    if ((memberProbe?.items.length ?? 0) > 0 || filters.scope === 'member') {
        scopes.push('member');
    }
    if (hasPermission(me, 'shared.view')) {
        scopes.push('shared');
    }
    if (hasPermission(me, 'others.view')) {
        scopes.push('others');
    }
    const order = requestOrder(filters);
    const create = () => navigate({ pathname: '/requests/new', search: location.search });
    const groupChips = filters.scope === 'group' && me.groups.length >= 2;
    const rekeyChip = config.data?.features.e2e_available === true || filters.rekey_suggested;
    const filtered = filters.rekey_suggested || filters.owner_group_id !== null;

    return (
        <>
            <PageHeader
                title={t('page.requests')}
                description={t('requests.description')}
                actions={
                    canCreate ? (
                        <Button variant='primary' icon='add' onClick={create}>
                            {t('requests.create')}
                        </Button>
                    ) : undefined
                }
            />
            {config.data?.features.requests === false && (
                <p className='mb-4 text-sm text-muted'>{t('requests.disabled')}</p>
            )}
            <div className='space-y-3'>
                <div className='flex flex-wrap items-center justify-between gap-x-6 gap-y-3'>
                    {scopes.length > 1 && (
                        <div role='tablist' aria-label={t('requests.scopeLabel')} className={TAB_LIST}>
                            {scopes.map(s => (
                                <button
                                    key={s}
                                    type='button'
                                    role='tab'
                                    aria-selected={filters.scope === s}
                                    className={tabClass(filters.scope === s)}
                                    onClick={() =>
                                        apply({
                                            ...filters,
                                            scope: s,
                                            owner_group_id: s === 'group' ? filters.owner_group_id : null,
                                        })
                                    }
                                >
                                    {t(`requests.scopes.${s}`)}
                                </button>
                            ))}
                        </div>
                    )}
                    <select
                        aria-label={t('files.sort.label')}
                        className={`${INPUT_INLINE} ml-auto max-sm:flex-1`}
                        value={`${filters.sort}:${order}`}
                        onChange={e => {
                            const [sort, o] = e.currentTarget.value.split(':') as [RequestSort, RequestOrder];
                            apply({ ...filters, sort, order: o === defaultRequestOrder(sort) ? null : o });
                        }}
                    >
                        {REQUEST_SORTS.flatMap(s =>
                            (['desc', 'asc'] as const).map(o => (
                                <option key={`${s}:${o}`} value={`${s}:${o}`}>
                                    {t(`requests.sort.${s}.${o}`)}
                                </option>
                            ))
                        )}
                    </select>
                </div>
                {filters.scope === 'shared' && <p className='text-sm text-muted'>{t('owner.sharedDescription')}</p>}
                {(groupChips || rekeyChip) && (
                    <div className='flex flex-wrap gap-2'>
                        {groupChips && (
                            <>
                                <button
                                    type='button'
                                    aria-pressed={filters.owner_group_id === null}
                                    className={chipClass(filters.owner_group_id === null)}
                                    onClick={() => apply({ ...filters, owner_group_id: null })}
                                >
                                    {t('files.allGroups')}
                                </button>
                                {me.groups.map(g => (
                                    <button
                                        key={g.id}
                                        type='button'
                                        aria-pressed={filters.owner_group_id === g.id}
                                        className={chipClass(filters.owner_group_id === g.id)}
                                        onClick={() => apply({ ...filters, owner_group_id: g.id })}
                                    >
                                        {g.name}
                                    </button>
                                ))}
                            </>
                        )}
                        {rekeyChip && (
                            <button
                                type='button'
                                aria-pressed={filters.rekey_suggested}
                                className={chipClass(filters.rekey_suggested)}
                                onClick={() => apply({ ...filters, rekey_suggested: !filters.rekey_suggested })}
                            >
                                {filters.rekey_suggested && <Icon name='check' className='text-base' />}
                                {t('requests.rekeySuggested')}
                            </button>
                        )}
                    </div>
                )}

                {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
                {data === undefined && error === undefined && slow && <Skeleton lines={5} />}
                {data !== undefined &&
                    (requests.length === 0 ? (
                        filtered || filters.scope !== 'all' ? (
                            <EmptyState>{t('requests.emptyFiltered')}</EmptyState>
                        ) : (
                            <EmptyState
                                action={
                                    canCreate ? (
                                        <Button icon='add' onClick={create}>
                                            {t('requests.create')}
                                        </Button>
                                    ) : undefined
                                }
                            >
                                {t('requests.empty')}
                            </EmptyState>
                        )
                    ) : (
                        <>
                            <RequestList requests={requests} onCopy={actions.copyUrl} />
                            <Pager pages={pages} nextCursor={data.next_cursor} />
                        </>
                    ))}
            </div>
            <Outlet />
            {actions.lossDialog}
        </>
    );
}
