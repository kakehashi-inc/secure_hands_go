import type { ReactNode } from 'react';
import { CARD } from './styles';

/** A column of a DataList. */
export interface Column<T> {
    key: string;
    header: ReactNode;
    cell: (row: T) => ReactNode;
    /** Classes of the cells of the table. */
    className?: string;
}

/** How wide the place of a list must be to show it as a table, by how much its columns hold. */
const TABLE_FROM = {
    narrow: { table: '@lg:block', cards: '@lg:hidden' },
    medium: { table: '@min-[40rem]:block', cards: '@min-[40rem]:hidden' },
    wide: { table: '@4xl:block', cards: '@4xl:hidden' },
    wider: { table: '@5xl:block', cards: '@5xl:hidden' },
};

export interface DataListProps<T> {
    /** The name of the list for assistive technology. */
    caption: string;
    rows: readonly T[];
    rowKey: (row: T) => string | number;
    /** The first column is the title of each card. */
    columns: readonly Column<T>[];
    /** The buttons of a row, in the last column and beside the title of its card. */
    actions?: (row: T) => ReactNode;
    actionsHeader?: ReactNode;
    /** Without its own cards, for a list inside a card. */
    inset?: boolean;
    /** The room that the table needs; with less there are cards. */
    tableFrom?: keyof typeof TABLE_FROM;
}

/**
 * A list shown as a table where there is room for it and as cards where
 * there is not, so that nothing scrolls sideways. A card that is too narrow
 * for the labels beside the values puts each value under its label.
 */
export function DataList<T>({
    caption,
    rows,
    rowKey,
    columns,
    actions,
    actionsHeader,
    inset = false,
    tableFrom = 'medium',
}: DataListProps<T>) {
    const [title, ...rest] = columns;
    const edges = inset ? 'first:pl-0 last:pr-0' : '';
    const from = TABLE_FROM[tableFrom];
    return (
        <div className='@container'>
            <div className={`hidden ${from.table} ${inset ? '' : `overflow-hidden ${CARD}`}`}>
                <table className='w-full text-left text-base'>
                    <caption className='sr-only'>{caption}</caption>
                    <thead className='border-b border-line text-sm text-muted'>
                        <tr>
                            {columns.map(c => (
                                <th key={c.key} scope='col' className={`px-4 py-2.5 font-medium break-keep ${edges}`}>
                                    {c.header}
                                </th>
                            ))}
                            {actions !== undefined && (
                                <th scope='col' className={`px-4 py-2.5 text-right font-medium ${edges}`}>
                                    {actionsHeader}
                                </th>
                            )}
                        </tr>
                    </thead>
                    <tbody className='divide-y divide-line'>
                        {rows.map(row => (
                            <tr key={rowKey(row)} className='align-top transition-colors hover:bg-subtle/60'>
                                {columns.map(c => (
                                    <td key={c.key} className={`px-4 py-3 ${edges} ${c.className ?? ''}`}>
                                        {c.cell(row)}
                                    </td>
                                ))}
                                {actions !== undefined && (
                                    <td className={`px-4 py-3 ${edges}`}>
                                        <div className='-my-2 flex flex-wrap justify-end gap-2'>{actions(row)}</div>
                                    </td>
                                )}
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            <ul aria-label={caption} className={`${from.cards} ${inset ? 'divide-y divide-line' : 'space-y-3'}`}>
                {rows.map(row => (
                    <li key={rowKey(row)} className={inset ? 'py-4 last:pb-0' : `p-4 ${CARD}`}>
                        <div className='@container'>
                            <div className='flex flex-wrap items-start justify-between gap-x-3'>
                                {title !== undefined && (
                                    <div className='min-w-0 flex-1 basis-40 font-medium wrap-anywhere'>
                                        {title.cell(row)}
                                    </div>
                                )}
                                {actions !== undefined && (
                                    <div className='-my-2 ml-auto flex flex-wrap justify-end gap-2'>{actions(row)}</div>
                                )}
                            </div>
                            <dl className='mt-2 grid gap-x-3 text-sm @2xs:grid-cols-[fit-content(45%)_minmax(0,1fr)] @2xs:gap-y-1 [&>div:last-child>dd]:mb-0'>
                                {rest.map(c => (
                                    <div key={c.key} className='contents'>
                                        <dt className='text-muted'>{c.header}</dt>
                                        <dd className='mb-2 min-w-0 wrap-anywhere @2xs:mb-0'>{c.cell(row)}</dd>
                                    </div>
                                ))}
                            </dl>
                        </div>
                    </li>
                ))}
            </ul>
        </div>
    );
}
