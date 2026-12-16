import { describe, expect, it } from 'vitest';
import {
    EMPTY_RECEIVED_FILTERS,
    isReceivedView,
    parseReceivedFilters,
    receivedApiQuery,
    receivedFiltersToQuery,
    receivedOrder,
} from './receivedQuery';

const parse = (qs: string) => parseReceivedFilters(new URLSearchParams(qs));

describe('received filters', () => {
    it('tells the received view by view=received', () => {
        expect(isReceivedView(new URLSearchParams('view=received'))).toBe(true);
        expect(isReceivedView(new URLSearchParams('view=sent'))).toBe(false);
        expect(isReceivedView(new URLSearchParams(''))).toBe(false);
    });

    it('reads nothing as the defaults and writes only the view', () => {
        expect(parse('view=received')).toEqual(EMPTY_RECEIVED_FILTERS);
        expect(receivedApiQuery(EMPTY_RECEIVED_FILTERS)).toBe('');
        expect(receivedFiltersToQuery(EMPTY_RECEIVED_FILTERS)).toBe('view=received');
    });

    it('reads a link, or the files without a link', () => {
        expect(parse('file_request_id=7').link).toEqual({ kind: 'request', id: 7 });
        expect(parse('unlinked=true').link).toEqual({ kind: 'unlinked' });
        expect(parse('file_request_id=7&unlinked=true').link).toEqual({ kind: 'request', id: 7 });
        expect(parse('file_request_id=x').link).toEqual({ kind: 'all' });
    });

    it('writes the names in alphabetical order without the defaults', () => {
        const f = parse('q=%20report%20&sort=name&order=desc&file_request_id=4');
        expect(receivedApiQuery(f)).toBe('file_request_id=4&order=desc&q=report&sort=name');
        expect(receivedFiltersToQuery(parse('unlinked=true&sort=size&order=desc'))).toBe(
            'sort=size&unlinked=true&view=received'
        );
    });

    it('orders by the newest and the largest first and names from A', () => {
        expect(receivedOrder(parse(''))).toBe('desc');
        expect(receivedOrder(parse('sort=size'))).toBe('desc');
        expect(receivedOrder(parse('sort=name'))).toBe('asc');
        expect(parse('sort=name&order=asc').order).toBeNull();
    });
});
