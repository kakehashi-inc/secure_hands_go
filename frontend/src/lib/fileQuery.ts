// The conditions of the file list (GET /files) as one value: read from and
// written to the query string of /files, sent to the API and saved as saved
// filters in the same normalized form.
import type { ChipId, FileType } from '../api/types';
import { parseIsoDate } from './calendar';

export type ListScope = 'all' | 'mine' | 'group' | 'shared' | 'others';
export type SortKey = 'uploaded' | 'expires' | 'name' | 'size' | 'downloads';
export type SortOrder = 'asc' | 'desc';
export type Encryption = 'none' | 'server' | 'e2e' | 'both';

export const SCOPES: readonly ListScope[] = ['all', 'mine', 'group', 'shared', 'others'];
export const SORT_KEYS: readonly SortKey[] = ['uploaded', 'expires', 'name', 'size', 'downloads'];
export const FILE_TYPES: readonly FileType[] = ['image', 'video', 'audio', 'document', 'archive', 'other'];
export const ENCRYPTIONS: readonly Encryption[] = ['none', 'server', 'e2e', 'both'];

/** The nine chips that the personal settings can choose from, in their order. */
export const CHIP_IDS: readonly ChipId[] = [
    'has_expiry',
    'has_password',
    'has_download_limit',
    'expires_within_7d',
    'server_encrypted',
    'e2e',
    'has_hotlink',
    'not_downloaded',
    'images',
];

/** The chips shown while the personal settings choose none. */
export const DEFAULT_CHIPS: readonly ChipId[] = [
    'has_expiry',
    'has_password',
    'has_download_limit',
    'expires_within_7d',
];

/** How many chips the list shows at most. */
export const MAX_CHIPS = 6;

/** The limits of the keyword: words, characters per word, characters in all. */
export const MAX_KEYWORD_WORDS = 5;
export const MAX_KEYWORD_WORD_LENGTH = 100;
export const MAX_KEYWORD_LENGTH = 200;

/** The conditions of the file list; null is "not given". */
export interface FileFilters {
    scope: ListScope;
    q: string;
    has_expiry: boolean | null;
    expires_within_days: number | null;
    has_password: boolean | null;
    has_download_limit: boolean | null;
    has_hotlink: boolean | null;
    remaining_lte: number | null;
    downloaded: boolean | null;
    encryption: Encryption[];
    owner_user_id: number | null;
    owner_group_id: number | null;
    uploaded_by_user_id: number | null;
    type: FileType[];
    size_min: number | null;
    size_max: number | null;
    uploaded_from: string | null;
    uploaded_to: string | null;
    inactive: boolean | null;
    sort: SortKey;
    /** null: the default order of sort. */
    order: SortOrder | null;
}

export const EMPTY_FILTERS: FileFilters = {
    scope: 'all',
    q: '',
    has_expiry: null,
    expires_within_days: null,
    has_password: null,
    has_download_limit: null,
    has_hotlink: null,
    remaining_lte: null,
    downloaded: null,
    encryption: [],
    owner_user_id: null,
    owner_group_id: null,
    uploaded_by_user_id: null,
    type: [],
    size_min: null,
    size_max: null,
    uploaded_from: null,
    uploaded_to: null,
    inactive: null,
    sort: 'uploaded',
    order: null,
};

/** The names of the conditions that narrow the list (everything but scope, sort and order). */
export type ConditionKey = Exclude<keyof FileFilters, 'scope' | 'sort' | 'order'>;

/** The conditions in the order in which the list shows them as chips. */
export const CONDITION_KEYS: readonly ConditionKey[] = [
    'q',
    'has_expiry',
    'expires_within_days',
    'has_password',
    'has_download_limit',
    'remaining_lte',
    'downloaded',
    'inactive',
    'encryption',
    'has_hotlink',
    'owner_user_id',
    'owner_group_id',
    'uploaded_by_user_id',
    'type',
    'size_min',
    'size_max',
    'uploaded_from',
    'uploaded_to',
];

const BOOLEAN_KEYS = [
    'has_expiry',
    'has_password',
    'has_download_limit',
    'has_hotlink',
    'downloaded',
    'inactive',
] as const;

