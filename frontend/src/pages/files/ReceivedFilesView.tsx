import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate, useSearchParams } from 'react-router';
import { api, apiURL } from '../../api/client';
import { useQuery } from '../../api/query';
import type { FileItem, FilePage, FileRequest, FileRequestPage } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { E2ESearchResults } from '../../components/E2ESearchResults';
import { EmptyState } from '../../components/EmptyState';
import { LoadError, Skeleton, useDelayedFlag } from '../../components/Loading';
import type { MenuItem } from '../../components/Menu';
import { PageHeader } from '../../components/PageHeader';
import { Pager, useCursorPages } from '../../components/Pager';
import { ReceivedFileList, useReceivedDownload } from '../../components/ReceivedFileList';
import { SearchField } from '../../components/SearchField';
import { INPUT } from '../../components/styles';
import { useToast } from '../../components/Toast';
import { fileRights } from '../../lib/fileRights';
import {
    defaultReceivedOrder,
    parseReceivedFilters,
    receivedApiQuery,
    receivedFiltersToQuery,
    receivedOrder,
    RECEIVED_SORTS,
    type ReceivedFilters,
    type ReceivedLink,
    type ReceivedOrder,
    type ReceivedSort,
} from '../../lib/receivedQuery';
import { requestRights } from '../../lib/requestRights';
import { isAdmin, useMe } from '../../session/session';
import { DuplicateDialog } from './FileDialogs';
import { MAX_BULK_FILES, useFileActions, useHiddenFiles } from './fileActions';

/** How many files a page of the list shows. */
const PAGE_SIZE = 50;
/** How many links the link filter offers. */
const LINK_OPTIONS = 200;

/** The query key of the links that the link filter offers. */
const RECEIVED_LINKS_KEY = 'requests?received-links';

/** Returns the option value of a link filter. */
function linkCode(link: ReceivedLink): string {
    return link.kind === 'request' ? `r:${link.id}` : link.kind;
}

/** Returns the link filter of an option value. */
function linkOfCode(code: string): ReceivedLink {
    if (code.startsWith('r:')) {
        return { kind: 'request', id: Number(code.slice(2)) };
    }
    return code === 'unlinked' ? { kind: 'unlinked' } : { kind: 'all' };
}

/**
 * The received files on /files?view=received: the files of every link the
 * user may see and the received files without a link, with the keyword,
 * the link filter, sorting and the bulk ZIP and deletion. The conditions
 * live in the query of the URL; toggle goes under the heading.
 */
