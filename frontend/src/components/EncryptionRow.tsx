import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { serverEncryptionValue, type ServerEncryptionPolicy } from '../lib/uploadSettings';
import { FieldRow } from './FieldRow';
import { CHECK, CONTROL_HEIGHT } from './styles';

/**
 * The row that chooses how new content is encrypted, under the policies of
 * the site: the server-side and the end-to-end encryption side by side,
 * and below them what the chosen ones mean. A required encryption cannot
 * be turned off, and one that is unavailable does not show. There is no
 * row when both are unavailable.
 */
export function EncryptionRow({
    server,
    serverOn,
    onServer,
    e2e,
    e2eOn,
    onE2e,
    note,
    extra,
}: {
    server: ServerEncryptionPolicy;
    /** The choice of the user, which the policy may override. */
    serverOn: boolean;
    onServer: (on: boolean) => void;
    /** The end-to-end policy of the site; unavailable also where the browser cannot encrypt. */
    e2e: 'unavailable' | 'optional' | 'required';
    /** Whether the content is encrypted end to end. */
    e2eOn: boolean;
    onE2e: (on: boolean) => void;
    /** A caution about the end-to-end encryption, such as how the link is shown. */
    note: string | null;
    /** What else the choice means. */
    extra?: string;
}) {
    const { t } = useTranslation();
    const id = useId();
    if (server === 'unavailable' && e2e === 'unavailable') {
        return null;
    }
    const check = (key: string, label: string, on: boolean, required: boolean, change: (on: boolean) => void) => (
        <span className={`flex ${CONTROL_HEIGHT} items-center gap-2.5`}>
            <input
                id={`${id}-${key}`}
                type='checkbox'
                className={CHECK}
                checked={on}
                disabled={required}
                aria-describedby={`${id}-help`}
                onChange={e => change(e.currentTarget.checked)}
            />
            <label htmlFor={`${id}-${key}`} className='text-base'>
                {label}
            </label>
        </span>
    );
    const serverChecked = serverEncryptionValue(server, serverOn);
    const help = e2eOn
        ? e2e === 'required'
            ? `${t('encryption.e2eRequired')} ${t('encryption.e2eHelp')}`
            : t('encryption.e2eHelp')
        : server === 'required'
          ? t('encryption.serverRequired')
          : serverChecked
            ? t('encryption.serverHelp')
            : '';
    return (
        <FieldRow label={t('encryption.label')}>
            <div className='flex flex-wrap items-center gap-x-6 gap-y-1'>
                {server !== 'unavailable' &&
                    check('server', t('encryption.server'), serverChecked, server === 'required', onServer)}
                {e2e !== 'unavailable' && check('e2e', t('encryption.e2e'), e2eOn, e2e === 'required', onE2e)}
            </div>
            <p id={`${id}-help`} className='mt-1 min-h-5 text-sm text-muted'>
                {help}
                {extra !== undefined && ` ${extra}`}
                {note !== null && <span className='text-warning'> {note}</span>}
            </p>
        </FieldRow>
    );
}
