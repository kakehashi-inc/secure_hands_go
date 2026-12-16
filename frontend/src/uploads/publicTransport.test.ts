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

    it('keeps the end-to-end envelopes', () => {
        const e2e = { header: 'h', meta: 'm', comment: 'c', request_key_id: 4, wrapped_key: 'w' };
        expect(publicCreateBody({ name: '', size: 16, e2e })).toEqual({ name: '', size: 16, e2e });
    });
});
