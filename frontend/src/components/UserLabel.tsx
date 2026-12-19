import { useTranslation } from 'react-i18next';

/** A user as named in the answers of the API. */
export interface UserLike {
    id: number;
    display_name: string;
    email?: string | null;
    deleted?: boolean;
    anonymized?: boolean;
}

/**
 * Shows a user as "display name (email address)", or the display name when
 * the email address is not given; a deleted user as "Deleted user: name"
 * without the address, and an anonymized one as "Deleted user #id".
 */
export function UserLabel({ user }: { user: UserLike }) {
    const { t } = useTranslation();
    if (user.anonymized) {
        return <span className='text-muted'>{t('users.anonymized', { id: user.id })}</span>;
    }
    if (user.deleted) {
        return <span className='text-muted'>{t('users.deleted', { name: user.display_name })}</span>;
    }
    if (user.email) {
        return (
            <span className='wrap-anywhere'>
                {t('users.withEmail', { name: user.display_name, email: user.email })}
            </span>
        );
    }
    return <span className='wrap-anywhere'>{user.display_name}</span>;
}
