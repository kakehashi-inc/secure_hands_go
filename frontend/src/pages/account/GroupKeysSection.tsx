import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import type { MyGroup, MyGroupList } from '../../api/types';
import { Badge } from '../../components/Badge';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { E2EStatusBadge } from '../../components/E2EStatusBadge';
import { LoadError, Skeleton } from '../../components/Loading';
import { CARD } from '../../components/styles';
import { useToast } from '../../components/Toast';
import { createGeneration, ensureGeneration, fetchKeyring, shareGroupKey, waitingMembers } from '../../e2e/groupKeys';
import { useUnlocked } from '../../e2e/keyState';
import { formatNumber } from '../../i18n/format';
import { e2eErrorMessage } from '../../lib/errors';

/** The members of a group with the state of their wrap of the group key, and the operations on the key. */
function GroupKeyDetail({ group }: { group: MyGroup }) {
    const { t, i18n } = useTranslation();
    const toast = useToast();
    const unlocked = useUnlocked();
    const key = `me/groups/${group.id}/e2e-keys`;
    const { data, error, refetch } = useQuery(key, () => fetchKeyring(group.id));
    const [busy, setBusy] = useState<'create' | 'share' | null>(null);
    const [rekeying, setRekeying] = useState(false);
    if (error !== undefined && data === undefined) {
        return <LoadError error={error} retry={refetch} />;
    }
    if (data === undefined) {
        return <Skeleton lines={2} />;
    }
    const holds = data.my_share !== null && unlocked !== null && data.my_share.user_key_id === unlocked.userKeyId;
    const current = data.generations.find(g => g.retired_at === null) ?? null;
    const waiting = waitingMembers(data);
    const run = async (kind: 'create' | 'share') => {
        setBusy(kind);
        try {
            if (kind === 'create') {
                await ensureGeneration(group.id);
                toast.success(t('e2e.groups.created'));
            } else if (current !== null) {
                const n = await shareGroupKey(group.id, current.group_key_id, waiting);
                toast.success(t('e2e.shared', { keys: 0, shares: n }));
            }
            refetch();
        } catch (e) {
            toast.error(e2eErrorMessage(t, e));
        } finally {
            setBusy(null);
        }
    };
    return (
        <div className='mt-3 space-y-3 border-t border-line pt-3'>
            <p className='text-xs text-muted'>
                {t('e2e.groups.generations', { n: formatNumber(data.generations.length, i18n.language) })}
            </p>
            <ul className='space-y-1 text-sm'>
                {data.members.map(m => (
                    <li key={m.id} className='flex flex-wrap items-center gap-2'>
                        <span className='break-all' dir='auto'>
                            {m.display_name}
                        </span>
                        <E2EStatusBadge status={m.e2e_status} />
                    </li>
                ))}
            </ul>
            <div className='flex flex-wrap gap-2'>
                {current === null && (
                    <Button
                        size='sm'
                        icon='key'
                        disabled={unlocked === null}
                        busy={busy === 'create'}
                        onClick={() => void run('create')}
                    >
                        {t('e2e.groups.create')}
                    </Button>
                )}
                {current !== null && waiting.length > 0 && (
                    <Button
                        size='sm'
                        icon='share'
                        disabled={!holds}
                        busy={busy === 'share'}
                        onClick={() => void run('share')}
                    >
                        {t('e2e.shareKeys')}
                    </Button>
                )}
                {current !== null && (
                    <Button size='sm' icon='autorenew' disabled={!holds} onClick={() => setRekeying(true)}>
                        {t('e2e.groups.rekey')}
                    </Button>
                )}
            </div>
            {unlocked === null && <p className='text-xs text-muted'>{t('e2e.key.unlockFirst')}</p>}
            {unlocked !== null && current !== null && !holds && (
                <p className='text-xs text-muted'>{t('e2e.groups.notHolder')}</p>
            )}
            <ConfirmDialog
                open={rekeying}
                title={t('e2e.groups.rekey')}
                confirmLabel={t('e2e.groups.rekey')}
                onClose={() => setRekeying(false)}
                onConfirm={async () => {
                    await createGeneration(group.id);
                    toast.success(t('e2e.groups.rekeyed'));
                    refetch();
                }}
            >
                {t('e2e.groups.rekeyText')}
            </ConfirmDialog>
        </div>
    );
}

/** The key of each group of the user: its fingerprint, the members holding it, and the rekey advice. */
export function GroupKeysSection() {
    const { t, i18n } = useTranslation();
    const { data, error, refetch } = useQuery<MyGroupList>('me/groups', () => api<MyGroupList>('/me/groups'));
    const [openId, setOpenId] = useState<number | null>(null);
    let body;
    if (error !== undefined && data === undefined) {
        body = <LoadError error={error} retry={refetch} />;
    } else if (data === undefined) {
        body = <Skeleton lines={2} />;
    } else if (data.items.length === 0) {
        body = <p className='text-sm text-muted'>{t('preferences.noGroups')}</p>;
    } else {
        body = (
            <ul className='space-y-3'>
                {data.items.map(g => (
                    <li key={g.id} className='rounded-md border border-line p-4' data-testid='group-key'>
                        <div className='flex flex-wrap items-start justify-between gap-2'>
                            <div className='min-w-0 space-y-1'>
                                <p className='font-medium break-words' dir='auto'>
                                    {g.name}
                                </p>
                                <p className='font-mono text-xs break-all text-muted'>
                                    {g.e2e_key === null ? t('groups.noGroupKey') : g.e2e_key.fingerprint}
                                </p>
                                <p className='text-xs text-muted'>
                                    {t('e2e.groups.holders', { n: formatNumber(g.e2e_key_holders, i18n.language) })}
                                </p>
                                {g.e2e_rekey_suggested_at !== null && (
                                    <Badge tone='warning'>{t('e2e.groups.rekeySuggested')}</Badge>
                                )}
                            </div>
                            <Button
                                size='sm'
                                variant='ghost'
                                icon={openId === g.id ? 'expand_less' : 'expand_more'}
                                aria-expanded={openId === g.id}
                                onClick={() => setOpenId(openId === g.id ? null : g.id)}
                            >
                                {t('e2e.groups.details')}
                            </Button>
                        </div>
                        {openId === g.id && <GroupKeyDetail group={g} />}
                    </li>
                ))}
            </ul>
        );
    }
    return (
        <section className={`space-y-4 p-5 ${CARD}`}>
            <h2 className='text-lg font-semibold'>{t('e2e.groups.title')}</h2>
            <p className='text-sm text-muted'>{t('e2e.groups.text')}</p>
            {body}
        </section>
    );
}
