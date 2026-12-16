import { useTranslation } from 'react-i18next';
import { Checkbox } from './Field';

export interface E2EFieldProps {
    /** The end-to-end policy of the site; unavailable also where the browser cannot encrypt. */
    policy: 'unavailable' | 'optional' | 'required';
    /** The choice of the user, which the policy may override. */
    checked: boolean;
    onChange: (checked: boolean) => void;
    /** A note under the choice, such as how the link is shown. */
    note?: string | null;
}

/**
 * The choice of end-to-end encryption under the policy of the site:
 * nothing while it is unavailable, a checked box that cannot be changed
 * while it is required, and a check box otherwise.
 */
export function E2EField({ policy, checked, onChange, note }: E2EFieldProps) {
    const { t } = useTranslation();
    if (policy === 'unavailable') {
        return null;
    }
    const required = policy === 'required';
    return (
        <div className='space-y-1'>
            <Checkbox
                label={t('encryption.e2e')}
                checked={required || checked}
                disabled={required}
                onChange={e => onChange(e.currentTarget.checked)}
                description={required ? t('encryption.e2eRequired') : t('encryption.e2eHelp')}
            />
            {note !== undefined && note !== null && <p className='pl-6 text-xs text-warning'>{note}</p>}
        </div>
    );
}
