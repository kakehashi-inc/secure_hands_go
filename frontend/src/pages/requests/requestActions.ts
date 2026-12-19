// The operations on file request links that the list and the detail
// share: deletion with undo, copying and reissuing the address, the ZIP of
// the received files and the moves of the owner.
import { useSyncExternalStore } from 'react';
import { useTranslation } from 'react-i18next';
import { api, apiURL } from '../../api/client';
import { invalidate } from '../../api/query';
import type { ArchiveTicket, FileItem, FileRequest } from '../../api/types';
import { useE2ELossConfirm } from '../../components/E2ELossConfirm';
import { useToast } from '../../components/Toast';
import { copyText } from '../../lib/clipboard';
import { errorMessage } from '../../lib/errors';

/** What happens to the received files of a deleted link. */
export type ReceivedHandling = 'delete' | 'move';

let hidden: ReadonlySet<number> = new Set();
const listeners = new Set<() => void>();

function setHidden(next: ReadonlySet<number>): void {
    hidden = next;
    listeners.forEach(l => l());
}

/** Returns the ids of the links that were deleted from this page and not restored. */
export function useHiddenRequests(): ReadonlySet<number> {
    return useSyncExternalStore(
        l => {
            listeners.add(l);
            return () => listeners.delete(l);
        },
        () => hidden
    );
}

/** Reads again what a change of links touches: the links, the received files and the menus. */
function refresh(): void {
    invalidate('requests');
    invalidate('files');
    invalidate('me');
}

/**
 * Returns the operations on links with their toasts. Deletion hides the
 * link at once and offers to undo it for 10 seconds; files moved to the
 * user stay moved when the deletion is undone.
 */
export function useRequestActions() {
    const { t } = useTranslation();
    const toast = useToast();
    const loss = useE2ELossConfirm();

    const restore = async (r: FileRequest) => {
        try {
            await api(`/file-requests/${r.id}/restore`, { method: 'POST' });
            const next = new Set(hidden);
            next.delete(r.id);
            setHidden(next);
            refresh();
            toast.success(t('requests.restored', { title: r.title }));
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    /** Deletes the link; received is required when it has received files. Errors are thrown. */
    const remove = async (r: FileRequest, received: ReceivedHandling | null) => {
        const done = await loss.run(accept =>
            api(`/file-requests/${r.id}`, {
                method: 'DELETE',
                query: { received, accept_e2e_loss: accept || undefined },
            })
        );
        if (!done) {
            return;
        }
        setHidden(new Set([...hidden, r.id]));
        refresh();
        toast.success(
            received === 'move'
                ? t('requests.deletedMoved', { title: r.title })
                : t('requests.deleted', { title: r.title }),
            { label: t('files.undo'), onClick: () => void restore(r) }
        );
    };

    const copyUrl = (r: Pick<FileRequest, 'url'>) => {
        copyText(r.url).then(
            () => toast.success(t('requests.copied')),
            () => toast.error(t('common.copyFailed'))
        );
    };

    /** Makes a new address for the link, which stops the old one; errors are thrown. */
    const regenerate = async (r: FileRequest) => {
        await api<FileRequest>(`/file-requests/${r.id}/regenerate-link`, { method: 'POST' });
        refresh();
        toast.success(t('requests.regenerated'));
    };

    /** Downloads the received files of the link as a ZIP: files, or all of them when files is null. */
    const downloadZip = async (r: Pick<FileRequest, 'id'>, files: readonly FileItem[] | null) => {
        try {
            const ticket = await api<ArchiveTicket>(`/file-requests/${r.id}/archive`, {
                method: 'POST',
                body: files === null ? {} : { file_ids: files.map(f => f.id) },
            });
            const left = files === null ? 0 : files.length - ticket.files;
            if (left > 0) {
                toast.error(t('files.zipExcluded', { count: left }));
            }
            window.location.assign(apiURL(`/files/archive/${encodeURIComponent(ticket.ticket)}/content`));
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    /** Moves the link to the shared area; errors are thrown. */
    const moveToShared = async (r: FileRequest) => {
        const done = await loss.run(accept =>
            api(`/file-requests/${r.id}/move-to-shared`, {
                method: 'POST',
                body: accept ? { accept_e2e_loss: true } : {},
            })
        );
        if (!done) {
            return;
        }
        refresh();
        toast.success(t('requests.movedToShared', { title: r.title }));
    };

    const returnToMe = async (r: FileRequest, userId: number) => {
        try {
            const done = await loss.run(accept =>
                api(`/file-requests/${r.id}/transfer`, {
                    method: 'POST',
                    body: accept ? { owner_user_id: userId, accept_e2e_loss: true } : { owner_user_id: userId },
                })
            );
            if (!done) {
                return;
            }
            refresh();
            toast.success(t('requests.returned', { title: r.title }));
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    return {
        remove,
        restore,
        copyUrl,
        regenerate,
        downloadZip,
        moveToShared,
        returnToMe,
        /** The confirmation of an operation that end-to-end files would not survive; render it once. */
        lossDialog: loss.dialog,
    };
}
