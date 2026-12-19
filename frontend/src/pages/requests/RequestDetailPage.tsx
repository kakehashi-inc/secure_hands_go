import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, Outlet, useLocation, useNavigate, useParams } from 'react-router';
import { isApiError } from '../../api/client';
import { useFileRequest } from '../../api/requests';
import type { FileRequest } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { CopyInput } from '../../components/CopyField';
import { Info, InfoList } from '../../components/InfoList';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton } from '../../components/Loading';
import { Menu, type MenuItem } from '../../components/Menu';
import { OwnerLabel, UserRefLabel } from '../../components/OwnerLabel';
import { PageHeader, Section } from '../../components/PageHeader';
import { CARD, TEXT_LINK } from '../../components/styles';
import { ListTime } from '../../components/TimeText';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatBytes, formatNumber } from '../../i18n/format';
import { transferTargets } from '../../lib/fileRights';
import { fileEncryption } from '../../lib/fileState';
import { requestAsTransferable, requestRights } from '../../lib/requestRights';
import { useMe } from '../../session/session';
import { NotFoundPage } from '../notfound/NotFoundPage';
import { TransferDialog } from '../files/TransferDialog';
import { useGroupOptions } from '../files/UploadPanel';
import { RequestDeleteDialog } from './RequestDeleteDialog';
import { RequestFilesSection } from './RequestFilesSection';
import { RequestKeysSection } from './RequestKeysSection';
import { RequestMembersSection } from './RequestMembersSection';
import { useRequestActions } from './requestActions';
import { RequestExpiry, RequestStatusBadges } from './RequestStatus';

/**
 * /requests/:requestId: one file request link. The address to hand out and
 * the received files come first; beside them are the settings, the members
 * and the E2E key. The operations that are rarely used are in a menu.
 * /requests/:requestId/edit shows the change of the settings over it.
 */
export function RequestDetailPage() {
    const { requestId } = useParams();
    const id = /^[1-9][0-9]*$/.test(requestId ?? '') ? Number(requestId) : null;
    const { data, error, refetch } = useFileRequest(id);
    if (id === null || isApiError(error, 'not_found')) {
        return <NotFoundPage />;
    }
    if (data === undefined) {
        return error !== undefined ? <LoadError error={error} retry={refetch} /> : <Skeleton />;
    }
    return <RequestDetail request={data.data} />;
}

type Pending = 'regenerate' | 'delete' | 'transfer' | 'moveToShared' | null;

