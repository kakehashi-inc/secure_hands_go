import { useId, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import type { FileItem } from '../api/types';
import { useE2EMeta } from '../e2e/names';
import { formatBytes } from '../i18n/format';
import { typeIcon } from '../lib/fileState';
import { useMe } from '../session/session';
import { Badge } from './Badge';
import { Button } from './Button';
import { ConfirmDialog } from './ConfirmDialog';
import { Icon } from './Icon';
import { Menu, type MenuItem } from './Menu';
import { OwnerLabel } from './OwnerLabel';
import { CARD, CHECK, CONTROL_HEIGHT, TEXT_LINK } from './styles';
import { ListTime } from './TimeText';

/** What a row of the received files can do. */
export interface ReceivedRowActions {
    /** Downloads the file after the caution about received files. */
    download: (f: FileItem) => void;
    menu: (f: FileItem) => MenuItem[];
}

/**
 * The comment of a received file as plain text: on one line cut at its
 * end with the whole text as its title, or with its line breaks.
 */
export function CommentText({ comment, oneLine = false }: { comment: string; oneLine?: boolean }) {
    if (oneLine) {
        return (
            <span className='block truncate' dir='auto' title={comment}>
                {comment}
            </span>
        );
    }
    return (
        <p className='text-sm wrap-anywhere whitespace-pre-wrap' dir='auto'>
            {comment}
        </p>
    );
}

/** The link a received file came through, or "No link" with the owner of the file. */
export function ReceivedLinkLabel({ file }: { file: FileItem }) {
    const { t } = useTranslation();
    if (file.file_request_id !== null) {
        return (
            <Link to={`/requests/${file.file_request_id}`} className={`${TEXT_LINK} wrap-anywhere`} dir='auto'>
                {file.file_request_title ?? t('received.linkId', { id: file.file_request_id })}
            </Link>
        );
    }
    return (
        <span className='inline-flex flex-wrap items-center gap-x-1'>
            <span className='text-muted'>{t('received.noLink')}</span>
            <OwnerLabel file={file} />
        </span>
    );
}

/**
 * Returns the caution shown before received files are downloaded, and ask,
 * which shows it and runs download once it is confirmed.
 */
export function useReceivedDownload(): { ask: (download: () => unknown) => void; dialog: ReactNode } {
    const { t } = useTranslation();
    const [pending, setPending] = useState<{ run: () => unknown } | null>(null);
    const dialog = (
        <ConfirmDialog
            open={pending !== null}
            title={t('received.downloadTitle')}
            confirmLabel={t('files.download')}
            onClose={() => setPending(null)}
            onConfirm={async () => {
                await pending?.run();
            }}
        >
            {t('received.caution')}
        </ConfirmDialog>
    );
    return { ask: run => setPending({ run }), dialog };
}

/**
 * The received files of a page: a table where there is room for it, and
 * cards where there is not. Each shows when it arrived, the comment on one
 * line, the link when showLink is set and the size, with a check box for
 * the bulk operations; the name opens the detail with detailSearch as its
 * query.
 */
export function ReceivedFileList({
    files,
    showLink,
    selected,
    onSelect,
    onSelectAll,
    errors,
    actions,
    detailSearch,
}: {
    files: readonly FileItem[];
    showLink: boolean;
    selected: ReadonlySet<number>;
    onSelect: (id: number, on: boolean) => void;
    onSelectAll: (on: boolean) => void;
    /** The reasons of the rows that a bulk operation could not change. */
    errors: ReadonlyMap<number, string>;
    actions: ReceivedRowActions;
    detailSearch: string;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const lang = i18n.language;
    const selectAllId = useId();
    const allSelected = files.length > 0 && files.every(f => selected.has(f.id));
    const metaOf = useE2EMeta(files);
    const nameOf = (f: FileItem) => (f.e2e ? (metaOf(f)?.name ?? t('files.encryptedName')) : f.name);
    const check = (f: FileItem) => (
        <input
            type='checkbox'
            className={CHECK}
            checked={selected.has(f.id)}
            onChange={e => onSelect(f.id, e.currentTarget.checked)}
            aria-label={t('files.selectOne', { name: nameOf(f) })}
        />
    );
    const name = (f: FileItem, size: boolean) => (
        <div className='flex min-w-0 items-start gap-3'>
            <Icon name={typeIcon(f.type_category)} className='text-2xl text-muted' />
            <div className='min-w-0 space-y-1'>
                <Link
                    to={{ pathname: `/files/${f.id}`, search: detailSearch }}
                    className={`${TEXT_LINK} font-medium wrap-anywhere`}
                    dir='auto'
                >
                    {nameOf(f)}
                </Link>
                <div className='flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted'>
                    <span>
                        <span className='sr-only'>{t('received.columns.received')}: </span>
                        <ListTime value={f.created_at} timeZone={me.timezone} />
                    </span>
                    {size && <span>{formatBytes(f.size, lang)}</span>}
                    {f.server_encryption && <Badge>{t('files.badges.server')}</Badge>}
                    {f.e2e && <Badge>{t('files.badges.e2e')}</Badge>}
                </div>
                {errors.has(f.id) && (
                    <p role='alert' className='text-sm text-danger'>
                        {errors.get(f.id)}
                    </p>
                )}
            </div>
        </div>
    );
    const comment = (f: FileItem) =>
        f.comment !== null && f.comment !== '' && <CommentText comment={f.comment} oneLine />;
    const buttons = (f: FileItem) => (
        <div className='flex flex-wrap items-center justify-end'>
            <Button size='xs' variant='ghost' onClick={() => actions.download(f)}>
                {t('files.download')}
                <span className='sr-only'> {nameOf(f)}</span>
            </Button>
            <Menu label={t('files.moreOf', { name: nameOf(f) })} items={actions.menu(f)} />
        </div>
    );

    return (
        <div className='@container'>
            <div className={`hidden @4xl:block ${CARD}`}>
                <table className='w-full text-left text-base'>
                    <caption className='sr-only'>{t('received.caption')}</caption>
                    <thead className='border-b border-line text-sm text-muted'>
                        <tr>
                            <th scope='col' className='w-10 px-3 py-2.5'>
                                <input
                                    type='checkbox'
                                    className={CHECK}
                                    checked={allSelected}
                                    onChange={e => onSelectAll(e.currentTarget.checked)}
                                    aria-label={t('files.selectAll')}
                                />
                            </th>
                            <th scope='col' className='w-1/2 px-3 py-2.5 font-medium'>
                                {t('files.columns.name')}
                            </th>
                            <th scope='col' className='w-1/2 px-3 py-2.5 font-medium'>
                                {t('received.columns.comment')}
                            </th>
                            {showLink && (
                                <th scope='col' className='px-3 py-2.5 font-medium'>
                                    {t('received.columns.link')}
                                </th>
                            )}
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.size')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 text-right font-medium'>
                                <span className='sr-only'>{t('common.actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className='divide-y divide-line'>
                        {files.map(f => (
                            <tr
                                key={f.id}
                                className={`align-top transition-colors ${selected.has(f.id) ? 'bg-accent-soft/60' : 'hover:bg-subtle/60'}`}
                            >
                                <td className='px-3 py-3'>{check(f)}</td>
                                <td className='px-3 py-3'>
                                    <div className='min-w-40'>{name(f, false)}</div>
                                </td>
                                <td className='max-w-0 px-3 py-3 text-muted'>{comment(f)}</td>
                                {showLink && (
                                    <td className='px-3 py-3'>
                                        <div className='min-w-32'>
                                            <ReceivedLinkLabel file={f} />
                                        </div>
                                    </td>
                                )}
                                <td className='px-3 py-3 whitespace-nowrap'>{formatBytes(f.size, lang)}</td>
                                <td className='px-3 py-2'>
                                    <div className='ml-auto w-max max-w-60'>{buttons(f)}</div>
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            <div className='@4xl:hidden'>
                <div className={`mb-2 flex ${CONTROL_HEIGHT} items-center gap-3 px-4`}>
                    <input
                        id={selectAllId}
                        type='checkbox'
                        className={CHECK}
                        checked={allSelected}
                        onChange={e => onSelectAll(e.currentTarget.checked)}
                    />
                    <label htmlFor={selectAllId} className='text-base'>
                        {t('files.selectAll')}
                    </label>
                </div>
                <ul aria-label={t('received.caption')} className='space-y-3'>
                    {files.map(f => (
                        <li
                            key={f.id}
                            className={`px-4 pt-4 pb-2 @lg:flex @lg:items-start @lg:gap-3 @lg:pb-4 ${CARD} ${selected.has(f.id) ? 'border-accent' : ''}`}
                        >
                            <div className='flex min-w-0 flex-1 items-start gap-3'>
                                <div className='pt-0.5'>{check(f)}</div>
                                <div className='min-w-0 flex-1 space-y-1'>
                                    {name(f, true)}
                                    <div className='space-y-1 pl-9 text-sm'>
                                        {comment(f)}
                                        {showLink && <ReceivedLinkLabel file={f} />}
                                    </div>
                                </div>
                            </div>
                            <div className='@lg:-my-1.5'>{buttons(f)}</div>
                        </li>
                    ))}
                </ul>
            </div>
        </div>
    );
}
