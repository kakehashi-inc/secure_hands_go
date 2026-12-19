import { useTranslation } from 'react-i18next';
import type { FileItem, UserRef } from '../api/types';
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
 * The owner of a file: a user, a group (a deleted one as "Deleted group:
 * name"), or the shared area.
 */
export function OwnerLabel({ file }: { file: Pick<FileItem, 'owner_kind' | 'owner_user' | 'owner_group'> }) {
    const { t } = useTranslation();
    if (file.owner_kind === 'shared') {
        return <span>{t('owner.shared')}</span>;
    }
    if (file.owner_kind === 'group' && file.owner_group !== null) {
        return (
            <span className={`wrap-anywhere ${file.owner_group.deleted ? 'text-muted' : ''}`}>
                {file.owner_group.deleted
                    ? t('owner.deletedGroup', { name: file.owner_group.name })
                    : file.owner_group.name}
            </span>
        );
    }
    return <UserRefLabel user={file.owner_user} />;
}
