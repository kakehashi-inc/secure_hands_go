import { useId, type InputHTMLAttributes, type ReactNode } from 'react';
import { Button } from './Button';
import { INPUT } from './styles';
import { RowNotes, rowNotesProps } from './TextRow';

/** A labelled text input and the button that sends it in one line, with the error below them. */
export function ActionField({
    label,
    error,
    action,
    icon,
    busy,
    children,
    ...rest
}: {
    label: ReactNode;
    error: string | null;
    /** The text of the button. */
    action: string;
    icon?: string;
    busy: boolean;
    /** What the input refers to, such as its datalist. */
    children?: ReactNode;
} & InputHTMLAttributes<HTMLInputElement>) {
    const id = useId();
    return (
        <div className='max-w-lg'>
            <label htmlFor={id} className='mb-1 block text-base font-medium text-ink'>
                {label}
            </label>
            <div className='flex flex-wrap items-start gap-2'>
                <div className='min-w-40 flex-1'>
                    <input id={id} className={INPUT} {...rowNotesProps(id, undefined, error)} {...rest} />
                </div>
                <Button type='submit' icon={icon} busy={busy}>
                    {action}
                </Button>
            </div>
            {children}
            <RowNotes id={id} error={error} />
        </div>
    );
}
