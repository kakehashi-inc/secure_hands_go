import { useId, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { MyFile, PublicRequest } from '../../api/types';
import { Button } from '../../components/Button';
import { DropZone } from '../../components/DropZone';
import { Icon } from '../../components/Icon';
import { ICON_BUTTON, INPUT } from '../../components/styles';
import { SHC1_CHUNK_SIZE, shc1StoredSize } from '../../crypto/shc1';
import { prepareE2EUpload } from '../../e2e/upload';
import { formatBytes, formatNumber } from '../../i18n/format';
import { commentFits, commentLength, MAX_COMMENT, normalizeComment } from '../../lib/comment';
import type { UploadQueue } from '../../uploads/queue';

/** A file chosen to send with its comment. */
interface Staged {
    key: number;
    file: File;
    comment: string;
}

/**
 * A comment, which may be left empty: one line that grows with its text.
 * Its length shows once it is over the limit.
 */
function CommentInput({
    label,
    placeholder,
    value,
    onChange,
}: {
    label: string;
    placeholder?: string;
    value: string;
    onChange: (comment: string) => void;
}) {
    const { t, i18n } = useTranslation();
    const id = useId();
    const limit = formatNumber(MAX_COMMENT, i18n.language);
    const fits = commentFits(value);
    return (
        <div className='min-w-0 flex-1'>
            <textarea
                rows={1}
                dir='auto'
                className={`field-sizing-content ${INPUT}`}
                aria-label={label}
                placeholder={placeholder}
                value={value}
                onChange={e => onChange(e.currentTarget.value)}
                aria-invalid={!fits || undefined}
                aria-describedby={fits ? undefined : id}
            />
            {!fits && (
                <p id={id} className='mt-1 text-sm font-medium text-danger'>
                    {t('validation.tooLong', { limit })}{' '}
                    {t('requestUpload.commentCount', {
                        length: formatNumber(commentLength(value), i18n.language),
                        limit,
                    })}
                </p>
            )}
        </div>
    );
}

/**
 * The files to send through a link: the drop zone (folders are left out)
 * and, once files are chosen, each with its comment, one comment for
 * several files and the send button. slots is how many more files the link
 * takes (null for no limit). For an end-to-end link each file, its name and
 * its comment are encrypted in the browser and its file key is wrapped with
 * the public key of the link; the size limit applies to the ciphertext.
 * With folded the form shows only while files are chosen, and keeps them.
 */
export function SendForm({
    request,
    queue,
    slots,
    folded,
}: {
    request: PublicRequest;
    queue: UploadQueue<MyFile>;
    slots: number | null;
    folded: boolean;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const nextKey = useRef(1);
    const [staged, setStaged] = useState<Staged[]>([]);
    const [sameComment, setSameComment] = useState('');
    const [notes, setNotes] = useState<string[]>([]);
    const maxBytes = request.max_file_bytes;
    const linkKey = request.e2e ? request.e2e_key : null;

    const add = (files: readonly File[], folders: number) => {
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

    if (folded && staged.length === 0) {
        return null;
    }
    return (
        <div className='w-full space-y-4 text-left'>
            <DropZone
                onFiles={add}
                note={t('requestUpload.noFolders')}
                primary={staged.length === 0}
                testId='request-upload-input'
            />
            {notes.length > 0 && (
                <p role='status' className='text-sm text-warning'>
                    {notes.join(' ')}
                </p>
            )}

            {staged.length > 0 && (
                <>
                    {staged.length > 1 && (
                        <div className='flex flex-wrap items-start gap-2 rounded-md bg-subtle p-3'>
                            <div className='flex min-w-52 flex-1'>
                                <CommentInput
                                    label={t('requestUpload.sameComment')}
                                    placeholder={t('requestUpload.sameComment')}
                                    value={sameComment}
                                    onChange={setSameComment}
                                />
                            </div>
                            <Button
                                variant='ghost'
                                className='max-sm:w-full'
                                disabled={!commentFits(sameComment)}
                                onClick={() => setStaged(list => list.map(s => ({ ...s, comment: sameComment })))}
                            >
                                {t('requestUpload.applyToAll')}
                            </Button>
                        </div>
                    )}
                    <ul
                        aria-label={t('requestUpload.stagedLabel')}
                        className='divide-y divide-line border-y border-line'
                    >
                        {staged.map(s => (
                            <li key={s.key} className='flex items-start gap-2 py-3'>
                                <div className='min-w-0 flex-1 gap-4 max-sm:space-y-2 sm:flex sm:items-start'>
                                    <p className='min-w-0 flex-1 sm:py-1.5'>
                                        <span className='text-base font-medium wrap-anywhere' dir='auto'>
                                            {s.file.name}
                                        </span>{' '}
                                        <span className='text-sm whitespace-nowrap text-muted'>
                                            {formatBytes(s.file.size, lang)}
                                        </span>
                                    </p>
                                    <CommentInput
                                        label={t('requestUpload.commentOf', { name: s.file.name })}
                                        placeholder={t('requestUpload.commentPlaceholder')}
                                        value={s.comment}
                                        onChange={comment =>
                                            setStaged(list => list.map(x => (x.key === s.key ? { ...x, comment } : x)))
                                        }
                                    />
                                </div>
                                <button
                                    type='button'
                                    className={ICON_BUTTON}
                                    aria-label={t('requestUpload.removeStaged', { name: s.file.name })}
                                    onClick={() => setStaged(list => list.filter(x => x.key !== s.key))}
                                >
                                    <Icon name='close' className='text-xl' />
                                </button>
                            </li>
                        ))}
                    </ul>
                    {overSlots && (
                        <p role='alert' className='text-base font-medium text-danger'>
                            {t('requestUpload.overSlots', { count: slots ?? 0, value: formatNumber(slots ?? 0, lang) })}
                        </p>
                    )}
                    <div className='flex items-center justify-end gap-2 max-sm:flex-col-reverse'>
                        {staged.length > 1 && (
                            <Button variant='ghost' onClick={() => setStaged([])}>
                                {t('requestUpload.clearStaged')}
                            </Button>
                        )}
                        <Button
                            variant='primary'
                            size='lg'
                            className='max-sm:w-full'
                            disabled={!canSend}
                            onClick={send}
                        >
                            {t('requestUpload.send', { count: staged.length })}
                        </Button>
                    </div>
                </>
            )}
        </div>
    );
}
