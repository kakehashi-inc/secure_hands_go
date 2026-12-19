import { useId, type InputHTMLAttributes, type ReactNode, type Ref, type TextareaHTMLAttributes } from 'react';
import { FieldRow } from './FieldRow';
import { INPUT } from './styles';

/** The description and the error below the control with the id of a row. */
export function RowNotes({ id, description, error }: { id: string; description?: ReactNode; error?: string | null }) {
    return (
        <>
            {description !== undefined && (
                <p id={`${id}-desc`} className='mt-1 text-sm text-muted'>
                    {description}
                </p>
            )}
            {error && (
                <p id={`${id}-err`} className='mt-1 text-sm font-medium text-danger'>
                    {error}
                </p>
            )}
        </>
    );
}

/** The aria attributes that tie a control to its RowNotes. */
export function rowNotesProps(id: string, description: unknown, error: unknown) {
    const ids = [description !== undefined ? `${id}-desc` : '', error ? `${id}-err` : ''].filter(Boolean);
    return {
        'aria-invalid': error ? true : undefined,
        'aria-describedby': ids.length > 0 ? ids.join(' ') : undefined,
    };
}

export interface TextRowProps extends InputHTMLAttributes<HTMLInputElement> {
    label: ReactNode;
    description?: ReactNode;
    error?: string | null;
    /** Says beside the label that the value may be left out. */
    optional?: boolean;
    ref?: Ref<HTMLInputElement>;
}

/** A row of a form with one text input, and its description and error below the input. */
export function TextRow({ label, description, error, optional, className = '', ...rest }: TextRowProps) {
    const id = useId();
    return (
        <FieldRow label={label} htmlFor={id} optional={optional}>
            <input id={id} className={`${INPUT} ${className}`} {...rowNotesProps(id, description, error)} {...rest} />
            <RowNotes id={id} description={description} error={error} />
        </FieldRow>
    );
}

export interface TextAreaRowProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
    label: ReactNode;
    description?: ReactNode;
    error?: string | null;
    /** Says beside the label that the value may be left out. */
    optional?: boolean;
}

/** A row of a form with one text area, and its description and error below the input. */
export function TextAreaRow({ label, description, error, optional, className = '', ...rest }: TextAreaRowProps) {
    const id = useId();
    return (
        <FieldRow label={label} htmlFor={id} optional={optional}>
            <textarea
                id={id}
                className={`${INPUT} ${className}`}
                {...rowNotesProps(id, description, error)}
                {...rest}
            />
            <RowNotes id={id} description={description} error={error} />
        </FieldRow>
    );
}
