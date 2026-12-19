import { describe, expect, it } from 'vitest';
import {
    destinationFields,
    expiryDateProblem,
    initialSettings,
    maxExpirySeconds,
    replaceServerEncryption,
    serverEncryptionFields,
    utcTime,
    type UploadPolicy,
} from './uploadSettings';

const OPEN: UploadPolicy = {
    max_expiry_days: 0,
    max_downloads: 0,
    allow_no_expiry: true,
    allow_unlimited_downloads: true,
};
const STRICT: UploadPolicy = {
    max_expiry_days: 14,
    max_downloads: 5,
    allow_no_expiry: false,
    allow_unlimited_downloads: false,
};
const ACCESS = { canShared: true, groupIds: new Set([3]) };

describe('initialSettings', () => {
    it('starts without an expiry and a download limit when there are no last values', () => {
        expect(initialSettings({}, OPEN, ACCESS, 'optional_on')).toEqual({
            expiryDays: null,
            downloads: null,
            passwordEnabled: false,
            destination: { kind: 'mine' },
            serverEncryption: true,
            adjustments: [],
        });
    });

    it('starts with the limits that the policy requires when there are no last values', () => {
        expect(initialSettings({}, STRICT, ACCESS, 'optional_on')).toMatchObject({
            expiryDays: 14,
            downloads: 5,
            adjustments: [],
        });
        expect(
            initialSettings({}, { ...STRICT, max_expiry_days: 3, max_downloads: 2 }, ACCESS, 'required')
        ).toMatchObject({ expiryDays: 3, downloads: 2, adjustments: [] });
    });

    it('uses the last values that the policy allows', () => {
        const s = initialSettings(
            { expiry: 604800, downloads: 'unlimited', password_enabled: true, owner_group_id: 3, shared: false },
            OPEN,
            ACCESS,
            'optional_on'
        );
        expect(s.expiryDays).toBe(7);
        expect(s.downloads).toBeNull();
        expect(s.passwordEnabled).toBe(true);
        expect(s.destination).toEqual({ kind: 'group', groupId: 3 });
        expect(s.adjustments).toEqual([]);
    });

    it('rounds a last expiry up to whole days', () => {
        expect(initialSettings({ expiry: 3600, downloads: 1 }, OPEN, ACCESS, 'optional_on')).toMatchObject({
            expiryDays: 1,
            downloads: 1,
        });
        expect(initialSettings({ expiry: 86_401 }, OPEN, ACCESS, 'optional_on').expiryDays).toBe(2);
    });

    it('changes what the policy no longer allows and says so', () => {
        expect(initialSettings({ expiry: 30 * 86400, downloads: 10 }, STRICT, ACCESS, 'optional_on')).toMatchObject({
            expiryDays: 14,
            downloads: 5,
            adjustments: [
                { kind: 'expiryCapped', fromSeconds: 30 * 86400, toSeconds: 14 * 86400 },
                { kind: 'downloadsCapped', from: 10, to: 5 },
            ],
        });
        expect(
            initialSettings({ expiry: 'none', downloads: 'unlimited' }, STRICT, ACCESS, 'optional_on')
        ).toMatchObject({
            expiryDays: 14,
            downloads: 5,
            adjustments: [{ kind: 'noExpiryNotAllowed' }, { kind: 'unlimitedNotAllowed' }],
        });
    });

    it('falls back to the own files for a group or the shared area that is not allowed', () => {
        const none = { canShared: false, groupIds: new Set<number>() };
        expect(initialSettings({ owner_group_id: 3 }, OPEN, none, 'optional_on')).toMatchObject({
            destination: { kind: 'mine' },
            adjustments: [{ kind: 'groupNotAllowed' }],
        });
        expect(initialSettings({ shared: true }, OPEN, none, 'optional_on')).toMatchObject({
            destination: { kind: 'mine' },
            adjustments: [{ kind: 'sharedNotAllowed' }],
        });
    });

    it('starts with 14 days after an expiry at an entered date', () => {
        expect(initialSettings({ expiry: 'custom' }, OPEN, ACCESS, 'optional_on').expiryDays).toBe(14);
    });

    it('starts the server-side encryption with the default of the policy without a last value', () => {
        expect(initialSettings({}, OPEN, ACCESS, 'optional_on').serverEncryption).toBe(true);
        expect(initialSettings({}, OPEN, ACCESS, 'optional_off').serverEncryption).toBe(false);
        expect(initialSettings({}, OPEN, ACCESS, 'required').serverEncryption).toBe(true);
        expect(initialSettings({}, OPEN, ACCESS, 'unavailable').serverEncryption).toBe(false);
    });

    it('keeps the last server-side encryption while the policy offers a choice', () => {
        for (const policy of ['optional_on', 'optional_off'] as const) {
            expect(initialSettings({ server_encryption: false }, OPEN, ACCESS, policy)).toMatchObject({
                serverEncryption: false,
                adjustments: [],
            });
            expect(initialSettings({ server_encryption: true }, OPEN, ACCESS, policy)).toMatchObject({
                serverEncryption: true,
                adjustments: [],
            });
        }
    });

    it('turns the last server-side encryption to what a fixed policy gives and says so', () => {
        expect(initialSettings({ server_encryption: false }, OPEN, ACCESS, 'required')).toMatchObject({
            serverEncryption: true,
            adjustments: [{ kind: 'serverEncryptionRequired' }],
        });
        expect(initialSettings({ server_encryption: true }, OPEN, ACCESS, 'unavailable')).toMatchObject({
            serverEncryption: false,
            adjustments: [{ kind: 'serverEncryptionUnavailable' }],
        });
        expect(initialSettings({ server_encryption: true }, OPEN, ACCESS, 'required').adjustments).toEqual([]);
        expect(initialSettings({ server_encryption: false }, OPEN, ACCESS, 'unavailable').adjustments).toEqual([]);
    });
});

