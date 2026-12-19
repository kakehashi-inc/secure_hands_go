import {
    useId,
    type InputHTMLAttributes,
    type ReactNode,
    type Ref,
    type SelectHTMLAttributes,
    type TextareaHTMLAttributes,
} from 'react';
import { CHECK, INPUT } from './styles';

interface FieldFrameProps {
    id: string;
    label: ReactNode;
    description?: ReactNode;
    error?: string | null;
    children: ReactNode;
    className?: string;
}

/** The label, the description and the error message around one control. */
function FieldFrame({ id, label, description, error, children, className = '' }: FieldFrameProps) {
    return (
        <div className={className}>
            <label htmlFor={id} className='mb-1 block text-base font-medium wrap-anywhere text-ink'>
                {label}
            </label>
            {children}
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
        </div>
    );
}

/** The aria-describedby of a control with description and error. */
function describedBy(id: string, description: unknown, error: unknown): string | undefined {
    const ids = [description !== undefined ? `${id}-desc` : '', error ? `${id}-err` : ''].filter(Boolean);
    return ids.length > 0 ? ids.join(' ') : undefined;
}

export interface TextFieldProps extends InputHTMLAttributes<HTMLInputElement> {
    label: ReactNode;
    description?: ReactNode;
    error?: string | null;
    fieldClassName?: string;
    ref?: Ref<HTMLInputElement>;
}

/** A labelled text input; an error marks it invalid and is read with it. */
export function TextField({ label, description, error, fieldClassName, id, className = '', ...rest }: TextFieldProps) {
    const auto = useId();
    const fid = id ?? auto;
    return (
        <FieldFrame id={fid} label={label} description={description} error={error} className={fieldClassName}>
            <input
                id={fid}
                className={`${INPUT} ${className}`}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy(fid, description, error)}
                {...rest}
            />
        </FieldFrame>
    );
}

/**
 * The attributes of every input of an email address: a text input (the
 * browser does not rewrite the value) with the email keyboard.
 */
export const EMAIL_INPUT = {
    type: 'text',
    inputMode: 'email',
    autoCapitalize: 'none',
    spellCheck: false,
} as const;

export interface TextAreaFieldProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
    label: ReactNode;
    description?: ReactNode;
    error?: string | null;
    fieldClassName?: string;
}

/** A labelled text area. */
export function TextAreaField({
    label,
    description,
    error,
    fieldClassName,
    id,
    className = '',
    ...rest
}: TextAreaFieldProps) {
    const auto = useId();
    const fid = id ?? auto;
    return (
        <FieldFrame id={fid} label={label} description={description} error={error} className={fieldClassName}>
            <textarea
                id={fid}
                className={`${INPUT} ${className}`}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy(fid, description, error)}
                {...rest}
            />
        </FieldFrame>
    );
}

export interface SelectFieldProps extends SelectHTMLAttributes<HTMLSelectElement> {
    label: ReactNode;
    description?: ReactNode;
    error?: string | null;
    fieldClassName?: string;
}

/** A labelled select. */
export function SelectField({
    label,
    description,
    error,
    fieldClassName,
    id,
    className = '',
    children,
    ...rest
}: SelectFieldProps) {
    const auto = useId();
    const fid = id ?? auto;
    return (
        <FieldFrame id={fid} label={label} description={description} error={error} className={fieldClassName}>
            <select
                id={fid}
                className={`${INPUT} ${className}`}
                aria-invalid={error ? true : undefined}
                aria-describedby={describedBy(fid, description, error)}
                {...rest}
            >
                {children}
            </select>
        </FieldFrame>
    );
}

export interface CheckboxProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'type'> {
    /** Puts the description beside the label where both fit in one line. */
    beside?: boolean;
    label: ReactNode;
    description?: ReactNode;
}

/** A check box with its label to the right. */
export function Checkbox({ label, description, beside = false, id, className = '', ...rest }: CheckboxProps) {
    const auto = useId();
    const fid = id ?? auto;
    return (
        <div className={`flex items-start gap-2.5 ${className}`}>
            <input
                id={fid}
                type='checkbox'
                className={`mt-0.5 ${CHECK}`}
                aria-describedby={description !== undefined ? `${fid}-desc` : undefined}
                {...rest}
            />
            <div className={beside ? 'flex min-w-0 flex-wrap items-baseline gap-x-2 text-base' : 'text-base'}>
                <label htmlFor={fid} className='text-ink'>
                    {label}
                </label>
                {description !== undefined && (
                    <p id={`${fid}-desc`} className='text-sm text-muted'>
                        {description}
                    </p>
                )}
            </div>
        </div>
    );
}

export interface RadioOption<T extends string> {
    value: T;
    label: ReactNode;
    description?: ReactNode;
}

export interface RadioGroupProps<T extends string> {
    legend: ReactNode;
    name: string;
    value: T;
    options: readonly RadioOption<T>[];
    onChange: (value: T) => void;
    /** Shows the options side by side. */
    inline?: boolean;
    disabled?: boolean;
    className?: string;
}

/** A group of radio buttons in a fieldset. */
export function RadioGroup<T extends string>({
    legend,
    name,
    value,
    options,
    onChange,
    inline = false,
    disabled,
    className = '',
}: RadioGroupProps<T>) {
    const base = useId();
    return (
        <fieldset className={className} disabled={disabled}>
            <legend className='mb-1 text-base font-medium text-ink'>{legend}</legend>
            <div className={inline ? 'flex flex-wrap gap-x-5 gap-y-2' : 'space-y-2'}>
                {options.map(o => {
                    const id = `${base}-${o.value}`;
                    return (
                        <div key={o.value} className='flex items-start gap-2.5'>
                            <input
                                id={id}
                                type='radio'
                                name={name}
                                value={o.value}
                                checked={value === o.value}
                                onChange={() => onChange(o.value)}
                                className={`mt-0.5 ${CHECK}`}
                                aria-describedby={o.description !== undefined ? `${id}-desc` : undefined}
                            />
                            <div className='text-base'>
                                <label htmlFor={id} className='text-ink'>
                                    {o.label}
                                </label>
                                {o.description !== undefined && (
                                    <p id={`${id}-desc`} className='text-sm text-muted'>
                                        {o.description}
                                    </p>
                                )}
                            </div>
                        </div>
                    );
                })}
            </div>
        </fieldset>
    );
}
