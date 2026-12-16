// Which menus and pages after login a user may open.
import { api } from '../api/client';
import { useQuery } from '../api/query';
import type { ApiKeyPage, Me, SystemConfig } from '../api/types';
import { hasPermission, isAdmin } from './session';

/** The fields of the user that the menus depend on. */
type AccessUser = Pick<Me, 'role' | 'effective_permissions' | 'has_request_access'>;

/**
 * Reports whether me sees the switch between sent and received files:
 * administrators, holders of others.view, and users with a file request
 * link or a received file of their own (has_request_access).
 */
export function canSeeReceived(me: AccessUser): boolean {
    return isAdmin(me) || hasPermission(me, 'others.view') || me.has_request_access;
}

/**
 * Reports whether me sees the file request links: administrators, holders
 * of requests.create, shared.view or others.view, and users with access to
 * a link or a received file of their own (has_request_access).
 */
export function canSeeRequests(me: AccessUser): boolean {
    return (
        isAdmin(me) ||
        hasPermission(me, 'requests.create') ||
        hasPermission(me, 'shared.view') ||
        hasPermission(me, 'others.view') ||
        me.has_request_access
    );
}

/**
 * Reports whether me may create file request links: holders of
 * requests.create while the site accepts links (config is undefined while
 * it is being read).
 */
export function canCreateRequests(me: AccessUser, config: Pick<SystemConfig, 'features'> | undefined): boolean {
    return hasPermission(me, 'requests.create') && config?.features.requests === true;
}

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
