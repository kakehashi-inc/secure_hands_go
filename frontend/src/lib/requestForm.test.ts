import { describe, expect, it } from 'vitest';
import {
    bytesInput,
    bytesLimit,
    filesLimit,
    limitInput,
    requestCreateBody,
    requestExpiryPolicy,
    requestExpiryProblem,
    requestUpdateBody,
    textLength,
    validTitle,
    type RequestFormValues,
} from './requestForm';

const base: RequestFormValues = {
    title: '  Reports  ',
    note: '',
    expiry: { kind: 'default' },
    maxFiles: { kind: 'default' },
    maxFileBytes: { kind: 'default' },
    serverEncryption: undefined,
    password: { kind: 'keep' },
};

const link = {
    title: 'Reports',
    note: 'Send them here',
    max_files: 100,
    max_file_bytes: 1024,
    server_encryption: true,
    has_password: true,
};

describe('requestCreateBody', () => {
    it('leaves the defaults of the site out', () => {
        expect(requestCreateBody(base, { kind: 'mine' }, { users: [], groups: [] })).toEqual({ title: 'Reports' });
    });

    it('sends every chosen value, the owner and the members', () => {
        const at = new Date(Date.UTC(2027, 0, 2, 3, 4, 5));
        expect(
            requestCreateBody(
                {
                    ...base,
                    note: 'Line 1\nLine 2',
                    expiry: { kind: 'at', at },
                    maxFiles: { kind: 'value', value: 5 },
                    maxFileBytes: { kind: 'unlimited' },
                    serverEncryption: false,
                    password: { kind: 'set', value: 'secret' },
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
                { ...base, expiry: { kind: 'seconds', seconds: 86_400 }, maxFiles: { kind: 'unlimited' } },
                { kind: 'shared' },
                { users: [], groups: [] }
            )
        ).toEqual({ title: 'Reports', expires_in: 86_400, unlimited_files: true, shared: true });
        expect(
            requestCreateBody({ ...base, expiry: { kind: 'none' } }, { kind: 'mine' }, { users: [], groups: [] })
                .no_expiry
        ).toBe(true);
    });
});

describe('requestUpdateBody', () => {
    const keep: RequestFormValues = {
        ...base,
        note: link.note,
        expiry: { kind: 'keep' },
        maxFiles: { kind: 'keep' },
        maxFileBytes: { kind: 'keep' },
    };

    it('sends nothing when nothing changed', () => {
        expect(requestUpdateBody(keep, link)).toEqual({});
        expect(
            requestUpdateBody({ ...keep, maxFiles: { kind: 'value', value: 100 }, serverEncryption: true }, link)
        ).toEqual({});
    });

    it('sends only the changed items', () => {
        expect(
            requestUpdateBody(
                {
                    ...keep,
                    title: 'Invoices',
                    note: '',
                    expiry: { kind: 'none' },
                    maxFiles: { kind: 'unlimited' },
                    maxFileBytes: { kind: 'value', value: 2048 },
                    serverEncryption: false,
                    password: { kind: 'remove' },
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
        expect(requestUpdateBody({ ...keep, expiry: { kind: 'seconds', seconds: 3600 } }, link)).toEqual({
            expires_in: 3600,
        });
        expect(requestUpdateBody({ ...keep, password: { kind: 'set', value: 'new' } }, link)).toEqual({
            password: 'new',
        });
        expect(requestUpdateBody({ ...keep, password: { kind: 'remove' } }, { ...link, has_password: false })).toEqual(
            {}
        );
    });
});

describe('checks', () => {
    it('counts characters without the spaces at both ends', () => {
        expect(textLength('  ab  ')).toBe(2);
        expect(validTitle('   ')).toBe(false);
        expect(validTitle('x'.repeat(200))).toBe(true);
        expect(validTitle('x'.repeat(201))).toBe(false);
    });

    it('accepts expiries from 60 seconds to 3,650 days ahead', () => {
        const now = Date.UTC(2026, 0, 1);
        expect(requestExpiryProblem(new Date(now + 59_000), now)).toBe('tooSoon');
        expect(requestExpiryProblem(new Date(now + 60_000), now)).toBeNull();
        expect(requestExpiryProblem(new Date(now + 3_650 * 86_400_000), now)).toBeNull();
        expect(requestExpiryProblem(new Date(now + 3_650 * 86_400_000 + 1000), now)).toBe('tooLate');
    });

    it('offers no expiry only when the site allows it', () => {
        expect(requestExpiryPolicy(true)).toMatchObject({ max_expiry_days: 3_650, allow_no_expiry: true });
        expect(requestExpiryPolicy(false)).toMatchObject({ max_expiry_days: 3_650, allow_no_expiry: false });
    });
});

describe('limits', () => {
    it('reads the number of files', () => {
        expect(filesLimit(limitInput('default'))).toEqual({ kind: 'default' });
        expect(filesLimit(limitInput('unlimited'))).toEqual({ kind: 'unlimited' });
        expect(filesLimit({ ...limitInput('value'), amount: ' 25 ' })).toEqual({ kind: 'value', value: 25 });
        expect(filesLimit({ ...limitInput('value'), amount: '0' })).toBeNull();
        expect(filesLimit({ ...limitInput('value'), amount: '1.5' })).toBeNull();
        expect(filesLimit({ ...limitInput('value'), amount: '' })).toBeNull();
    });

    it('reads the size of one file in its unit', () => {
        expect(bytesLimit(limitInput('keep'))).toEqual({ kind: 'keep' });
        expect(bytesLimit({ mode: 'value', amount: '1.5', unit: 'GiB' })).toEqual({
            kind: 'value',
            value: 1_610_612_736,
        });
        expect(bytesLimit({ mode: 'value', amount: '500', unit: 'MiB' })).toEqual({
            kind: 'value',
            value: 524_288_000,
        });
        expect(bytesLimit({ mode: 'value', amount: '-1', unit: 'MiB' })).toBeNull();
        expect(bytesLimit({ mode: 'value', amount: '1e3', unit: 'MiB' })).toBeNull();
    });

    it('shows a size in the largest fitting unit', () => {
        expect(bytesInput(2 * 1024 ** 3)).toEqual({ mode: 'value', amount: '2', unit: 'GiB' });
        expect(bytesInput(300 * 1024 ** 2)).toEqual({ mode: 'value', amount: '300', unit: 'MiB' });
    });
});
