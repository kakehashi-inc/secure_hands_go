import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { displayRecoveryKey } from '../crypto/userKey';
import { Button } from './Button';
import { Dialog } from './Dialog';
import { Checkbox, TextField } from './Field';
import { InlineAlert } from './InlineAlert';

/** The name of the text file that "Save as a text file" offers. */
const FILE_NAME = 'secure_hands-recovery-key.txt';

/**
 * Shows a new recovery key once, with copy, save as a text file and print.
 * It closes only after the user confirms that the key is kept in a safe
 * place and types its last 4 characters.
 */
export function RecoveryKeyDialog({ recoveryKey, onDone }: { recoveryKey: string | null; onDone: () => void }) {
    const { t } = useTranslation();
    const [kept, setKept] = useState(false);
    const [tail, setTail] = useState('');
    const [copied, setCopied] = useState<'idle' | 'copied' | 'failed'>('idle');
    const shown = recoveryKey === null ? '' : displayRecoveryKey(recoveryKey);
    const tailOk = recoveryKey !== null && tail.trim().toLowerCase() === recoveryKey.slice(-4);
    const done = () => {
        setKept(false);
        setTail('');
        setCopied('idle');
        onDone();
    };
    const save = () => {
        const url = URL.createObjectURL(new Blob([`${shown}\n`], { type: 'text/plain' }));
        const a = document.createElement('a');
        a.href = url;
        a.download = FILE_NAME;
        a.hidden = true;
        document.body.append(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 10_000);
    };
    return (
        <Dialog
            open={recoveryKey !== null}
            title={t('e2e.recovery.title')}
            onClose={() => {}}
            footer={
                <Button variant='primary' disabled={!kept || !tailOk} onClick={done}>
                    {t('e2e.recovery.done')}
                </Button>
            }
        >
            <InlineAlert tone='warning'>{t('e2e.recovery.once')}</InlineAlert>
            <div className='print-target space-y-2'>
                <p className='text-sm font-medium'>{t('e2e.recovery.label')}</p>
                <p
                    className='rounded-md border border-line bg-subtle px-3 py-2 font-mono text-base break-all select-all'
                    data-testid='recovery-key'
                >
                    {shown}
                </p>
            </div>
            <div className='flex flex-wrap gap-2'>
                <Button
                    size='sm'
                    icon='content_copy'
                    onClick={() =>
                        navigator.clipboard.writeText(shown).then(
                            () => setCopied('copied'),
                            () => setCopied('failed')
                        )
                    }
                >
                    {copied === 'copied' ? t('common.copied') : t('common.copy')}
                </Button>
                <Button size='sm' icon='download' onClick={save}>
                    {t('e2e.recovery.saveText')}
                </Button>
                <Button size='sm' icon='print' onClick={() => window.print()}>
                    {t('e2e.recovery.print')}
                </Button>
            </div>
            {copied === 'failed' && <p className='text-xs text-warning'>{t('e2e.recovery.copyFailed')}</p>}
            <Checkbox label={t('e2e.recovery.kept')} checked={kept} onChange={e => setKept(e.currentTarget.checked)} />
            <TextField
                label={t('e2e.recovery.tail')}
                value={tail}
                maxLength={8}
                autoComplete='off'
                spellCheck={false}
                autoCapitalize='none'
                onChange={e => setTail(e.currentTarget.value)}
                error={tail !== '' && !tailOk ? t('e2e.recovery.tailMismatch') : null}
            />
        </Dialog>
    );
}
