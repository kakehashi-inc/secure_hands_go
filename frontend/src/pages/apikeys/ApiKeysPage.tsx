import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { ApiKey, ApiKeyPage, Me } from '../../api/types';
import { Badge, type BadgeTone } from '../../components/Badge';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DataList } from '../../components/DataList';
import { EmptyState } from '../../components/EmptyState';
import { SelectField } from '../../components/Field';
import { Forbidden } from '../../components/Forbidden';
import { LoadError, Skeleton } from '../../components/Loading';
import { PageHeader } from '../../components/PageHeader';
import { Pager, useCursorPages } from '../../components/Pager';
import { useToast } from '../../components/Toast';
import { UserLabel } from '../../components/UserLabel';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatListDateTime } from '../../i18n/format';
import { scopeKey } from '../../lib/labels';
import { useApiKeysAccess } from '../../session/access';
import { hasPermission, isAdmin, useMe } from '../../session/session';
import { CreateApiKeyDialog, EditApiKeyDialog } from './ApiKeyDialogs';

const STATUS_TONE: Record<ApiKey['status'], BadgeTone> = { active: 'success', revoked: 'neutral', expired: 'warning' };

/** How many keys a page of the list shows. */
const PAGE_SIZE = 50;

/** The list of API keys with their operations; the owner column shows with showOwner. */
export function ApiKeyTable({ keys, showOwner, me }: { keys: readonly ApiKey[]; showOwner: boolean; me: Me }) {
    const { t } = useTranslation();
    const toast = useToast();
    const [editing, setEditing] = useState<ApiKey | null>(null);
    const [revoking, setRevoking] = useState<ApiKey | null>(null);
    const [deleting, setDeleting] = useState<ApiKey | null>(null);
    const own = (k: ApiKey) => k.user.id === me.id;
    return (
        <>
            <DataList
                caption={t('apiKeys.caption')}
                rows={keys}
                rowKey={k => k.id}
                columns={[
                    {
                        key: 'name',
                        header: t('apiKeys.name'),
                        cell: k => (
                            <>
                                <span className='break-words'>{k.name}</span>
                                <code className='mt-0.5 block font-mono text-xs text-muted'>{k.key_prefix}</code>
                            </>
                        ),
                    },
                    ...(showOwner
                        ? [
                              {
                                  key: 'owner',
                                  header: t('apiKeys.owner'),
                                  cell: (k: ApiKey) => <UserLabel user={k.user} />,
                              },
                          ]
                        : []),
                    {
                        key: 'scopes',
                        header: t('apiKeys.scopes'),
                        cell: k => (
                            <ul className='flex max-w-xs flex-wrap gap-1'>
                                {k.scopes.map(s => (
                                    <li key={s}>
                                        <Badge title={t(`scopes.${scopeKey(s)}`)}>{s}</Badge>
                                    </li>
                                ))}
                            </ul>
                        ),
                    },
                    {
                        key: 'status',
                        header: t('apiKeys.status'),
                        cell: k => <Badge tone={STATUS_TONE[k.status]}>{t(`apiKeys.statuses.${k.status}`)}</Badge>,
                    },
                    {
                        key: 'expires',
                        header: t('apiKeys.expires'),
                        cell: k => formatListDateTime(k.expires_at, me.timezone),
                        className: 'whitespace-nowrap',
                    },
                    {
                        key: 'used',
                        header: t('apiKeys.lastUsed'),
                        cell: k =>
                            k.last_used_at === null
                                ? t('apiKeys.neverUsed')
                                : formatListDateTime(k.last_used_at, me.timezone),
                        className: 'whitespace-nowrap',
                    },
                ]}
                actionsHeader={<span className='sr-only'>{t('common.actions')}</span>}
                actions={k => (
                    <>
                        {own(k) && (
                            <Button size='sm' onClick={() => setEditing(k)}>
                                {t('common.edit')}
                            </Button>
                        )}
                        {k.status === 'active' && (own(k) || isAdmin(me)) && (
                            <Button size='sm' onClick={() => setRevoking(k)}>
                                {t('apiKeys.revoke')}
                            </Button>
                        )}
                        {own(k) && (
                            <Button size='sm' variant='danger' onClick={() => setDeleting(k)}>
                                {t('common.delete')}
                            </Button>
                        )}
                    </>
                )}
            />
            {editing !== null && (
                <EditApiKeyDialog key={editing.id} apiKey={editing} onClose={() => setEditing(null)} />
            )}
            <ConfirmDialog
                open={revoking !== null}
                title={t('apiKeys.revokeTitle', { name: revoking?.name ?? '' })}
                confirmLabel={t('apiKeys.revoke')}
                danger
                onClose={() => setRevoking(null)}
                onConfirm={async () => {
                    if (revoking !== null) {
                        await api(`/api-keys/${revoking.id}/revoke`, { method: 'POST' });
                        invalidate('api-keys');
                        toast.success(t('apiKeys.revoked'));
                    }
                }}
            >
                {t('apiKeys.revokeConfirm')}
            </ConfirmDialog>
            <ConfirmDialog
                open={deleting !== null}
                title={t('apiKeys.deleteTitle', { name: deleting?.name ?? '' })}
                confirmLabel={t('common.delete')}
                danger
                onClose={() => setDeleting(null)}
                onConfirm={async () => {
                    if (deleting !== null) {
                        await api(`/api-keys/${deleting.id}`, { method: 'DELETE' });
                        invalidate('api-keys');
                        toast.success(t('apiKeys.deleted'));
                    }
                }}
            >
                {t('apiKeys.deleteConfirm')}
            </ConfirmDialog>
        </>
    );
}

