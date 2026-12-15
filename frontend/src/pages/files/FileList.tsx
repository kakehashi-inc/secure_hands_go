import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useLocation } from 'react-router';
import type { FileItem } from '../../api/types';
import { Badge } from '../../components/Badge';
import { Icon } from '../../components/Icon';
import { Menu, type MenuItem } from '../../components/Menu';
import { OwnerLabel, UserRefLabel } from '../../components/OwnerLabel';
import { CARD, FOCUS_RING, TEXT_LINK } from '../../components/styles';
import { ListTime, RelativeTime } from '../../components/TimeText';
import { useNow } from '../../hooks/useNow';
import { formatBytes, formatNumber } from '../../i18n/format';
import type { ListScope } from '../../lib/fileQuery';
import { expiringSoon, fileStatus, purgeAt, typeIcon } from '../../lib/fileState';
import { useMe } from '../../session/session';

/** What a row of the list can do. */
export interface RowActions {
    copy: (f: FileItem) => void;
    share: (f: FileItem) => void;
    menu: (f: FileItem) => MenuItem[];
}

const ICON_BUTTON = `rounded-md p-1.5 text-muted hover:bg-subtle hover:text-ink ${FOCUS_RING}`;

/** The badges after the name of a file. */
function FileBadges({ file }: { file: FileItem }) {
    const { t } = useTranslation();
    return (
        <>
            {file.has_password && (
                <Badge title={t('files.badges.password')}>
                    <Icon name='lock' className='mr-0.5 text-sm' />
                    {t('files.badges.password')}
                </Badge>
            )}
            {file.server_encryption && (
                <Badge tone='info'>
                    <Icon name='enhanced_encryption' className='mr-0.5 text-sm' />
                    {t('files.badges.server')}
                </Badge>
            )}
            {file.e2e && <Badge tone='info'>{t('files.badges.e2e')}</Badge>}
            {file.hotlink_url !== null && (
                <Badge tone='accent'>
                    <Icon name='link' className='mr-0.5 text-sm' />
                    {t('files.badges.hotlink')}
                </Badge>
            )}
            {file.owner_kind === 'group' && (
                <Badge>
                    <Icon name='group' className='mr-0.5 text-sm' />
                    {t('files.badges.group')}
                </Badge>
            )}
            {file.owner_kind === 'shared' && (
                <Badge>
                    <Icon name='workspaces' className='mr-0.5 text-sm' />
                    {t('owner.shared')}
                </Badge>
            )}
        </>
    );
}

/** The state of a file that cannot be downloaded: "Inactive" and when it is deleted. */
function InactiveNote({ file, now }: { file: FileItem; now: number }) {
    const { t } = useTranslation();
    const me = useMe();
    const status = fileStatus(file, now);
    if (status === 'active') {
        return null;
    }
    const at = purgeAt(file, now);
    return (
        <span className='flex flex-wrap items-center gap-1 text-xs text-muted'>
            <Badge tone='danger'>{t(`files.status.${status}`)}</Badge>
            {at !== null && (
                <span>
                    {t('files.purgeAt')} <ListTime value={at} timeZone={me.timezone} />
                </span>
            )}
        </span>
    );
}

/** The expiry of a file: relative and absolute, "No expiry" or "Expired". */
export function ExpiryText({ file, now }: { file: FileItem; now: number }) {
    const { t } = useTranslation();
    const me = useMe();
    if (file.expires_at === null) {
        return <span>{t('files.noExpiry')}</span>;
    }
    if (Date.parse(file.expires_at) <= now) {
        return (
            <span className='text-danger'>
                {t('files.expired')}{' '}
                <span className='text-xs text-muted'>
                    (<ListTime value={file.expires_at} timeZone={me.timezone} />)
                </span>
            </span>
        );
    }
    return (
        <span className='inline-flex flex-wrap items-center gap-x-1'>
            <RelativeTime value={file.expires_at} timeZone={me.timezone} />
            <span className='text-xs text-muted'>
                (<ListTime value={file.expires_at} timeZone={me.timezone} />)
            </span>
            {expiringSoon(file, now) && <Badge tone='warning'>{t('files.expiringSoon')}</Badge>}
        </span>
    );
}

/** "3 / 10" or "3 / Unlimited". */
export function DownloadsText({ file }: { file: FileItem }) {
    const { t, i18n } = useTranslation();
    const count = formatNumber(file.download_count, i18n.language);
    if (file.downloads_remaining === null) {
        return <span>{t('files.downloadsUnlimited', { done: count })}</span>;
    }
    return (
        <span>
            {t('files.downloadsOf', {
                done: count,
                total: formatNumber(file.download_count + file.downloads_remaining, i18n.language),
            })}
        </span>
    );
}

function NameCell({ file, now }: { file: FileItem; now: number }) {
    const { t } = useTranslation();
    const { search } = useLocation();
    return (
        <div className='min-w-0 space-y-1'>
            <div className='flex min-w-0 items-start gap-2'>
                <Icon name={typeIcon(file.type_category)} className='mt-0.5 shrink-0 text-xl text-muted' />
                <Link
                    to={{ pathname: `/files/${file.id}`, search }}
                    className={`${TEXT_LINK} min-w-0 font-medium break-words`}
                    dir='auto'
                >
                    {file.e2e && file.name === '' ? t('files.encryptedName') : file.name}
                </Link>
            </div>
            <div className='flex flex-wrap gap-1 pl-7'>
                <FileBadges file={file} />
            </div>
            <div className='pl-7'>
                <InactiveNote file={file} now={now} />
            </div>
        </div>
    );
}

