// The ready-made sets of scopes of the API key form.
import { SCOPES, type Me, type Scope } from '../../api/types';
import { hasPermission, isAdmin } from '../../session/session';

/** The ready-made sets of scopes, and custom for a chosen set. */
export type ScopePreset = 'readOnly' | 'upload' | 'all' | 'custom';

/** Scopes that only administrators can use. */
const ADMIN_SCOPES: readonly Scope[] = ['logs:write', 'users:read', 'users:write', 'settings:read', 'settings:write'];

/** Returns the scopes that me can use: every scope for administrators, else the ones that the role and permissions allow. */
export function ownerScopes(me: Me): Scope[] {
    if (isAdmin(me)) {
        return [...SCOPES];
    }
    return SCOPES.filter(s => !ADMIN_SCOPES.includes(s) && (s !== 'logs:read' || hasPermission(me, 'logs.view')));
}

/** Returns the scopes of a ready-made set for me. */
export function presetScopes(preset: Exclude<ScopePreset, 'custom'>, me: Me): Scope[] {
    switch (preset) {
        case 'readOnly':
            return ['files:read', 'requests:read', 'me:read'];
        case 'upload':
            return ['files:read', 'files:write', 'me:read'];
        case 'all':
            return ownerScopes(me);
    }
}
