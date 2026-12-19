import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useCopy } from '../hooks/useCopy';
import { generatePassword } from '../lib/generatePassword';
import { Button } from './Button';
import { CopyStatus } from './CopyStatus';
import { Dialog } from './Dialog';
import { IconButton } from './IconButton';

/**
 * Shows a random password in plain text, makes another as often as asked,
 * and gives the shown one to onApply. Closing it gives nothing.
 */
export function PasswordGeneratorDialog({
    onApply,
    onClose,
}: {
    onApply: (password: string) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const [password, setPassword] = useState(generatePassword);
    const { state, copy } = useCopy(password);
    return (
        <Dialog
            open
            title={t('limits.passwordGenerate')}
            onClose={onClose}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant='primary' data-autofocus onClick={() => onApply(password)}>
                        {t('filters.apply')}
                    </Button>
                </>
            }
        >
            <div>
                <div className='flex items-center gap-1'>
                    <output
                        aria-label={t('limits.password')}
                        className='min-w-0 flex-1 rounded-md border border-line bg-subtle px-3 py-2 font-mono text-lg break-all select-all'
                        data-testid='generated-password'
                    >
                        {password}
                    </output>
                    <IconButton
                        icon='refresh'
                        label={t('limits.passwordAgain')}
                        onClick={() => setPassword(generatePassword())}
                    />
                    <IconButton
                        icon={state === 'copied' ? 'check' : 'content_copy'}
                        label={t('limits.passwordCopy')}
                        onClick={copy}
                    />
                </div>
                <CopyStatus state={state} />
            </div>
        </Dialog>
    );
}