export function ReceivedFilesView({ toggle }: { toggle: ReactNode }) {
    const { t } = useTranslation();
    const me = useMe();
    const navigate = useNavigate();
    const location = useLocation();
    const toast = useToast();
    const [params, setParams] = useSearchParams();
    const filters = parseReceivedFilters(params);
    const apiQs = receivedApiQuery(filters);
    const pages = useCursorPages(apiQs);
    const { data, error, refetch, loading } = useQuery<FilePage>(
        `files/received?${apiQs}&cursor=${pages.cursor ?? ''}`,
        () =>
            api<FilePage>('/received-files', {
                query: { ...Object.fromEntries(new URLSearchParams(apiQs)), cursor: pages.cursor, limit: PAGE_SIZE },
            })
    );
    const { data: linkPage } = useQuery<FileRequestPage>(RECEIVED_LINKS_KEY, () =>
        api<FileRequestPage>('/file-requests', { query: { scope: 'all', sort: 'title', limit: LINK_OPTIONS } })
    );
    const slow = useDelayedFlag(loading && data === undefined);
    const hidden = useHiddenFiles();
    const files = (data?.items ?? []).filter(f => !hidden.has(f.id));
    const actions = useFileActions();
    const caution = useReceivedDownload();
    const [selection, setSelection] = useState<{ qs: string; ids: ReadonlySet<number> }>({
        qs: apiQs,
        ids: new Set(),
    });
    const [rowErrors, setRowErrors] = useState<ReadonlyMap<number, string>>(new Map());
    const [confirmBulk, setConfirmBulk] = useState(false);
    const [duplicating, setDuplicating] = useState<FileItem | null>(null);

    const links = (linkPage?.items ?? []).filter(r => requestRights(me, r).files);
    const linkById = new Map<number, FileRequest>(links.map(r => [r.id, r]));
    const selected = selection.qs === apiQs ? selection.ids : new Set<number>();
    const selectedFiles = files.filter(f => selected.has(f.id));
    const setSelected = (ids: ReadonlySet<number>) => setSelection({ qs: apiQs, ids });
    const order = receivedOrder(filters);
    const detailSearch = location.search;

    const apply = (next: ReceivedFilters, replace = false) => {
        setParams(new URLSearchParams(receivedFiltersToQuery(next)), { replace });
        setRowErrors(new Map());
    };

    const canDuplicate = (f: FileItem): boolean => {
        if (f.e2e) {
            return false;
        }
        if (f.file_request_id === null) {
            return fileRights(me, f).duplicate;
        }
        const link = linkById.get(f.file_request_id);
        return isAdmin(me) || (link !== undefined && requestRights(me, link).duplicate);
    };

    // An end-to-end file is decrypted by the detail, which opens its key.
    const download = (f: FileItem) =>
        f.e2e
            ? navigate({ pathname: `/files/${f.id}`, search: detailSearch })
            : caution.ask(() => window.location.assign(apiURL(`/files/${f.id}/content`)));

    const menuOf = (f: FileItem): MenuItem[] => {
        const items: MenuItem[] = [
            {
                label: t('files.details'),
                icon: 'info',
                onSelect: () => navigate({ pathname: `/files/${f.id}`, search: detailSearch }),
            },
            { label: t('files.download'), icon: 'download', onSelect: () => download(f) },
        ];
        if (canDuplicate(f)) {
            items.push({ label: t('files.duplicate'), icon: 'file_copy', onSelect: () => setDuplicating(f) });
        }
        if (fileRights(me, f).manage) {
            items.push({
                label: t('common.delete'),
                icon: 'delete',
                danger: true,
                onSelect: () => void actions.remove([f]).catch(() => undefined),
            });
        }
        return items;
    };

    const removeSelected = async () => {
        const out = await actions.remove(selectedFiles.slice(0, MAX_BULK_FILES));
        setRowErrors(out.failed);
        setSelected(new Set(out.failed.keys()));
    };

    const filteredLink = filters.link.kind === 'request' ? (linkById.get(filters.link.id) ?? null) : null;
    const copyLinkUrl = (r: FileRequest) =>
        navigator.clipboard.writeText(r.url).then(
            () => toast.success(t('requests.copied')),
            () => toast.error(t('common.copyFailed'))
        );

    const empty = () => {
        if (filters.q.trim() !== '') {
            return (
                <EmptyState
                    icon='search_off'
                    action={
                        <Button size='sm' onClick={() => apply({ ...filters, q: '' })}>
                            {t('files.clearSearch')}
                        </Button>
                    }
                >
                    {t('files.empty.search', { q: filters.q.trim() })}
                </EmptyState>
            );
        }
        return (
            <EmptyState
                icon='move_to_inbox'
                action={
                    filteredLink !== null ? (
                        <Button size='sm' icon='content_copy' onClick={() => void copyLinkUrl(filteredLink)}>
                            {t('received.copyLink')}
                        </Button>
                    ) : (
                        <Button size='sm' icon='inbox' onClick={() => navigate('/requests')}>
                            {t('received.openRequests')}
                        </Button>
                    )
                }
            >
                {t('received.empty')}
            </EmptyState>
        );
    };

    const knownLink = filters.link.kind !== 'request' || linkById.has(filters.link.id);

    return (
        <>
            <PageHeader title={t('page.files')} />
            {toggle}
            <div className='space-y-3'>
                <div className='flex flex-wrap items-start gap-3'>
                    <SearchField
                        value={filters.q}
                        onChange={q => apply({ ...filters, q }, true)}
                        label={t('received.search')}
                    />
                    <div className='ml-auto flex flex-wrap items-center gap-2'>
                        <label className='sr-only' htmlFor='received-link'>
                            {t('received.linkFilter')}
                        </label>
                        <select
                            id='received-link'
                            className={`${INPUT} w-auto max-w-64`}
                            value={linkCode(filters.link)}
                            onChange={e => apply({ ...filters, link: linkOfCode(e.currentTarget.value) })}
                        >
                            <option value='all'>{t('received.allLinks')}</option>
                            <option value='unlinked'>{t('received.noLink')}</option>
                            {!knownLink && filters.link.kind === 'request' && (
                                <option value={linkCode(filters.link)}>
                                    {t('received.linkId', { id: filters.link.id })}
                                </option>
                            )}
                            {links.map(r => (
                                <option key={r.id} value={`r:${r.id}`}>
                                    {r.title}
                                </option>
                            ))}
                        </select>
                        <label className='sr-only' htmlFor='received-sort'>
                            {t('files.sort.label')}
                        </label>
                        <select
                            id='received-sort'
                            className={`${INPUT} w-auto`}
                            value={`${filters.sort}:${order}`}
                            onChange={e => {
                                const [sort, o] = e.currentTarget.value.split(':') as [ReceivedSort, ReceivedOrder];
                                apply({ ...filters, sort, order: o === defaultReceivedOrder(sort) ? null : o });
                            }}
                        >
                            {RECEIVED_SORTS.flatMap(s =>
                                (['desc', 'asc'] as const).map(o => (
                                    <option key={`${s}:${o}`} value={`${s}:${o}`}>
                                        {t(`received.sort.${s}.${o}`)}
                                    </option>
                                ))
                            )}
                        </select>
                    </div>
                </div>

                {selectedFiles.length > 0 && (
                    <div
                        className='sticky top-2 z-20 flex flex-wrap items-center gap-2 rounded-lg border border-accent bg-surface px-3 py-2 shadow-sm'
                        role='region'
                        aria-label={t('files.bulk.label')}
                    >
                        <span className='text-sm font-medium' aria-live='polite'>
                            {t('files.bulk.selected', { count: selectedFiles.length })}
                        </span>
                        <Button
                            size='sm'
                            icon='folder_zip'
                            onClick={() => caution.ask(() => actions.downloadZip(selectedFiles))}
                        >
                            {t('files.bulk.zip')}
                        </Button>
                        {selectedFiles.some(f => fileRights(me, f).manage) && (
                            <Button size='sm' variant='danger' icon='delete' onClick={() => setConfirmBulk(true)}>
                                {t('files.bulk.delete')}
                            </Button>
                        )}
                        <Button size='sm' variant='ghost' className='ml-auto' onClick={() => setSelected(new Set())}>
                            {t('files.bulk.clear')}
                        </Button>
                    </div>
                )}

                {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
                {data === undefined && error === undefined && slow && <Skeleton lines={5} />}
                {data !== undefined &&
                    (files.length === 0 ? (
                        empty()
                    ) : (
                        <>
                            <ReceivedFileList
                                files={files}
                                showLink={filters.link.kind !== 'request'}
                                selected={selected}
                                onSelect={(id, on) => {
                                    const next = new Set(selected);
                                    if (on) {
                                        next.add(id);
                                    } else {
                                        next.delete(id);
                                    }
                                    setSelected(next);
                                }}
                                onSelectAll={on => setSelected(on ? new Set(files.map(f => f.id)) : new Set())}
                                errors={rowErrors}
                                actions={{ download, menu: menuOf }}
                                detailSearch={detailSearch}
                            />
                            <Pager pages={pages} nextCursor={data.next_cursor} />
                        </>
                    ))}
                <E2ESearchResults
                    path='/received-files/e2e-index'
                    qs={apiQs}
                    q={filters.q}
                    requestIds={[
                        ...links.filter(r => r.e2e).map(r => r.id),
                        ...files.flatMap(f => (f.e2e && f.file_request_id !== null ? [f.file_request_id] : [])),
                    ]}
                    detailSearch={detailSearch}
                />
            </div>

            {caution.dialog}
            {duplicating !== null && <DuplicateDialog file={duplicating} onClose={() => setDuplicating(null)} />}
            <ConfirmDialog
                open={confirmBulk}
                title={t('files.bulk.deleteTitle', { count: selectedFiles.length })}
                confirmLabel={t('common.delete')}
                danger
                onClose={() => setConfirmBulk(false)}
                onConfirm={removeSelected}
            >
                {t('files.bulk.deleteBody', { count: selectedFiles.length })}
            </ConfirmDialog>
        </>
    );
}