function RequestDetail({ request }: { request: FileRequest }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const me = useMe();
    const navigate = useNavigate();
    const { search } = useLocation();
    const actions = useRequestActions();
    const { groups } = useGroupOptions(me);
    const [pending, setPending] = useState<Pending>(null);
    const urlId = useId();
    useDocumentTitle(request.title);
    const rights = requestRights(me, request);
    const transferable = requestAsTransferable(request);
    const targets = transferTargets(me, transferable, groups);
    const canTransfer = targets.me || targets.groups.length > 0 || targets.user;
    const shared = request.owner_kind === 'shared';

    const count = (n: number) => t('requests.files', { count: n, value: formatNumber(n, lang) });
    const more: MenuItem[] = [
        ...(rights.regenerate
            ? [
                  {
                      label: t('requests.detail.regenerate'),
                      icon: 'autorenew',
                      onSelect: () => setPending('regenerate'),
                  },
              ]
            : []),
        ...(canTransfer
            ? [{ label: t('transfer.title'), icon: 'manage_accounts', onSelect: () => setPending('transfer') }]
            : []),
        ...(rights.moveToShared
            ? [
                  {
                      label: t('requests.detail.moveToShared'),
                      icon: 'folder_shared',
                      onSelect: () => setPending('moveToShared'),
                  },
              ]
            : []),
        ...(rights.returnToMe
            ? [
                  {
                      label: t('requests.detail.returnToMe'),
                      icon: 'undo',
                      onSelect: () => void actions.returnToMe(request, me.id),
                  },
              ]
            : []),
        ...(rights.manage
            ? [{ label: t('common.delete'), icon: 'delete', danger: true, onSelect: () => setPending('delete') }]
            : []),
    ];

    return (
        <>
            <p className='mb-2 text-sm'>
                <Link to='/requests' className={TEXT_LINK}>
                    {t('requests.detail.back')}
                </Link>
            </p>
            <PageHeader
                title={<span dir='auto'>{request.title}</span>}
                actions={
                    <>
                        {rights.edit && (
                            <Button icon='edit' onClick={() => navigate({ pathname: 'edit', search })}>
                                {t('requests.detail.edit')}
                            </Button>
                        )}
                        <Menu showLabel label={t('common.moreActions')} items={more} />
                    </>
                }
            />
            <div className='space-y-6'>
                <div className={`space-y-3 p-5 sm:p-6 ${CARD}`}>
                    {request.status === 'stopped' && (
                        <InlineAlert tone='warning'>{t('requests.detail.stopped')}</InlineAlert>
                    )}
                    <div className='space-y-1'>
                        <div className='mb-2 flex flex-wrap items-center justify-between gap-x-4 gap-y-1'>
                            <label htmlFor={urlId} className='text-base font-medium'>
                                {t('requests.detail.urlLabel')}
                            </label>
                            <RequestStatusBadges request={request} />
                        </div>
                        <CopyInput id={urlId} value={request.url} variant='primary' />
                        <p className='text-sm text-muted'>
                            {request.has_password ? t('requests.detail.urlHelp') : t('requests.noPasswordNote')}
                        </p>
                    </div>
                </div>

                <div className='grid items-start gap-6 xl:grid-cols-5'>
                    <div className='min-w-0 xl:col-span-3'>
                        {rights.files ? (
                            <RequestFilesSection request={request} duplicate={rights.duplicate} />
                        ) : (
                            <Section title={t('requests.detail.files')}>
                                <p className='text-base text-muted'>{t('requests.detail.filesHidden')}</p>
                            </Section>
                        )}
                    </div>
                    <div className='min-w-0 space-y-6 xl:col-span-2'>
                        <Section title={t('requests.detail.settings')}>
                            {request.note !== '' && (
                                <p className='text-sm wrap-anywhere whitespace-pre-wrap' dir='auto'>
                                    {request.note}
                                </p>
                            )}
                            <InfoList>
                                <Info label={t('limits.expiry')}>
                                    <RequestExpiry request={request} />
                                </Info>
                                <Info label={t('requests.columns.received')}>{count(request.received_count)}</Info>
                                <Info label={t('requests.form.maxFiles')}>
                                    {request.max_files === null ? t('limits.unlimited') : count(request.max_files)}
                                </Info>
                                <Info label={t('requests.form.maxFileBytes')}>
                                    {request.max_file_bytes === null
                                        ? t('limits.unlimited')
                                        : formatBytes(request.max_file_bytes, lang)}
                                </Info>
                                <Info label={t('requests.form.password')}>
                                    {request.has_password ? (
                                        t('requests.detail.passwordSet')
                                    ) : (
                                        <span className='text-warning'>{t('common.none')}</span>
                                    )}
                                </Info>
                                <Info label={t('encryption.label')}>
                                    {t(`filters.encryptions.${fileEncryption(request)}`)}
                                </Info>
                                <Info label={t('files.columns.owner')}>
                                    <OwnerLabel file={request} />
                                </Info>
                                {shared && (
                                    <Info label={t('requests.detail.sharedBy')}>
                                        <UserRefLabel user={request.shared_by_user} />
                                    </Info>
                                )}
                                <Info label={t('requests.detail.createdBy')}>
                                    <UserRefLabel user={request.created_by_user} />
                                </Info>
                                <Info label={t('requests.detail.created')}>
                                    <ListTime value={request.created_at} timeZone={me.timezone} />
                                </Info>
                                <Info label={t('requests.detail.updated')}>
                                    <ListTime value={request.updated_at} timeZone={me.timezone} />
                                </Info>
                            </InfoList>
                        </Section>

                        <RequestMembersSection request={request} manage={rights.manage} />

                        {request.e2e && rights.files && <RequestKeysSection request={request} manage={rights.manage} />}
                    </div>
                </div>
            </div>

            <ConfirmDialog
                open={pending === 'regenerate'}
                title={t('requests.detail.regenerateTitle')}
                confirmLabel={t('requests.detail.regenerate')}
                danger
                onClose={() => setPending(null)}
                onConfirm={() => actions.regenerate(request)}
            >
                {t('requests.detail.regenerateBody')}
            </ConfirmDialog>
            <ConfirmDialog
                open={pending === 'moveToShared'}
                title={t('requests.detail.moveToSharedTitle')}
                confirmLabel={t('requests.detail.moveToShared')}
                onClose={() => setPending(null)}
                onConfirm={() => actions.moveToShared(request)}
            >
                <p>{t('requests.detail.moveToSharedBody')}</p>
                <p className='mt-2 text-muted'>{t('owner.sharedDescription')}</p>
            </ConfirmDialog>
            {pending === 'delete' && (
                <RequestDeleteDialog
                    request={request}
                    onClose={() => setPending(null)}
                    onDeleted={() => navigate({ pathname: '/requests' })}
                />
            )}
            {pending === 'transfer' && (
                <TransferDialog
                    file={{ ...transferable, id: request.id }}
                    path={`/file-requests/${request.id}/transfer`}
                    mineLabel={t('requests.scopes.mine')}
                    note={t('requests.detail.ownerHelp')}
                    onClose={() => setPending(null)}
                    onDone={() => setPending(null)}
                />
            )}
            {actions.lossDialog}
            <Outlet />
        </>
    );
}
