import { useState, useSyncExternalStore } from 'react';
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
import { CommentText } from '../../components/ReceivedFileList';
import { DetailTime } from '../../components/TimeText';
import { useToast } from '../../components/Toast';
import { formatBytes, formatNumber } from '../../i18n/format';
import { commentFits, commentLength, MAX_COMMENT, normalizeComment } from '../../lib/comment';
import { errorMessage } from '../../lib/errors';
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

type Editing = { file: MyFile; field: 'name' | 'comment' } | null;

/**
 * The files that the uploader sent through the link with token (found by
 * the uploader cookie): name, size, time and comment, with the download,
 * the change of the name and of the comment, and the deletion with 10
 * seconds to undo it. Nothing is shown while there are none.
 */
export function MyFilesSection({ token, access, zone }: { token: string; access: LinkAccess; zone: string }) {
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
            toast.success(t('requestUpload.restored', { name: f.name }));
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
            toast.success(t('requestUpload.deleted', { name: f.name }), {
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
                {files.map(f => (
                    <li key={f.id} className='space-y-2 px-3 py-3'>
                        <div className='flex flex-wrap items-start gap-2'>
                            <div className='min-w-0 flex-1'>
                                <p className='text-sm font-medium break-all' dir='auto'>
                                    {f.name}
                                </p>
                                <p className='text-xs text-muted'>
                                    {formatBytes(f.size, lang)} · <DetailTime value={f.created_at} timeZone={zone} />
                                </p>
                            </div>
                            <div className='flex flex-wrap gap-1'>
                                <a
                                    href={apiURL(`${base}/${f.id}/content`)}
                                    className={buttonClass('secondary', 'sm')}
                                    download
                                    aria-label={t('requestUpload.downloadOf', { name: f.name })}
                                >
                                    <Icon name='download' className='text-base' />
                                    {t('files.download')}
                                </a>
                                <Button
                                    size='sm'
                                    icon='edit'
                                    aria-label={t('requestUpload.renameOf', { name: f.name })}
                                    onClick={() => setEditing({ file: f, field: 'name' })}
                                >
                                    {t('requestUpload.rename')}
                                </Button>
                                <Button
                                    size='sm'
                                    icon='comment'
                                    aria-label={t('requestUpload.editCommentOf', { name: f.name })}
                                    onClick={() => setEditing({ file: f, field: 'comment' })}
                                >
                                    {t('requestUpload.editComment')}
                                </Button>
                                <Button
                                    size='sm'
                                    variant='danger'
                                    icon='delete'
                                    aria-label={t('requestUpload.deleteOf', { name: f.name })}
                                    onClick={() => void remove(f)}
                                >
                                    {t('common.delete')}
                                </Button>
                            </div>
                        </div>
                        {f.comment !== null && f.comment !== '' && (
                            <div className='rounded-md bg-subtle px-3 py-2 text-sm'>
                                <span className='sr-only'>{t('received.columns.comment')}: </span>
                                <CommentText comment={f.comment} />
                            </div>
                        )}
                    </li>
                ))}
            </ul>
            <Pager pages={pages} nextCursor={data.next_cursor} />
            <p className='text-xs text-muted'>{t('requestUpload.myFilesHelp')}</p>
            {editing !== null && (
                <EditDialog
                    key={`${editing.file.id}:${editing.field}`}
                    file={editing.file}
                    field={editing.field}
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
    path,
    access,
    onClose,
    onDone,
}: {
    file: MyFile;
    field: 'name' | 'comment';
    path: string;
    access: LinkAccess;
    onClose: () => void;
    onDone: () => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const toast = useToast();
    const [value, setValue] = useState(field === 'name' ? file.name : (file.comment ?? ''));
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
            const res = await apiFetch<MyFile>(path, {
                method: 'PATCH',
                body: field === 'name' ? { name: value.trim() } : { comment: normalizeComment(value) },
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
