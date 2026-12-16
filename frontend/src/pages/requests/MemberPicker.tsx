import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import { useQuery } from '../../api/query';
import type { AdminUserPage, GroupLookup, GroupPage, UserLookup } from '../../api/types';
import { Button } from '../../components/Button';
import { EMAIL_INPUT, SelectField, TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { SearchField } from '../../components/SearchField';
import { UserLabel } from '../../components/UserLabel';
import { errorMessage } from '../../lib/errors';
import { isAdmin, useMe } from '../../session/session';

/** How many search results the administrators are offered. */
const SEARCH_LIMIT = 10;

/** A user chosen as a member. */
export interface PickedUser {
    id: number;
    display_name: string;
    email?: string | null;
    deleted?: boolean;
}

/** A group chosen as a member. */
export interface PickedGroup {
    id: number;
    name: string;
    member_count?: number;
    deleted?: boolean;
}

/** The users and groups that are members, each with a remove button when onRemove is given. */
export function MemberList({
    users,
    groups,
    onRemoveUser,
    onRemoveGroup,
}: {
    users: readonly PickedUser[];
    groups: readonly PickedGroup[];
    onRemoveUser?: (u: PickedUser) => void;
    onRemoveGroup?: (g: PickedGroup) => void;
}) {
    const { t } = useTranslation();
    if (users.length === 0 && groups.length === 0) {
        return <p className='text-sm text-muted'>{t('requests.members.none')}</p>;
    }
    return (
        <ul className='divide-y divide-line rounded-md border border-line'>
            {groups.map(g => (
                <li key={`g${g.id}`} className='flex items-center gap-2 px-3 py-2 text-sm'>
                    <Icon name='group' className='shrink-0 text-base text-muted' />
                    <span className={`min-w-0 flex-1 break-words ${g.deleted ? 'text-muted' : ''}`}>
                        {g.deleted ? t('owner.deletedGroup', { name: g.name }) : g.name}
                        {g.member_count !== undefined && (
                            <span className='ml-1 text-xs text-muted'>
                                {t('requests.members.groupCount', { count: g.member_count })}
                            </span>
                        )}
                    </span>
                    {onRemoveGroup !== undefined && (
                        <Button size='sm' variant='ghost' icon='close' onClick={() => onRemoveGroup(g)}>
                            {t('requests.members.remove')}
                        </Button>
                    )}
                </li>
            ))}
            {users.map(u => (
                <li key={`u${u.id}`} className='flex items-center gap-2 px-3 py-2 text-sm'>
                    <Icon name='person' className='shrink-0 text-base text-muted' />
                    <span className='min-w-0 flex-1'>
                        <UserLabel user={u} />
                    </span>
                    {onRemoveUser !== undefined && (
                        <Button size='sm' variant='ghost' icon='close' onClick={() => onRemoveUser(u)}>
                            {t('requests.members.remove')}
                        </Button>
                    )}
                </li>
            ))}
        </ul>
    );
}

/** Administrators search the users of the site by name or email address. */
function UserSearch({ onAdd }: { onAdd: (u: PickedUser) => void }) {
    const { t } = useTranslation();
    const [q, setQ] = useState('');
    const query = q.trim();
    const { data } = useQuery<AdminUserPage>(query === '' ? null : `users?member-search=${query}`, () =>
        api<AdminUserPage>('/users', { query: { q: query, limit: SEARCH_LIMIT } })
    );
    return (
        <div className='space-y-2'>
            <SearchField value={q} onChange={setQ} label={t('requests.members.searchUsers')} />
            {query !== '' && data !== undefined && (
                <ul className='space-y-1'>
                    {data.items.length === 0 && <li className='text-sm text-muted'>{t('requests.members.noMatch')}</li>}
                    {data.items.map(u => (
                        <li key={u.id} className='flex items-center gap-2 text-sm'>
                            <span className='min-w-0 flex-1'>
                                <UserLabel user={u} />
                            </span>
                            <Button size='sm' icon='person_add' onClick={() => onAdd(u)}>
                                {t('common.add')}
                            </Button>
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}

/** Users other than administrators look up a user by the exact email address. */
function UserLookupField({ onAdd }: { onAdd: (u: PickedUser) => void }) {
    const { t } = useTranslation();
    const [email, setEmail] = useState('');
    const [found, setFound] = useState<UserLookup | null>(null);
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const lookUp = async () => {
        if (email.trim() === '') {
            setError(t('validation.required'));
            return;
        }
        setBusy(true);
        setError(null);
        setFound(null);
        try {
            setFound(await api<UserLookup>('/users/lookup', { query: { email: email.trim() } }));
        } catch (e) {
            setError(isApiError(e, 'not_found') ? t('requests.members.userNotFound') : errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <div className='space-y-2'>
            <div className='flex items-end gap-2'>
                <TextField
                    label={t('requests.members.email')}
                    {...EMAIL_INPUT}
                    fieldClassName='min-w-0 flex-1'
                    value={email}
                    onChange={e => {
                        setEmail(e.currentTarget.value);
                        setFound(null);
                    }}
                    onKeyDown={e => {
                        if (e.key === 'Enter') {
                            e.preventDefault();
                            void lookUp();
                        }
                    }}
                    error={error}
                />
                <Button icon='person_search' busy={busy} onClick={() => void lookUp()} className='mb-0.5'>
                    {t('requests.members.lookUp')}
                </Button>
            </div>
            {found !== null && (
                <div className='flex items-center gap-2 rounded-md bg-subtle px-3 py-2 text-sm'>
                    <span className='min-w-0 flex-1'>
                        <UserLabel user={found} />
                    </span>
                    <Button
                        size='sm'
                        variant='primary'
                        icon='person_add'
                        onClick={() => {
                            onAdd(found);
                            setFound(null);
                            setEmail('');
                        }}
                    >
                        {t('common.add')}
                    </Button>
                </div>
            )}
        </div>
    );
}

/** Administrators search the groups of the site by name. */
function GroupSearch({ onAdd }: { onAdd: (g: PickedGroup) => void }) {
    const { t } = useTranslation();
    const [q, setQ] = useState('');
    const query = q.trim();
    const { data } = useQuery<GroupPage>(query === '' ? null : `groups?member-search=${query}`, () =>
        api<GroupPage>('/groups', { query: { q: query, limit: SEARCH_LIMIT } })
    );
    return (
        <div className='space-y-2'>
            <SearchField value={q} onChange={setQ} label={t('requests.members.searchGroups')} />
            {query !== '' && data !== undefined && (
                <ul className='space-y-1'>
                    {data.items.length === 0 && <li className='text-sm text-muted'>{t('requests.members.noMatch')}</li>}
                    {data.items.map(g => (
                        <li key={g.id} className='flex items-center gap-2 text-sm'>
                            <Icon name='group' className='text-base text-muted' />
                            <span className='min-w-0 flex-1 break-words'>{g.name}</span>
                            <Button
                                size='sm'
                                icon='group_add'
                                onClick={() => onAdd({ id: g.id, name: g.name, member_count: g.member_count })}
                            >
                                {t('common.add')}
                            </Button>
                        </li>
                    ))}
                </ul>
            )}
        </div>
    );
}

/**
 * Users other than administrators choose one of their groups, or look up
 * another group by its exact name.
 */
function GroupChoice({ onAdd }: { onAdd: (g: PickedGroup) => void }) {
    const { t } = useTranslation();
    const me = useMe();
    const [chosen, setChosen] = useState(me.groups[0]?.id ?? 0);
    const [name, setName] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const lookUp = async () => {
        if (name.trim() === '') {
            setError(t('validation.required'));
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const g = await api<GroupLookup>('/groups/lookup', { query: { name: name.trim() } });
            onAdd({ id: g.id, name: g.name });
            setName('');
        } catch (e) {
            setError(isApiError(e, 'not_found') ? t('requests.members.groupNotFound') : errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <div className='space-y-3'>
            {me.groups.length > 0 && (
                <div className='flex items-end gap-2'>
                    <SelectField
                        label={t('requests.members.myGroups')}
                        fieldClassName='min-w-0 flex-1'
                        value={String(chosen)}
                        onChange={e => setChosen(Number(e.currentTarget.value))}
                    >
                        {me.groups.map(g => (
                            <option key={g.id} value={g.id}>
                                {g.name}
                            </option>
                        ))}
                    </SelectField>
                    <Button
                        icon='group_add'
                        className='mb-0.5'
                        onClick={() => {
                            const g = me.groups.find(x => x.id === chosen);
                            if (g !== undefined) {
                                onAdd({ id: g.id, name: g.name });
                            }
                        }}
                    >
                        {t('common.add')}
                    </Button>
                </div>
            )}
            <div className='flex items-end gap-2'>
                <TextField
                    label={t('requests.members.groupName')}
                    fieldClassName='min-w-0 flex-1'
                    value={name}
                    autoComplete='off'
                    onChange={e => setName(e.currentTarget.value)}
                    onKeyDown={e => {
                        if (e.key === 'Enter') {
                            e.preventDefault();
                            void lookUp();
                        }
                    }}
                    error={error}
                />
                <Button icon='group_add' busy={busy} className='mb-0.5' onClick={() => void lookUp()}>
                    {t('requests.members.lookUpAndAdd')}
                </Button>
            </div>
        </div>
    );
}

/**
 * Finds users and groups to make members: administrators search the site,
 * other users give the exact email address of a user and check the name
 * before adding, and choose a group of their own or give the exact name.
 */
export function MemberPicker({
    onAddUser,
    onAddGroup,
}: {
    onAddUser: (u: PickedUser) => void;
    onAddGroup: (g: PickedGroup) => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const admin = isAdmin(me);
    return (
        <div className='grid gap-4 md:grid-cols-2'>
            <fieldset className='space-y-2'>
                <legend className='mb-1 text-sm font-medium'>{t('requests.members.addUser')}</legend>
                {admin ? <UserSearch onAdd={onAddUser} /> : <UserLookupField onAdd={onAddUser} />}
            </fieldset>
            <fieldset className='space-y-2'>
                <legend className='mb-1 text-sm font-medium'>{t('requests.members.addGroup')}</legend>
                {admin ? <GroupSearch onAdd={onAddGroup} /> : <GroupChoice onAdd={onAddGroup} />}
            </fieldset>
        </div>
    );
}
