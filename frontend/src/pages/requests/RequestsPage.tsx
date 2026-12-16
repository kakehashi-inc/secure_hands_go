import { useTranslation } from 'react-i18next';
import { Link, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router';
import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { FileRequest, FileRequestPage } from '../../api/types';
import { Button } from '../../components/Button';
import { EmptyState } from '../../components/EmptyState';
import { Icon } from '../../components/Icon';
import { LoadError, Skeleton, useDelayedFlag } from '../../components/Loading';
import { OwnerLabel } from '../../components/OwnerLabel';
import { PageHeader } from '../../components/PageHeader';
import { Pager, useCursorPages } from '../../components/Pager';
import { CARD, FOCUS_RING, INPUT, TEXT_LINK } from '../../components/styles';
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

const CHIP = `inline-flex items-center gap-1 rounded-full border px-3 py-1 text-xs font-medium transition-colors ${FOCUS_RING}`;
const ICON_BUTTON = `rounded-md p-1.5 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`;

function chipClass(on: boolean): string {
    return `${CHIP} ${on ? 'border-accent bg-accent-soft text-ink' : 'border-line-strong text-muted hover:bg-subtle hover:text-ink'}`;
}

/** The buttons of a row: copying the address and the detail. */
function RowButtons({ request, onCopy }: { request: FileRequest; onCopy: () => void }) {
    const { t } = useTranslation();
    return (
        <div className='flex items-center justify-end gap-0.5'>
            <button
                type='button'
                className={ICON_BUTTON}
                onClick={onCopy}
                aria-label={t('requests.copyUrlOf', { title: request.title })}
                title={t('requests.copyUrl')}
            >
                <Icon name='content_copy' className='text-xl' />
            </button>
            <Link
                to={`/requests/${request.id}`}
                className={ICON_BUTTON}
                aria-label={t('requests.detailsOf', { title: request.title })}
                title={t('files.details')}
            >
                <Icon name='chevron_right' className='text-xl' />
            </Link>
        </div>
    );
}

/**
 * The links of a page: a table from the lg width and cards below it, with
 * the title, owner, received count, expiry and state.
 */
function RequestList({ requests, onCopy }: { requests: readonly FileRequest[]; onCopy: (r: FileRequest) => void }) {
    const { t, i18n } = useTranslation();
    const title = (r: FileRequest) => (
        <Link to={`/requests/${r.id}`} className={`${TEXT_LINK} font-medium break-words`} dir='auto'>
            {r.title}
        </Link>
    );
    return (
        <>
            <div className={`hidden lg:block ${CARD}`}>
                <table className='w-full text-left text-sm'>
                    <caption className='sr-only'>{t('requests.caption')}</caption>
                    <thead className='border-b border-line bg-subtle text-xs text-muted'>
                        <tr>
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('requests.columns.title')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('files.columns.owner')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('requests.columns.received')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('files.columns.expiry')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('requests.columns.status')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 text-right font-medium'>
                                <span className='sr-only'>{t('common.actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className='divide-y divide-line'>
                        {requests.map(r => (
                            <tr key={r.id} className='align-top hover:bg-subtle/60'>
                                <td className='max-w-sm px-3 py-3'>{title(r)}</td>
                                <td className='px-3 py-3'>
                                    <OwnerLabel file={r} />
                                </td>
                                <td className='px-3 py-3 whitespace-nowrap'>
                                    {formatNumber(r.received_count, i18n.language)}
                                </td>
                                <td className='px-3 py-3'>
                                    <RequestExpiry request={r} />
                                </td>
                                <td className='px-3 py-3'>
                                    <RequestStatusBadges request={r} />
                                </td>
                                <td className='px-3 py-2'>
                                    <RowButtons request={r} onCopy={() => onCopy(r)} />
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            <ul aria-label={t('requests.caption')} className='space-y-3 lg:hidden'>
                {requests.map(r => (
                    <li key={r.id} className={`p-3 ${CARD}`}>
                        <div className='flex items-start gap-2'>
                            <div className='min-w-0 flex-1 space-y-1'>
                                {title(r)}
                                <div>
                                    <RequestStatusBadges request={r} />
                                </div>
                                <p className='flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted'>
                                    <OwnerLabel file={r} />
                                    <span>
                                        {t('requests.receivedCount', {
                                            count: r.received_count,
                                            value: formatNumber(r.received_count, i18n.language),
                                        })}
                                    </span>
                                    <RequestExpiry request={r} />
                                </p>
                            </div>
                            <RowButtons request={r} onCopy={() => onCopy(r)} />
                        </div>
                    </li>
                ))}
            </ul>
        </>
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
                <div className='flex flex-wrap items-center justify-end gap-2'>
                    <label className='sr-only' htmlFor='requests-sort'>
                        {t('files.sort.label')}
                    </label>
                    <select
                        id='requests-sort'
                        className={`${INPUT} w-auto`}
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

                {scopes.length > 1 && (
                    <div
                        role='tablist'
                        aria-label={t('requests.scopeLabel')}
                        className='flex flex-wrap gap-1 border-b border-line'
                    >
                        {scopes.map(s => (
                            <button
                                key={s}
                                type='button'
                                role='tab'
                                aria-selected={filters.scope === s}
                                onClick={() =>
                                    apply({
                                        ...filters,
                                        scope: s,
                                        owner_group_id: s === 'group' ? filters.owner_group_id : null,
                                    })
                                }
                                className={`-mb-px inline-flex items-center gap-1 border-b-2 px-3 py-2 text-sm font-medium ${FOCUS_RING} ${
                                    filters.scope === s
                                        ? 'border-accent text-ink'
                                        : 'border-transparent text-muted hover:text-ink'
                                }`}
                            >
                                {s === 'group' && <Icon name='group' className='text-base' />}
                                {s === 'shared' && <Icon name='workspaces' className='text-base' />}
                                {t(`requests.scopes.${s}`)}
                            </button>
                        ))}
                    </div>
                )}
                {filters.scope === 'shared' && <p className='text-xs text-muted'>{t('owner.sharedDescription')}</p>}
                <div className='flex flex-wrap gap-2'>
                    {filters.scope === 'group' && me.groups.length >= 2 && (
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
                                    <Icon name='group' className='text-sm' />
                                    {g.name}
                                </button>
                            ))}
                        </>
                    )}
                    {(config.data?.features.e2e_available === true || filters.rekey_suggested) && (
                        <button
                            type='button'
                            aria-pressed={filters.rekey_suggested}
                            className={chipClass(filters.rekey_suggested)}
                            onClick={() => apply({ ...filters, rekey_suggested: !filters.rekey_suggested })}
                        >
                            {filters.rekey_suggested && <Icon name='check' className='text-sm' />}
                            {t('requests.rekeySuggested')}
                        </button>
                    )}
                </div>

                {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
                {data === undefined && error === undefined && slow && <Skeleton lines={5} />}
                {data !== undefined &&
                    (requests.length === 0 ? (
                        filtered || filters.scope !== 'all' ? (
                            <EmptyState icon='inbox'>{t('requests.emptyFiltered')}</EmptyState>
                        ) : (
                            <EmptyState
                                icon='inbox'
                                action={
                                    canCreate ? (
                                        <Button size='sm' variant='primary' icon='add' onClick={create}>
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