function RowButtons({ file, actions }: { file: FileItem; actions: RowActions }) {
    const { t } = useTranslation();
    const name = file.name;
    return (
        <div className='flex items-center justify-end gap-0.5'>
            {file.share_url !== null && (
                <button
                    type='button'
                    className={ICON_BUTTON}
                    onClick={() => actions.copy(file)}
                    aria-label={t('files.copyLinkOf', { name })}
                    title={t('files.copyLink')}
                >
                    <Icon name='content_copy' className='text-xl' />
                </button>
            )}
            {!file.received && (
                <button
                    type='button'
                    className={ICON_BUTTON}
                    onClick={() => actions.share(file)}
                    aria-label={t('files.shareOf', { name })}
                    title={t('files.share')}
                >
                    <Icon name='share' className='text-xl' />
                </button>
            )}
            <Menu label={t('files.moreOf', { name })} items={actions.menu(file)} />
        </div>
    );
}

/**
 * The files of a page of the list: a table from the lg width, cards below
 * it (the name and badges, then size, expiry and downloads, with the copy
 * button and the menu). Each row has a check box for the bulk operations.
 */
export function FileList({
    files,
    scope,
    selected,
    onSelect,
    onSelectAll,
    errors,
    actions,
}: {
    files: readonly FileItem[];
    scope: ListScope;
    selected: ReadonlySet<number>;
    onSelect: (id: number, on: boolean) => void;
    onSelectAll: (on: boolean) => void;
    /** The reasons of the rows that a bulk operation could not change. */
    errors: ReadonlyMap<number, string>;
    actions: RowActions;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const now = useNow();
    const lang = i18n.language;
    const showOwner = scope === 'all' || scope === 'group' || scope === 'others';
    const showUploader = scope === 'group' || scope === 'shared';
    const selectAllId = useId();
    const allSelected = files.length > 0 && files.every(f => selected.has(f.id));
    const check = (f: FileItem) => (
        <input
            type='checkbox'
            className={`size-4 accent-accent ${FOCUS_RING}`}
            checked={selected.has(f.id)}
            onChange={e => onSelect(f.id, e.currentTarget.checked)}
            aria-label={t('files.selectOne', { name: f.name })}
        />
    );
    const rowError = (f: FileItem) =>
        errors.has(f.id) ? (
            <p role='alert' className='mt-1 text-xs text-danger'>
                {errors.get(f.id)}
            </p>
        ) : null;

    return (
        <>
            <div className={`hidden lg:block ${CARD}`}>
                <table className='w-full text-left text-sm'>
                    <caption className='sr-only'>{t('files.caption')}</caption>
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
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('files.columns.name')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.size')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium'>
                                {t('files.columns.expiry')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.downloads')}
                            </th>
                            {showOwner && (
                                <th scope='col' className='px-3 py-2.5 font-medium'>
                                    {t('files.columns.owner')}
                                </th>
                            )}
                            {showUploader && (
                                <th scope='col' className='px-3 py-2.5 font-medium'>
                                    {t('files.columns.uploadedBy')}
                                </th>
                            )}
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.uploaded')}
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
                                className={`align-top ${selected.has(f.id) ? 'bg-accent-soft/40' : 'hover:bg-subtle/60'}`}
                            >
                                <td className='px-3 py-3'>{check(f)}</td>
                                <td className='max-w-md px-3 py-3'>
                                    <NameCell file={f} now={now} />
                                    {rowError(f)}
                                </td>
                                <td className='px-3 py-3 whitespace-nowrap'>{formatBytes(f.size, lang)}</td>
                                <td className='px-3 py-3'>
                                    <ExpiryText file={f} now={now} />
                                </td>
                                <td className='px-3 py-3 whitespace-nowrap'>
                                    <DownloadsText file={f} />
                                </td>
                                {showOwner && (
                                    <td className='px-3 py-3'>
                                        <OwnerLabel file={f} />
                                    </td>
                                )}
                                {showUploader && (
                                    <td className='px-3 py-3'>
                                        <UserRefLabel user={f.uploaded_by_user} />
                                    </td>
                                )}
                                <td className='px-3 py-3 whitespace-nowrap'>
                                    <ListTime value={f.created_at} timeZone={me.timezone} />
                                </td>
                                <td className='px-3 py-2'>
                                    <RowButtons file={f} actions={actions} />
                                </td>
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
            <ul aria-label={t('files.caption')} className='space-y-3 lg:hidden'>
                {files.map(f => (
                    <li key={f.id} className={`p-3 ${CARD} ${selected.has(f.id) ? 'border-accent' : ''}`}>
                        <div className='flex items-start gap-2'>
                            <div className='pt-1'>{check(f)}</div>
                            <div className='min-w-0 flex-1'>
                                <NameCell file={f} now={now} />
                                <p className='mt-2 flex flex-wrap gap-x-3 gap-y-1 pl-7 text-xs text-muted'>
                                    <span>{formatBytes(f.size, lang)}</span>
                                    <ExpiryText file={f} now={now} />
                                    <DownloadsText file={f} />
                                </p>
                                {showOwner && (
                                    <p className='mt-1 pl-7 text-xs text-muted'>
                                        <OwnerLabel file={f} />
                                    </p>
                                )}
                                {rowError(f)}
                            </div>
                            <RowButtons file={f} actions={actions} />
                        </div>
                    </li>
                ))}
            </ul>
        </>
    );
}
