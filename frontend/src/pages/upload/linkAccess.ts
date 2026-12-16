// The acceptance tokens of the file request links that this page unlocked.
// They stay in memory only: a reload asks for the access password again.
import type { LinkHeaders } from '../../uploads/publicTransport';

/** The header that carries the acceptance token of a link. */
export const ACCEPTANCE_HEADER = 'X-SH-Acceptance-Token';

const tokens = new Map<string, string>();
/** The links that refused their held acceptance token and ask for the password again. */
const refused = new Set<string>();

/** The acceptance token of one link and the headers that carry it. */
export interface LinkAccess extends LinkHeaders {
    /** Keeps the acceptance token of an unlock. */
    keep(acceptance: string): void;
    /**
     * Takes the answer that the link asks for the password: a held
     * acceptance token is forgotten and the link counts as locked again.
     */
    locked(): void;
    /** Reports whether the link asked for the password again after an unlock. */
    relocked(): boolean;
}

/** Returns the access of the link with token. */
export function linkAccess(token: string): LinkAccess {
    return {
        headers(): Record<string, string> {
            const value = tokens.get(token);
            return value === undefined ? {} : { [ACCEPTANCE_HEADER]: value };
        },
        answered(headers) {
            const renewed = headers.get(ACCEPTANCE_HEADER);
            if (renewed !== null && renewed !== '' && tokens.has(token)) {
                tokens.set(token, renewed);
            }
        },
        keep(acceptance) {
            tokens.set(token, acceptance);
            refused.delete(token);
        },
        locked() {
            if (tokens.delete(token)) {
                refused.add(token);
            }
        },
        relocked: () => refused.has(token),
    };
}
