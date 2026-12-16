import { describe, expect, it } from 'vitest';
import { EMPTY_REQUEST_FILTERS, parseRequestFilters, requestFiltersToQuery, requestOrder } from './requestQuery';

const parse = (qs: string) => parseRequestFilters(new URLSearchParams(qs));

describe('request filters', () => {
    it('reads nothing as the defaults and writes them as nothing', () => {
        expect(parse('')).toEqual(EMPTY_REQUEST_FILTERS);
        expect(requestFiltersToQuery(EMPTY_REQUEST_FILTERS)).toBe('');
    });

    it('writes the names in alphabetical order without the defaults', () => {
        const f = parse('sort=title&scope=group&owner_group_id=3&rekey_suggested=true&order=desc');
        expect(f).toEqual({ scope: 'group', owner_group_id: 3, rekey_suggested: true, sort: 'title', order: 'desc' });
        expect(requestFiltersToQuery(f)).toBe(
            'owner_group_id=3&order=desc&rekey_suggested=true&scope=group&sort=title'
        );
        expect(requestFiltersToQuery(parse('sort=expires&order=asc'))).toBe('sort=expires');
        expect(requestFiltersToQuery(parse('order=desc'))).toBe('');
    });

    it('leaves out values that are not valid', () => {
        expect(parse('scope=everyone&sort=size&order=up&owner_group_id=0&rekey_suggested=1')).toEqual(
            EMPTY_REQUEST_FILTERS
        );
        expect(parse('owner_group_id=-2').owner_group_id).toBeNull();
    });

    it('orders created links from the newest and the others ascending by default', () => {
        expect(requestOrder(parse(''))).toBe('desc');
        expect(requestOrder(parse('sort=expires'))).toBe('asc');
        expect(requestOrder(parse('sort=title&order=desc'))).toBe('desc');
    });
});
