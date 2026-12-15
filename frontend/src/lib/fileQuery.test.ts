import { describe, expect, it } from 'vitest';
import {
    EMPTY_FILTERS,
    activeConditions,
    chipActive,
    chipsOf,
    clearCondition,
    clearConditions,
    effectiveOrder,
    filtersToQuery,
    keywordProblem,
    parseFilters,
    toggleChip,
} from './fileQuery';

const parse = (q: string) => parseFilters(new URLSearchParams(q));

describe('parseFilters and filtersToQuery', () => {
    it('drops defaults and sorts names and list values', () => {
        const f = parse('type=video,image&scope=shared&order=desc&sort=uploaded&has_password=true&limit=5&x=1');
        expect(filtersToQuery(f)).toBe('has_password=true&scope=shared&type=image%2Cvideo');
    });

    it('gives the same string for the same conditions in any order', () => {
        const a = filtersToQuery(parse('has_expiry=true&expires_within_days=7&encryption=server,none'));
        const b = filtersToQuery(parse('encryption=none,server&expires_within_days=7&has_expiry=true'));
        expect(a).toBe(b);
    });

    it('leaves out values outside their ranges and unknown values', () => {
        const f = parse(
            'scope=everyone&expires_within_days=366&remaining_lte=0&owner_user_id=abc&type=image,folder&uploaded_from=2026-02-30&has_hotlink=yes&sort=random'
        );
        expect(filtersToQuery(f)).toBe('type=image');
    });

    it('keeps an order only when it differs from the default of the sort', () => {
        expect(filtersToQuery(parse('sort=name&order=asc'))).toBe('sort=name');
        expect(filtersToQuery(parse('sort=name&order=desc'))).toBe('order=desc&sort=name');
        expect(effectiveOrder(parse('sort=expires'))).toBe('asc');
        expect(effectiveOrder(parse('sort=size'))).toBe('desc');
    });

    it('round-trips every condition', () => {
        const q =
            'downloaded=false&encryption=e2e&expires_within_days=30&has_download_limit=false&has_expiry=true&has_hotlink=true&has_password=false&inactive=true&order=asc&owner_group_id=4&owner_user_id=3&q=report+2026&remaining_lte=5&scope=group&size_max=2048&size_min=10&sort=size&type=document&uploaded_by_user_id=9&uploaded_from=2026-01-01&uploaded_to=2026-12-31';
        expect(filtersToQuery(parse(q))).toBe(q);
    });

    it('leaves out a keyword of spaces only', () => {
        expect(filtersToQuery(parse('q=%20%20'))).toBe('');
    });
});

describe('conditions and chips', () => {
    it('lists, clears one and clears all conditions', () => {
        const f = parse('scope=mine&sort=name&q=a&has_password=true&type=image');
        expect(activeConditions(f)).toEqual(['q', 'has_password', 'type']);
        expect(activeConditions(clearCondition(f, 'type'))).toEqual(['q', 'has_password']);
        const cleared = clearConditions(f);
        expect(activeConditions(cleared)).toEqual([]);
        expect(cleared.scope).toBe('mine');
        expect(cleared.sort).toBe('name');
    });

    it('toggles each chip on and off', () => {
        for (const id of [
            'has_expiry',
            'has_password',
            'has_download_limit',
            'expires_within_7d',
            'e2e',
            'server_encrypted',
            'has_hotlink',
            'not_downloaded',
            'images',
        ] as const) {
            const on = toggleChip(EMPTY_FILTERS, id);
            expect(chipActive(on, id)).toBe(true);
            expect(filtersToQuery(toggleChip(on, id))).toBe('');
        }
        expect(filtersToQuery(toggleChip(EMPTY_FILTERS, 'not_downloaded'))).toBe('downloaded=false');
        expect(filtersToQuery(toggleChip(EMPTY_FILTERS, 'expires_within_7d'))).toBe('expires_within_days=7');
    });

    it('uses the four default chips when none are chosen', () => {
        expect(chipsOf(undefined)).toEqual(['has_expiry', 'has_password', 'has_download_limit', 'expires_within_7d']);
        expect(chipsOf(['images'])).toEqual(['images']);
    });
});

describe('keywordProblem', () => {
    it('accepts up to 5 words of 100 characters and 200 in all', () => {
        expect(keywordProblem('a b c d e')).toBeNull();
        expect(keywordProblem('a b c d e f')).toBe('words');
        expect(keywordProblem('x'.repeat(101))).toBe('wordLength');
        expect(keywordProblem(`${'x'.repeat(100)} ${'y'.repeat(100)}`)).toBe('length');
        expect(keywordProblem('\u{1F600}'.repeat(100))).toBeNull();
    });
});
