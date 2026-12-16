import { describe, expect, it } from 'vitest';
import type { Permission } from '../api/types';
import { canCreateRequests, canSeeReceived, canSeeRequests } from './access';

function user(perms: Permission[] = [], access = false, role: 'admin' | 'user' = 'user') {
    return { role, effective_permissions: perms, has_request_access: access };
}

describe('canSeeReceived', () => {
    it('shows the received files to administrators, others.view and users with links or received files', () => {
        expect(canSeeReceived(user())).toBe(false);
        expect(canSeeReceived(user(['requests.create', 'shared.view']))).toBe(false);
        expect(canSeeReceived(user(['others.view']))).toBe(true);
        expect(canSeeReceived(user([], true))).toBe(true);
        expect(canSeeReceived(user([], false, 'admin'))).toBe(true);
    });
});

describe('canSeeRequests', () => {
    it('shows the links to the holders of requests.create, shared.view or others.view and to users with access', () => {
        expect(canSeeRequests(user())).toBe(false);
        expect(canSeeRequests(user(['api_keys.create']))).toBe(false);
        for (const p of ['requests.create', 'shared.view', 'others.view'] as const) {
            expect(canSeeRequests(user([p])), p).toBe(true);
        }
        expect(canSeeRequests(user([], true))).toBe(true);
        expect(canSeeRequests(user([], false, 'admin'))).toBe(true);
    });
});

describe('canCreateRequests', () => {
    it('lets the holders of requests.create create links while the site accepts them', () => {
        const on = {
            features: { requests: true, hotlinks: true, e2e_available: false, service_worker_downloads: true },
        };
        const off = { features: { ...on.features, requests: false } };
        expect(canCreateRequests(user(['requests.create']), on)).toBe(true);
        expect(canCreateRequests(user(['requests.create']), off)).toBe(false);
        expect(canCreateRequests(user(['requests.create']), undefined)).toBe(false);
        expect(canCreateRequests(user([], false, 'admin'), on)).toBe(true);
        expect(canCreateRequests(user(['shared.manage']), on)).toBe(false);
    });
});