/** The integer conditions with their lowest and highest values. */
const INTEGER_KEYS: Readonly<Record<string, readonly [number, number]>> = {
    expires_within_days: [1, 365],
    remaining_lte: [1, 1_000_000],
    owner_user_id: [1, Number.MAX_SAFE_INTEGER],
    owner_group_id: [1, Number.MAX_SAFE_INTEGER],
    uploaded_by_user_id: [1, Number.MAX_SAFE_INTEGER],
    size_min: [0, Number.MAX_SAFE_INTEGER],
    size_max: [0, Number.MAX_SAFE_INTEGER],
};

/** Returns the order that sort uses when none is given. */
export function defaultOrder(sort: SortKey): SortOrder {
    return sort === 'name' || sort === 'expires' ? 'asc' : 'desc';
}

/** Returns the order that f lists in. */
export function effectiveOrder(f: FileFilters): SortOrder {
    return f.order ?? defaultOrder(f.sort);
}

function parseBool(v: string | null): boolean | null {
    return v === 'true' ? true : v === 'false' ? false : null;
}

function parseInteger(v: string | null, [min, max]: readonly [number, number]): number | null {
    if (v === null || !/^\d{1,16}$/.test(v)) {
        return null;
    }
    const n = Number(v);
    return n >= min && n <= max ? n : null;
}

function parseList<T extends string>(v: string | null, allowed: readonly T[]): T[] {
    if (v === null) {
        return [];
    }
    const set = new Set(v.split(','));
    return allowed.filter(a => set.has(a));
}

/**
 * Reads the conditions of the query string; values that the list does not
 * accept are left out, as are the email addresses (the page keeps users by
 * ID only).
 */
export function parseFilters(params: URLSearchParams): FileFilters {
    const f: FileFilters = { ...EMPTY_FILTERS, encryption: [], type: [] };
    const scope = params.get('scope');
    if (scope !== null && (SCOPES as readonly string[]).includes(scope)) {
        f.scope = scope as ListScope;
    }
    f.q = (params.get('q') ?? '').slice(0, MAX_KEYWORD_LENGTH);
    for (const key of BOOLEAN_KEYS) {
        f[key] = parseBool(params.get(key));
    }
    for (const [key, range] of Object.entries(INTEGER_KEYS)) {
        (f as unknown as Record<string, number | null>)[key] = parseInteger(params.get(key), range);
    }
    f.encryption = parseList(params.get('encryption'), ENCRYPTIONS);
    f.type = parseList(params.get('type'), FILE_TYPES);
    for (const key of ['uploaded_from', 'uploaded_to'] as const) {
        const v = params.get(key);
        f[key] = v !== null && parseIsoDate(v) !== null ? v : null;
    }
    const sort = params.get('sort');
    if (sort !== null && (SORT_KEYS as readonly string[]).includes(sort)) {
        f.sort = sort as SortKey;
    }
    const order = params.get('order');
    if ((order === 'asc' || order === 'desc') && order !== defaultOrder(f.sort)) {
        f.order = order;
    }
    return f;
}

/**
 * Writes f as a query string without defaults, names in dictionary order and
 * list values in dictionary order; equal conditions give equal strings.
 */
export function filtersToQuery(f: FileFilters): string {
    const pairs: [string, string][] = [];
    const put = (name: string, value: string | number | boolean | null) => {
        if (value !== null && value !== '') {
            pairs.push([name, String(value)]);
        }
    };
    if (f.scope !== 'all') {
        put('scope', f.scope);
    }
    put('q', f.q.trim() === '' ? '' : f.q);
    for (const key of BOOLEAN_KEYS) {
        put(key, f[key]);
    }
    for (const key of Object.keys(INTEGER_KEYS)) {
        put(key, (f as unknown as Record<string, number | null>)[key]);
    }
    put('encryption', [...f.encryption].sort().join(','));
    put('type', [...f.type].sort().join(','));
    put('uploaded_from', f.uploaded_from);
    put('uploaded_to', f.uploaded_to);
    if (f.sort !== 'uploaded') {
        put('sort', f.sort);
    }
    if (f.order !== null && f.order !== defaultOrder(f.sort)) {
        put('order', f.order);
    }
    pairs.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
    return String(new URLSearchParams(pairs));
}

