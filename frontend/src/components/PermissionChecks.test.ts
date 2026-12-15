import { describe, expect, it } from 'vitest';
import { togglePermission } from './PermissionChecks';

describe('togglePermission', () => {
    it('adds the view permission with its manage permission', () => {
        expect(togglePermission([], 'shared.manage', true)).toEqual(['shared.view', 'shared.manage']);
        expect(togglePermission(['logs.view'], 'others.manage', true)).toEqual([
            'others.view',
            'others.manage',
            'logs.view',
        ]);
    });

    it('removes the manage permission with its view permission', () => {
        expect(togglePermission(['shared.view', 'shared.manage'], 'shared.view', false)).toEqual([]);
    });

    it('keeps the view permission when the manage permission is removed', () => {
        expect(togglePermission(['others.view', 'others.manage'], 'others.manage', false)).toEqual(['others.view']);
    });

    it('keeps the order of the API', () => {
        expect(togglePermission(['logs.view'], 'requests.create', true)).toEqual(['requests.create', 'logs.view']);
    });
});
