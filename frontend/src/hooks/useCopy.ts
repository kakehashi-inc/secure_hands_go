import { useState } from 'react';
import { copyText } from '../lib/clipboard';

/** What became of the last copy of a value. */
export type CopyState = 'none' | 'copied' | 'failed';

/** Returns copy, which writes value to the clipboard, and its result until value changes. */
export function useCopy(value: string): { state: CopyState; copy: () => void } {
    const [last, setLast] = useState<{ value: string; state: CopyState } | null>(null);
    const copy = () => {
        copyText(value).then(
            () => setLast({ value, state: 'copied' }),
            () => setLast({ value, state: 'failed' })
        );
    };
    return { state: last !== null && last.value === value ? last.state : 'none', copy };
}
