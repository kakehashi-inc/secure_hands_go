import { describe, expect, it } from 'vitest';
import doc from '../../../Documents/openapi.json';
import type { SettingDefinition } from '../api/types';
import {
    SETTING_SECTIONS,
    buildPatch,
    bytesInput,
    draftOf,
    inputOf,
    isLoopbackHost,
    isSettingSection,
    isShown,
    plainAuthToOtherHost,
    readInput,
    requirementOf,
    sameValue,
    saveNotes,
    type Draft,
} from './settingsForm';

function def(key: string, type: SettingDefinition['type'], extra: Partial<SettingDefinition> = {}): SettingDefinition {
    return {
        key,
        type,
        category: 'general',
        default: null,
        required: false,
        restart_required: false,
        secret: type === 'secret',
        ...extra,
    } as SettingDefinition;
}

const port = def('smtp.port', 'int', { minimum: 0, maximum: 65535 });
const parallel = def('upload.parallel', 'int', { minimum: 1, maximum: 4 });
const maxFile = def('upload.max_file_bytes', 'bytes', { minimum: 1024 ** 2, maximum: 625 * 1024 ** 3 });
const proxies = def('server.trusted_proxies', 'cidr_list');
const password = def('smtp.password', 'secret', { required_when: 'smtp.auth=true' });
const permissions = def('users.default_permissions', 'json');
const links = def('site.footer_links', 'json');

describe('sections', () => {
    it('knows the ten sections', () => {
        expect(isSettingSection('mail')).toBe(true);
        expect(isSettingSection('storage')).toBe(true);
        expect(isSettingSection('other')).toBe(false);
        expect(isSettingSection(undefined)).toBe(false);
    });
});

describe('the settings of the API description', () => {
    const schema = (
        doc as unknown as {
            components: {
                schemas: { SettingDefinition: { properties: Record<'category' | 'type', { enum: string[] }> } };
            };
        }
    ).components.schemas.SettingDefinition.properties;

    it('has a section of the screen for every category', () => {
        expect([...SETTING_SECTIONS].sort()).toEqual([...schema.category.enum].sort());
    });

    it('edits a value of every type', () => {
        const samples: Record<string, unknown> = {
            bool: true,
            int: 3,
            bytes: 2 * 1024 ** 2,
            enum: 'tls',
            string: 'Box',
            url: 'https://example.org',
            ip: '::1',
            host: 'mail.example.org',
            email: 'sender@example.org',
            path: '/etc/ca.pem',
            cidr_list: ['10.0.0.0/8'],
            json: { a: 1 },
            secret: 'a new secret',
        };
        for (const type of schema.type.enum) {
            const d = def(`x.${type}`, type as SettingDefinition['type']);
            expect(type in samples, type).toBe(true);
            const input =
                type === 'secret'
                    ? { kind: 'secret' as const, set: true, action: 'replace' as const, value: String(samples[type]) }
                    : inputOf(d, samples[type]);
            expect(readInput(d, input), type).toEqual({ ok: true, value: samples[type] });
        }
    });
});

describe('inputs', () => {
    it('shows a size in the largest exact unit', () => {
        expect(bytesInput(10 * 1024 ** 3)).toEqual({ kind: 'bytes', amount: '10', unit: 'GiB' });
        expect(bytesInput(1536 * 1024)).toEqual({ kind: 'bytes', amount: '1536', unit: 'KiB' });
        expect(bytesInput(1000)).toEqual({ kind: 'bytes', amount: '1000', unit: 'B' });
        expect(bytesInput(0)).toEqual({ kind: 'bytes', amount: '0', unit: 'B' });
    });

    it('shows port 0 as empty and reads empty as 0', () => {
        const draft = draftOf([port], { 'smtp.port': 0 });
        expect(draft['smtp.port']).toEqual({ kind: 'text', value: '' });
        expect(readInput(port, { kind: 'text', value: '' })).toEqual({ ok: true, value: 0 });
    });

    it('reads numbers within their range', () => {
        expect(readInput(parallel, { kind: 'text', value: '3' })).toEqual({ ok: true, value: 3 });
        expect(readInput(parallel, { kind: 'text', value: '' })).toEqual({ ok: false, problem: { rule: 'required' } });
        expect(readInput(parallel, { kind: 'text', value: '2.5' })).toEqual({
            ok: false,
            problem: { rule: 'integer' },
        });
        expect(readInput(parallel, { kind: 'text', value: '5' })).toEqual({
            ok: false,
            problem: { rule: 'range', min: 1, max: 4 },
        });
        expect(readInput(maxFile, { kind: 'bytes', amount: '1.5', unit: 'GiB' })).toEqual({
            ok: true,
            value: 1.5 * 1024 ** 3,
        });
        expect(readInput(maxFile, { kind: 'bytes', amount: '1', unit: 'KiB' })).toMatchObject({ ok: false });
    });

    it('splits a list on spaces, commas and line breaks', () => {
        expect(readInput(proxies, { kind: 'list', value: '10.0.0.0/8,\n192.0.2.1  ::1' })).toEqual({
            ok: true,
            value: ['10.0.0.0/8', '192.0.2.1', '::1'],
        });
    });

    it('reads a secret as its new text or null', () => {
        expect(readInput(password, { kind: 'secret', set: true, action: 'clear', value: '' })).toEqual({
            ok: true,
            value: null,
        });
        expect(readInput(password, { kind: 'secret', set: false, action: 'replace', value: '' })).toEqual({
            ok: false,
            problem: { rule: 'required' },
        });
    });

    it('compares permissions in any order', () => {
        expect(sameValue(permissions, ['a', 'b'], ['b', 'a'])).toBe(true);
        expect(sameValue(permissions, ['a'], ['a', 'b'])).toBe(false);
    });
});

