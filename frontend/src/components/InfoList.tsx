import type { ReactNode } from 'react';

/** The columns of an InfoList: the labels take at most half of the width. */
const COLUMNS = 'grid-cols-[fit-content(50%)_minmax(0,1fr)]';
const WIDE_COLUMNS = `${COLUMNS} lg:grid-cols-[fit-content(25%)_minmax(0,1fr)_fit-content(25%)_minmax(0,1fr)]`;

/** A list of facts: each label on the left and its value on the right. */
export function InfoList({
    children,
    wide = false,
}: {
    children: ReactNode;
    /** Puts two facts on a line from the lg width. */
    wide?: boolean;
}) {
    return <dl className={`grid gap-x-4 gap-y-1.5 text-sm ${wide ? WIDE_COLUMNS : COLUMNS}`}>{children}</dl>;
}

/** A fact of an InfoList. */
export function Info({ label, children }: { label: ReactNode; children: ReactNode }) {
    return (
        <>
            <dt className='text-muted'>{label}</dt>
            <dd className='min-w-0 wrap-anywhere'>{children}</dd>
        </>
    );
}
