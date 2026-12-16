import { describe, expect, it } from 'vitest';
import type { Permission } from '../api/types';
import type { RightsUser } from './fileRights';
import { transferTargets } from './fileRights';
import { requestAsTransferable, requestRights, type RightsRequest } from './requestRights';

const alice = { id: 1, display_name: 'Alice' };
const bob = { id: 2, display_name: 'Bob' };
const groupG = { id: 10, name: 'G' };
const groupK = { id: 12, name: 'K' };

function user(perms: Permission[] = [], role: RightsUser['role'] = 'user'): RightsUser {
    return { id: alice.id, role, effective_permissions: perms, groups: [groupG] };
}

const mine: RightsRequest = {
    owner_kind: 'user',
    owner_user: alice,
    owner_group: null,
    shared_by_user: null,
    is_member: false,
};
const ofGroup: RightsRequest = { ...mine, owner_kind: 'group', owner_user: null, owner_group: groupG };
const ofBob: RightsRequest = { ...mine, owner_user: bob };
const ofOtherGroup: RightsRequest = { ...ofGroup, owner_group: groupK };
const sharedByMe: RightsRequest = { ...mine, owner_kind: 'shared', owner_user: null, shared_by_user: alice };
const sharedByBob: RightsRequest = { ...sharedByMe, shared_by_user: bob };

describe('requestRights', () => {
    it('allows everything but the move to shared on the own links and those of the groups', () => {
        for (const r of [mine, ofGroup]) {
            expect(requestRights(user(), r)).toEqual({
                files: true,
                duplicate: true,
                edit: true,
                regenerate: true,
                manage: true,
                moveToShared: false,
                returnToMe: false,
            });
            expect(requestRights(user(['shared.manage']), r).moveToShared).toBe(true);
        }
    });

    it('lets members handle the received files and edit, but not manage', () => {
        expect(requestRights(user(), { ...ofBob, is_member: true })).toEqual({
            files: true,
            duplicate: false,
            edit: true,
            regenerate: false,
            manage: false,
            moveToShared: false,
            returnToMe: false,
        });
    });

    it('shows only the row of the links of others with others.*', () => {
        for (const r of [ofBob, ofOtherGroup]) {
            const view = requestRights(user(['others.view']), r);
            expect(view.files).toBe(false);
            expect(view.edit).toBe(false);
            const manage = requestRights(user(['others.manage']), r);
            expect(manage).toMatchObject({ files: false, edit: true, regenerate: true, manage: false });
            expect(manage.moveToShared).toBe(false);
            expect(requestRights(user(['others.manage', 'shared.manage']), r).moveToShared).toBe(true);
        }
    });

    it('lets shared.manage edit a shared link and only administrators manage it', () => {
        expect(requestRights(user(['shared.view']), sharedByBob)).toMatchObject({ files: false, edit: false });
        expect(requestRights(user(['shared.manage']), sharedByBob)).toMatchObject({
            files: false,
            edit: true,
            regenerate: true,
            manage: false,
            moveToShared: false,
        });
        expect(requestRights(user([], 'admin'), sharedByBob)).toMatchObject({ files: true, manage: true });
    });

    it('lets the user who moved a shared link take it back', () => {
        expect(requestRights(user(), sharedByMe).returnToMe).toBe(true);
        expect(requestRights(user(), sharedByBob).returnToMe).toBe(false);
    });

    it('gives administrators every right', () => {
        expect(requestRights(user([], 'admin'), ofBob)).toEqual({
            files: true,
            duplicate: true,
            edit: true,
            regenerate: true,
            manage: true,
            moveToShared: true,
            returnToMe: false,
        });
    });
});

describe('requestAsTransferable', () => {
    it('moves links like sent files', () => {
        const groups = [groupG, groupK];
        expect(transferTargets(user(), requestAsTransferable({ ...mine, e2e: false }), groups)).toEqual({
            me: false,
            groups: [groupG],
            user: false,
        });
        expect(transferTargets(user(), requestAsTransferable({ ...sharedByMe, e2e: false }), groups)).toEqual({
            me: true,
            groups: [],
            user: false,
        });
        expect(
            transferTargets(user([], 'admin'), requestAsTransferable({ ...ofGroup, e2e: false }), groups).groups
        ).toEqual([groupK]);
    });
});
