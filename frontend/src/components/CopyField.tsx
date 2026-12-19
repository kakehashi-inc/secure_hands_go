import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useCopy } from '../hooks/useCopy';
import { Button, type ButtonVariant } from './Button';
import { CopyStatus } from './CopyStatus';
import { INPUT } from './styles';

/**
 * A read-only value with a button that copies it to the clipboard and
 * further buttons at its right (children). The button says that the value
 * was copied.
 */
export function CopyInput({
    id,
    value,
    variant,
    children,
}: {
    id: string;
    value: string;
    /** The look of the button that copies. */
    variant?: ButtonVariant;
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const { state, copy } = useCopy(value);
    return (
        <div>
            <div className='flex flex-wrap gap-2'>
                <input
                    id={id}
                    readOnly
                    value={value}
                    dir='ltr'
                    className={`${INPUT} min-w-40 flex-1`}
                    onFocus={e => e.currentTarget.select()}
                    spellCheck={false}
                />
                <Button variant={variant} icon={state === 'copied' ? 'check' : 'content_copy'} onClick={copy}>
                    {state === 'copied' ? t('common.copied') : t('common.copy')}
                </Button>
                {children}
            </div>
            <CopyStatus state={state} />
        </div>
    );
}

/** A read-only value under its label with a button that copies it to the clipboard. */
export function CopyField({ label, value }: { label: string; value: string }) {
    const id = useId();
    return (
        <div>
            <label htmlFor={id} className='mb-1 block text-base font-medium'>
                {label}
            </label>
            <CopyInput id={id} value={value} />
        </div>
    );
}
