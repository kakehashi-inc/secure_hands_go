import { useId, type ReactNode } from 'react';
import { FieldRow } from './FieldRow';
import { CHECK, CONTROL_HEIGHT } from './styles';

/** A choice of a RadioRow. */
export interface RadioChoice<T extends string> {
    value: T;
    label: ReactNode;
    /**
     * The input that belongs to the choice, at its right; it gets the id of
     * the label of the choice, and of the error of the row while there is one.
     */
    control?: (labelId: string, errorId?: string) => ReactNode;
    /** What the choice means: below the row, or below the choice in a stacked row. */
    note?: ReactNode;
}

/**
 * A row of a form that chooses one of a few values: radio buttons side by
 * side, or one below the other when stacked, each with the input that it
 * needs at its right. The input of a choice that is not taken looks off,
 * and a click on it takes the choice. An error goes below them.
 */
export function RadioRow<T extends string>({
    label,
    value,
    options,
    onChange,
    stacked = false,
    disabled = false,
    error = null,
}: {
    label: ReactNode;
    value: T;
    options: readonly RadioChoice<T>[];
    onChange: (value: T) => void;
    stacked?: boolean;
    disabled?: boolean;
    error?: string | null;
}) {
    const name = useId();
    const note = (o: RadioChoice<T>) => (
        <p key={o.value} id={`${name}-${o.value}-note`} className='mt-1 text-sm text-muted'>
            {o.note}
        </p>
    );
    return (
        <FieldRow role='radiogroup' label={label}>
            <div className={stacked ? 'space-y-2' : 'flex flex-wrap items-center gap-x-6 gap-y-1'}>
                {options.map(o => (
                    <div key={o.value} className='min-w-0'>
                        <div className='flex flex-wrap items-center gap-x-3'>
                            <span className={`flex ${CONTROL_HEIGHT} items-center gap-2.5`}>
                                <input
                                    id={`${name}-${o.value}`}
                                    type='radio'
                                    name={name}
                                    className={CHECK}
                                    checked={value === o.value}
                                    disabled={disabled}
                                    onChange={() => onChange(o.value)}
                                    aria-describedby={o.note !== undefined ? `${name}-${o.value}-note` : undefined}
                                />
                                <label
                                    id={`${name}-${o.value}-label`}
                                    htmlFor={`${name}-${o.value}`}
                                    className='text-base'
                                >
                                    {o.label}
                                </label>
                            </span>
                            {o.control !== undefined && (
                                <div
                                    data-off={value === o.value ? undefined : ''}
                                    onClick={value === o.value ? undefined : () => onChange(o.value)}
                                    className='min-w-0'
                                >
                                    {o.control(`${name}-${o.value}-label`, error !== null ? `${name}-err` : undefined)}
                                </div>
                            )}
                        </div>
                        {stacked && o.note !== undefined && <div className='pl-7.5'>{note(o)}</div>}
                    </div>
                ))}
            </div>
            {!stacked && options.filter(o => o.note !== undefined).map(note)}
            {error !== null && (
                <p id={`${name}-err`} className='mt-1 text-sm font-medium text-danger'>
                    {error}
                </p>
            )}
        </FieldRow>
    );
}
