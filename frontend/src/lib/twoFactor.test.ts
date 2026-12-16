import { describe, expect, it } from 'vitest';
import { codeDigits, groupSecret, isTotpCode, mustEnrollTotp, recoveryCodesLow, recoveryCodesText } from './twoFactor';

describe('twoFactor', () => {
    it('groups the secret by four characters', () => {
        expect(groupSecret('GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ')).toBe('GEZD GNBV GY3T QOJQ GEZD GNBV GY3T QOJQ');
        expect(groupSecret('ABCDEF')).toBe('ABCD EF');
        expect(groupSecret('')).toBe('');
    });

    it('keeps the digits of a code', () => {
        expect(codeDigits(' 123 456 ')).toBe('123456');
        expect(codeDigits('12a3456789')).toBe('123456');
        expect(isTotpCode('123456')).toBe(true);
        expect(isTotpCode('12345')).toBe(false);
        expect(isTotpCode('12345x')).toBe(false);
    });

    it('asks for the enrollment only when the policy requires it and the password is changed', () => {
        expect(mustEnrollTotp({ must_change_password: false, totp_required: true, totp_enabled: false })).toBe(true);
        expect(mustEnrollTotp({ must_change_password: true, totp_required: true, totp_enabled: false })).toBe(false);
        expect(mustEnrollTotp({ must_change_password: false, totp_required: true, totp_enabled: true })).toBe(false);
        expect(mustEnrollTotp({ must_change_password: false, totp_required: false, totp_enabled: false })).toBe(false);
    });

    it('suggests new recovery codes when two or fewer are left', () => {
        expect(recoveryCodesLow({ totp_enabled: true, recovery_codes_remaining: 2 })).toBe(true);
        expect(recoveryCodesLow({ totp_enabled: true, recovery_codes_remaining: 3 })).toBe(false);
        expect(recoveryCodesLow({ totp_enabled: false, recovery_codes_remaining: 0 })).toBe(false);
    });

    it('writes one recovery code per line', () => {
        expect(recoveryCodesText(['aaaaa-bbbbb', 'ccccc-ddddd'])).toBe('aaaaa-bbbbb\nccccc-ddddd\n');
    });
});
