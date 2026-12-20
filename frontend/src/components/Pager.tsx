import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from './Button';

/** The cursors of the pages of a list, from its first page. */
export interface CursorPages {
    /** The cursor of the shown page; undefined on the first page. */
    cursor: string | undefined;
    /** The 1-based number of the shown page. */
    page: number;
    next(cursor: string): void;
    previous(): void;
}

/**
 * Keeps the cursors of the pages of a list. A change of filter (the
 * filter of the list as a string) returns to the first page.
 */
export function useCursorPages(filter: string): CursorPages {
    const [state, setState] = useState<{ filter: string; stack: string[] }>({ filter, stack: [] });
    const stack = state.filter === filter ? state.stack : [];
    return {
        cursor: stack.at(-1),
        page: stack.length + 1,
        next: cursor => setState({ filter, stack: [...stack, cursor] }),
        previous: () => setState({ filter, stack: stack.slice(0, -1) }),
    };
}

/** The buttons to the previous and the next page of a list. */
export function Pager({ pages, nextCursor }: { pages: CursorPages; nextCursor: string | null | undefined }) {
    const { t } = useTranslation();
    if (pages.page === 1 && !nextCursor) {
        return null;
    }
    return (
        <nav aria-label={t('common.pagination')} className='mt-4 flex flex-wrap items-center justify-end gap-2'>
            <span className='text-sm text-muted'>{t('common.page', { page: pages.page })}</span>
            <Button size='sm' icon='chevron_left' disabled={pages.page === 1} onClick={pages.previous}>
                {t('common.previous')}
            </Button>
            <Button size='sm' disabled={!nextCursor} onClick={() => nextCursor && pages.next(nextCursor)}>
                {t('common.next')}
            </Button>
        </nav>
    );
}
