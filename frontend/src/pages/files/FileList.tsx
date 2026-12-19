import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useLocation } from 'react-router';
import type { FileItem } from '../../api/types';
import { Badge } from '../../components/Badge';
import { Button } from '../../components/Button';
import { FileNameText } from '../../components/FileNameText';
import { Icon } from '../../components/Icon';
import { Menu, type MenuItem } from '../../components/Menu';
import { OwnerLabel, UserRefLabel } from '../../components/OwnerLabel';
import { CARD, CHECK, CONTROL_HEIGHT, TEXT_LINK } from '../../components/styles';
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

/** The badges after the name of a file. */
function FileBadges({ file }: { file: FileItem }) {
    const { t } = useTranslation();
    return (
        <>
            {file.has_password && <Badge>{t('files.badges.password')}</Badge>}
            {file.server_encryption && <Badge>{t('files.badges.server')}</Badge>}
            {file.e2e && <Badge>{t('files.badges.e2e')}</Badge>}
            {file.hotlink_url !== null && <Badge>{t('files.badges.hotlink')}</Badge>}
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
        <span className='flex flex-wrap items-center gap-1 text-sm text-muted'>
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
        return <span className='whitespace-nowrap'>{t('files.noExpiry')}</span>;
    }
    if (Date.parse(file.expires_at) <= now) {
        return (
            <span className='text-danger'>
                {t('files.expired')}{' '}
                <span className='text-sm text-muted'>
                    (<ListTime value={file.expires_at} timeZone={me.timezone} />)
                </span>
            </span>
        );
    }
    return (
        <span className='inline-flex flex-wrap items-center gap-x-1'>
            <span className='whitespace-nowrap'>
                <RelativeTime value={file.expires_at} timeZone={me.timezone} />
            </span>
            <span className='text-sm whitespace-nowrap text-muted'>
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

/**
 * The name of a file that opens its detail, and below it when it was sent,
 * its size with size, its owner unless it is the user, who sent it with
 * uploader, its badges and its state.
 */
function NameCell({
    file,
    now,
    uploader,
    size = false,
}: {
    file: FileItem;
    now: number;
    uploader: boolean;
    size?: boolean;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const { search } = useLocation();
    return (
        <div className='flex min-w-0 items-start gap-3'>
            <Icon name={typeIcon(file.type_category)} className='text-2xl text-muted' />
            <div className='min-w-0 space-y-1'>
                <Link
                    to={{ pathname: `/files/${file.id}`, search }}
                    className={`${TEXT_LINK} font-medium wrap-anywhere`}
                    dir='auto'
                >
                    <FileNameText file={file} />
                </Link>
                <div className='flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted'>
                    <span>
                        <span className='sr-only'>{t('files.columns.uploaded')}: </span>
                        <ListTime value={file.created_at} timeZone={me.timezone} />
                    </span>
                    {size && (
                        <span>
                            <span className='sr-only'>{t('files.columns.size')}: </span>
                            {formatBytes(file.size, i18n.language)}
                        </span>
                    )}
                    {file.owner_user?.id !== me.id && (
                        <span className='min-w-0'>
                            {t('files.columns.owner')}: <OwnerLabel file={file} />
                        </span>
                    )}
                    {uploader && (
                        <span className='min-w-0'>
                            {t('files.columns.uploadedBy')}: <UserRefLabel user={file.uploaded_by_user} />
                        </span>
                    )}
                    <FileBadges file={file} />
                </div>
                <InactiveNote file={file} now={now} />
            </div>
        </div>
    );
}

function RowButtons({ file, actions }: { file: FileItem; actions: RowActions }) {
    const { t } = useTranslation();
    const name = file.name;
    return (
        <div className='flex flex-wrap items-center justify-end'>
            {file.share_url !== null && (
                <Button size='xs' variant='ghost' onClick={() => actions.copy(file)}>
                    {t('files.copyLink')}
                    <span className='sr-only'> {name}</span>
                </Button>
            )}
            {!file.received && (
                <Button size='xs' variant='ghost' onClick={() => actions.share(file)}>
                    {t('files.share')}
                    <span className='sr-only'> {name}</span>
                </Button>
            )}
            <Menu label={t('files.moreOf', { name })} items={actions.menu(file)} />
        </div>
    );
}

/**
 * The files of a page of the list: a table from the xl width, cards below
 * it (the name with its notes, then the expiry and the downloads, and the
 * buttons). Each row has a check box for the bulk operations.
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
    const now = useNow();
    const lang = i18n.language;
    const showUploader = scope === 'group' || scope === 'shared';
    const selectAllId = useId();
    const allSelected = files.length > 0 && files.every(f => selected.has(f.id));
    const check = (f: FileItem) => (
        <input
            type='checkbox'
            className={CHECK}
            checked={selected.has(f.id)}
            onChange={e => onSelect(f.id, e.currentTarget.checked)}
            aria-label={t('files.selectOne', { name: f.name })}
        />
    );
    const rowError = (f: FileItem) =>
        errors.has(f.id) ? (
            <p role='alert' className='mt-1 text-sm text-danger'>
                {errors.get(f.id)}
            </p>
        ) : null;

    return (
        <>
            <div className={`hidden xl:block ${CARD}`}>
                <table className='w-full text-left text-base'>
                    <caption className='sr-only'>{t('files.caption')}</caption>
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
                            <th scope='col' className='w-full px-3 py-2.5 font-medium'>
                                {t('files.columns.name')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.size')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium whitespace-nowrap'>
                                {t('files.columns.expiry')}
                            </th>
                            <th scope='col' className='px-3 py-2.5 font-medium break-keep'>
                                {t('files.columns.downloads')}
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
                                    <div className='min-w-48'>
                                        <NameCell file={f} now={now} uploader={showUploader} />
                                        {rowError(f)}
                                    </div>
                                </td>
                                <td className='px-3 py-3 whitespace-nowrap'>{formatBytes(f.size, lang)}</td>
                                <td className='px-3 py-3'>
                                    <ExpiryText file={f} now={now} />
                                </td>
                                <td className='px-3 py-3 break-keep'>
                                    <div className='min-w-28'>
                                        <DownloadsText file={f} />
                                    </div>
                                </td>
                                <td className='px-3 py-2'>
                                    <div className='ml-auto w-max max-w-60'>
                                        <RowButtons file={f} actions={actions} />
                                    </div>
                                </td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            <div className={`mb-2 flex ${CONTROL_HEIGHT} items-center gap-3 px-4 xl:hidden`}>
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
            <ul aria-label={t('files.caption')} className='space-y-3 xl:hidden'>
                {files.map(f => (
                    <li key={f.id} className={`p-4 pb-2 ${CARD} ${selected.has(f.id) ? 'border-accent' : ''}`}>
                        <div className='flex items-start gap-3'>
                            <div className='pt-0.5'>{check(f)}</div>
                            <div className='min-w-0 flex-1'>
                                <NameCell file={f} now={now} uploader={showUploader} size />
                                <dl className='mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm'>
                                    <div className='flex flex-wrap gap-x-2'>
                                        <dt className='text-muted'>{t('files.columns.expiry')}</dt>
                                        <dd>
                                            <ExpiryText file={f} now={now} />
                                        </dd>
                                    </div>
                                    <div className='flex flex-wrap gap-x-2'>
                                        <dt className='text-muted'>{t('files.columns.downloads')}</dt>
                                        <dd>
                                            <DownloadsText file={f} />
                                        </dd>
                                    </div>
                                </dl>
                                {rowError(f)}
                            </div>
                        </div>
                        <RowButtons file={f} actions={actions} />
                    </li>
                ))}
            </ul>
        </>
    );
}