/** Reports whether the condition key of f narrows the list. */
export function conditionSet(f: FileFilters, key: ConditionKey): boolean {
    const v = f[key];
    if (Array.isArray(v)) {
        return v.length > 0;
    }
    return key === 'q' ? f.q.trim() !== '' : v !== null;
}

/** Returns the conditions of f that narrow the list, in the order of CONDITION_KEYS. */
export function activeConditions(f: FileFilters): ConditionKey[] {
    return CONDITION_KEYS.filter(k => conditionSet(f, k));
}

/** Returns f without the condition key. */
export function clearCondition(f: FileFilters, key: ConditionKey): FileFilters {
    return { ...f, [key]: EMPTY_FILTERS[key] };
}

/** Returns f without any condition; the scope and the order stay. */
export function clearConditions(f: FileFilters): FileFilters {
    return { ...EMPTY_FILTERS, scope: f.scope, sort: f.sort, order: f.order };
}

/** Reports whether the chip id is on in f. */
export function chipActive(f: FileFilters, id: ChipId): boolean {
    switch (id) {
        case 'has_expiry':
            return f.has_expiry === true;
        case 'has_password':
            return f.has_password === true;
        case 'has_download_limit':
            return f.has_download_limit === true;
        case 'expires_within_7d':
            return f.expires_within_days === 7;
        case 'e2e':
            return f.encryption.includes('e2e');
        case 'server_encrypted':
            return f.encryption.includes('server');
        case 'has_hotlink':
            return f.has_hotlink === true;
        case 'not_downloaded':
            return f.downloaded === false;
        case 'images':
            return f.type.includes('image');
    }
    return false;
}

function toggleIn<T>(list: readonly T[], value: T, on: boolean): T[] {
    const rest = list.filter(v => v !== value);
    return on ? [...rest, value] : rest;
}

/** Returns f with the chip id turned on or off. */
export function toggleChip(f: FileFilters, id: ChipId): FileFilters {
    const on = !chipActive(f, id);
    switch (id) {
        case 'has_expiry':
            return { ...f, has_expiry: on ? true : null };
        case 'has_password':
            return { ...f, has_password: on ? true : null };
        case 'has_download_limit':
            return { ...f, has_download_limit: on ? true : null };
        case 'expires_within_7d':
            return { ...f, expires_within_days: on ? 7 : null };
        case 'e2e':
            return { ...f, encryption: toggleIn(f.encryption, 'e2e', on) };
        case 'server_encrypted':
            return { ...f, encryption: toggleIn(f.encryption, 'server', on) };
        case 'has_hotlink':
            return { ...f, has_hotlink: on ? true : null };
        case 'not_downloaded':
            return { ...f, downloaded: on ? false : null };
        case 'images':
            return { ...f, type: toggleIn(f.type, 'image', on) };
    }
    return f;
}

/** Returns the chips of the list preferences, or the default four. */
export function chipsOf(chips: readonly ChipId[] | undefined): readonly ChipId[] {
    if (chips === undefined) {
        return DEFAULT_CHIPS;
    }
    return chips.filter(c => CHIP_IDS.includes(c)).slice(0, MAX_CHIPS);
}

/**
 * Checks a keyword against the limits of the list: returns null when it
 * fits, or which limit it breaks.
 */
export function keywordProblem(q: string): 'words' | 'wordLength' | 'length' | null {
    const trimmed = q.trim();
    if ([...trimmed].length > MAX_KEYWORD_LENGTH) {
        return 'length';
    }
    const words = trimmed === '' ? [] : trimmed.split(/\s+/);
    if (words.length > MAX_KEYWORD_WORDS) {
        return 'words';
    }
    if (words.some(w => [...w].length > MAX_KEYWORD_WORD_LENGTH)) {
        return 'wordLength';
    }
    return null;
}
