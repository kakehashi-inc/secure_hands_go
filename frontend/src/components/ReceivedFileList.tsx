import { useId, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import type { FileItem } from '../api/types';
import { useE2EMeta } from '../e2e/names';
import { formatBytes } from '../i18n/format';
import { typeIcon } from '../lib/fileState';
import { useMe } from '../session/session';
import { Badge } from './Badge';
import { ConfirmDialog } from './ConfirmDialog';
import { Icon } from './Icon';
import { Menu, type MenuItem } from './Menu';
import { OwnerLabel } from './OwnerLabel';
import { CARD, FOCUS_RING, TEXT_LINK } from './styles';
import { ListTime } from './TimeText';

/** What a row of the received files can do. */
export interface ReceivedRowActions {
    /** Downloads the file after the caution about received files. */
    download: (f: FileItem) => void;
    menu: (f: FileItem) => MenuItem[];
}

const ICON_BUTTON = `rounded-md p-1.5 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`;

/** The badge of a file that came through a file request link. */
export function ReceivedBadge() {
    const { t } = useTranslation();
    return (
        <Badge tone='info' title={t('received.badgeTitle')}>
            <Icon name='move_to_inbox' className='mr-0.5 text-sm' />
            {t('received.badge')}
        </Badge>
    );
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
        <p className='text-sm break-words whitespace-pre-wrap' dir='auto'>
            {comment}
        </p>
    );
}