function ApiKeys({ me }: { me: Me }) {
    const { t } = useTranslation();
    const canCreate = hasPermission(me, 'api_keys.create');
    const [all, setAll] = useState(false);
    const [creating, setCreating] = useState(false);
    const pages = useCursorPages(all ? 'all' : 'own');
    const key = `api-keys?${all ? 'all=true&' : ''}cursor=${pages.cursor ?? ''}`;
    const { data, error, refetch } = useQuery<ApiKeyPage>(key, () =>
        api<ApiKeyPage>('/api-keys', { query: { all: all || undefined, cursor: pages.cursor, limit: PAGE_SIZE } })
    );
    const createButton = canCreate ? (
        <Button variant='primary' icon='add' onClick={() => setCreating(true)}>
            {t('apiKeys.create')}
        </Button>
    ) : undefined;
    return (
        <>
            <PageHeader title={t('page.apiKeys')} description={t('apiKeys.description')} actions={createButton} />
            {isAdmin(me) && (
                <SelectField
                    label={t('apiKeys.showing')}
                    fieldClassName='mb-4 max-w-xs'
                    value={all ? 'all' : 'own'}
                    onChange={e => setAll(e.currentTarget.value === 'all')}
                >
                    <option value='own'>{t('apiKeys.showOwn')}</option>
                    <option value='all'>{t('apiKeys.showAll')}</option>
                </SelectField>
            )}
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined &&
                (data.items.length === 0 && pages.page === 1 ? (
                    <EmptyState icon='vpn_key' action={createButton}>
                        {t('apiKeys.empty')}
                    </EmptyState>
                ) : (
                    <>
                        <ApiKeyTable keys={data.items} showOwner={all} me={me} />
                        <Pager pages={pages} nextCursor={data.next_cursor} />
                    </>
                ))}
            <CreateApiKeyDialog open={creating} onClose={() => setCreating(false)} />
        </>
    );
}

/** /api-keys: the API keys of the user (all keys for administrators who choose so). */
export function ApiKeysPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.apiKeys'));
    const me = useMe();
    const access = useApiKeysAccess(me);
    if (access === undefined) {
        return <Skeleton />;
    }
    return access ? <ApiKeys me={me} /> : <Forbidden />;
}
