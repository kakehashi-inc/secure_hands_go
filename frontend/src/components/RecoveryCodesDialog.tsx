import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { copyText } from '../lib/clipboard';
import { saveBlob } from '../lib/download';
import { recoveryCodesText } from '../lib/twoFactor';
import { Button } from './Button';
import { Dialog } from './Dialog';
import { Checkbox } from './Field';
import { InlineAlert } from './InlineAlert';

/** The name of the text file that "Save as a text file" offers. */
const FILE_NAME = 'secure_hands-recovery-codes.txt';

/**
 * Shows new recovery codes of two-factor authentication once, with copy,
 * save as a text file and print. It closes only after the user confirms
 * that the codes are kept in a safe place.
 */
export function RecoveryCodesDialog({ codes, onDone }: { codes: readonly string[] | null; onDone: () => void }) {
    const { t } = useTranslation();
    const [kept, setKept] = useState(false);
    const [copied, setCopied] = useState<'idle' | 'copied' | 'failed'>('idle');
    const text = recoveryCodesText(codes ?? []);
    const done = () => {
        setKept(false);
        setCopied('idle');
        onDone();
    };
    return (
        <Dialog
            open={codes !== null}
            title={t('twoFactor.codes.title')}
            onClose={() => {}}
            footer={
                <Button variant='primary' disabled={!kept} onClick={done}>
                    {t('twoFactor.codes.done')}
                </Button>
            }
        >
            <InlineAlert tone='warning'>{t('twoFactor.codes.once')}</InlineAlert>
            <ul
                className='print-target grid grid-cols-1 gap-x-6 gap-y-1 rounded-md border border-line bg-subtle px-3 py-2 font-mono text-base sm:grid-cols-2'
                data-testid='recovery-codes'
            >
                {(codes ?? []).map(code => (
                    <li key={code} className='select-all'>
                        {code}
                    </li>
                ))}
            </ul>
            <div className='flex flex-wrap gap-2'>
                <Button
                    size='sm'
                    icon='content_copy'
                    onClick={() =>
                        copyText(text).then(
                            () => setCopied('copied'),
                            () => setCopied('failed')
                        )
                    }
                >
                    {copied === 'copied' ? t('common.copied') : t('common.copy')}
                </Button>
                <Button
                    size='sm'
                    icon='download'
                    onClick={() => saveBlob(new Blob([text], { type: 'text/plain' }), FILE_NAME)}
                >
                    {t('twoFactor.codes.saveText')}
                </Button>
                <Button size='sm' icon='print' onClick={() => window.print()}>
                    {t('twoFactor.codes.print')}
                </Button>
            </div>
            {copied === 'failed' && <p className='text-sm text-warning'>{t('common.copyFailed')}</p>}
            <Checkbox
                label={t('twoFactor.codes.kept')}
                checked={kept}
                onChange={e => setKept(e.currentTarget.checked)}
            />
        </Dialog>
    );
}
