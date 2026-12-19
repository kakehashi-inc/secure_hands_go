import { describe, expect, it } from 'vitest';
import {
    bytesInput,
    readBytes,
    requestCreateBody,
    requestExpiryPolicy,
    requestUpdateBody,
    sameBytes,
    textLength,
    validTitle,
    type RequestFormValues,
} from './requestForm';

const base: RequestFormValues = {
    title: '  Reports  ',
    note: '',
    expiry: undefined,
    maxFiles: undefined,
    maxFileBytes: undefined,
    serverEncryption: undefined,
    password: undefined,
};

const link = {
    title: 'Reports',
    note: 'Send them here',
    server_encryption: true,
};

describe('requestCreateBody', () => {
    it('leaves the defaults of the site out', () => {
        expect(requestCreateBody(base, { kind: 'mine' }, { users: [], groups: [] })).toEqual({ title: 'Reports' });
    });

    it('sends every chosen value, the owner and the members', () => {
        expect(
            requestCreateBody(
                {
                    ...base,
                    note: 'Line 1\nLine 2',
                    expiry: { expires_at: '2027-01-02T03:04:05Z' },
                    maxFiles: 5,
                    maxFileBytes: null,
                    serverEncryption: false,
                    password: 'secret',
                },
                { kind: 'group', groupId: 3 },
                { users: [7], groups: [8, 9] }
            )
        ).toEqual({
            title: 'Reports',
            note: 'Line 1\nLine 2',
            expires_at: '2027-01-02T03:04:05Z',
            max_files: 5,
            unlimited_file_bytes: true,
            server_encryption: false,
            password: 'secret',
            owner_group_id: 3,
            member_user_ids: [7],
            member_group_ids: [8, 9],
        });
    });

    it('sends a duration, no expiry and the shared area', () => {
        expect(
            requestCreateBody(
                { ...base, expiry: { expires_in: 86_400 }, maxFiles: null, password: null },
                { kind: 'shared' },
                { users: [], groups: [] }
            )
        ).toEqual({ title: 'Reports', expires_in: 86_400, unlimited_files: true, shared: true });
        expect(
            requestCreateBody({ ...base, expiry: { no_expiry: true } }, { kind: 'mine' }, { users: [], groups: [] })
                .no_expiry
        ).toBe(true);
    });
});

describe('requestUpdateBody', () => {
    const keep: RequestFormValues = { ...base, note: link.note };

    it('sends nothing when nothing changed', () => {
        expect(requestUpdateBody(keep, link)).toEqual({});
        expect(requestUpdateBody({ ...keep, serverEncryption: true }, link)).toEqual({});
    });

    it('sends only the changed items', () => {
        expect(
            requestUpdateBody(
                {
                    title: 'Invoices',
                    note: '',
                    expiry: { no_expiry: true },
                    maxFiles: null,
                    maxFileBytes: 2048,
                    serverEncryption: false,
                    password: null,
                },
                link
            )
        ).toEqual({
            title: 'Invoices',
            note: '',
            expires_at: null,
            max_files: null,
            max_file_bytes: 2048,
            server_encryption: false,
            password: null,
        });
        expect(requestUpdateBody({ ...keep, expiry: { expires_in: 3600 } }, link)).toEqual({ expires_in: 3600 });
        expect(requestUpdateBody({ ...keep, password: 'new' }, link)).toEqual({ password: 'new' });
    });
});

describe('checks', () => {
    it('counts characters without the spaces at both ends', () => {
        expect(textLength('  ab  ')).toBe(2);
        expect(validTitle('   ')).toBe(false);
        expect(validTitle('x'.repeat(200))).toBe(true);
        expect(validTitle('x'.repeat(201))).toBe(false);
    });

    it('offers no expiry only when the site allows it', () => {
        expect(requestExpiryPolicy(true)).toMatchObject({ max_expiry_days: 3_650, allow_no_expiry: true });
        expect(requestExpiryPolicy(false)).toMatchObject({ max_expiry_days: 3_650, allow_no_expiry: false });
    });
});

describe('size limits', () => {
    it('read the size of one file in its unit', () => {
        expect(readBytes({ on: true, amount: '1.5', unit: 'GiB' })).toBe(1_610_612_736);
        expect(readBytes({ on: true, amount: '500', unit: 'MiB' })).toBe(524_288_000);
        expect(readBytes({ on: true, amount: '2', unit: 'GiB' }, 1024 ** 3)).toBeNull();
        for (const amount of ['', '-1', '1e3', '0']) {
            expect(readBytes({ on: true, amount, unit: 'MiB' }), amount).toBeNull();
        }
    });

    it('show a size in the largest fitting unit, and no limit with the size it starts with', () => {
        expect(bytesInput(2 * 1024 ** 3, 1)).toEqual({ on: true, amount: '2', unit: 'GiB' });
        expect(bytesInput(300 * 1024 ** 2, 1)).toEqual({ on: true, amount: '300', unit: 'MiB' });
        expect(bytesInput(null, 1024 ** 3)).toEqual({ on: false, amount: '1', unit: 'GiB' });
    });

    it('tell whether a size was changed', () => {
        const one = bytesInput(1024 ** 3, 1);
        expect(sameBytes(one, { ...one })).toBe(true);
        expect(sameBytes(one, { ...one, unit: 'MiB' })).toBe(false);
        expect(sameBytes(one, { ...one, on: false })).toBe(false);
    });
});
