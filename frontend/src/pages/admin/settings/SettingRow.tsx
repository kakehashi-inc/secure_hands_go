import type { ReactNode } from 'react';
import { CHECK } from '../../../components/styles';

const LABEL = 'flex flex-wrap items-center gap-x-2 text-base font-medium text-ink @xl:min-h-10 @xl:w-60 @xl:shrink-0';

/** What every row of a setting shows around its input. */
export interface SettingRowProps {
    /** The id that the parts of the row derive theirs from; the input of a single value has it. */
    id: string;
    name: ReactNode;
    /** Whether the setting is required or optional, as text. */
    mark?: ReactNode;
    /** The range and the default, at the right of a short input. */
    aside?: string | null;
    /** What the setting does, below the input. */
    help?: ReactNode;
    error?: string | null;
}

/** The ids of the texts that describe the input of a row. */
export function describedBy({ id, aside, help, error }: Omit<SettingRowProps, 'name'>): string | undefined {
    const ids = [aside ? `${id}-aside` : '', help !== undefined ? `${id}-help` : '', error ? `${id}-err` : ''];
    return ids.filter(Boolean).join(' ') || undefined;
}

function Notes({ id, help, error }: { id: string; help?: ReactNode; error?: string | null }) {
    return (
        <>
            {help !== undefined && (
                <p id={`${id}-help`} className='mt-1 text-sm text-muted'>
                    {help}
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

/**
 * A row of a setting: its name on the left, and on the right the input with
 * the range and the default beside it and the explanation below. In a
 * narrow container the name goes above the input. single means that the
 * name labels one input; a row of several inputs is a group.
 */
export function SettingRow({
    single = false,
    children,
    ...row
}: SettingRowProps & { single?: boolean; children: ReactNode }) {
    const { id, name, mark, aside, help, error } = row;
    const label = (
        <>
            <span>{name}</span>
            {mark !== undefined && <span className='text-sm font-normal text-muted'>{mark}</span>}
        </>
    );
    return (
        <div
            role={single ? undefined : 'group'}
            aria-labelledby={single ? undefined : `${id}-label`}
            className='gap-x-6 space-y-1 @xl:flex @xl:items-start @xl:space-y-0'
        >
            {single ? (
                <label htmlFor={id} className={LABEL}>
                    {label}
                </label>
            ) : (
                <span id={`${id}-label`} className={LABEL}>
                    {label}
                </span>
            )}
            <div className='min-w-0 flex-1'>
                <div className='flex flex-wrap items-center gap-x-4 gap-y-1'>
                    {children}
                    {aside && (
                        <span id={`${id}-aside`} className='text-sm text-muted'>
                            {aside}
                        </span>
                    )}
                </div>
                <Notes id={id} help={help} error={error} />
            </div>
        </div>
    );
}

/** A row of a setting that a check box turns on, with the default and the explanation at its right. */
export function SettingCheckRow({
    checked,
    onChecked,
    disabled,
    ...row
}: SettingRowProps & { checked: boolean; onChecked: (on: boolean) => void; disabled?: boolean }) {
    const { id, name, mark, aside, help, error } = row;
    return (
        <div className='gap-x-6 @xl:flex @xl:items-start'>
            <span className={LABEL}>
                <span className='flex min-h-11 items-center gap-2.5 lg:min-h-10'>
                    <input
                        id={id}
                        type='checkbox'
                        className={CHECK}
                        checked={checked}
                        disabled={disabled}
                        aria-describedby={describedBy({ id, aside, help, error })}
                        onChange={e => onChecked(e.currentTarget.checked)}
                    />
                    <label htmlFor={id}>{name}</label>
                </span>
                {mark !== undefined && <span className='text-sm font-normal text-muted'>{mark}</span>}
            </span>
            <div className='min-w-0 flex-1 @xl:pt-2.5'>
                {aside && (
                    <p id={`${id}-aside`} className='text-sm text-muted'>
                        {aside}
                    </p>
                )}
                <Notes id={id} help={help} error={error} />
            </div>
        </div>
    );
}
