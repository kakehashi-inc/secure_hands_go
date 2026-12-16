import { describe, expect, it } from 'vitest';
import type { UnlockedKey } from './keyState';
import { resolveUploadTarget, type TargetInput, type TargetIo } from './uploadTarget';

const KEY = { userKeyId: 1 } as unknown as UnlockedKey;

/** Returns the input and the reads of one decision, recording what was asked. */
function setup(opts: {
    destination: TargetInput['destination'];
    member?: boolean;
    hasUserKey?: boolean;
    unlocked?: boolean;
    unlockAnswer?: boolean;
    groupKey?: boolean;
    confirm?: boolean;
}) {
    const asked: string[] = [];
    const input: TargetInput = {
        me: { groups: opts.member === false ? [] : [{ id: 5, name: 'g' }] } as unknown as TargetInput['me'],
        destination: opts.destination,
        hasUserKey: opts.hasUserKey ?? true,
        askUnlock: async () => (asked.push('unlock'), opts.unlockAnswer === false ? null : KEY),
        confirmOnce: async () => (asked.push('once'), opts.confirm ?? true),
    };
    const io: TargetIo = {
        unlocked: () => (opts.unlocked ? KEY : null),
        currentGroupKey: async (_id, member) => (
            asked.push(member ? 'keyring' : 'group'),
            opts.groupKey ? { groupKeyId: 3, publicKey: 'pk' } : null
        ),
        firstGeneration: async () => (asked.push('create'), { groupKeyId: 4, publicKey: 'new' }),
    };
    return { input, io, asked };
}

describe('resolveUploadTarget', () => {
    it('wraps for the current group generation without unlocking', async () => {
        const s = setup({ destination: { kind: 'group', groupId: 5 }, groupKey: true, hasUserKey: false });
        expect(await resolveUploadTarget(s.input, s.io)).toEqual({
            kind: 'envelope',
            target: { kind: 'group', groupKeyId: 3, publicKey: 'pk' },
        });
        expect(s.asked).toEqual(['keyring']);
    });

    it('asks a member with a key to unlock and makes the first generation', async () => {
        const s = setup({ destination: { kind: 'group', groupId: 5 } });
        expect(await resolveUploadTarget(s.input, s.io)).toEqual({
            kind: 'envelope',
            target: { kind: 'group', groupKeyId: 4, publicKey: 'new' },
        });
        expect(s.asked).toEqual(['keyring', 'unlock', 'create']);
    });

    it('does not start when the member cancels the unlock', async () => {
        const s = setup({ destination: { kind: 'group', groupId: 5 }, unlockAnswer: false });
        expect(await resolveUploadTarget(s.input, s.io)).toEqual({ kind: 'cancel' });
        expect(s.asked).not.toContain('create');
    });

    it('shows the link once for a member without a key and an admin outside the group', async () => {
        const member = setup({ destination: { kind: 'group', groupId: 5 }, hasUserKey: false });
        expect(await resolveUploadTarget(member.input, member.io)).toEqual({ kind: 'once' });
        expect(member.asked).toEqual(['keyring', 'once']);
        const admin = setup({ destination: { kind: 'group', groupId: 5 }, member: false, confirm: false });
        expect(await resolveUploadTarget(admin.input, admin.io)).toEqual({ kind: 'cancel' });
        expect(admin.asked).toEqual(['group', 'once']);
    });

    it('wraps with the UMK of the uploader, unlocking first, or shows the link once without a key', async () => {
        const locked = setup({ destination: { kind: 'mine' } });
        expect(await resolveUploadTarget(locked.input, locked.io)).toEqual({
            kind: 'envelope',
            target: { kind: 'user' },
        });
        expect(locked.asked).toEqual(['unlock']);
        const open = setup({ destination: { kind: 'shared' }, unlocked: true });
        expect((await resolveUploadTarget(open.input, open.io)).kind).toBe('envelope');
        expect(open.asked).toEqual([]);
        const none = setup({ destination: { kind: 'mine' }, hasUserKey: false });
        expect(await resolveUploadTarget(none.input, none.io)).toEqual({ kind: 'once' });
    });
});
