import { useId, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { api } from '../../../api/client';
import { invalidate, useQuery } from '../../../api/query';
import type { AdminUserDetail, GroupLookup, GroupPage, GroupRef } from '../../../api/types';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { useE2ELossConfirm } from '../../../components/E2ELossConfirm';
import { TextField } from '../../../components/Field';
import { Section } from '../../../components/PageHeader';
import { TEXT_LINK } from '../../../components/styles';
import { useToast } from '../../../components/Toast';
import { errorMessage } from '../../../lib/errors';
import { userKey } from './UserProfileSection';

/** The groups that a user belongs to, with adding the user to a group by its name and removing. */
export function UserGroupsSection({ user }: { user: AdminUserDetail }) {
    const { t } = useTranslation();
    const toast = useToast();
    const loss = useE2ELossConfirm();
    const listId = useId();
    const [name, setName] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [removing, setRemoving] = useState<GroupRef | null>(null);
    const { data: groups } = useQuery<GroupPage>('groups?names', () =>
        api<GroupPage>('/groups', { query: { limit: 200 } })
    );

    const add = async (e: FormEvent) => {
        e.preventDefault();
        if (name.trim() === '') {
            setError(t('validation.required'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const group = await api<GroupLookup>('/groups/lookup', { query: { name } });
            await api(`/groups/${group.id}/members`, { method: 'POST', body: { user_id: user.id } });
            setName('');
            invalidate(userKey(user.id));
            invalidate('groups');
            toast.success(t('users.addedToGroup', { group: group.name }));
        } catch (err) {
            setError(errorMessage(t, err));
        } finally {
            setBusy(false);
        }
    };

    return (
        <Section title={t('users.groups')}>
            {user.groups.length === 0 ? (
                <p className='text-sm text-muted'>{t('users.noGroups')}</p>
            ) : (
                <ul className='divide-y divide-line rounded-md border border-line'>
                    {user.groups.map(g => (
                        <li
                            key={g.id}
                            className='flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-sm'
                        >
                            <Link to={`/admin/groups/${g.id}`} className={TEXT_LINK}>
                                {g.name}
                            </Link>
                            <Button size='sm' onClick={() => setRemoving(g)}>
                                {t('users.removeFromGroup')}
                            </Button>
                        </li>
                    ))}
                </ul>
            )}
            <form noValidate onSubmit={e => void add(e)} className='flex flex-wrap items-start gap-2'>
                <TextField
                    label={t('users.addToGroup')}
                    fieldClassName='w-full max-w-xs'
                    list={listId}
                    value={name}
                    onChange={e => setName(e.currentTarget.value)}
                    error={error}
                    autoComplete='off'
                />
                <datalist id={listId}>
                    {(groups?.items ?? [])
                        .filter(g => !user.groups.some(m => m.id === g.id))
                        .map(g => (
                            <option key={g.id} value={g.name} />
                        ))}
                </datalist>
                <Button type='submit' icon='group_add' busy={busy} className='mt-6'>
                    {t('common.add')}
                </Button>
            </form>
            <ConfirmDialog
                open={removing !== null}
                title={t('users.removeTitle', { group: removing?.name ?? '' })}
                confirmLabel={t('users.removeFromGroup')}
                danger
                onClose={() => setRemoving(null)}
                onConfirm={async () => {
                    if (removing !== null) {
                        const done = await loss.run(accept =>
                            api(`/groups/${removing.id}/members/${user.id}`, {
                                method: 'DELETE',
                                query: { accept_e2e_loss: accept || undefined },
                            })
                        );
                        if (!done) {
                            return;
                        }
                        invalidate(userKey(user.id));
                        invalidate('groups');
                        toast.success(t('users.removedFromGroup', { group: removing.name }));
                    }
                }}
            >
                {t('users.removeConfirm')}
            </ConfirmDialog>
            {loss.dialog}
        </Section>
    );
}
