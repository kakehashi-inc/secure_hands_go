// The password that protects a link: what its field holds as typed, and
// why it cannot be used.

/** The shortest password of a link, in characters. */
export const MIN_LINK_PASSWORD = 8;
/** The longest password of a link, in characters. */
export const MAX_LINK_PASSWORD = 256;

/** A password as typed; off is no password. */
export interface PasswordInput {
    on: boolean;
    password: string;
}

/** Why a password cannot be used. */
export type PasswordProblem = 'empty' | 'tooShort' | 'tooLong';

/**
 * Checks v as the server does, which counts the characters of the NFKC
 * form. An empty password is no problem when kept is set: the link keeps
 * the one that it has.
 */
export function passwordProblem(v: PasswordInput, kept: boolean): PasswordProblem | null {
    if (!v.on) {
        return null;
    }
    if (v.password === '') {
        return kept ? null : 'empty';
    }
    const length = [...v.password.normalize('NFKC')].length;
    if (length < MIN_LINK_PASSWORD) {
        return 'tooShort';
    }
    return length > MAX_LINK_PASSWORD ? 'tooLong' : null;
}
