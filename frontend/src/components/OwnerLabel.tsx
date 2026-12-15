import { useTranslation } from 'react-i18next';
import type { FileItem, UserRef } from '../api/types';
import { Icon } from './Icon';
import { UserLabel } from './UserLabel';

/**
 * A user reference of a file, or "No record" when there is none (a user
 * that was removed from the record).
 */
export function UserRefLabel({ user }: { user: UserRef | null }) {
    const { t } = useTranslation();
    if (user === null) {
        return <span className='text-muted'>{t('owner.noRecord')}</span>;
    }
    return <UserLabel user={user} />;
}

/**
 * The owner of a file: a user, a group with the group icon (a deleted one
 * as "Deleted group: name"), or the shared area with its icon.
 */
export function OwnerLabel({ file }: { file: Pick<FileItem, 'owner_kind' | 'owner_user' | 'owner_group'> }) {
    const { t } = useTranslation();
    if (file.owner_kind === 'shared') {
        return (
            <span className='inline-flex items-center gap-1'>
                <Icon name='workspaces' className='text-base text-muted' />
                {t('owner.shared')}
            </span>
        );
    }
    if (file.owner_kind === 'group' && file.owner_group !== null) {
        return (
            <span className='inline-flex min-w-0 items-center gap-1'>
                <Icon name='group' className='shrink-0 text-base text-muted' />
                <span className={`break-words ${file.owner_group.deleted ? 'text-muted' : ''}`}>
                    {file.owner_group.deleted
                        ? t('owner.deletedGroup', { name: file.owner_group.name })
                        : file.owner_group.name}
                </span>
            </span>
        );
    }
    return <UserRefLabel user={file.owner_user} />;
}
