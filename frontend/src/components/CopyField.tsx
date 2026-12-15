import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from './Button';
import { INPUT } from './styles';

/** A read-only value with a button that copies it to the clipboard. */
export function CopyField({ label, value }: { label: string; value: string }) {
    const { t } = useTranslation();
    const id = useId();
    const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
    const copy = () => {
        navigator.clipboard.writeText(value).then(
            () => setState('copied'),
            () => setState('failed')
        );
    };
    return (
        <div>
            <label htmlFor={id} className='mb-1 block text-sm font-medium'>
                {label}
            </label>
            <div className='flex gap-2'>
                <input
                    id={id}
                    readOnly
                    value={value}
                    className={`${INPUT} font-mono`}
                    onFocus={e => e.currentTarget.select()}
                    spellCheck={false}
                />
                <Button icon='content_copy' onClick={copy}>
                    {t('common.copy')}
                </Button>
            </div>
            <p role='status' className='mt-1 min-h-4 text-xs text-muted'>
                {state === 'copied' ? t('common.copied') : state === 'failed' ? t('common.copyFailed') : ''}
            </p>
        </div>
    );
}
