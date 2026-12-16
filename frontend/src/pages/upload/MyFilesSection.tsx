import { useEffect, useState, useSyncExternalStore } from 'react';
import { useTranslation } from 'react-i18next';
import { apiFetch, apiURL, isApiError } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { MyFile, MyFiles } from '../../api/types';
import { Button, buttonClass } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { TextAreaField, TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { Pager, useCursorPages } from '../../components/Pager';
import { E2EDownloadButton } from '../../components/E2EDownloadButton';
import { CommentText } from '../../components/ReceivedFileList';
import { DetailTime } from '../../components/TimeText';
import { useToast } from '../../components/Toast';
import { fromBase64Url, toBase64Url, type Bytes } from '../../crypto/bytes';
import { openComment, sealComment, sealFileMeta } from '../../crypto/envelope';
import { openMeta, type OpenedMeta } from '../../e2e/names';
import { fetchCiphertext } from '../../e2e/save';
import { browserUploaderKeys, pruneUploaderKeys, uploaderKey } from '../../e2e/uploaderKeys';
import { formatBytes, formatNumber } from '../../i18n/format';
import { commentFits, commentLength, MAX_COMMENT, normalizeComment } from '../../lib/comment';
import { errorMessage } from '../../lib/errors';
import { sanitizeFileName } from '../../lib/fileName';
import type { LinkAccess } from './linkAccess';
import { publicRequestKey } from './publicQueue';

let hidden: ReadonlySet<string> = new Set();
const listeners = new Set<() => void>();

function setHidden(next: ReadonlySet<string>): void {
    hidden = next;
    listeners.forEach(l => l());
}

/** Returns the keys ("token/id") of the files deleted on this page and not restored. */
function useHiddenMyFiles(): ReadonlySet<string> {
    return useSyncExternalStore(
        l => {
            listeners.add(l);
            return () => listeners.delete(l);
        },
        () => hidden
    );
}

type Editing = { file: MyFile; field: 'name' | 'comment'; opened: OpenedSent | null } | null;

/** A sent end-to-end file opened with the file key kept on this device. */
interface OpenedSent {
    key: CryptoKey;
    header: Bytes;
    meta: OpenedMeta;
    comment: string;
}

/**
 * Opens the sent end-to-end files with the file keys kept on this device:
 * by file, the opened file, null without a key (or when it does not open),
 * undefined while unknown. With the whole list on one page, the keys of
 * files no longer in it are forgotten.
 */
function useSentKeys(
    token: string,
    files: readonly MyFile[],
    complete: boolean
): (f: MyFile) => OpenedSent | null | undefined {
    const [opened, setOpened] = useState<ReadonlyMap<string, OpenedSent | null>>(new Map());
    const keyOf = (f: MyFile) => `${f.id}:${f.etag}`;
    const wanted = files.filter(f => f.e2e_meta !== null && f.e2e_header !== null && !opened.has(keyOf(f)));
    const wantedKey = wanted.map(keyOf).join(',');
    const ids = complete ? files.map(f => f.id).join(',') : null;
    useEffect(() => {
        const store = browserUploaderKeys();
        if (store === null || ids === null) {
            return;
        }
        const sent = new Set(ids === '' ? [] : ids.split(',').map(Number));
        void pruneUploaderKeys(store, token, sent).catch(() => undefined);
    }, [token, ids]);
    useEffect(() => {
        if (wantedKey === '') {
            return;
        }
        const store = browserUploaderKeys();
        let stop = false;
        void (async () => {
            const next = new Map<string, OpenedSent | null>();
            for (const f of wanted) {
                let value: OpenedSent | null = null;
                try {
                    const key = store === null ? undefined : await uploaderKey(store, token, f.id);
                    if (key !== undefined && f.e2e_header !== null && f.e2e_meta !== null) {
                        const header = fromBase64Url(f.e2e_header);
                        const meta = await openMeta(key, f.e2e_header, f.e2e_meta);
                        const comment =
                            f.e2e_comment === null
                                ? ''
                                : normalizeComment(await openComment(key, header, fromBase64Url(f.e2e_comment)));
                        value = { key, header, meta, comment };
                    }
                } catch {
                    value = null;
                }
                next.set(keyOf(f), value);
            }
            if (!stop) {
                setOpened(old => new Map([...old, ...next]));
            }
        })();
        return () => {
            stop = true;
        };
        // wanted follows wantedKey.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [token, wantedKey]);
    return f => opened.get(keyOf(f));
}

/**
 * The files that the uploader sent through the link with token (found by
 * the uploader cookie): name, size, time and comment, with the download,
 * the change of the name and of the comment, and the deletion with 10
 * seconds to undo it. End-to-end files are opened with the file keys kept
 * on this device; without one, only the deletion is offered. Nothing is
 * shown while there are none.
 */
export function MyFilesSection({
    token,
    access,
    zone,
    e2e,
    blobMax,
}: {
    token: string;
    access: LinkAccess;
    zone: string;
    /** The link takes end-to-end files. */
    e2e: boolean;
    /** The largest end-to-end file saved through a Blob. */
    blobMax: number;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const toast = useToast();
    const pages = useCursorPages(token);
    const base = `/public/requests/${encodeURIComponent(token)}/my-files`;
    const key = `${publicRequestKey(token)}/my-files?cursor=${pages.cursor ?? ''}`;
    const { data, error, refetch } = useQuery<MyFiles>(key, async () => {
        const res = await apiFetch<MyFiles>(base, {
            query: { cursor: pages.cursor },
            headers: access.headers(),
            anonymous: true,
        });
        access.answered(res.headers);
        return res.data;
    });
    const hiddenFiles = useHiddenMyFiles();
    const [editing, setEditing] = useState<Editing>(null);
    const files = (data?.items ?? []).filter(f => f.deleted_at === null && !hiddenFiles.has(`${token}/${f.id}`));
    const sentOf = useSentKeys(token, data?.items ?? [], data !== undefined && pages.page === 1 && !data.next_cursor);
    const nameOf = (f: MyFile) => (f.e2e_meta === null ? f.name : (sentOf(f)?.meta.name ?? t('files.encryptedName')));

    const refresh = () => invalidate(publicRequestKey(token));

    const restore = async (f: MyFile) => {
        try {
            const res = await apiFetch(`${base}/${f.id}/restore`, {
                method: 'POST',
                headers: access.headers(),
                anonymous: true,
            });
            access.answered(res.headers);
            const next = new Set(hidden);
            next.delete(`${token}/${f.id}`);
            setHidden(next);
            refresh();
            toast.success(t('requestUpload.restored', { name: nameOf(f) }));
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    const remove = async (f: MyFile) => {
        try {
            const res = await apiFetch(`${base}/${f.id}`, {
                method: 'DELETE',
                headers: access.headers(),
                anonymous: true,
            });
            access.answered(res.headers);
            setHidden(new Set([...hidden, `${token}/${f.id}`]));
            refresh();
            toast.success(t('requestUpload.deleted', { name: nameOf(f) }), {
                label: t('files.undo'),
                onClick: () => void restore(f),
            });
        } catch (e) {
            toast.error(errorMessage(t, e));
        }
    };

    if (error !== undefined && data === undefined) {
        return isApiError(error, 'not_found') ? null : <LoadError error={error} retry={refetch} />;
    }
    if (data === undefined) {
        return <Skeleton lines={2} />;
    }
    if (files.length === 0 && pages.page === 1 && !data.next_cursor) {
        return null;
    }
    return (
        <section className='space-y-3' aria-labelledby='my-files'>
            <h2 id='my-files' className='text-base font-semibold'>
                {t('requestUpload.myFiles')}
            </h2>
            <ul className='divide-y divide-line rounded-md border border-line'>
                {files.map(f => {
                    const name = nameOf(f);
                    const isE2E = f.e2e_meta !== null;
                    const opened = isE2E ? sentOf(f) : null;
                    const comment = isE2E ? (opened?.comment ?? null) : f.comment;
                    const canEdit = !isE2E || (opened !== null && opened !== undefined);
                    return (
                        <li key={f.id} className='space-y-2 px-3 py-3'>
                            <div className='flex flex-wrap items-start gap-2'>
                                <div className='min-w-0 flex-1'>
                                    <p className='text-sm font-medium break-all' dir='auto'>
                                        {name}
                                    </p>
                                    <p className='text-xs text-muted'>
                                        {formatBytes(opened?.meta.size ?? f.size, lang)} ·{' '}
                                        <DetailTime value={f.created_at} timeZone={zone} />
                                    </p>
                                </div>
                                <div className='flex flex-wrap gap-1'>
                                    {!isE2E && (
                                        <a
                                            href={apiURL(`${base}/${f.id}/content`)}
                                            className={buttonClass('secondary', 'sm')}
                                            download
                                            aria-label={t('requestUpload.downloadOf', { name })}
                                        >
                                            <Icon name='download' className='text-base' />
                                            {t('files.download')}
                                        </a>
                                    )}
                                    {canEdit && (
                                        <>
                                            <Button
                                                size='sm'
                                                icon='edit'
                                                aria-label={t('requestUpload.renameOf', { name })}
                                                onClick={() =>
                                                    setEditing({ file: f, field: 'name', opened: opened ?? null })
                                                }
                                            >
                                                {t('requestUpload.rename')}
                                            </Button>
                                            <Button
                                                size='sm'
                                                icon='comment'
                                                aria-label={t('requestUpload.editCommentOf', { name })}
                                                onClick={() =>
                                                    setEditing({ file: f, field: 'comment', opened: opened ?? null })
                                                }
                                            >
                                                {t('requestUpload.editComment')}
                                            </Button>
                                        </>
                                    )}
                                    <Button
                                        size='sm'
                                        variant='danger'
                                        icon='delete'
                                        aria-label={t('requestUpload.deleteOf', { name })}
                                        onClick={() => void remove(f)}
                                    >
                                        {t('common.delete')}
                                    </Button>
                                </div>
                            </div>
                            {isE2E && opened === null && (
                                <p className='text-xs text-muted'>{t('requestUpload.e2eNoDeviceKey')}</p>
                            )}
                            {isE2E && opened !== null && opened !== undefined && (
                                <E2EDownloadButton
                                    size='sm'
                                    save={{
                                        name: opened.meta.name,
                                        plainSize: opened.meta.size,
                                        cipherSize: f.size,
                                        header: opened.header,
                                        fileKey: opened.key,
                                        fetchCiphertext: signal =>
                                            fetchCiphertext(apiURL(`${base}/${f.id}/content`), {
                                                signal,
                                                headers: access.headers(),
                                            }),
                                        blobMax,
                                    }}
                                />
                            )}
                            {comment !== null && comment !== '' && (
                                <div className='rounded-md bg-subtle px-3 py-2 text-sm'>
                                    <span className='sr-only'>{t('received.columns.comment')}: </span>
                                    <CommentText comment={comment} />
                                </div>
                            )}
                        </li>
                    );
                })}
            </ul>
            <Pager pages={pages} nextCursor={data.next_cursor} />
            <p className='text-xs text-muted'>{t('requestUpload.myFilesHelp')}</p>
            {e2e && <p className='text-xs text-muted'>{t('requestUpload.e2eKeysHelp')}</p>}
            {editing !== null && (
                <EditDialog
                    key={`${editing.file.id}:${editing.field}`}
                    file={editing.file}
                    field={editing.field}
                    opened={editing.opened}
                    path={`${base}/${editing.file.id}`}
                    access={access}
                    onClose={() => setEditing(null)}
                    onDone={() => {
                        setEditing(null);
                        refresh();
                    }}
                />
            )}
        </section>
    );
}

/** Changes the name or the comment of a sent file, with the ETag of the list. */
function EditDialog({
    file,
    field,
    opened,
    path,
    access,
    onClose,
    onDone,
}: {
    file: MyFile;
    field: 'name' | 'comment';
    /** The opened end-to-end file, whose envelopes are made again with its key. */
    opened: OpenedSent | null;
    path: string;
    access: LinkAccess;
    onClose: () => void;
    onDone: () => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const toast = useToast();
    const [value, setValue] = useState(
        opened !== null
            ? field === 'name'
                ? opened.meta.name
                : opened.comment
            : field === 'name'
              ? file.name
              : (file.comment ?? '')
    );
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const valid = field === 'name' ? value.trim() !== '' : commentFits(value);

    const submit = async () => {
        if (!valid) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const body =
                opened === null
                    ? field === 'name'
                        ? { name: value.trim() }
                        : { comment: normalizeComment(value) }
                    : field === 'name'
                      ? {
                            e2e_meta: toBase64Url(
                                await sealFileMeta(opened.key, opened.header, {
                                    name: sanitizeFileName(value.trim()),
                                    type: opened.meta.type,
                                    size: opened.meta.size,
                                })
                            ),
                        }
                      : {
                            e2e_comment: toBase64Url(
                                await sealComment(opened.key, opened.header, normalizeComment(value))
                            ),
                        };
            const res = await apiFetch<MyFile>(path, {
                method: 'PATCH',
                body,
                ifMatch: file.etag,
                headers: access.headers(),
                anonymous: true,
            });
            access.answered(res.headers);
            toast.success(field === 'name' ? t('requestUpload.renamed') : t('requestUpload.commentSaved'));
            onDone();
        } catch (e) {
            setError(errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open
            title={field === 'name' ? t('requestUpload.rename') : t('requestUpload.editComment')}
            onClose={onClose}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy} disabled={!valid}>
                        {t('common.save')}
                    </Button>
                </>
            }
        >
            {field === 'name' ? (
                <TextField
                    label={t('files.columns.name')}
                    value={value}
                    dir='auto'
                    autoComplete='off'
                    onChange={e => setValue(e.currentTarget.value)}
                    error={value.trim() === '' ? t('validation.required') : null}
                />
            ) : (
                <TextAreaField
                    label={t('received.columns.comment')}
                    value={value}
                    rows={4}
                    dir='auto'
                    onChange={e => setValue(e.currentTarget.value)}
                    description={t('requestUpload.commentCount', {
                        length: formatNumber(commentLength(value), lang),
                        limit: formatNumber(MAX_COMMENT, lang),
                    })}
                    error={valid ? null : t('validation.tooLong', { limit: formatNumber(MAX_COMMENT, lang) })}
                />
            )}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