describe('server-side encryption', () => {
    it('sends the value shown, and nothing while the encryption is unavailable', () => {
        expect(serverEncryptionFields('optional_on', false)).toEqual({ server_encryption: false });
        expect(serverEncryptionFields('optional_off', true)).toEqual({ server_encryption: true });
        expect(serverEncryptionFields('required', false)).toEqual({ server_encryption: true });
        expect(serverEncryptionFields('unavailable', true)).toEqual({});
    });

    it('starts a replacement encrypted when the content or the policy default is', () => {
        expect(replaceServerEncryption('optional_off', true)).toBe(true);
        expect(replaceServerEncryption('optional_off', false)).toBe(false);
        expect(replaceServerEncryption('optional_on', false)).toBe(true);
        expect(replaceServerEncryption('required', false)).toBe(true);
        expect(replaceServerEncryption('unavailable', true)).toBe(false);
    });
});

describe('fields', () => {
    it('gives the owner of the API and the longest expiry', () => {
        expect(destinationFields({ kind: 'group', groupId: 4 })).toEqual({ owner_group_id: 4 });
        expect(destinationFields({ kind: 'shared' })).toEqual({ shared: true });
        expect(destinationFields({ kind: 'mine' })).toEqual({});
        expect(utcTime(new Date(0))).toBe('1970-01-01T00:00:00Z');
        expect(maxExpirySeconds(OPEN)).toBe(3650 * 86400);
        expect(maxExpirySeconds(STRICT)).toBe(14 * 86400);
    });

    it('checks an entered expiry against the policy', () => {
        const now = Date.UTC(2026, 11, 15);
        expect(expiryDateProblem(new Date(now + 59_000), STRICT, now)).toBe('tooSoon');
        expect(expiryDateProblem(new Date(now + 60_000), STRICT, now)).toBeNull();
        expect(expiryDateProblem(new Date(now + 14 * 86_400_000 + 1000), STRICT, now)).toBe('tooLate');
    });
});
