import { useId, useState, type InputHTMLAttributes, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import { useQuery } from '../../api/query';
import type { AdminUserPage, GroupLookup, GroupPage, UserLookup } from '../../api/types';
import { Button } from '../../components/Button';
import { Icon } from '../../components/Icon';
import { SearchField } from '../../components/SearchField';
import { CONTROL_HEIGHT, INPUT } from '../../components/styles';
import { UserLabel } from '../../components/UserLabel';
import { isEnterCommand } from '../../lib/enterKey';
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
        return <p className='text-muted'>{t('requests.members.none')}</p>;
    }
    const removal = (onRemove: () => void) => (
        <Button size='xs' variant='ghost' onClick={onRemove}>
            {t('requests.members.remove')}
        </Button>
    );
    return (
        <ul className='divide-y divide-line'>
            {groups.map(g => (
                <li key={`g${g.id}`} className={`flex ${CONTROL_HEIGHT} items-center gap-2 py-1`}>
                    <Icon name='group' className='text-xl text-muted' />
                    <span className={`min-w-0 flex-1 wrap-anywhere ${g.deleted ? 'text-muted' : ''}`}>
                        {g.deleted ? t('owner.deletedGroup', { name: g.name }) : g.name}
                        {g.member_count !== undefined && (
                            <span className='ml-1 text-sm text-muted'>
                                {t('requests.members.groupCount', { count: g.member_count })}
                            </span>
                        )}
                    </span>
                    {onRemoveGroup !== undefined && removal(() => onRemoveGroup(g))}
                </li>
            ))}
            {users.map(u => (
                <li key={`u${u.id}`} className={`flex ${CONTROL_HEIGHT} items-center gap-2 py-1`}>
                    <Icon name='person' className='text-xl text-muted' />
                    <span className='min-w-0 flex-1 wrap-anywhere'>
                        <UserLabel user={u} />
                    </span>
                    {onRemoveUser !== undefined && removal(() => onRemoveUser(u))}
                </li>
            ))}
        </ul>
    );
}

