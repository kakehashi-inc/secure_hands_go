import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import type { MyFile } from '../../api/types';
import { Button } from '../../components/Button';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { ProgressBar } from '../../components/ProgressBar';
import { ICON_BUTTON } from '../../components/styles';
import { useNow } from '../../hooks/useNow';
import { formatBytes, formatDuration, formatNumber } from '../../i18n/format';
import { uploadErrorMessage } from '../../lib/errors';
import type { QueueView, RowError, RowView } from '../../uploads/queue';
import { publicQueue } from './publicQueue';

/** Returns the message of a failed upload through a link. */
function rowErrorMessage(t: TFunction, error: RowError): string {
    if (error.kind === 'api' && error.error.code === 'not_found') {
        return t('requestUpload.unavailable');
    }
    if (error.kind === 'api' && error.error.code === 'request_full') {
        return t('requestUpload.full');
    }
    return uploadErrorMessage(t, error, false);
}

/** One upload: its state and progress, with cancel, retry and removal. */
function QueueRow({ row, token }: { row: RowView<MyFile>; token: string }) {
    const { t, i18n } = useTranslation();
    const queue = publicQueue(token);
    const percent = row.size === 0 ? (row.state === 'done' ? 100 : 0) : Math.floor((row.sent / row.size) * 100);
    const state =
        row.state === 'waiting' && row.limited ? t('upload.state.waitingLimit') : t(`upload.state.${row.state}`);
    const tone =
        row.state === 'failed'
            ? 'font-medium text-danger'
            : row.state === 'done'
              ? 'font-medium text-success'
              : undefined;
    const stopped = row.state === 'cancelled' || row.state === 'failed';
    return (
        <li className='space-y-1 py-3'>
            <div className='flex items-start gap-2'>
                <div className='min-w-0 flex-1'>
                    <p className='truncate text-base font-medium' dir='auto' title={row.name}>
                        {row.name}
                    </p>
                    <p className='text-sm text-muted'>
                        <span className={tone}>{state}</span>
                        <span> · {formatBytes(row.size, i18n.language)}</span>
                        {row.state === 'uploading' && <span> · {t('upload.percent', { percent })}</span>}
                    </p>
                </div>
                <div className='flex shrink-0 items-center'>
                    {row.state === 'failed' && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.retryFile', { name: row.name })}
                            onClick={() => queue.retry(row.id)}
                        >
                            <Icon name='refresh' className='text-xl' />
                        </button>
                    )}
                    {row.state !== 'done' && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t(stopped ? 'upload.removeFile' : 'upload.cancelFile', { name: row.name })}
                            onClick={() => (stopped ? queue.remove(row.id) : queue.cancel(row.id))}
                        >
                            <Icon name='close' className='text-xl' />
                        </button>
                    )}
                </div>
            </div>
            {(row.state === 'uploading' || row.state === 'paused' || row.state === 'completing') && (
                <ProgressBar value={row.sent} max={row.size} label={t('upload.progressOf', { name: row.name })} />
            )}
            {row.error !== null && <p className='text-sm text-danger'>{rowErrorMessage(t, row.error)}</p>}
        </li>
    );
}

/**
 * The uploads through the link with token: each with its progress while
 * they run, with the notice of the rate limit. Once they are over, the
 * number of the files that were sent stands out, and only the files that
 * were not sent stay in the list. onMore offers to send more files.
 */
export function SendQueue({
    view,
    token,
    onMore,
}: {
    view: QueueView<MyFile>;
    token: string;
    onMore: (() => void) | null;
}) {
    const { t, i18n } = useTranslation();
    const now = useNow();
    if (view.rows.length === 0) {
        return null;
    }
    const done = view.rows.filter(r => r.state === 'done').length;
    const rows = view.active ? view.rows : view.rows.filter(r => r.state !== 'done');
    const wait = view.rateLimitedUntil === null ? 0 : Math.max(view.rateLimitedUntil - now, 0);
    return (
        <>
            {!view.active && done > 0 && (
                <div className='flex flex-col items-center gap-5'>
                    <p role='status' className='flex flex-col items-center gap-2 text-xl font-semibold'>
                        <Icon name='check_circle' className='text-6xl text-success' />
                        {t('requestUpload.sent', { count: done, value: formatNumber(done, i18n.language) })}
                    </p>
                    {onMore !== null && <Button onClick={onMore}>{t('requestUpload.sendMore')}</Button>}
                </div>
            )}
            {rows.length > 0 && (
                <section className='w-full space-y-3 text-left' aria-labelledby='request-queue'>
                    <h2 id='request-queue' className={view.active ? 'text-lg font-semibold' : 'sr-only'}>
                        {t('requestUpload.queue')}
                    </h2>
                    {wait > 0 && (
                        <InlineAlert tone='warning' live>
                            {t('requestUpload.rateLimited', {
                                duration: formatDuration(Math.ceil(wait / 60_000) * 60, i18n.language) ?? '',
                            })}
                        </InlineAlert>
                    )}
                    <ul className='divide-y divide-line border-y border-line'>
                        {rows.map(r => (
                            <QueueRow key={r.id} row={r} token={token} />
                        ))}
                    </ul>
                    {view.active && <p className='text-sm text-muted'>{t('requestUpload.keepOpen')}</p>}
                </section>
            )}
        </>
    );
}
