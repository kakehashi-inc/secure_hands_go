import type { ReactNode } from 'react';

/**
 * Rows of a form (FieldRow and LimitCheck) one below the other. From the
 * sm width their controls begin in one column, so that the eye follows a
 * single line.
 */
export function FormRows({ children }: { children: ReactNode }) {
    return (
        <div data-rows className='space-y-3'>
            {children}
        </div>
    );
}
