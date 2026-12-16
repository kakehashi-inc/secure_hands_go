import { useId, useRef, useState, type DragEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { MyFile, PublicRequest } from '../../api/types';
import { Button } from '../../components/Button';
import { TextAreaField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { FOCUS_RING } from '../../components/styles';
import { formatBytes, formatNumber } from '../../i18n/format';
import { SHC1_CHUNK_SIZE, shc1StoredSize } from '../../crypto/shc1';
import { prepareE2EUpload } from '../../e2e/upload';
import { commentFits, commentLength, MAX_COMMENT, normalizeComment } from '../../lib/comment';
import { mimeCategory, typeIcon } from '../../lib/fileState';
import { collectDropped } from '../../uploads/drop';
import type { UploadQueue } from '../../uploads/queue';

const ICON_BUTTON = `rounded-md p-1.5 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`;

/** A file chosen to send with its comment. */
interface Staged {
    key: number;
    file: File;
    comment: string;
}

/**
 * The files chosen on the upload page of a link before they are sent: the
 * drop zone and the file choice (folders are left out), a comment for each
 * file, one comment for all of them, and the send button. slots is how
 * many more files the link takes (null for no limit). For an end-to-end
 * link each file, its name and its comment are encrypted in the browser
 * and its file key is wrapped with the public key of the link; the size
 * limit applies to the ciphertext.
 */
export function SendForm({
    request,
    queue,
    slots,
}: {
    request: PublicRequest;
    queue: UploadQueue<MyFile>;
    slots: number | null;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const input = useRef<HTMLInputElement>(null);
    const nextKey = useRef(1);
    const hintId = useId();
    const [staged, setStaged] = useState<Staged[]>([]);
    const [sameComment, setSameComment] = useState('');
    const [dragging, setDragging] = useState(false);
    const [notes, setNotes] = useState<string[]>([]);
    const maxBytes = request.max_file_bytes;
    const linkKey = request.e2e ? request.e2e_key : null;

    const add = (files: readonly File[], folders = 0) => {
        const next: string[] = [];
        if (folders > 0) {
            next.push(t('upload.foldersSkipped', { count: folders }));
        }
        const sizeOf = (f: File) => (linkKey !== null ? shc1StoredSize(f.size, SHC1_CHUNK_SIZE) : f.size);
        const fits = maxBytes === null ? files : files.filter(f => sizeOf(f) <= maxBytes);
        if (maxBytes !== null && fits.length < files.length) {
            next.push(
                t('requestUpload.tooLargeSkipped', {
                    count: files.length - fits.length,
                    limit: formatBytes(maxBytes, lang),
                })
            );
        }
        setNotes(next);
        setStaged(list => [...list, ...fits.map(file => ({ key: nextKey.current++, file, comment: '' }))]);
    };

    const onDrop = (e: DragEvent<HTMLDivElement>) => {
        e.preventDefault();
        setDragging(false);
        const items = e.dataTransfer.items;
        if (items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
            const { files, folders } = collectDropped(items);
            add(files, folders);
        } else {
            add([...e.dataTransfer.files]);
        }
    };

    const overSlots = slots !== null && staged.length > slots;
    const badComment = staged.some(s => !commentFits(s.comment));
    const canSend = staged.length > 0 && !overSlots && !badComment;

    const send = () => {
        if (!canSend) {
            return;
        }
        for (const s of staged) {
            const comment = normalizeComment(s.comment);
            if (linkKey === null) {
                queue.add([s.file], { comment });
            } else {
                const owner = {
                    kind: 'request',
                    requestKeyId: linkKey.request_key_id,
                    publicKey: linkKey.public_key,
                } as const;
                queue.add([s.file], { comment }, file => prepareE2EUpload(file, owner, comment));
            }
        }
        setStaged([]);
        setSameComment('');
        setNotes([]);
    };

    return (
        <div className='space-y-4'>
            <div
                onDragOver={e => {
                    e.preventDefault();
                    e.dataTransfer.dropEffect = 'copy';
                    setDragging(true);
                }}
                onDragLeave={() => setDragging(false)}
                onDrop={onDrop}
                aria-describedby={hintId}
                className={`flex flex-col items-center justify-center gap-3 rounded-lg border-2 border-dashed px-6 py-10 text-center transition-colors ${
                    dragging ? 'border-accent bg-accent-soft' : 'border-line-strong'
                }`}
            >
                <Icon name='cloud_upload' className='text-4xl text-muted' />
                <p className='text-sm'>{t('upload.dropHere')}</p>
                <Button variant='primary' icon='upload_file' onClick={() => input.current?.click()}>
                    {t('upload.choose')}
                </Button>
                <input
                    ref={input}
                    type='file'
                    multiple
                    hidden
                    data-testid='request-upload-input'
                    onChange={e => {
                        add([...(e.currentTarget.files ?? [])]);
                        e.currentTarget.value = '';
                    }}
                />
                <p id={hintId} className='text-xs text-muted'>
                    {t('requestUpload.noFolders')}
                </p>
            </div>
            {notes.length > 0 && (
                <p role='status' className='text-sm text-warning'>
                    {notes.join(' ')}
                </p>
            )}

            {staged.length > 0 && (
                <section className='space-y-3' aria-labelledby={`${hintId}-staged`}>
                    <h2 id={`${hintId}-staged`} className='text-base font-semibold'>
                        {t('requestUpload.staged', {
                            count: staged.length,
                            value: formatNumber(staged.length, lang),
                        })}
                    </h2>
                    <div className='space-y-2 rounded-md bg-subtle p-3'>
                        <TextAreaField
                            label={t('requestUpload.sameComment')}
                            rows={2}
                            dir='auto'
                            value={sameComment}
                            onChange={e => setSameComment(e.currentTarget.value)}
                            error={
                                commentFits(sameComment)
                                    ? null
                                    : t('validation.tooLong', { limit: formatNumber(MAX_COMMENT, lang) })
                            }
                        />
                        <Button
                            size='sm'
                            icon='done_all'
                            disabled={!commentFits(sameComment)}
                            onClick={() => setStaged(list => list.map(s => ({ ...s, comment: sameComment })))}
                        >
                            {t('requestUpload.applyToAll')}
                        </Button>
                    </div>
                    <ul className='divide-y divide-line rounded-md border border-line'>
                        {staged.map(s => (
                            <li key={s.key} className='space-y-2 px-3 py-3'>
                                <div className='flex items-start gap-2'>
                                    <Icon
                                        name={typeIcon(mimeCategory(s.file.type))}
                                        className='mt-0.5 text-lg text-muted'
                                    />
                                    <div className='min-w-0 flex-1'>
                                        <p className='text-sm font-medium break-all' dir='auto'>
                                            {s.file.name}
                                        </p>
                                        <p className='text-xs text-muted'>{formatBytes(s.file.size, lang)}</p>
                                    </div>
                                    <button
                                        type='button'
                                        className={ICON_BUTTON}
                                        aria-label={t('requestUpload.removeStaged', { name: s.file.name })}
                                        onClick={() => setStaged(list => list.filter(x => x.key !== s.key))}
                                    >
                                        <Icon name='close' className='text-lg' />
                                    </button>
                                </div>
                                <TextAreaField
                                    label={t('requestUpload.commentOf', { name: s.file.name })}
                                    rows={2}
                                    dir='auto'
                                    value={s.comment}
                                    onChange={e => {
                                        const comment = e.currentTarget.value;
                                        setStaged(list => list.map(x => (x.key === s.key ? { ...x, comment } : x)));
                                    }}
                                    description={t('requestUpload.commentCount', {
                                        length: formatNumber(commentLength(s.comment), lang),
                                        limit: formatNumber(MAX_COMMENT, lang),
                                    })}
                                    error={
                                        commentFits(s.comment)
                                            ? null
                                            : t('validation.tooLong', { limit: formatNumber(MAX_COMMENT, lang) })
                                    }
                                />
                            </li>
                        ))}
                    </ul>
                    {overSlots && (
                        <p role='alert' className='text-sm font-medium text-danger'>
                            {t('requestUpload.overSlots', { count: slots ?? 0, value: formatNumber(slots ?? 0, lang) })}
                        </p>
                    )}
                    <div className='flex flex-wrap gap-2'>
                        <Button variant='primary' icon='send' disabled={!canSend} onClick={send}>
                            {t('requestUpload.send', { count: staged.length })}
                        </Button>
                        <Button variant='ghost' onClick={() => setStaged([])}>
                            {t('requestUpload.clearStaged')}
                        </Button>
                    </div>
                </section>
            )}
        </div>
    );
}
