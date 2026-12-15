import { describe, expect, it } from 'vitest';
import { defaultAfterLogin, loginPath, safeNextPath } from './nextPath';

const ORIGIN = 'https://files.example.org';

describe('safeNextPath', () => {
    it.each([
        ['/files', '', '/files'],
        ['/files?view=received#x', '', '/files?view=received'],
        ['/admin/users/3', '', '/admin/users/3'],
        ['/share/files', '/share', '/share/files'],
        ['/share', '/share', '/share'],
        ['/account/preferences?a=1', '', '/account/preferences?a=1'],
    ])('accepts %s under "%s"', (next, base, want) => {
        expect(safeNextPath(next, ORIGIN, base)).toBe(want);
    });

    it.each([
        [null, ''],
        ['', ''],
        ['files', ''],
        ['//evil.example/files', ''],
        ['/\\evil.example', ''],
        ['https://evil.example/files', ''],
        ['/files\u0000', ''],
        ['/files\n', ''],
        [`/${'a'.repeat(2048)}`, ''],
        ['/api/v1/me', ''],
        ['/s/token', ''],
        ['/dl/token', ''],
        ['/i/token', ''],
        ['/r/token', ''],
        ['/_sw/dl/x', ''],
        ['/branding/logo-1.png', ''],
        ['/password/change', ''],
        ['/login', ''],
        ['/login?next=/files', ''],
        ['/files', '/share'],
        ['/sharefiles', '/share'],
        ['/share/login', '/share'],
        ['/share/../files', '/share'],
    ])('refuses %j under "%s"', (next, base) => {
        expect(safeNextPath(next, ORIGIN, base)).toBeNull();
    });
});

describe('loginPath', () => {
    it('keeps the path and query of the page', () => {
        expect(loginPath({ pathname: '/share/files', search: '?view=received' }, '/share')).toBe(
            '/share/login?next=%2Fshare%2Ffiles%3Fview%3Dreceived'
        );
        expect(defaultAfterLogin('/share')).toBe('/share/files');
    });
});
