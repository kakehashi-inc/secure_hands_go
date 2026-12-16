import { describe, expect, it } from 'vitest';
import { EVENT_KINDS } from './eventHub';
import { keysForEvent } from './notifications';

describe('keysForEvent', () => {
    it('maps each notification to the reads it changes', () => {
        expect(keysForEvent('me.changed')).toEqual(['me']);
        expect(keysForEvent('user.changed')).toEqual(['users']);
        expect(keysForEvent('group.changed')).toEqual(['me', 'groups', 'users']);
        expect(keysForEvent('api_key.changed')).toEqual(['api-keys']);
        expect(keysForEvent('settings.changed')).toEqual(['system/config']);
        expect(keysForEvent('file.changed')).toEqual(['files']);
        expect(keysForEvent('request.changed')).toEqual(['requests', 'me']);
        expect(keysForEvent('resync')).toBe('all');
    });

    it('covers every kind except session.revoked, which ends the session', () => {
        for (const kind of EVENT_KINDS) {
            if (kind === 'session.revoked') {
                expect(keysForEvent(kind)).toEqual([]);
            } else {
                expect(keysForEvent(kind), kind).not.toEqual([]);
            }
        }
    });

    it('ignores unknown kinds', () => {
        expect(keysForEvent('other')).toEqual([]);
    });
});
