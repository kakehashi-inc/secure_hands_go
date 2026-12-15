import { describe, expect, it } from 'vitest';
import { SCOPES, type Me } from '../../api/types';
import { ownerScopes, presetScopes } from './scopes';

function user(role: Me['role'], effective: Me['effective_permissions'] = []): Me {
    return { role, effective_permissions: effective } as Me;
}

describe('ownerScopes', () => {
    it('gives administrators every scope', () => {
        expect(ownerScopes(user('admin'))).toEqual(SCOPES);
    });

    it('leaves out the administrator scopes and logs:read without logs.view', () => {
        expect(ownerScopes(user('user'))).toEqual([
            'files:read',
            'files:write',
            'files:delete',
            'requests:read',
            'requests:write',
            'api_keys:read',
            'api_keys:write',
            'me:read',
            'me:write',
        ]);
    });

    it('adds logs:read with logs.view', () => {
        expect(ownerScopes(user('user', ['logs.view']))).toContain('logs:read');
        expect(ownerScopes(user('user', ['logs.view']))).not.toContain('logs:write');
    });
});

describe('presetScopes', () => {
    it('reads only with readOnly', () => {
        expect(presetScopes('readOnly', user('user'))).toEqual(['files:read', 'requests:read', 'me:read']);
    });

    it('uploads with upload', () => {
        expect(presetScopes('upload', user('user'))).toEqual(['files:read', 'files:write', 'me:read']);
    });

    it('gives the owner scopes with all', () => {
        expect(presetScopes('all', user('admin'))).toEqual(SCOPES);
    });
});
