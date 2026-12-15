// Which menus and pages after login a user may open.
import { api } from '../api/client';
import { useQuery } from '../api/query';
import type { ApiKeyPage, Me } from '../api/types';
import { hasPermission, isAdmin } from './session';

/** The query key of the first API key of the signed-in user. */
export const OWN_KEY_PROBE = 'api-keys?probe';

/**
 * Reports whether me may open the API keys: administrators, holders of
 * api_keys.create, and users with at least one key of their own. It is
 * undefined while the keys are being read.
 */
export function useApiKeysAccess(me: Me): boolean | undefined {
    const direct = isAdmin(me) || hasPermission(me, 'api_keys.create');
    const { data, error } = useQuery<ApiKeyPage>(direct ? null : OWN_KEY_PROBE, () =>
        api<ApiKeyPage>('/api-keys', { query: { limit: 1 } })
    );
    if (direct) {
        return true;
    }
    if (error !== undefined) {
        return false;
    }
    return data === undefined ? undefined : data.items.length > 0;
}
