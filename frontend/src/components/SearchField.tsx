import { useEffect, useId, useState } from 'react';
import { Icon } from './Icon';
import { INPUT } from './styles';

/** How long typing waits before the search follows it, in milliseconds. */
const SEARCH_DELAY_MS = 300;

/**
 * A keyword field that reports its text a moment after typing stops. A
 * change of value from outside replaces the text.
 */
export function SearchField({
    value,
    onChange,
    label,
}: {
    value: string;
    onChange: (q: string) => void;
    label: string;
}) {
    const id = useId();
    const [text, setText] = useState(value);
    const [shown, setShown] = useState(value);
    if (value !== shown) {
        setShown(value);
        setText(value);
    }
    useEffect(() => {
        if (text.trim() === value.trim()) {
            return;
        }
        const timer = window.setTimeout(() => onChange(text), SEARCH_DELAY_MS);
        return () => window.clearTimeout(timer);
    }, [text, value, onChange]);
    return (
        <div className='w-full max-w-md'>
            <label htmlFor={id} className='sr-only'>
                {label}
            </label>
            <div className='relative'>
                <Icon
                    name='search'
                    className='pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-lg text-muted'
                />
                <input
                    id={id}
                    type='search'
                    className={`${INPUT} pl-9`}
                    placeholder={label}
                    value={text}
                    onChange={e => setText(e.currentTarget.value)}
                    spellCheck={false}
                    autoCapitalize='none'
                />
            </div>
        </div>
    );
}
