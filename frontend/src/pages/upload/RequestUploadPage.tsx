import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { useParams } from 'react-router';
import { apiFetch, isApiError } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { MyFile, PublicRequest, PublicRequestLocked, RequestUnlocked } from '../../api/types';
import { Button } from '../../components/Button';
import { TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { ProgressBar } from '../../components/ProgressBar';
import { CARD, FOCUS_RING } from '../../components/styles';
import { DetailTime, RelativeTime } from '../../components/TimeText';
import { e2eCryptoAvailable } from '../../e2e/save';
import { browserUploaderKeys, pruneUploaderKeys } from '../../e2e/uploaderKeys';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { useNow } from '../../hooks/useNow';
import { browserTimeZone, formatBytes, formatDuration, formatNumber } from '../../i18n/format';
import { errorMessage, uploadErrorMessage } from '../../lib/errors';
import type { QueueView, RowError, RowView } from '../../uploads/queue';
import { linkAccess, type LinkAccess } from './linkAccess';
import { MyFilesSection } from './MyFilesSection';
import { publicQueue, publicRequestKey, usePublicQueue } from './publicQueue';
import { SendForm } from './SendForm';

const ICON_BUTTON = `rounded p-1 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`;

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

/** The password form of a link with an access password. */
function UnlockForm({ token, access }: { token: string; access: LinkAccess }) {
    const { t } = useTranslation();
    const [password, setPassword] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const submit = async () => {
        if (password === '') {
            setError(t('download.passwordRequired'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const res = await apiFetch<RequestUnlocked>(`/public/requests/${encodeURIComponent(token)}/unlock`, {
                method: 'POST',
                body: { password },
                anonymous: true,
            });
            access.keep(res.data.acceptance_token);
            invalidate(publicRequestKey(token));
        } catch (e) {
            setError(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <form
            noValidate
            className='space-y-4'
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
        >
            {access.relocked() ? (
                <InlineAlert tone='warning'>{t('requestUpload.relocked')}</InlineAlert>
            ) : (
                <p className='flex items-center gap-2 text-sm'>
                    <Icon name='lock' className='text-xl text-muted' />
                    {t('requestUpload.locked')}
                </p>
            )}
            <TextField
                label={t('requests.form.password')}
                type='password'
                autoComplete='off'
                value={password}
                onChange={e => setPassword(e.currentTarget.value)}
                error={error}
                autoFocus
            />
            <Button variant='primary' type='submit' busy={busy} icon='lock_open'>
                {t('download.unlock')}
            </Button>
        </form>
    );
}

/** One upload of the queue of the page: its state and progress, with cancel, retry and removal. */
function QueueRow({ row, token }: { row: RowView<MyFile>; token: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const queue = publicQueue(token);
    const percent = row.size === 0 ? (row.state === 'done' ? 100 : 0) : Math.floor((row.sent / row.size) * 100);
    const state =
        row.state === 'waiting' && row.limited ? t('upload.state.waitingLimit') : t(`upload.state.${row.state}`);
    return (
        <li className='space-y-1 px-3 py-2'>
            <div className='flex items-start gap-2'>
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
                        <span> · {formatBytes(row.size, lang)}</span>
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
                            <Icon name='refresh' className='text-lg' />
                        </button>
                    )}
                    {row.state !== 'done' && row.state !== 'cancelled' && row.state !== 'failed' && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.cancelFile', { name: row.name })}
                            onClick={() => queue.cancel(row.id)}
                        >
                            <Icon name='close' className='text-lg' />
                        </button>
                    )}
                    {(row.state === 'cancelled' || row.state === 'failed') && (
                        <button
                            type='button'
                            className={ICON_BUTTON}
                            aria-label={t('upload.removeFile', { name: row.name })}
                            onClick={() => queue.remove(row.id)}
                        >
                            <Icon name='delete_sweep' className='text-lg' />
                        </button>
                    )}
                </div>
            </div>
            {(row.state === 'uploading' || row.state === 'paused' || row.state === 'completing') && (
                <ProgressBar value={row.sent} max={row.size} label={t('upload.progressOf', { name: row.name })} />
            )}
            {row.error !== null && <p className='text-xs text-danger'>{rowErrorMessage(t, row.error)}</p>}
        </li>
    );
}

/** The uploads of the page with the notice of the rate limit and the summary of the sent files. */
function QueueSection({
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
    const finished = !view.active;
    const wait = view.rateLimitedUntil === null ? 0 : Math.max(view.rateLimitedUntil - now, 0);
    return (
        <section className='space-y-3' aria-labelledby='request-queue'>
            <h2 id='request-queue' className='text-base font-semibold'>
                {t('requestUpload.queue')}
            </h2>
            {wait > 0 && (
                <InlineAlert tone='warning' live>
                    {t('requestUpload.rateLimited', {
                        duration: formatDuration(Math.ceil(wait / 60_000) * 60, i18n.language) ?? '',
                    })}
                </InlineAlert>
            )}
            <ul className='divide-y divide-line rounded-md border border-line'>
                {view.rows.map(r => (
                    <QueueRow key={r.id} row={r} token={token} />
                ))}
            </ul>
            {finished && done > 0 && (
                <div className='flex flex-wrap items-center gap-3'>
                    <p role='status' className='text-sm font-medium text-success'>
                        {t('requestUpload.sent', { count: done, value: formatNumber(done, i18n.language) })}
                    </p>
                    {onMore !== null && (
                        <Button size='sm' icon='add' onClick={onMore}>
                            {t('requestUpload.sendMore')}
                        </Button>
                    )}
                </div>
            )}
            {view.active && <p className='text-xs text-muted'>{t('requestUpload.keepOpen')}</p>}
        </section>
    );
}

/** The link after the password (or without one): the conditions, the sending and the sent files. */
function OpenRequest({ request, token, access }: { request: PublicRequest; token: string; access: LinkAccess }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const zone = browserTimeZone() ?? 'UTC';
    const view = usePublicQueue(token);
    const running = view.rows.filter(r => r.state !== 'done' && r.state !== 'failed' && r.state !== 'cancelled');
    const slots = request.remaining_files === null ? null : Math.max(request.remaining_files - running.length, 0);
    // After a batch is sent the summary replaces the form until "Send more" clears it.
    const sentAll = !view.active && view.rows.some(r => r.state === 'done');

    const e2eReady = request.e2e && request.e2e_key !== null && e2eCryptoAvailable();
    const canSend = !request.e2e || e2eReady;
    return (
        <div className='space-y-6'>
            {request.note !== '' && (
                <p className='text-sm whitespace-pre-wrap break-words' dir='auto'>
                    {request.note}
                </p>
            )}
            <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm'>
                <dt className='text-muted'>{t('requestUpload.owner')}</dt>
                <dd className='break-words' dir='auto'>
                    {request.owner_name}
                </dd>
                <dt className='text-muted'>{t('requestUpload.until')}</dt>
                <dd>
                    {request.expires_at === null ? (
                        t('files.noExpiry')
                    ) : (
                        <>
                            <RelativeTime value={request.expires_at} timeZone={zone} />
                            <span className='block text-xs text-muted'>
                                <DetailTime value={request.expires_at} timeZone={zone} />
                            </span>
                        </>
                    )}
                </dd>
                <dt className='text-muted'>{t('requestUpload.maxFileBytes')}</dt>
                <dd>
                    {request.max_file_bytes === null
                        ? t('limits.unlimited')
                        : formatBytes(request.max_file_bytes, lang)}
                </dd>
                <dt className='text-muted'>{t('requestUpload.remaining')}</dt>
                <dd>
                    {request.remaining_files === null
                        ? t('limits.unlimited')
                        : t('requests.files', {
                              count: request.remaining_files,
                              value: formatNumber(request.remaining_files, lang),
                          })}
                </dd>
            </dl>
            {request.server_encryption && (
                <p className='flex items-center gap-2 text-sm text-muted'>
                    <Icon name='lock' className='text-base' />
                    {t('requestUpload.encrypted')}
                </p>
            )}
            {request.e2e &&
                (!e2eCryptoAvailable() ? (
                    <InlineAlert tone='warning'>{t('requestUpload.e2eUnsupported')}</InlineAlert>
                ) : request.e2e_key === null ? (
                    <InlineAlert tone='warning'>{t('requestUpload.e2eNoKey')}</InlineAlert>
                ) : (
                    <div className='space-y-1'>
                        <p className='flex items-center gap-2 text-sm text-muted'>
                            <Icon name='enhanced_encryption' className='text-base' />
                            {t('requestUpload.e2e')}
                        </p>
                        {browserUploaderKeys() === null && (
                            <p className='text-xs text-warning'>{t('requestUpload.e2eNoStorage')}</p>
                        )}
                    </div>
                ))}
            {request.remaining_files === 0 ? (
                <InlineAlert tone='info'>{t('requestUpload.full')}</InlineAlert>
            ) : (
                canSend && !sentAll && <SendForm request={request} queue={publicQueue(token)} slots={slots} />
            )}
            <QueueSection
                view={view}
                token={token}
                onMore={request.remaining_files !== 0 ? () => publicQueue(token).clearDone() : null}
            />
            {/* Asking for the files of a visitor without any counts as a guess on the server. */}
            {request.has_my_files && (
                <MyFilesSection
                    token={token}
                    access={access}
                    zone={zone}
                    e2e={request.e2e}
                    blobMax={request.e2e_blob_max_bytes}
                />
            )}
            <p className='text-xs text-muted'>{t('download.timeZoneNote', { zone })}</p>
        </div>
    );
}

/**
 * /r/:token: the upload page of a file request link for anyone who knows
 * the URL. A link with an access password shows only the site name, its
 * title and the password field until it is unlocked. A link that does not
 * accept files shows one notice whatever the reason. Times are in the time
 * zone of the browser.
 */
export function RequestUploadPage() {
    const { t } = useTranslation();
    const { token = '' } = useParams();
    const [access] = useState(() => linkAccess(token));
    const { data, error, refetch } = useQuery<PublicRequest | PublicRequestLocked>(
        token === '' ? null : publicRequestKey(token),
        async () => {
            const res = await apiFetch<PublicRequest | PublicRequestLocked>(
                `/public/requests/${encodeURIComponent(token)}`,
                { headers: access.headers(), anonymous: true }
            );
            if (res.data.password_required) {
                access.locked();
            } else {
                access.answered(res.headers);
            }
            return res.data;
        }
    );
    useDocumentTitle(data?.title ?? t('page.requestUpload'));
    // The file keys kept for a link that is gone are of no use any more.
    const gone = error !== undefined && isApiError(error, 'not_found');
    useEffect(() => {
        const store = gone ? browserUploaderKeys() : null;
        if (store !== null) {
            void pruneUploaderKeys(store, token, null).catch(() => undefined);
        }
    }, [gone, token]);

    let body;
    if (error !== undefined && data === undefined) {
        body = isApiError(error, 'not_found') ? (
            <InlineAlert tone='warning'>{t('requestUpload.unavailable')}</InlineAlert>
        ) : isApiError(error, 'rate_limited') ? (
            <InlineAlert tone='danger'>{errorMessage(t, error)}</InlineAlert>
        ) : (
            <LoadError error={error} retry={refetch} />
        );
    } else if (data === undefined) {
        body = <Skeleton lines={4} />;
    } else if (data.password_required) {
        body = <UnlockForm token={token} access={access} />;
    } else {
        body = <OpenRequest request={data} token={token} access={access} />;
    }
    return (
        <>
            {data !== undefined && (
                <header className='mb-6'>
                    <p className='text-sm text-muted'>{data.site_name}</p>
                    <h1 className='text-2xl font-semibold tracking-tight break-words' dir='auto'>
                        {data.title}
                    </h1>
                </header>
            )}
            {data === undefined && (
                <h1 className='mb-6 text-2xl font-semibold tracking-tight'>{t('page.requestUpload')}</h1>
            )}
            <div className={`p-5 ${CARD}`}>{body}</div>
        </>
    );
}
