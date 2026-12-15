import { describe, expect, it } from 'vitest';
import { expiringSoon, fileEncryption, fileExtension, fileStatus, fileStem, hotlinkCause, purgeAt } from './fileState';

const now = Date.parse('2026-12-15T12:00:00Z');
const base = { expires_at: null, downloads_remaining: null, received: false, purge_at: null };

describe('fileStatus', () => {
    it('expires at the second of the expiry', () => {
        expect(fileStatus({ ...base, expires_at: '2026-12-15T12:00:01Z' }, now)).toBe('active');
        expect(fileStatus({ ...base, expires_at: '2026-12-15T12:00:00Z' }, now)).toBe('expired');
        expect(fileStatus({ ...base, downloads_remaining: 0 }, now)).toBe('exhausted');
        expect(fileStatus({ ...base, received: true, downloads_remaining: 0 }, now)).toBe('active');
    });

    it('shows the removal time of the server once the file is expired or used up', () => {
        const purge = '2026-12-15T17:00:00Z';
        expect(purgeAt({ ...base, expires_at: '2026-12-15T11:00:00Z', purge_at: purge }, now)).toBe(Date.parse(purge));
        expect(purgeAt({ ...base, expires_at: '2026-12-15T12:00:01Z', purge_at: purge }, now)).toBeNull();
        expect(purgeAt({ ...base, downloads_remaining: 0, purge_at: purge }, now)).toBe(Date.parse(purge));
        expect(purgeAt({ ...base, downloads_remaining: 0 }, now)).toBeNull();
        expect(purgeAt({ ...base, received: true, downloads_remaining: 0, purge_at: purge }, now)).toBeNull();
    });

    it('marks an expiry within 24 hours as near', () => {
        expect(expiringSoon({ ...base, expires_at: '2026-12-16T12:00:00Z' }, now)).toBe(true);
        expect(expiringSoon({ ...base, expires_at: '2026-12-16T12:00:01Z' }, now)).toBe(false);
        expect(expiringSoon(base, now)).toBe(false);
    });
});

describe('fileEncryption', () => {
    it('names the encryption as the list condition does', () => {
        expect(fileEncryption({ e2e: false, server_encryption: false })).toBe('none');
        expect(fileEncryption({ e2e: false, server_encryption: true })).toBe('server');
        expect(fileEncryption({ e2e: true, server_encryption: false })).toBe('e2e');
        expect(fileEncryption({ e2e: true, server_encryption: true })).toBe('both');
    });
});

describe('names and hotlinks', () => {
    it('splits the extension', () => {
        expect(fileStem('report.final.pdf')).toBe('report.final');
        expect(fileStem('.env')).toBe('.env');
        expect(fileExtension('Photo.JPG')).toBe('jpg');
        expect(fileExtension('README')).toBe('');
    });

    it('follows the hotlink rules of the server', () => {
        const f = {
            name: 'a.png',
            content_type: 'image/png',
            has_password: false,
            e2e: false,
            received: false,
            downloads_remaining: null,
        };
        expect(hotlinkCause(f)).toBeNull();
        expect(hotlinkCause({ ...f, downloads_remaining: 3 })).toBeNull();
        expect(hotlinkCause({ ...f, name: 'a.gif' })).toBe('unsupported_format');
        expect(hotlinkCause({ ...f, content_type: 'image/svg+xml', name: 'a.svg' })).toBe('unsupported_format');
        expect(hotlinkCause({ ...f, content_type: 'application/pdf' })).toBe('not_media');
        expect(hotlinkCause({ ...f, has_password: true })).toBe('password');
        expect(hotlinkCause({ ...f, content_type: 'video/mp4', name: 'a.mp4', downloads_remaining: 1 })).toBe(
            'limited_video'
        );
        expect(hotlinkCause({ ...f, received: true })).toBe('received');
    });
});
