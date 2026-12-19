import { useId, type ReactNode } from 'react';
import { FOCUS_RING, SEGMENTS, segmentClass } from './styles';

/**
 * A choice of one of a few values shown side by side: radio buttons drawn
 * as one switch. The radio group around it names the choice.
 */
export function Segmented<T extends string>({
    value,
    options,
    onChange,
}: {
    value: T;
    options: readonly { value: T; label: ReactNode }[];
    onChange: (value: T) => void;
}) {
    const name = useId();
    return (
        <div className={SEGMENTS}>
            {options.map(o => (
                <label key={o.value} className={`relative cursor-pointer ${segmentClass(o.value === value)}`}>
                    <input
                        type='radio'
                        name={name}
                        value={o.value}
                        checked={o.value === value}
                        onChange={() => onChange(o.value)}
                        className={`absolute inset-0 cursor-pointer appearance-none rounded-full ${FOCUS_RING}`}
                    />
                    {o.label}
                </label>
            ))}
        </div>
    );
}
