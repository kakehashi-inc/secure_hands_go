import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import type { PasswordResetAvailability } from '../../api/types';

/** The key of the availability of password resets in the query cache. */
export const PASSWORD_RESET_KEY = 'auth/password-reset';

/**
 * Whether password resets can be used now (GET /auth/password-reset):
 * undefined while it is read, false when the read fails.
 */
export function usePasswordResetAvailable(): boolean | undefined {
    const { data, error } = useQuery(PASSWORD_RESET_KEY, () =>
        api<PasswordResetAvailability>('/auth/password-reset', { anonymous: true })
    );
    if (data !== undefined) {
        return data.available;
    }
    return error !== undefined ? false : undefined;
}

/** Reads the token of a reset link from the fragment of the URL (#token=...); null without one. */
export function tokenFromHash(hash: string): string | null {
    const token = new URLSearchParams(hash.replace(/^#/, '')).get('token');
    return token !== null && token !== '' ? token : null;
}
