import { describe, expect, it } from 'vitest';
import { publicCreateBody } from './publicTransport';

describe('publicCreateBody', () => {
    it('keeps the name, size, type and a comment', () => {
        expect(
            publicCreateBody({ name: 'a.txt', size: 3, content_type: 'text/plain', comment: 'hi', shared: true })
        ).toEqual({ name: 'a.txt', size: 3, content_type: 'text/plain', comment: 'hi' });
    });

    it('leaves out an empty comment', () => {
        expect(publicCreateBody({ name: 'a.txt', size: 3, comment: '' })).toEqual({ name: 'a.txt', size: 3 });
    });
});