describe('buildPatch', () => {
    const defs = [parallel, password, links, def('smtp.auth', 'bool')];
    const values = { 'upload.parallel': 3, 'smtp.password': { set: true }, 'site.footer_links': [], 'smtp.auth': true };

    it('sends only what changed and skips a kept secret', () => {
        const draft = draftOf(defs, values);
        expect(buildPatch(defs, draft, values)).toEqual({ patch: {}, problems: {} });
        draft['upload.parallel'] = { kind: 'text', value: '4' };
        draft['site.footer_links'] = { kind: 'links', value: [{ label: 'Help', url: 'https://example.com/' }] };
        expect(buildPatch(defs, draft, values).patch).toEqual({
            'upload.parallel': 4,
            'site.footer_links': [{ label: 'Help', url: 'https://example.com/' }],
        });
    });

    it('collects problems and leaves hidden inputs out', () => {
        const draft = draftOf(defs, values);
        draft['upload.parallel'] = { kind: 'text', value: 'x' };
        draft['smtp.password'] = { kind: 'secret', set: true, action: 'replace', value: 'new' };
        const res = buildPatch(defs, draft, values, key => key !== 'smtp.password');
        expect(res.patch).toEqual({});
        expect(res.problems).toEqual({ 'upload.parallel': { rule: 'integer' } });
        expect(buildPatch(defs, draft, values, key => key !== 'upload.parallel').patch).toEqual({
            'smtp.password': 'new',
        });
    });
});

describe('mail inputs', () => {
    const draft = (security: string, auth: boolean, host: string): Draft => ({
        'smtp.security': { kind: 'text', value: security },
        'smtp.auth': { kind: 'bool', value: auth },
        'smtp.host': { kind: 'text', value: host },
    });

    it('marks the requirements', () => {
        expect(requirementOf(def('smtp.host', 'host', { required: true }))).toEqual({ kind: 'required' });
        expect(requirementOf(password)).toEqual({ kind: 'when', key: 'smtp.auth', value: 'true' });
        expect(requirementOf(parallel)).toEqual({ kind: 'optional' });
    });

    it('shows the sign-in with authentication and the certificate check with encryption', () => {
        expect(isShown('smtp.username', draft('starttls', false, 'mail.example.com'))).toBe(false);
        expect(isShown('smtp.username', draft('starttls', true, 'mail.example.com'))).toBe(true);
        expect(isShown('smtp.tls_verify', draft('none', false, 'localhost'))).toBe(false);
        expect(isShown('smtp.tls_verify', draft('tls', false, 'mail.example.com'))).toBe(true);
        expect(isShown('site.name', {})).toBe(true);
    });

    it('refuses authentication in plain text to another host', () => {
        expect(isLoopbackHost('[::1]')).toBe(true);
        expect(isLoopbackHost('LOCALHOST ')).toBe(true);
        expect(isLoopbackHost('mail.example.com')).toBe(false);
        expect(plainAuthToOtherHost(draft('none', true, 'mail.example.com'))).toBe(true);
        expect(plainAuthToOtherHost(draft('none', true, '127.0.0.1'))).toBe(false);
        expect(plainAuthToOtherHost(draft('starttls', true, 'mail.example.com'))).toBe(false);
        expect(plainAuthToOtherHost(draft('none', false, 'mail.example.com'))).toBe(false);
    });
});

describe('saveNotes', () => {
    const none = { received_files_to_delete: 0, uploads_to_abort: 0, requests_stopped: 0, restart_required: [] };

    it('asks nothing when nothing is affected', () => {
        expect(saveNotes(none, { 'site.name': 'A' }, false, k => k.join())).toEqual([]);
    });

    it('names every effect, the irreversible ones as danger', () => {
        const notes = saveNotes(
            {
                received_files_to_delete: 2,
                uploads_to_abort: 1,
                requests_stopped: 3,
                restart_required: ['server.port'],
            },
            { 'server.public_url': 'https://files.example.com', 'logs.ip_mode': 'truncated' },
            true,
            k => k.join(', ')
        );
        expect(notes.map(n => n.key)).toEqual([
            'adminSettings.confirm.receivedFiles',
            'adminSettings.confirm.uploadsAborted',
            'adminSettings.confirm.requestsStopped',
            'adminSettings.confirm.restart',
            'adminSettings.confirm.publicUrl',
            'adminSettings.confirm.ipTruncate',
        ]);
        expect(notes.filter(n => n.danger).map(n => n.key)).toEqual([
            'adminSettings.confirm.receivedFiles',
            'adminSettings.confirm.ipTruncate',
        ]);
        expect(notes[3].values).toEqual({ keys: 'server.port' });
        expect(saveNotes(none, { 'logs.ip_mode': 'none' }, true, k => k.join())[0].key).toBe(
            'adminSettings.confirm.ipClear'
        );
    });
});
