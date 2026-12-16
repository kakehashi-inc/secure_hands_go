// The kind and the filter of the log screen in the query string of its URL,
// and the query of the log API that they select.
import type { Query } from '../api/client';

/** The two logs of the log screen. */
export type LogKind = 'audit' | 'access';

/** The filter of the log screen; '' and [] are "any". */
export interface LogFilter {
    /** The start of the period (RFC 3339 in UTC, inclusive). */
    from: string;
    /** The end of the period (RFC 3339 in UTC, inclusive). */
    to: string;
    events: string[];
    /** A full IP address or a CIDR network. */
    ip: string;
    fileId: string;
    requestId: string;
    /** The result of an audit record. */
    result: '' | 'success' | 'failure';
    /** The email address, or the user ID, of the actor of an audit record. */
    actor: string;
    targetType: string;
    targetId: string;
}

/** The empty filter. */
export const EMPTY_LOG_FILTER: LogFilter = {
    from: '',
    to: '',
    events: [],
    ip: '',
    fileId: '',
    requestId: '',
    result: '',
    actor: '',
    targetType: '',
    targetId: '',
};

/** The events of the access log. */
export const ACCESS_EVENTS: readonly string[] = [
    'file.download',
    'file.download_redirected',
    'file.unlock_failed',
    'request.unlock_failed',
    'request.upload_completed',
];

/** The actions of the audit log, grouped by their prefix. */
export const AUDIT_EVENTS: readonly string[] = [
    'auth.login',
    'auth.login_failed',
    'auth.account_locked',
    'auth.reauth',
    'auth.reauth_failed',
    'auth.logout',
    'auth.password_reset_request',
    'auth.password_reset',
    'auth.totp_failed',
    'auth.recovery_code_used',
    'session.revoke',
    'user.create',
    'user.update',
    'user.password_change',
    'user.email_change',
    'user.totp_enable',
    'user.totp_disable',
    'user.recovery_codes_regenerate',
    'user.role_change',
    'user.permissions_change',
    'user.password_reissue',
    'user.totp_reset',
    'user.delete',
    'user.anonymize',
    'group.create',
    'group.update',
    'group.permissions_change',
    'group.member_add',
    'group.member_remove',
    'group.delete',
    'group.e2e_key_create',
    'group.e2e_key_share',
    'e2e_key.create',
    'e2e_key.passphrase_change',
    'e2e_key.recovery_key_rotate',
    'e2e_key.reset',
    'api_key.create',
    'api_key.update',
    'api_key.revoke',
    'api_key.delete',
    'api_key.show_full',
    'file.upload',
    'file.update',
    'file.replace',
    'file.duplicate',
    'file.transfer',
    'file.links_regenerate',
    'file.hotlink_create',
    'file.hotlink_delete',
    'file.content_downloaded',
    'file.zip_downloaded',
    'file.unlock_suspended',
    'file.delete',
    'file.restore',
    'file.purge',
    'request.create',
    'request.update',
    'request.delete',
    'request.restore',
    'request.link_regenerate',
    'request.move_to_shared',
    'request.transfer',
    'request.key_rotate',
    'request.key_share',
    'request.member_add',
    'request.member_remove',
    'request.unlock_suspended',
    'request.purge',
    'request.uploader_file_update',
    'request.uploader_file_delete',
    'request.uploader_file_restore',
    'blob.integrity_failure',
    'storage.set',
    'storage.update',
    'storage.delete',
    'storage.encrypt_existing',
    'storage.move',
    'key.rotate',
    'compat.enable',
    'compat.disable',
    'settings.update',
    'mail.test',
    'logs.export',
    'logs.delete',
    'logs.anonymize',
    'legacy_links.import',
];

/** How many rows a page of the log screen shows. */
export const LOG_PAGE_SIZE = 100;

/** How many rows one export may hold. */
export const MAX_EXPORT_ROWS = 100_000;

/** How many days old a record must at least be to be deleted by date. */
export const MIN_PURGE_DAYS = 30;

/** Reads the kind of log of the screen; anything but "access" is the audit log. */
export function readLogKind(params: URLSearchParams): LogKind {
    return params.get('kind') === 'access' ? 'access' : 'audit';
}

const ID = /^[1-9][0-9]*$/;

