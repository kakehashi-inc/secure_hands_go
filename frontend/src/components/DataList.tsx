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

export interface DataListProps<T> {
    /** The name of the list for assistive technology. */
    caption: string;
    rows: readonly T[];
    rowKey: (row: T) => string | number;
    /** The first column is the title of each card below the md width. */
    columns: readonly Column<T>[];
    /** The buttons of a row, in the last column and at the bottom of its card. */
    actions?: (row: T) => ReactNode;
    actionsHeader?: ReactNode;
}

/**
 * A list shown as a table from the md width and as cards below it, so that
 * a narrow screen does not scroll sideways. Below the sm width each value
 * of a card goes under its label.
 */
export function DataList<T>({ caption, rows, rowKey, columns, actions, actionsHeader }: DataListProps<T>) {
    const [title, ...rest] = columns;
    return (
        <>
            <div className={`hidden overflow-hidden md:block ${CARD}`}>
                <table className='w-full text-left text-sm'>
                    <caption className='sr-only'>{caption}</caption>
                    <thead className='border-b border-line bg-subtle text-xs text-muted'>
                        <tr>
                            {columns.map(c => (
                                <th key={c.key} scope='col' className='px-4 py-2.5 font-medium'>
                                    {c.header}
                                </th>
                            ))}
                            {actions !== undefined && (
                                <th scope='col' className='px-4 py-2.5 text-right font-medium'>
                                    {actionsHeader}
                                </th>
                            )}
                        </tr>
                    </thead>
                    <tbody className='divide-y divide-line'>
                        {rows.map(row => (
                            <tr key={rowKey(row)} className='align-top hover:bg-subtle/60'>
                                {columns.map(c => (
                                    <td key={c.key} className={`px-4 py-3 ${c.className ?? ''}`}>
                                        {c.cell(row)}
                                    </td>
                                ))}
                                {actions !== undefined && (
                                    <td className='px-4 py-3'>
                                        <div className='flex flex-wrap justify-end gap-2'>{actions(row)}</div>
                                    </td>
                                )}
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            <ul aria-label={caption} className='space-y-3 md:hidden'>
                {rows.map(row => (
                    <li key={rowKey(row)} className={`p-4 ${CARD}`}>
                        {title !== undefined && <div className='font-medium break-words'>{title.cell(row)}</div>}
                        <dl className='mt-2 grid grid-cols-1 gap-x-3 text-sm sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-1 [&>div:last-child>dd]:mb-0'>
                            {rest.map(c => (
                                <div key={c.key} className='contents'>
                                    <dt className='text-muted'>{c.header}</dt>
                                    <dd className='mb-2 min-w-0 break-words sm:mb-0'>{c.cell(row)}</dd>
                                </div>
                            ))}
                        </dl>
                        {actions !== undefined && <div className='mt-3 flex flex-wrap gap-2'>{actions(row)}</div>}
                    </li>
                ))}
            </ul>
        </>
    );
}
