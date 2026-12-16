import { describe, expect, it } from 'vitest';
import { ACCEPTANCE_HEADER, linkAccess } from './linkAccess';

describe('linkAccess', () => {
    it('sends the kept acceptance token and takes a renewed one', () => {
        const a = linkAccess('tok-a');
        expect(a.headers()).toEqual({});
        a.keep('first');
        expect(a.headers()).toEqual({ [ACCEPTANCE_HEADER]: 'first' });
        a.answered(new Headers({ [ACCEPTANCE_HEADER]: 'second' }));
        expect(linkAccess('tok-a').headers()).toEqual({ [ACCEPTANCE_HEADER]: 'second' });
        a.answered(new Headers());
        expect(a.headers()).toEqual({ [ACCEPTANCE_HEADER]: 'second' });
        expect(linkAccess('tok-b').headers()).toEqual({});
    });

    it('does not take a token that was never unlocked from an answer', () => {
        const a = linkAccess('tok-c');
        a.answered(new Headers({ [ACCEPTANCE_HEADER]: 'stray' }));
        expect(a.headers()).toEqual({});
    });

    it('forgets the token when the link asks for the password again', () => {
        const a = linkAccess('tok-d');
        a.locked();
        expect(a.relocked()).toBe(false);
        a.keep('value');
        a.locked();
        expect(a.headers()).toEqual({});
        expect(a.relocked()).toBe(true);
        a.keep('again');
        expect(a.relocked()).toBe(false);
    });
});