/** The link a received file came through, or "No link" with the owner of the file. */
export function ReceivedLinkLabel({ file }: { file: FileItem }) {
    const { t } = useTranslation();
    if (file.file_request_id !== null) {
        return (
            <Link to={`/requests/${file.file_request_id}`} className={`${TEXT_LINK} break-words`} dir='auto'>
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
 * The received files of a page: a table from the lg width and cards below
 * it, with the comment on one line, the link when showLink is set, the
 * size and the time it arrived. Each row has a check box for the bulk
 * operations; the name opens the detail with detailSearch as its query.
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
            className={`size-4 accent-accent ${FOCUS_RING}`}
            checked={selected.has(f.id)}
            onChange={e => onSelect(f.id, e.currentTarget.checked)}
            aria-label={t('files.selectOne', { name: nameOf(f) })}
        />
    );
    const name = (f: FileItem) => (
        <div className='min-w-0 space-y-1'>
            <div className='flex min-w-0 items-start gap-2'>
                <Icon name={typeIcon(f.type_category)} className='mt-0.5 shrink-0 text-xl text-muted' />
                <Link
                    to={{ pathname: `/files/${f.id}`, search: detailSearch }}
                    className={`${TEXT_LINK} min-w-0 font-medium break-words`}
                    dir='auto'
                >
                    {nameOf(f)}
                </Link>
            </div>
            <div className='flex flex-wrap gap-1 pl-7'>
                <ReceivedBadge />
                {f.server_encryption && (
                    <Badge tone='info'>
                        <Icon name='enhanced_encryption' className='mr-0.5 text-sm' />
                        {t('files.badges.server')}
                    </Badge>
                )}
                {f.e2e && <Badge tone='info'>{t('files.badges.e2e')}</Badge>}
            </div>
            {errors.has(f.id) && (
                <p role='alert' className='pl-7 text-xs text-danger'>
                    {errors.get(f.id)}
                </p>
            )}
        </div>
    );
    const buttons = (f: FileItem) => (
        <div className='flex items-center justify-end gap-0.5'>
            <button
                type='button'
                className={ICON_BUTTON}
                onClick={() => actions.download(f)}
                aria-label={t('received.downloadOf', { name: nameOf(f) })}
                title={t('files.download')}
            >
                <Icon name='download' className='text-xl' />
            </button>
            <Menu label={t('files.moreOf', { name: nameOf(f) })} items={actions.menu(f)} />
        </div>
    );

    return (
        <>
            <div className={`hidden lg:block ${CARD}`}>
                <table className='w-full table-fixed text-left text-sm'>
                    <caption className='sr-only'>{t('received.caption')}</caption>
                    <thead className='border-b border-line bg-subtle text-xs text-muted'>
                        <tr>
                            <th scope='col' className='w-10 px-3 py-2.5'>
                                <input
                                    type='checkbox'
                                    className={`size-4 accent-accent ${FOCUS_RING}`}
                                    checked={allSelected}
                                    onChange={e => onSelectAll(e.currentTarget.checked)}
                                    aria-label={t('files.selectAll')}
                                />
                            </th>
                            <th scope='col' className='w-[30%] px-3 py-2.5 font-medium'>
                                {t('files.columns.name')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('received.columns.comment')}
                            </th>
                            {showLink && (
                                <th scope='col' className='w-[20%] px-3 py-2.5 font-medium'>
                                    {t('received.columns.link')}
                                </th>
                            )}
                            <th scope='col' className='w-24 px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.size')}
                            </th>
                            <th scope='col' className='w-40 px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('received.columns.received')}
                            </th>
                            <th scope='col' className='w-24 px-3 py-2.5 text-right font-medium'>
                                <span className='sr-only'>{t('common.actions')}</span>
                            </th>
                        </tr>
                    </thead>
                    <tbody className='divide-y divide-line'>
                        {files.map(f => (
                            <tr
                                key={f.id}
                                className={`align-top ${selected.has(f.id) ? 'bg-accent-soft/40' : 'hover:bg-subtle/60'}`}
                            >
                                <td className='px-3 py-3'>{check(f)}</td>
                                <td className='px-3 py-3'>{name(f)}</td>
                                <td className='px-3 py-3 text-muted'>
                                    {f.comment !== null && f.comment !== '' && (
                                        <CommentText comment={f.comment} oneLine />
                                    )}
                                </td>
                                {showLink && (
                                    <td className='px-3 py-3'>
                                        <ReceivedLinkLabel file={f} />
                                    </td>
                                )}
                                <td className='px-3 py-3 whitespace-nowrap'>{formatBytes(f.size, lang)}</td>
                                <td className='px-3 py-3 whitespace-nowrap'>
                                    <ListTime value={f.created_at} timeZone={me.timezone} />
                                </td>
                                <td className='px-3 py-2'>{buttons(f)}</td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            <div className='mb-2 flex items-center gap-2 px-1 lg:hidden'>
                <input
                    id={selectAllId}
                    type='checkbox'
                    className={`size-4 accent-accent ${FOCUS_RING}`}
                    checked={allSelected}
                    onChange={e => onSelectAll(e.currentTarget.checked)}
                />
                <label htmlFor={selectAllId} className='text-sm text-muted'>
                    {t('files.selectAll')}
                </label>
            </div>
            <ul aria-label={t('received.caption')} className='space-y-3 lg:hidden'>
                {files.map(f => (
                    <li key={f.id} className={`p-3 ${CARD} ${selected.has(f.id) ? 'border-accent' : ''}`}>
                        <div className='flex items-start gap-2'>
                            <div className='pt-1'>{check(f)}</div>
                            <div className='min-w-0 flex-1 space-y-1'>
                                {name(f)}
                                <p className='flex flex-wrap gap-x-3 gap-y-1 pl-7 text-xs text-muted'>
                                    <span>{formatBytes(f.size, lang)}</span>
                                    <ListTime value={f.created_at} timeZone={me.timezone} />
                                </p>
                                {showLink && (
                                    <p className='pl-7 text-xs'>
                                        <ReceivedLinkLabel file={f} />
                                    </p>
                                )}
                                {f.comment !== null && f.comment !== '' && (
                                    <div className='pl-7 text-xs text-muted'>
                                        <CommentText comment={f.comment} oneLine />
                                    </div>
                                )}
                            </div>
                            {buttons(f)}
                        </div>
                    </li>
                ))}
            </ul>
        </>
    );
}
