import { useEffect, useReducer, useRef, type RefObject } from 'react';

/** The controls that a form marks as wrong; a wrong group of check boxes is entered at its first one. */
const INVALID =
    'input[aria-invalid="true"], select[aria-invalid="true"], textarea[aria-invalid="true"], ' +
    'fieldset[aria-invalid="true"] input';

/**
 * Returns the function to call when the form inside the element of ref is
 * submitted: the focus then moves to the first control marked as wrong, at
 * once or when the answer of the server marks it, so that the message is
 * on the screen. Input after the submission leaves the focus alone.
 */
export function useInvalidFocus(ref: RefObject<HTMLElement | null>): () => void {
    const seeking = useRef(false);
    const [, render] = useReducer((n: number) => n + 1, 0);
    useEffect(() => {
        if (!seeking.current) {
            return;
        }
        const control = ref.current?.querySelector<HTMLElement>(INVALID);
        if (control) {
            seeking.current = false;
            // In the middle of the screen, the message below the control is on it too.
            control.focus({ preventScroll: true });
            control.scrollIntoView({ block: 'center' });
        }
    });
    return () => {
        seeking.current = true;
        const stop = () => {
            seeking.current = false;
        };
        ref.current?.addEventListener('input', stop, { once: true });
        render();
    };
}
