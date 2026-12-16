// Values and checks of two-factor authentication.
import type { Me } from '../api/types';

/** The number of digits of a code of an authenticator app. */
export const TOTP_DIGITS = 6;

/** The number of unused recovery codes at or below which the pages suggest new ones. */
export const RECOVERY_CODES_LOW = 2;

/** The longest recovery code input that the server reads. */
export const RECOVERY_CODE_MAX_LENGTH = 64;

/** Renders a base32 secret in groups of four characters for typing. */
export function groupSecret(secret: string): string {
    return (secret.match(/.{1,4}/g) ?? []).join(' ');
}

/** Keeps the digits of a typed code, at most TOTP_DIGITS of them. */
export function codeDigits(input: string): string {
    return input.replace(/\D/g, '').slice(0, TOTP_DIGITS);
}

/** Reports whether code is a complete code of an authenticator app. */
export function isTotpCode(code: string): boolean {
    return code.length === TOTP_DIGITS && /^\d+$/.test(code);
}

/**
 * Reports whether me must enable two-factor authentication before any
 * other page: the policy requires it and it is off. A required password
 * change comes first.
 */
export function mustEnrollTotp(me: Pick<Me, 'must_change_password' | 'totp_required' | 'totp_enabled'>): boolean {
    return !me.must_change_password && me.totp_required && !me.totp_enabled;
}

/** Reports whether me uses two-factor authentication with few recovery codes left. */
export function recoveryCodesLow(me: Pick<Me, 'totp_enabled' | 'recovery_codes_remaining'>): boolean {
    return me.totp_enabled && me.recovery_codes_remaining <= RECOVERY_CODES_LOW;
}

/** The content of the text file of recovery codes: one code per line. */
export function recoveryCodesText(codes: readonly string[]): string {
    return codes.map(c => `${c}\n`).join('');
}