/** What a search found, each with a button that adds it, or that nothing matches. */
function Results({ items }: { items: readonly { id: number; label: ReactNode; onAdd: () => void }[] }) {
    const { t } = useTranslation();
    return (
        <ul className='mt-1 divide-y divide-line'>
            {items.length === 0 && <li className='text-sm text-muted'>{t('requests.members.noMatch')}</li>}
            {items.map(x => (
                <li key={x.id} className='flex items-center gap-2 py-1'>
                    <span className='min-w-0 flex-1 wrap-anywhere'>{x.label}</span>
                    <Button size='sm' onClick={x.onAdd}>
                        {t('common.add')}
                    </Button>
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
        <div>
            <SearchField value={q} onChange={setQ} label={t('requests.members.searchUsers')} />
            {query !== '' && data !== undefined && (
                <Results
                    items={data.items.map(u => ({ id: u.id, label: <UserLabel user={u} />, onAdd: () => onAdd(u) }))}
                />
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
        <div>
            <SearchField value={q} onChange={setQ} label={t('requests.members.searchGroups')} />
            {query !== '' && data !== undefined && (
                <Results
                    items={data.items.map(g => ({
                        id: g.id,
                        label: g.name,
                        onAdd: () => onAdd({ id: g.id, name: g.name, member_count: g.member_count }),
                    }))}
                />
            )}
        </div>
    );
}

/**
 * A text with a button that looks it up, also on Enter. find resolves to
 * why nothing was found, or to null, which empties the text.
 */
function LookUp({
    label,
    placeholder,
    button,
    find,
    options,
    ...input
}: {
    label: string;
    /** What to enter, short enough for a narrow input. */
    placeholder: string;
    button: string;
    find: (text: string) => Promise<string | null>;
    /** Values that the browser offers while typing. */
    options?: readonly string[];
} & Pick<InputHTMLAttributes<HTMLInputElement>, 'inputMode' | 'autoCapitalize' | 'spellCheck'>) {
    const { t } = useTranslation();
    const id = useId();
    const [text, setText] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const run = async () => {
        if (text.trim() === '') {
            setError(t('validation.required'));
            return;
        }
        setBusy(true);
        setError(null);
        const problem = await find(text.trim()).catch((e: unknown) => errorMessage(t, e));
        setBusy(false);
        setError(problem);
        if (problem === null) {
            setText('');
        }
    };
    return (
        <div>
            <div className='flex flex-wrap gap-2'>
                <input
                    {...input}
                    type='text'
                    className={`${INPUT} min-w-40 flex-1`}
                    aria-label={label}
                    placeholder={placeholder}
                    autoComplete='off'
                    list={options !== undefined ? `${id}-list` : undefined}
                    value={text}
                    aria-invalid={error !== null || undefined}
                    aria-describedby={error !== null ? `${id}-err` : undefined}
                    onChange={e => setText(e.currentTarget.value)}
                    onKeyDown={e => {
                        if (isEnterCommand(e)) {
                            e.preventDefault();
                            void run();
                        }
                    }}
                />
                {options !== undefined && (
                    <datalist id={`${id}-list`}>
                        {options.map(o => (
                            <option key={o} value={o} />
                        ))}
                    </datalist>
                )}
                <Button busy={busy} onClick={() => void run()}>
                    {button}
                </Button>
            </div>
            {error !== null && (
                <p id={`${id}-err`} className='mt-1 text-sm font-medium text-danger'>
                    {error}
                </p>
            )}
        </div>
    );
}

/** Users other than administrators look up a user by the exact email address, and see the name before adding. */
function UserLookUp({ onAdd }: { onAdd: (u: PickedUser) => void }) {
    const { t } = useTranslation();
    const [found, setFound] = useState<UserLookup | null>(null);
    return (
        <div>
            <LookUp
                label={t('requests.members.email')}
                placeholder={t('security.email')}
                button={t('requests.members.lookUp')}
                inputMode='email'
                autoCapitalize='none'
                spellCheck={false}
                find={async email => {
                    setFound(null);
                    try {
                        setFound(await api<UserLookup>('/users/lookup', { query: { email } }));
                        return null;
                    } catch (e) {
                        return isApiError(e, 'not_found') ? t('requests.members.userNotFound') : errorMessage(t, e);
                    }
                }}
            />
            {found !== null && (
                <Results
                    items={[
                        {
                            id: found.id,
                            label: <UserLabel user={found} />,
                            onAdd: () => {
                                onAdd(found);
                                setFound(null);
                            },
                        },
                    ]}
                />
            )}
        </div>
    );
}

/** Users other than administrators add a group by its exact name; their own groups are offered. */
function GroupLookUp({ onAdd }: { onAdd: (g: PickedGroup) => void }) {
    const { t } = useTranslation();
    const me = useMe();
    return (
        <LookUp
            label={t('requests.members.groupName')}
            placeholder={t('groups.name')}
            button={t('common.add')}
            options={me.groups.map(g => g.name)}
            find={async name => {
                const own = me.groups.find(g => g.name === name);
                if (own !== undefined) {
                    onAdd({ id: own.id, name: own.name });
                    return null;
                }
                try {
                    const g = await api<GroupLookup>('/groups/lookup', { query: { name } });
                    onAdd({ id: g.id, name: g.name });
                    return null;
                } catch (e) {
                    return isApiError(e, 'not_found') ? t('requests.members.groupNotFound') : errorMessage(t, e);
                }
            }}
        />
    );
}

/**
 * Finds users and groups to make members, side by side where there is room.
 * Administrators search the site; other users give the exact email address
 * of a user or the exact name of a group.
 */
export function MemberPicker({
    onAddUser,
    onAddGroup,
}: {
    onAddUser: (u: PickedUser) => void;
    onAddGroup: (g: PickedGroup) => void;
}) {
    const admin = isAdmin(useMe());
    return (
        <div className='@container'>
            <div className='grid gap-3 @lg:grid-cols-2'>
                {admin ? <UserSearch onAdd={onAddUser} /> : <UserLookUp onAdd={onAddUser} />}
                {admin ? <GroupSearch onAdd={onAddGroup} /> : <GroupLookUp onAdd={onAddGroup} />}
            </div>
        </div>
    );
}
