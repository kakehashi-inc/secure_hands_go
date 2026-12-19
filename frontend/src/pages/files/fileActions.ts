// The operations on files that the list and the detail share: deletion
// with undo, the move to the shared area and back, copying links and the ZIP.
import { useSyncExternalStore } from 'react';
import { useTranslation } from 'react-i18next';
import { api, ApiError, apiURL } from '../../api/client';
import { invalidate } from '../../api/query';
import type { ArchiveTicket, BulkAction, BulkResult, FileItem } from '../../api/types';
import { useToast } from '../../components/Toast';
import { copyText } from '../../lib/clipboard';
import { errorMessage } from '../../lib/errors';
import { joinLinks } from '../../lib/share';

/** How many files one bulk operation or ZIP takes. */
export const MAX_BULK_FILES = 1_000;

let hidden: ReadonlySet<number> = new Set();
const listeners = new Set<() => void>();

function setHidden(next: ReadonlySet<number>): void {
    hidden = next;
    listeners.forEach(l => l());
}

/** Hides deleted files from the lists until they are restored. */
function hideFiles(ids: readonly number[]): void {
    setHidden(new Set([...hidden, ...ids]));
}

function showFiles(ids: readonly number[]): void {
    const next = new Set(hidden);
    ids.forEach(id => next.delete(id));
    setHidden(next);
}

/** Returns the ids of the files that were deleted from this page. */
export function useHiddenFiles(): ReadonlySet<number> {
    return useSyncExternalStore(
        l => {
            listeners.add(l);
            return () => listeners.delete(l);
        },
        () => hidden
    );
}

/** The result of an operation on several files: the ids that succeeded and the reasons of the others. */
export interface BulkOutcome {
    ok: number[];
    failed: Map<number, string>;
}

/** Runs a bulk action and splits its results. */
async function runBulk(
    action: BulkAction['action'],
    ids: readonly number[],
    t: ReturnType<typeof useTranslation>['t']
) {
    const out: BulkOutcome = { ok: [], failed: new Map() };
    if (ids.length === 1) {
        try {
            if (action === 'delete') {
                await api(`/files/${ids[0]}`, { method: 'DELETE' });
            } else {
                await api(`/files/${ids[0]}/${action === 'restore' ? 'restore' : 'move-to-shared'}`, {
                    method: 'POST',
                });
            }
            out.ok.push(ids[0]);
        } catch (e) {
            out.failed.set(ids[0], errorMessage(t, e));
        }
        return out;
    }
    const res = await api<BulkResult>('/files/bulk', { method: 'POST', body: { action, file_ids: ids } });
    for (const r of res.results) {
        if (r.ok) {
            out.ok.push(r.id);
        } else {
            const err = r.error?.error;
            out.failed.set(r.id, errorMessage(t, new ApiError(0, err?.code ?? 'unknown', err?.params ?? {})));
        }
    }
    return out;
}

/**
 * Returns the operations on files with their toasts. Deletion hides the
 * files at once and offers to undo it for 10 seconds; the reasons of the
 * files that failed are returned for the rows.
 */
export function useFileActions() {
    const { t } = useTranslation();
    const toast = useToast();

    const summary = (done: string, out: BulkOutcome) =>
        out.failed.size === 0 ? done : `${done} ${t('files.bulk.failed', { count: out.failed.size })}`;

    const restore = async (ids: number[]) => {
        try {
            const out = await runBulk('restore', ids, t);
            showFiles(out.ok);
            invalidate('files');
            invalidate('me');
            if (out.failed.size > 0) {
                toast.error([...out.failed.values()][0]);
            } else {
                toast.success(t('files.restored', { count: out.ok.length }));
            }
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    const remove = async (files: readonly FileItem[]): Promise<BulkOutcome> => {
        const out = await runBulk(
            'delete',
            files.map(f => f.id),
            t
        );
        hideFiles(out.ok);
        invalidate('files');
        invalidate('me');
        if (out.ok.length > 0) {
            const one = files.length === 1 ? files[0] : null;
            const done =
                one !== null ? t('files.deletedOne', { name: one.name }) : t('files.deleted', { count: out.ok.length });
            const ok = out.ok;
            toast.success(summary(done, out), { label: t('files.undo'), onClick: () => void restore(ok) });
        } else if (out.failed.size > 0) {
            toast.error([...out.failed.values()][0]);
        }
        return out;
    };

    const moveToShared = async (files: readonly FileItem[]): Promise<BulkOutcome> => {
        const out = await runBulk(
            'move_to_shared',
            files.map(f => f.id),
            t
        );
        invalidate('files');
        if (out.ok.length > 0) {
            toast.success(summary(t('files.movedToShared', { count: out.ok.length }), out));
        } else if (out.failed.size > 0) {
            toast.error([...out.failed.values()][0]);
        }
        return out;
    };

    const returnToMe = async (file: FileItem, userId: number) => {
        try {
            await api<FileItem>(`/files/${file.id}/transfer`, { method: 'POST', body: { owner_user_id: userId } });
            invalidate('files');
            invalidate('me');
            toast.success(t('transfer.returned', { name: file.name }));
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    const copyLinks = (files: readonly FileItem[]) => {
        const { text, skipped } = joinLinks(files.map(f => (f.e2e ? null : f.share_url)));
        if (text === '') {
            toast.error(t('files.bulk.noLinks'));
            return;
        }
        const count = files.length - skipped;
        copyText(text).then(
            () =>
                toast.success(
                    skipped > 0
                        ? `${t('upload.copiedLinks', { count })} ${t('files.bulk.skipped', { count: skipped })}`
                        : t('upload.copiedLinks', { count })
                ),
            () => toast.error(t('common.copyFailed'))
        );
    };

    const downloadZip = async (files: readonly FileItem[]) => {
        try {
            const ticket = await api<ArchiveTicket>('/files/archive', {
                method: 'POST',
                body: { file_ids: files.map(f => f.id) },
            });
            const left = files.length - ticket.files;
            if (left > 0) {
                toast.error(t('files.zipExcluded', { count: left }));
            }
            window.location.assign(apiURL(`/files/archive/${encodeURIComponent(ticket.ticket)}/content`));
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    return { remove, moveToShared, returnToMe, copyLinks, downloadZip };
}
