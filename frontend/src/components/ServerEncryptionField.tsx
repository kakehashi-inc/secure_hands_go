import { useTranslation } from 'react-i18next';
import { serverEncryptionValue, type ServerEncryptionPolicy } from '../lib/uploadSettings';
import { Checkbox } from './Field';

export interface ServerEncryptionFieldProps {
    /** The server-side encryption policy of the site. */
    policy: ServerEncryptionPolicy;
    /** The choice of the user, which the policy may override. */
    checked: boolean;
    onChange: (checked: boolean) => void;
}

/**
 * The choice of the server-side encryption of new content under the policy
 * of the site: nothing while the encryption is unavailable, a checked box
 * that cannot be changed while it is required, and a check box otherwise.
 */
export function ServerEncryptionField({ policy, checked, onChange }: ServerEncryptionFieldProps) {
    const { t } = useTranslation();
    if (policy === 'unavailable') {
        return null;
    }
    const required = policy === 'required';
    return (
        <Checkbox
            label={t('encryption.server')}
            checked={serverEncryptionValue(policy, checked)}
            disabled={required}
            onChange={e => onChange(e.currentTarget.checked)}
            description={required ? t('encryption.serverRequired') : t('encryption.serverHelp')}
        />
    );
}
