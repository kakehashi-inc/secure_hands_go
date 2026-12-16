import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import type { FileItem } from '../api/types';
import { formatBytes, formatDuration } from '../i18n/format';
import { uploadErrorMessage } from '../lib/errors';
import { mimeCategory, typeIcon } from '../lib/fileState';
import { encodeLinkKey } from '../crypto/envelope';
import { linkWithKey } from '../e2e/linkKey';
import { joinLinks } from '../lib/share';
import { isAdmin, useMe } from '../session/session';
import type { RowView } from '../uploads/queue';
import {
    setQueuePanelOpen,
    startUploadPageHooks,
    uploadQueue,
    useQueuePanelOpen,
    useUploadParallel,
    useUploadQueue,
} from '../uploads/uploadQueue';
import { Icon } from './Icon';
import { ProgressBar } from './ProgressBar';
import { ShareDialog, type ShareE2E } from './ShareDialog';
import { FOCUS_RING } from './styles';
import { useToast, useToastDock } from './Toast';

const ICON_BUTTON = `rounded p-1 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`;

/** Returns the link of an uploaded row: with the file key in #k= for an end-to-end upload. */
export function rowLink(row: RowView): string | null {
    const url = row.file?.share_url ?? null;
    if (url === null || row.e2e === null) {
        return url;
    }
    return linkWithKey(url, encodeLinkKey(row.e2e.fileKey));
}

/** Returns what the share dialog of an end-to-end row needs, or undefined. */
function rowShare(row: RowView): ShareE2E | undefined {
    if (row.e2e === null) {
        return undefined;
    }
    return { name: row.name, linkKey: encodeLinkKey(row.e2e.fileKey), once: !row.e2e.hasEnvelope };
}

function QueueRow({ row, onShare }: { row: RowView; onShare: (f: FileItem, e2e?: ShareE2E) => void }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const lang = i18n.language;
    const percent = row.size === 0 ? (row.state === 'done' ? 100 : 0) : Math.floor((row.sent / row.size) * 100);
    const state =
        row.state === 'waiting' && row.limited ? t('upload.state.waitingLimit') : t(`upload.state.${row.state}`);
    const details = [
        formatBytes(row.size, lang),
        row.state === 'uploading' || row.state === 'paused' ? t('upload.percent', { percent }) : null,
        row.speed !== null ? t('upload.speed', { speed: formatBytes(row.speed, lang) }) : null,
        row.remaining !== null
            ? t('upload.remaining', { duration: formatDuration(row.remaining, lang) ?? t('upload.underMinute') })
            : null,
    ].filter((d): d is string => d !== null);
    const copy = (url: string) => {
        navigator.clipboard.writeText(url).then(
            () => toast.success(t('common.copied')),
            () => toast.error(t('common.copyFailed'))
        );
    };
    return (
        <li className='space-y-1 px-3 py-2'>
            <div className='flex items-start gap-2'>
                <Icon name={typeIcon(mimeCategory(row.type))} className='mt-0.5 text-lg text-muted' />
                <div className='min-w-0 flex-1'>
                    <p className='truncate text-sm font-medium' dir='auto' title={row.name}>
                        {row.name}
                    </p>
                    <p className='text-xs text-muted'>
                        <span
                            className={
                                row.state === 'failed'
                                    ? 'font-medium text-danger'
                                    : row.state === 'done'
                                      ? 'font-medium text-success'
                                      : ''
                            }
                        >
                            {state}
                        </span>
                        {details.length > 0 && <span> · {details.join(' · ')}</span>}
                    </p>
                </div>
                <div className='flex shrink-0 items-center'>
                    {(row.state === 'uploading' || row.state === 'waiting') && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.pauseFile', { name: row.name })}
                            onClick={() => uploadQueue.pause(row.id)}
                        >
                            <Icon name='pause' className='text-lg' />
                        </button>
                    )}
                    {row.state === 'paused' && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.resumeFile', { name: row.name })}
                            onClick={() => uploadQueue.resume(row.id)}
                        >
                            <Icon name='play_arrow' className='text-lg' />
                        </button>
                    )}
                    {row.state === 'failed' && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.retryFile', { name: row.name })}
                            onClick={() => uploadQueue.retry(row.id)}
                        >
                            <Icon name='refresh' className='text-lg' />
                        </button>
                    )}
                    {row.state === 'done' && row.file?.share_url && (
                        <>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                aria-label={t('upload.copyLink', { name: row.name })}
                                onClick={() => copy(rowLink(row) ?? '')}
                            >
                                <Icon name='content_copy' className='text-lg' />
                            </button>
                            <button
                                type='button'
                                className={ICON_BUTTON}
                                aria-label={t('upload.shareFile', { name: row.name })}
                                onClick={() => row.file && onShare(row.file, rowShare(row))}
                            >
                                <Icon name='share' className='text-lg' />
                            </button>
                        </>
                    )}
                    {row.state !== 'done' && row.state !== 'cancelled' && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.cancelFile', { name: row.name })}
                            onClick={() => uploadQueue.cancel(row.id)}
                        >
                            <Icon name='close' className='text-lg' />
                        </button>
                    )}
                    {(row.state === 'cancelled' || row.state === 'failed') && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.removeFile', { name: row.name })}
                            onClick={() => uploadQueue.remove(row.id)}
                        >
                            <Icon name='delete_sweep' className='text-lg' />
                        </button>
                    )}
                </div>
            </div>
            {(row.state === 'uploading' || row.state === 'paused' || row.state === 'completing') && (
                <ProgressBar value={row.sent} max={row.size} label={t('upload.progressOf', { name: row.name })} />
            )}
            {row.error !== null && (
                <p className='text-xs text-danger'>{uploadErrorMessage(t, row.error, isAdmin(me))}</p>
            )}
            {row.limited && <p className='text-xs text-muted'>{t('upload.limitedNote')}</p>}
            {row.state === 'done' && row.e2e !== null && !row.e2e.hasEnvelope && (
                <p className='text-xs text-warning'>{t('upload.e2eOnce')}</p>
            )}
        </li>
    );
}

