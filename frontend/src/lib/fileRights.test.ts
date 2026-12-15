import { describe, expect, it } from 'vitest';
import type { Permission } from '../api/types';
import { fileRights, transferTargets, type RightsFile, type RightsUser } from './fileRights';

const alice = { id: 1, display_name: 'Alice', email: 'alice@example.test' };
const bob = { id: 2, display_name: 'Bob', email: 'bob@example.test' };
const groupG = { id: 10, name: 'G' };
const groupH = { id: 11, name: 'H' };
const groupK = { id: 12, name: 'K' };

function user(perms: Permission[] = [], groups = [groupG, groupH], role: RightsUser['role'] = 'user'): RightsUser {
    return {
        id: alice.id,
        role,
        effective_permissions: perms,
        groups,
    };
}

const sent = {
    owner_kind: 'user',
    owner_user: alice,
    owner_group: null,
    shared_by_user: null,
    received: false,
    e2e: false,
    file_request_id: null,
} as RightsFile;
const ofBob = { ...sent, owner_user: bob } as RightsFile;
const ofGroup = { ...sent, owner_kind: 'group', owner_user: null, owner_group: groupH } as RightsFile;
const ofOtherGroup = { ...ofGroup, owner_group: groupK } as RightsFile;
const sharedByMe = { ...sent, owner_kind: 'shared', owner_user: null, shared_by_user: alice } as RightsFile;
const sharedByBob = { ...sharedByMe, shared_by_user: bob } as RightsFile;

describe('fileRights', () => {
    it('allows everything on the own files and those of the groups', () => {
        for (const f of [sent, ofGroup]) {
            expect(fileRights(user(), f)).toEqual({
                download: true,
                manage: true,
                duplicate: true,
                moveToShared: false,
                returnToMe: false,
            });
        }
        expect(fileRights(user(['shared.manage']), sent).moveToShared).toBe(true);
    });

    it('needs others.view and others.manage for the files of others', () => {
        for (const f of [ofBob, ofOtherGroup]) {
            expect(fileRights(user(), f)).toMatchObject({ download: false, manage: false, duplicate: false });
            expect(fileRights(user(['others.view']), f)).toMatchObject({
                download: true,
                manage: false,
                duplicate: false,
            });
            expect(fileRights(user(['others.view', 'others.manage']), f)).toMatchObject({
                download: true,
                manage: true,
                duplicate: true,
                moveToShared: false,
            });
            expect(fileRights(user(['others.manage', 'shared.manage']), f).moveToShared).toBe(true);
        }
    });

    it('needs shared.view and shared.manage for shared files', () => {
        expect(fileRights(user(['shared.view']), sharedByBob)).toMatchObject({
            download: true,
            manage: false,
            duplicate: false,
            moveToShared: false,
            returnToMe: false,
        });
        expect(fileRights(user(['shared.view', 'shared.manage']), sharedByBob)).toMatchObject({
            manage: true,
            moveToShared: false,
        });
    });

    it('lets the user who moved a shared file take it back without seeing the shared area', () => {
        expect(fileRights(user(), sharedByMe)).toEqual({
            download: false,
            manage: false,
            duplicate: false,
            moveToShared: false,
            returnToMe: true,
        });
    });

    it('follows the link of a received file, or its owner without one', () => {
        const linked = { ...ofBob, received: true, file_request_id: 5 } as RightsFile;
        expect(fileRights(user(), linked)).toMatchObject({ download: true, manage: true, duplicate: false });
        const mine = { ...sent, received: true } as RightsFile;
        expect(fileRights(user(), mine)).toMatchObject({ manage: true, duplicate: true, moveToShared: false });
        expect(fileRights(user(), { ...mine, e2e: true }).duplicate).toBe(false);
        const others = { ...ofBob, received: true } as RightsFile;
        expect(fileRights(user(['others.view']), others)).toMatchObject({ download: true, manage: false });
    });

    it('allows administrators everything but copying an end-to-end encrypted received file', () => {
        const admin = user([], [], 'admin');
        expect(fileRights(admin, sharedByBob)).toMatchObject({ download: true, manage: true, moveToShared: false });
        expect(fileRights(admin, ofBob).moveToShared).toBe(true);
        expect(fileRights(admin, { ...ofBob, received: true, e2e: true } as RightsFile).duplicate).toBe(false);
    });
});

describe('transferTargets', () => {
    const all = [groupG, groupH, groupK];

    it('moves the own files and those of the groups to another group of the user', () => {
        expect(transferTargets(user(), sent, all)).toEqual({ me: false, groups: [groupG, groupH], user: false });
        expect(transferTargets(user(), ofGroup, all)).toEqual({ me: false, groups: [groupG], user: false });
    });

    it('moves nothing of others, even with others.manage', () => {
        const none = { me: false, groups: [], user: false };
        expect(transferTargets(user(['others.manage']), ofBob, all)).toEqual(none);
        expect(transferTargets(user(['others.manage']), ofOtherGroup, all)).toEqual(none);
        expect(transferTargets(user(['shared.manage']), sharedByBob, all)).toEqual(none);
    });

    it('returns a shared file only to the user who moved it there', () => {
        expect(transferTargets(user(), sharedByMe, all)).toEqual({ me: true, groups: [], user: false });
    });

    it('lets administrators move anywhere but not a file received through a link', () => {
        const admin = user([], [], 'admin');
        expect(transferTargets(admin, ofGroup, all)).toEqual({ me: true, groups: [groupG, groupK], user: true });
        expect(transferTargets(admin, sent, all).me).toBe(false);
        const linked = { ...ofBob, received: true, file_request_id: 5 } as RightsFile;
        expect(transferTargets(admin, linked, all)).toEqual({ me: false, groups: [], user: false });
    });
});
