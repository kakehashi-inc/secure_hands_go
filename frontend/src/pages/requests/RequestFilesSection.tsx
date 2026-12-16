import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { api, apiURL } from '../../api/client';
import { useQuery } from '../../api/query';
import type { FileItem, FilePage, FileRequest } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { EmptyState } from '../../components/EmptyState';
import { LoadError, Skeleton, useDelayedFlag } from '../../components/Loading';
import type { MenuItem } from '../../components/Menu';
import { Section } from '../../components/PageHeader';
import { Pager, useCursorPages } from '../../components/Pager';
import { ReceivedFileList, useReceivedDownload } from '../../components/ReceivedFileList';
import { SearchField } from '../../components/SearchField';
import { INPUT } from '../../components/styles';
import { fileRights } from '../../lib/fileRights';
import {
    defaultReceivedOrder,
    RECEIVED_SORTS,
    RECEIVED_VIEW,
    type ReceivedOrder,
    type ReceivedSort,
} from '../../lib/receivedQuery';
import { useMe } from '../../session/session';
import { DuplicateDialog } from '../files/FileDialogs';
import { MAX_BULK_FILES, useFileActions, useHiddenFiles } from '../files/fileActions';
import { useRequestActions } from './requestActions';

/** How many files a page of the list shows. */
const PAGE_SIZE = 50;

/**
 * The received files of a link (GET /file-requests/{id}/files) with the
 * keyword, sorting, the ZIP of all or of the chosen files and the deletion.
 * duplicate tells whether the user may duplicate them.
 */
export function RequestFilesSection({ request, duplicate }: { request: FileRequest; duplicate: boolean }) {
    const { t } = useTranslation();
    const me = useMe();
    const navigate = useNavigate();
    const [q, setQ] = useState('');
    const [sort, setSort] = useState<ReceivedSort>('uploaded');
    const [order, setOrder] = useState<ReceivedOrder>(defaultReceivedOrder('uploaded'));
    const qs = String(new URLSearchParams({ order, q: q.trim(), sort }));
    const pages = useCursorPages(qs);
    const { data, error, refetch, loading } = useQuery<FilePage>(
        `files/request/${request.id}?${qs}&cursor=${pages.cursor ?? ''}`,
        () =>
            api<FilePage>(`/file-requests/${request.id}/files`, {
                query: { q: q.trim() || undefined, sort, order, cursor: pages.cursor, limit: PAGE_SIZE },
            })
    );
    const slow = useDelayedFlag(loading && data === undefined);
    const hidden = useHiddenFiles();
    const files = (data?.items ?? []).filter(f => !hidden.has(f.id));
    const fileActions = useFileActions();
    const requestActions = useRequestActions();
    const caution = useReceivedDownload();
    const [selection, setSelection] = useState<{ qs: string; ids: ReadonlySet<number> }>({ qs, ids: new Set() });
    const [rowErrors, setRowErrors] = useState<ReadonlyMap<number, string>>(new Map());
    const [confirmBulk, setConfirmBulk] = useState(false);
    const [duplicating, setDuplicating] = useState<FileItem | null>(null);
    const selected = selection.qs === qs ? selection.ids : new Set<number>();
    const selectedFiles = files.filter(f => selected.has(f.id));
    const setSelected = (ids: ReadonlySet<number>) => setSelection({ qs, ids });
    const detailSearch = `?${new URLSearchParams({ file_request_id: String(request.id), view: RECEIVED_VIEW })}`;

    const download = (f: FileItem) => caution.ask(() => window.location.assign(apiURL(`/files/${f.id}/content`)));

    const menuOf = (f: FileItem): MenuItem[] => {
        const items: MenuItem[] = [
            {
                label: t('files.details'),
                icon: 'info',
                onSelect: () => navigate({ pathname: `/files/${f.id}`, search: detailSearch }),
            },
            { label: t('files.download'), icon: 'download', onSelect: () => download(f) },
        ];
        if (duplicate && !f.e2e) {
            items.push({ label: t('files.duplicate'), icon: 'file_copy', onSelect: () => setDuplicating(f) });
        }
        if (fileRights(me, f).manage) {
            items.push({
                label: t('common.delete'),
                icon: 'delete',
                danger: true,
                onSelect: () => void fileActions.remove([f]).catch(() => undefined),
            });
        }
        return items;
    };

    const removeSelected = async () => {
        const out = await fileActions.remove(selectedFiles.slice(0, MAX_BULK_FILES));
        setRowErrors(out.failed);
        setSelected(new Set(out.failed.keys()));
    };

    return (
        <Section
            title={t('requests.detail.files')}
            actions={
                request.received_count > 0 ? (
                    <Button
                        size='sm'
                        icon='folder_zip'
                        onClick={() => caution.ask(() => requestActions.downloadZip(request, null))}
                    >
                        {t('requests.detail.zipAll')}
                    </Button>
                ) : undefined
            }
        >
            <div className='flex flex-wrap items-start gap-3'>
                <SearchField
                    value={q}
                    onChange={v => {
                        setQ(v);
                        setRowErrors(new Map());
                    }}
                    label={t('received.search')}
                />
                <label className='sr-only' htmlFor='request-files-sort'>
                    {t('files.sort.label')}
                </label>
                <select
                    id='request-files-sort'
                    className={`${INPUT} ml-auto w-auto`}
                    value={`${sort}:${order}`}
                    onChange={e => {
                        const [s, o] = e.currentTarget.value.split(':') as [ReceivedSort, ReceivedOrder];
                        setSort(s);
                        setOrder(o);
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
                        onClick={() => caution.ask(() => requestActions.downloadZip(request, selectedFiles))}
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
            {data === undefined && error === undefined && slow && <Skeleton lines={4} />}
            {data !== undefined &&
                (files.length === 0 ? (
                    <EmptyState icon={q.trim() === '' ? 'move_to_inbox' : 'search_off'}>
                        {q.trim() === '' ? t('requests.detail.noFiles') : t('files.empty.search', { q: q.trim() })}
                    </EmptyState>
                ) : (
                    <>
                        <ReceivedFileList
                            files={files}
                            showLink={false}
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
        </Section>
    );
}