/**
 * The upload queue at the bottom right of the signed-in pages (bottom
 * center below the lg width), under the toasts. It can be minimized and
 * stays while the user moves between pages; it also starts the page hooks
 * of the queue (cancelling what an earlier page left, and what this page
 * leaves when it goes away) and keeps the number of chunks sent at once at
 * the setting of the site.
 */
export function UploadQueuePanel() {
    const { t, i18n } = useTranslation();
    const toast = useToast();
    const dock = useToastDock();
    const view = useUploadQueue();
    const open = useQueuePanelOpen();
    const [share, setShare] = useState<{ file: FileItem; e2e?: ShareE2E } | null>(null);

    useEffect(startUploadPageHooks, []);
    useUploadParallel();

    if (dock === null || view.total === 0) {
        return share === null ? null : <ShareDialog file={share.file} e2e={share.e2e} onClose={() => setShare(null)} />;
    }
    const paused = view.rows.some(r => r.state === 'paused');
    const running = view.rows.some(r => r.state === 'waiting' || r.state === 'uploading');
    const doneLinks = view.rows.filter(r => r.state === 'done').map(rowLink);
    const summary =
        view.remaining !== null && view.active
            ? t('upload.summaryRemaining', {
                  done: view.done,
                  total: view.total,
                  duration: formatDuration(view.remaining, i18n.language) ?? t('upload.underMinute'),
              })
            : t('upload.summary', { done: view.done, total: view.total });

    const copyAll = () => {
        const { text } = joinLinks(doneLinks);
        navigator.clipboard.writeText(text).then(
            () => toast.success(t('upload.copiedLinks', { count: doneLinks.length })),
            () => toast.error(t('common.copyFailed'))
        );
    };

    const panel = (
        <section
            aria-label={t('upload.queue')}
            className='pointer-events-auto w-full overflow-hidden rounded-lg border border-line bg-surface text-ink shadow-xl'
        >
            <div className='flex items-center gap-2 border-b border-line px-3 py-2'>
                <Icon name={view.active ? 'cloud_upload' : 'cloud_done'} className='text-xl text-accent' />
                <p className='min-w-0 flex-1 truncate text-sm font-medium' aria-live='polite'>
                    {summary}
                </p>
                <button
                    type='button'
                    className={ICON_BUTTON}
                    aria-expanded={open}
                    aria-label={open ? t('upload.minimize') : t('upload.expand')}
                    onClick={() => setQueuePanelOpen(!open)}
                >
                    <Icon name={open ? 'expand_more' : 'expand_less'} className='text-xl' />
                </button>
            </div>
            {open && (
                <>
                    <div className='flex flex-wrap gap-x-3 gap-y-1 border-b border-line px-3 py-1.5 text-xs'>
                        {running && (
                            <button
                                type='button'
                                className={`rounded text-accent hover:underline ${FOCUS_RING}`}
                                onClick={() => uploadQueue.pauseAll()}
                            >
                                {t('upload.pauseAll')}
                            </button>
                        )}
                        {paused && (
                            <button
                                type='button'
                                className={`rounded text-accent hover:underline ${FOCUS_RING}`}
                                onClick={() => uploadQueue.resumeAll()}
                            >
                                {t('upload.resumeAll')}
                            </button>
                        )}
                        {doneLinks.length > 0 && (
                            <>
                                <button
                                    type='button'
                                    className={`rounded text-accent hover:underline ${FOCUS_RING}`}
                                    onClick={copyAll}
                                >
                                    {t('upload.copyAllLinks')}
                                </button>
                                <button
                                    type='button'
                                    className={`rounded text-accent hover:underline ${FOCUS_RING}`}
                                    onClick={() => uploadQueue.clearDone()}
                                >
                                    {t('upload.clearDone')}
                                </button>
                            </>
                        )}
                    </div>
                    <ul className='max-h-72 divide-y divide-line overflow-y-auto'>
                        {view.rows.map(row => (
                            <QueueRow key={row.id} row={row} onShare={(file, e2e) => setShare({ file, e2e })} />
                        ))}
                    </ul>
                    {view.active && (
                        <p className='border-t border-line px-3 py-1.5 text-xs text-muted'>
                            {t('upload.leaveWarning')}
                        </p>
                    )}
                </>
            )}
        </section>
    );
    return (
        <>
            {createPortal(panel, dock)}
            {share !== null && <ShareDialog file={share.file} e2e={share.e2e} onClose={() => setShare(null)} />}
        </>
    );
}
