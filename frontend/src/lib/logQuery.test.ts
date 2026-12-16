import { describe, expect, it } from 'vitest';
import {
    EMPTY_LOG_FILTER,
    actorText,
    dispositionFileName,
    exportFileName,
    hasLogFilter,
    latestPurgeBefore,
    logApiQuery,
    readLogFilter,
    readLogKind,
    targetPath,
    writeLogFilter,
} from './logQuery';

describe('the query string of the log screen', () => {
    it('reads the kind, the audit log unless access', () => {
        expect(readLogKind(new URLSearchParams('kind=access'))).toBe('access');
        expect(readLogKind(new URLSearchParams('kind=other'))).toBe('audit');
        expect(readLogKind(new URLSearchParams(''))).toBe('audit');
    });

    it('reads the filter and leaves out values in a wrong form', () => {
        const filter = readLogFilter(
            new URLSearchParams(
                'from=2026-12-01T00:00:00Z&to=nope&event=file.download, BAD ,auth.login&ip= 192.0.2.0/24 &file_id=12&file_request_id=0&result=maybe&actor=a@example.com&target_type=user&target_id=7'
            )
        );
        expect(filter).toEqual({
            from: '2026-12-01T00:00:00Z',
            to: '',
            events: ['file.download', 'auth.login'],
            ip: '192.0.2.0/24',
            fileId: '12',
            requestId: '',
            result: '',
            actor: 'a@example.com',
            targetType: 'user',
            targetId: '7',
        });
    });

    it('writes back what it reads, without the audit filters for the access log', () => {
        const filter = { ...EMPTY_LOG_FILTER, ip: '192.0.2.1', result: 'failure' as const, events: ['a.b', 'c.d'] };
        expect(String(writeLogFilter('audit', filter))).toBe('kind=audit&event=a.b%2Cc.d&ip=192.0.2.1&result=failure');
        expect(String(writeLogFilter('access', filter))).toBe('kind=access&event=a.b%2Cc.d&ip=192.0.2.1');
        expect(readLogFilter(writeLogFilter('audit', filter))).toEqual(filter);
        expect(hasLogFilter('access', { ...EMPTY_LOG_FILTER, actor: 'x' })).toBe(false);
        expect(hasLogFilter('audit', { ...EMPTY_LOG_FILTER, actor: 'x' })).toBe(true);
    });
});

describe('logApiQuery', () => {
    it('sends a numeric actor as a user ID and any other as an email address', () => {
        expect(logApiQuery('audit', { ...EMPTY_LOG_FILTER, actor: '42' })).toMatchObject({ actor_user_id: '42' });
        expect(logApiQuery('audit', { ...EMPTY_LOG_FILTER, actor: 'a@example.com' })).toMatchObject({
            actor_email: 'a@example.com',
        });
        expect(logApiQuery('access', { ...EMPTY_LOG_FILTER, actor: '42' })).not.toHaveProperty('actor_user_id');
    });
});

describe('deletion and export', () => {
    it('accepts deletions of records at least 30 days old', () => {
        const now = Date.parse('2026-12-31T00:00:00Z');
        expect(latestPurgeBefore(now).toISOString()).toBe('2026-12-01T00:00:00.000Z');
    });

    it('names the export file', () => {
        expect(exportFileName('access', 'csv', '20261216-101500')).toBe('access-logs-20261216-101500.csv');
        expect(dispositionFileName('attachment; filename="audit-logs-1.json"')).toBe('audit-logs-1.json');
        expect(dispositionFileName('attachment; filename="../x.csv"')).toBeNull();
        expect(dispositionFileName(null)).toBeNull();
    });
});

describe('audit records', () => {
    it('shows the actor', () => {
        const base = { actor_type: 'user', actor_user_id: 3, actor_name: 'a@example.com', details: {} };
        expect(actorText(base)).toBe('a@example.com');
        expect(actorText({ ...base, actor_name: null })).toBe('#3');
        expect(actorText({ ...base, actor_type: 'cli_local', actor_user_id: null, details: { os_user: 'root' } })).toBe(
            'cli_local (root)'
        );
        expect(actorText({ ...base, actor_type: 'system', actor_user_id: null })).toBe('system');
    });

    it('links the targets that have a page', () => {
        expect(targetPath('user', 5)).toBe('/admin/users/5');
        expect(targetPath('file_request', 2)).toBe('/requests/2');
        expect(targetPath('setting', 1)).toBeNull();
        expect(targetPath('file', null)).toBeNull();
    });
});
