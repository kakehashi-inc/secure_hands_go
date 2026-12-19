import { useId, type ReactNode } from 'react';
import { CHECK, CONTROL_HEIGHT } from './styles';

/** The ids that the controls of a LimitCheck are named and described by. */
export interface LimitCheckIds {
    labelId: string;
    /** The id of the error, while there is one. */
    errorId: string | undefined;
}

/**
 * A setting that a check box turns on, with its controls to the right of
 * the label. The controls always show and look unused while the setting is
 * off; a click on them turns it on. A required setting cannot be turned
 * off.
 */
export function LimitCheck({
    label,
    checked,
    onChecked,
    required = false,
    error = null,
    grow = false,
    children,
}: {
    label: ReactNode;
    checked: boolean;
    onChecked: (on: boolean) => void;
    required?: boolean;
    error?: string | null;
    /** Gives the controls the room that is left in the line. */
    grow?: boolean;
    children: (ids: LimitCheckIds) => ReactNode;
}) {
    const id = useId();
    const on = required || checked;
    return (
        <div className={`max-sm:w-full ${grow ? 'grow' : ''}`}>
            <div className='flex flex-wrap items-start gap-x-3 gap-y-1 max-sm:justify-between sm:in-data-rows:flex-nowrap sm:in-data-rows:gap-x-4'>
                <span
                    className={`flex ${CONTROL_HEIGHT} items-center gap-2.5 sm:in-data-rows:w-44 sm:in-data-rows:shrink-0`}
                >
                    <input
                        id={id}
                        type='checkbox'
                        className={CHECK}
                        checked={on}
                        disabled={required}
                        onChange={e => onChecked(e.currentTarget.checked)}
                    />
                    <label id={`${id}-label`} htmlFor={id} className='text-base'>
                        {label}
                    </label>
                </span>
                <div
                    data-off={on ? undefined : ''}
                    onClick={on ? undefined : () => onChecked(true)}
                    className={`flex min-w-0 flex-wrap items-start gap-2 ${grow ? 'grow' : ''}`}
                >
                    {children({ labelId: `${id}-label`, errorId: error !== null ? `${id}-err` : undefined })}
                </div>
            </div>
            {error !== null && (
                <p id={`${id}-err`} className='mt-1 text-sm font-medium text-danger sm:in-data-rows:pl-48'>
                    {error}
                </p>
            )}
        </div>
    );
}
