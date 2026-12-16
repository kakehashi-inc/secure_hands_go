// The conditions of the list of file request links as the query of the URL
// (the names of GET /file-requests), without the values that are the
// defaults, so that the same conditions give the same text.

/** The scope tabs of the list. */
export type RequestScope = 'all' | 'mine' | 'group' | 'member' | 'shared' | 'others';
/** The sort keys of the list. */
export type RequestSort = 'created' | 'expires' | 'title';
/** The orders of the list. */
export type RequestOrder = 'asc' | 'desc';

export const REQUEST_SCOPES: readonly RequestScope[] = ['all', 'mine', 'group', 'member', 'shared', 'others'];
export const REQUEST_SORTS: readonly RequestSort[] = ['created', 'expires', 'title'];

/** The conditions of the list. */
export interface RequestFilters {
    scope: RequestScope;
    owner_group_id: number | null;
    rekey_suggested: boolean;
    sort: RequestSort;
    /** null is the default order of sort. */
    order: RequestOrder | null;
}

export const EMPTY_REQUEST_FILTERS: RequestFilters = {
    scope: 'all',
    owner_group_id: null,
    rekey_suggested: false,
    sort: 'created',
    order: null,
};

/** Returns the default order of sort: the newest first for created, ascending otherwise. */
export function defaultRequestOrder(sort: RequestSort): RequestOrder {
    return sort === 'created' ? 'desc' : 'asc';
}

/** Returns the order of the list. */
export function requestOrder(f: RequestFilters): RequestOrder {
    return f.order ?? defaultRequestOrder(f.sort);
}

function positiveId(v: string | null): number | null {
    return v !== null && /^[1-9]\d{0,15}$/.test(v) ? Number(v) : null;
}

/** Reads the conditions of params; values that are not valid are left out. */
export function parseRequestFilters(params: URLSearchParams): RequestFilters {
    const scope = params.get('scope');
    const sort = params.get('sort');
    const order = params.get('order');
    const f: RequestFilters = {
        scope: REQUEST_SCOPES.includes(scope as RequestScope) ? (scope as RequestScope) : 'all',
        owner_group_id: positiveId(params.get('owner_group_id')),
        rekey_suggested: params.get('rekey_suggested') === 'true',
        sort: REQUEST_SORTS.includes(sort as RequestSort) ? (sort as RequestSort) : 'created',
        order: order === 'asc' || order === 'desc' ? order : null,
    };
    if (f.order === defaultRequestOrder(f.sort)) {
        f.order = null;
    }
    return f;
}

/** Returns the query of f without the defaults, with the names in alphabetical order. */
export function requestFiltersToQuery(f: RequestFilters): string {
    const params = new URLSearchParams();
    if (f.owner_group_id !== null) {
        params.set('owner_group_id', String(f.owner_group_id));
    }
    if (f.order !== null && f.order !== defaultRequestOrder(f.sort)) {
        params.set('order', f.order);
    }
    if (f.rekey_suggested) {
        params.set('rekey_suggested', 'true');
    }
    if (f.scope !== 'all') {
        params.set('scope', f.scope);
    }
    if (f.sort !== 'created') {
        params.set('sort', f.sort);
    }
    return String(params);
}