/** Reads the filter of the log screen from its query string; values in a wrong form are left out. */
export function readLogFilter(params: URLSearchParams): LogFilter {
    const time = (name: string) => {
        const v = params.get(name) ?? '';
        return v !== '' && !Number.isNaN(Date.parse(v)) ? v : '';
    };
    const id = (name: string) => {
        const v = params.get(name) ?? '';
        return ID.test(v) ? v : '';
    };
    const result = params.get('result');
    return {
        from: time('from'),
        to: time('to'),
        events: (params.get('event') ?? '')
            .split(',')
            .map(s => s.trim())
            .filter(s => /^[a-z0-9_.]{1,64}$/.test(s)),
        ip: (params.get('ip') ?? '').trim(),
        fileId: id('file_id'),
        requestId: id('file_request_id'),
        result: result === 'success' || result === 'failure' ? result : '',
        actor: (params.get('actor') ?? '').trim(),
        targetType: (params.get('target_type') ?? '').trim(),
        targetId: id('target_id'),
    };
}

/**
 * Returns the query string of the log screen for kind and filter. The
 * filters that only the audit log has are left out for the access log.
 */
export function writeLogFilter(kind: LogKind, filter: LogFilter): URLSearchParams {
    const params = new URLSearchParams({ kind });
    const set = (name: string, value: string) => {
        if (value !== '') {
            params.set(name, value);
        }
    };
    set('from', filter.from);
    set('to', filter.to);
    set('event', filter.events.join(','));
    set('ip', filter.ip);
    set('file_id', filter.fileId);
    set('file_request_id', filter.requestId);
    if (kind === 'audit') {
        set('result', filter.result);
        set('actor', filter.actor);
        set('target_type', filter.targetType);
        set('target_id', filter.targetId);
    }
    return params;
}

/**
 * Returns the conditions of the log API (GET /logs/<kind> and its export)
 * for filter. The actor is sent as actor_user_id when it is a number and as
 * actor_email otherwise.
 */
export function logApiQuery(kind: LogKind, filter: LogFilter): Query {
    const query: Query = {
        from: filter.from,
        to: filter.to,
        event: filter.events.join(','),
        ip: filter.ip,
        file_id: filter.fileId,
        file_request_id: filter.requestId,
    };
    if (kind === 'audit') {
        query.result = filter.result;
        query.target_type = filter.targetType;
        query.target_id = filter.targetId;
        if (ID.test(filter.actor)) {
            query.actor_user_id = filter.actor;
        } else {
            query.actor_email = filter.actor;
        }
    }
    return query;
}

/** Reports whether filter selects anything for kind (an empty filter shows every row). */
export function hasLogFilter(kind: LogKind, filter: LogFilter): boolean {
    return [...writeLogFilter(kind, filter).keys()].some(k => k !== 'kind');
}

/** Returns the latest time that a deletion by date accepts: MIN_PURGE_DAYS days before now. */
export function latestPurgeBefore(now: number): Date {
    return new Date(now - MIN_PURGE_DAYS * 86_400_000);
}

/** Returns the time days days before now, for the choices of a deletion by date. */
export function daysBefore(now: number, days: number): Date {
    return new Date(now - days * 86_400_000);
}

/** Returns the name of an export file: "<kind>-logs-<YYYYMMDD-HHmmss>.<format>". */
export function exportFileName(kind: LogKind, format: 'csv' | 'json', stamp: string): string {
    return `${kind}-logs-${stamp}.${format}`;
}

/**
 * Returns the file name of a Content-Disposition header (its filename
 * parameter), or null when it has none or names a path.
 */
export function dispositionFileName(header: string | null): string | null {
    if (header === null) {
        return null;
    }
    const m = /filename="?([^";]+)"?/i.exec(header);
    if (m === null || /[\\/]/.test(m[1])) {
        return null;
    }
    return m[1];
}

/** The fields of an audit record that name its actor. */
interface ActorFields {
    actor_type: string;
    actor_user_id: number | null;
    actor_name: string | null;
    details: object;
}

/**
 * Returns how the actor of an audit record is shown: the recorded name
 * (the email address at that time) of a user, or the actor type in English
 * for a record without a user, "cli_local (<OS user>)" for the command line
 * on the server's host.
 */
export function actorText(entry: ActorFields): string {
    if (entry.actor_user_id !== null) {
        return entry.actor_name ?? `#${entry.actor_user_id}`;
    }
    const osUser = (entry.details as { os_user?: unknown }).os_user;
    if (entry.actor_type === 'cli_local' && typeof osUser === 'string' && osUser !== '') {
        return `cli_local (${osUser})`;
    }
    return entry.actor_type;
}

/** Returns the path of the page of the target of an audit record, or null when it has none. */
export function targetPath(targetType: string | null, targetId: number | null): string | null {
    if (targetId === null) {
        return null;
    }
    switch (targetType) {
        case 'user':
            return `/admin/users/${targetId}`;
        case 'group':
            return `/admin/groups/${targetId}`;
        case 'file':
            return `/files/${targetId}`;
        case 'file_request':
            return `/requests/${targetId}`;
    }
    return null;
}
