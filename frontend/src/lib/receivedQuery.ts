// The conditions of the list of received files as the query of /files
// (view=received and the names of GET /received-files), without the values
// that are the defaults, so that the same conditions give the same text.

/** The sort keys of the received files. */
export type ReceivedSort = 'uploaded' | 'name' | 'size';
/** The orders of the list. */
export type ReceivedOrder = 'asc' | 'desc';

export const RECEIVED_SORTS: readonly ReceivedSort[] = ['uploaded', 'name', 'size'];

/** The query value of view that shows the received files on /files. */
export const RECEIVED_VIEW = 'received';

/** Which link the received files came through. */
export type ReceivedLink = { kind: 'all' } | { kind: 'request'; id: number } | { kind: 'unlinked' };

/** The conditions of the received files. */
export interface ReceivedFilters {
    link: ReceivedLink;
    q: string;
    sort: ReceivedSort;
    /** null is the default order of sort. */
    order: ReceivedOrder | null;
}

export const EMPTY_RECEIVED_FILTERS: ReceivedFilters = { link: { kind: 'all' }, q: '', sort: 'uploaded', order: null };

/** Returns the default order of sort: the newest and the largest first, names from A. */
export function defaultReceivedOrder(sort: ReceivedSort): ReceivedOrder {
    return sort === 'name' ? 'asc' : 'desc';
}

/** Returns the order of the list. */
export function receivedOrder(f: ReceivedFilters): ReceivedOrder {
    return f.order ?? defaultReceivedOrder(f.sort);
}

/** Reports whether params ask for the received files. */
export function isReceivedView(params: URLSearchParams): boolean {
    return params.get('view') === RECEIVED_VIEW;
}

/** Reads the conditions of params; values that are not valid are left out. */
export function parseReceivedFilters(params: URLSearchParams): ReceivedFilters {
    const id = params.get('file_request_id');
    const sort = params.get('sort');
    const order = params.get('order');
    let link: ReceivedLink = { kind: 'all' };
    if (id !== null && /^[1-9]\d{0,15}$/.test(id)) {
        link = { kind: 'request', id: Number(id) };
    } else if (params.get('unlinked') === 'true') {
        link = { kind: 'unlinked' };
    }
    const f: ReceivedFilters = {
        link,
        q: params.get('q') ?? '',
        sort: RECEIVED_SORTS.includes(sort as ReceivedSort) ? (sort as ReceivedSort) : 'uploaded',
        order: order === 'asc' || order === 'desc' ? order : null,
    };
    if (f.order === defaultReceivedOrder(f.sort)) {
        f.order = null;
    }
    return f;
}

/**
 * Returns the conditions of f as the query of the API (without view), the
 * names in alphabetical order and without the defaults.
 */
export function receivedApiQuery(f: ReceivedFilters): string {
    const params = new URLSearchParams();
    if (f.link.kind === 'request') {
        params.set('file_request_id', String(f.link.id));
    }
    if (f.order !== null && f.order !== defaultReceivedOrder(f.sort)) {
        params.set('order', f.order);
    }
    if (f.q.trim() !== '') {
        params.set('q', f.q.trim());
    }
    if (f.sort !== 'uploaded') {
        params.set('sort', f.sort);
    }
    if (f.link.kind === 'unlinked') {
        params.set('unlinked', 'true');
    }
    return String(params);
}

/** Returns the query of /files that shows the received files with f. */
export function receivedFiltersToQuery(f: ReceivedFilters): string {
    const api = receivedApiQuery(f);
    return api === '' ? `view=${RECEIVED_VIEW}` : `${api}&view=${RECEIVED_VIEW}`;
}
