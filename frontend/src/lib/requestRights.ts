// What a user may do with a file request link, by the rules the server
// applies: the owners (the user, or the members of the owning group) and
// administrators may do everything; the members handle the received files
// and edit the settings; others.* and shared.* show the row of the link
// and allow editing and a new address, never its received files.
import type { FileRequest } from '../api/types';
import { hasPermission, isAdmin } from '../session/session';
import type { RightsFile, RightsUser } from './fileRights';

/** The fields of a link that the rights depend on. */
export type RightsRequest = Pick<
    FileRequest,
    'owner_kind' | 'owner_user' | 'owner_group' | 'shared_by_user' | 'is_member'
>;

/** The actions a user may take on a link. */
export interface RequestRights {
    /** Listing, downloading, zipping, deleting and restoring its received files. */
    files: boolean;
    /** Duplicating its received files into new sent files. */
    duplicate: boolean;
    /** Changing the title, note, expiry, limits, encryption and access password. */
    edit: boolean;
    /** Giving the link a new address. */
    regenerate: boolean;
    /** Adding and removing members, and deleting and restoring the link. */
    manage: boolean;
    /** Moving the link to the shared area. */
    moveToShared: boolean;
    /** Moving a shared link that the user moved there back to the user. */
    returnToMe: boolean;
}

/** Reports whether the link belongs to the user or to one of the groups of the user. */
export function ownsRequest(me: RightsUser, r: RightsRequest): boolean {
    const group = r.owner_group;
    return (
        (r.owner_user !== null && r.owner_user.id === me.id) ||
        (group !== null && me.groups.some(g => g.id === group.id))
    );
}

/** Returns the rights of the user on a link the user sees. */
export function requestRights(me: RightsUser, r: RightsRequest): RequestRights {
    const admin = isAdmin(me);
    const own = ownsRequest(me, r);
    const shared = r.owner_kind === 'shared';
    const widened = shared ? hasPermission(me, 'shared.manage') : !own && hasPermission(me, 'others.manage');
    const returnToMe = shared && r.shared_by_user !== null && r.shared_by_user.id === me.id;
    return {
        files: admin || own || r.is_member,
        duplicate: admin || own,
        edit: admin || own || r.is_member || widened,
        regenerate: admin || own || widened,
        manage: admin || own,
        moveToShared:
            !shared && hasPermission(me, 'shared.manage') && (admin || own || hasPermission(me, 'others.manage')),
        returnToMe,
    };
}

/**
 * Returns the link as a sent file without a link: its owner, the user who
 * moved it to the shared area and its end-to-end encryption.
 */
export function requestAsTransferable(r: RightsRequest & Pick<FileRequest, 'e2e'>): RightsFile {
    return {
        owner_kind: r.owner_kind,
        owner_user: r.owner_user,
        owner_group: r.owner_group,
        shared_by_user: r.shared_by_user,
        received: false,
        e2e: r.e2e,
        file_request_id: null,
    };
}
