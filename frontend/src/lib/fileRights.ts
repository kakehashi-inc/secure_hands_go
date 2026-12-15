// What a user may do with a file, by the rules the server applies: the own
// files and those of the groups of the user allow everything; the files of
// other users and groups need others.view and others.manage; shared files
// need shared.view and shared.manage, and the user who moved a shared file
// there sees it and may take it back. A received file follows the link it
// came through, or its owner when it has none.
import type { FileItem, Me } from '../api/types';
import { hasPermission, isAdmin } from '../session/session';

/** The fields of the user that the rights depend on. */
export type RightsUser = Pick<Me, 'id' | 'role' | 'groups' | 'effective_permissions'>;

/** The fields of a file that the rights depend on. */
export type RightsFile = Pick<
    FileItem,
    'owner_kind' | 'owner_user' | 'owner_group' | 'shared_by_user' | 'received' | 'e2e' | 'file_request_id'
>;

/** The actions a user may take on a file. */
export interface FileRights {
    /** Downloading the content, alone or in a ZIP. */
    download: boolean;
    /** Changing the name, limits, password, links, hotlink and content, and deleting. */
    manage: boolean;
    /** Copying the file into a new sent file. */
    duplicate: boolean;
    /** Moving the file to the shared area. */
    moveToShared: boolean;
    /** Moving a shared file that the user moved there back to the user. */
    returnToMe: boolean;
}

/** The owners a user may give a file. */
export interface TransferTargets<G> {
    /** The user. */
    me: boolean;
    /** The groups among the candidates. */
    groups: G[];
    /** Another user, by email address. */
    user: boolean;
}

/** Reports whether the file belongs to the user or to one of the groups of the user. */
function owns(me: RightsUser, f: RightsFile): boolean {
    const group = f.owner_group;
    return (
        (f.owner_user !== null && f.owner_user.id === me.id) ||
        (group !== null && me.groups.some(g => g.id === group.id))
    );
}

/** Reports whether the file is in the shared area because the user moved it there. */
function movedByMe(me: RightsUser, f: RightsFile): boolean {
    return f.owner_kind === 'shared' && !f.received && f.shared_by_user !== null && f.shared_by_user.id === me.id;
}

/** Returns the rights of the user on a file the user sees. */
export function fileRights(me: RightsUser, f: RightsFile): FileRights {
    const own = owns(me, f);
    let download: boolean;
    let manage: boolean;
    let duplicate: boolean;
    if (isAdmin(me)) {
        download = manage = true;
        duplicate = !(f.received && f.e2e);
    } else if (f.received) {
        // The holders of a link see every file it received; a file without a link follows its owner.
        const linked = f.file_request_id !== null;
        download = own || linked || hasPermission(me, 'others.view');
        manage = own || linked || hasPermission(me, 'others.manage');
        duplicate = own && !f.e2e;
    } else if (own) {
        download = manage = duplicate = true;
    } else if (f.owner_kind === 'shared') {
        download = hasPermission(me, 'shared.view');
        manage = duplicate = hasPermission(me, 'shared.manage');
    } else {
        download = hasPermission(me, 'others.view');
        manage = duplicate = hasPermission(me, 'others.manage');
    }
    return {
        download,
        manage,
        duplicate,
        moveToShared: !f.received && f.owner_kind !== 'shared' && manage && hasPermission(me, 'shared.manage'),
        returnToMe: movedByMe(me, f),
    };
}

/**
 * Returns the owners the user may give a file, with the groups taken from
 * candidates: administrators move any file but those received through a
 * link anywhere; others move their own files and those of their groups to
 * another of their groups, and a shared file they moved there back to
 * themselves.
 */
export function transferTargets<G extends { id: number }>(
    me: RightsUser,
    f: RightsFile,
    candidates: readonly G[]
): TransferTargets<G> {
    const none: TransferTargets<G> = { me: false, groups: [], user: false };
    if (f.received && f.file_request_id !== null) {
        return none;
    }
    const current = f.owner_group?.id ?? null;
    if (isAdmin(me)) {
        return {
            me: f.owner_user === null || f.owner_user.id !== me.id,
            groups: candidates.filter(g => g.id !== current),
            user: true,
        };
    }
    return {
        me: movedByMe(me, f),
        groups: owns(me, f) ? candidates.filter(g => g.id !== current && me.groups.some(m => m.id === g.id)) : [],
        user: false,
    };
}
