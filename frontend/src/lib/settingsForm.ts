// The values of the administration settings form: what each input holds
// for a setting of the definition (GET /settings/schema), how a value of
// GET /settings becomes an input, and how the inputs become the changes of
// PATCH /settings.
import type { SettingCategory, SettingDefinition, SettingsImpacts } from '../api/types';

/** The ten sections of the settings screen, in the order of the menu. */
export const SETTING_SECTIONS: readonly SettingCategory[] = [
    'general',
    'branding',
    'uploads',
    'hotlink',
    'requests',
    'encryption',
    'security',
    'logs',
    'mail',
    'storage',
];

/** Reports whether s is the ID of a section of the settings screen. */
export function isSettingSection(s: string | undefined): s is SettingCategory {
    return SETTING_SECTIONS.includes(s as SettingCategory);
}

/** The units of a size, by their number of bytes. */
export const BYTE_UNITS = { B: 1, KiB: 1024, MiB: 1024 ** 2, GiB: 1024 ** 3, TiB: 1024 ** 4 } as const;

/** A unit of a size. */
export type ByteUnit = keyof typeof BYTE_UNITS;

/** A link of the footer of the public pages, as typed. */
export interface LinkInput {
    label: string;
    url: string;
}

/** What a secret input does on save: keep the saved value, set a new one or remove it. */
export type SecretAction = 'keep' | 'replace' | 'clear';

/** What the input of one setting holds. */
export type InputValue =
    | { kind: 'bool'; value: boolean }
    | { kind: 'text'; value: string }
    | { kind: 'bytes'; amount: string; unit: ByteUnit }
    | { kind: 'list'; value: string }
    | { kind: 'links'; value: LinkInput[] }
    | { kind: 'permissions'; value: string[] }
    | { kind: 'json'; value: string }
    | { kind: 'secret'; set: boolean; action: SecretAction; value: string };

/** The inputs of a form by setting key. */
export type Draft = Record<string, InputValue>;

/** Why an input cannot be saved, found before it is sent. */
export type InputProblem =
    { rule: 'required' } | { rule: 'integer' } | { rule: 'range'; min?: number; max?: number } | { rule: 'json' };

/** The setting whose value is a list of footer links. */
export const FOOTER_LINKS_KEY = 'site.footer_links';
/** The setting whose value is the permissions of new users. */
export const DEFAULT_PERMISSIONS_KEY = 'users.default_permissions';
/** How many footer links the site may have. */
export const MAX_FOOTER_LINKS = 5;

/** The settings whose empty input saves 0 (the default of the encryption method). */
const EMPTY_IS_ZERO = new Set(['smtp.port']);

/** Returns the input of def that shows value, a value of GET /settings. */
export function inputOf(def: SettingDefinition, value: unknown): InputValue {
    switch (def.type) {
        case 'bool':
            return { kind: 'bool', value: value === true };
        case 'int':
            return {
                kind: 'text',
                value: typeof value === 'number' && !(value === 0 && EMPTY_IS_ZERO.has(def.key)) ? String(value) : '',
            };
        case 'bytes':
            return bytesInput(typeof value === 'number' ? value : 0);
        case 'cidr_list':
            return { kind: 'list', value: Array.isArray(value) ? value.map(String).join('\n') : '' };
        case 'secret':
            return {
                kind: 'secret',
                set: typeof value === 'object' && value !== null && (value as { set?: unknown }).set === true,
                action: 'keep',
                value: '',
            };
        case 'json':
            if (def.key === FOOTER_LINKS_KEY) {
                return { kind: 'links', value: Array.isArray(value) ? value.map(linkInput) : [] };
            }
            if (def.key === DEFAULT_PERMISSIONS_KEY) {
                return { kind: 'permissions', value: Array.isArray(value) ? value.map(String) : [] };
            }
            return { kind: 'json', value: JSON.stringify(value ?? null) };
    }
    return { kind: 'text', value: typeof value === 'string' ? value : value == null ? '' : String(value) };
}

function linkInput(v: unknown): LinkInput {
    const o = (typeof v === 'object' && v !== null ? v : {}) as { label?: unknown; url?: unknown };
    return { label: typeof o.label === 'string' ? o.label : '', url: typeof o.url === 'string' ? o.url : '' };
}

/** Returns the input of a size in the largest unit that holds it exactly. */
export function bytesInput(bytes: number): InputValue {
    const units: ByteUnit[] = ['TiB', 'GiB', 'MiB', 'KiB'];
    for (const unit of units) {
        if (bytes > 0 && bytes % BYTE_UNITS[unit] === 0) {
            return { kind: 'bytes', amount: String(bytes / BYTE_UNITS[unit]), unit };
        }
    }
    return { kind: 'bytes', amount: String(bytes), unit: 'B' };
}

/** Returns the inputs of the settings defs with the values of GET /settings. */
export function draftOf(defs: readonly SettingDefinition[], values: Record<string, unknown>): Draft {
    const out: Draft = {};
    for (const def of defs) {
        out[def.key] = inputOf(def, values[def.key]);
    }
    return out;
}

function inRange(def: SettingDefinition, n: number): InputProblem | null {
    if ((def.minimum !== undefined && n < def.minimum) || (def.maximum !== undefined && n > def.maximum)) {
        return { rule: 'range', min: def.minimum, max: def.maximum };
    }
    return null;
}

/** The value of PATCH /settings that an input holds, or why it cannot be sent. */
export type ReadResult = { ok: true; value: unknown } | { ok: false; problem: InputProblem };

/**
 * Reads the value that input holds for def: a number for int and bytes, an
 * array for cidr_list, the links and the permissions, the parsed JSON, and
 * the text for the other kinds. A secret reads as its new text, or null to
 * remove it. The server checks the value again with every rule.
 */
export function readInput(def: SettingDefinition, input: InputValue): ReadResult {
    switch (input.kind) {
        case 'bool':
            return { ok: true, value: input.value };
        case 'bytes': {
            const amount = input.amount.trim();
            if (amount === '') {
                return { ok: false, problem: { rule: 'required' } };
            }
            if (!/^\d+(\.\d+)?$/.test(amount)) {
                return { ok: false, problem: { rule: 'integer' } };
            }
            const n = Math.round(Number(amount) * BYTE_UNITS[input.unit]);
            const range = inRange(def, n);
            return range === null ? { ok: true, value: n } : { ok: false, problem: range };
        }
        case 'list':
            return {
                ok: true,
                value: input.value
                    .split(/[\s,]+/)
                    .map(s => s.trim())
                    .filter(s => s !== ''),
            };
        case 'links':
            return { ok: true, value: input.value.map(l => ({ label: l.label, url: l.url })) };
        case 'permissions':
            return { ok: true, value: [...input.value] };
        case 'json':
            try {
                return { ok: true, value: JSON.parse(input.value) as unknown };
            } catch {
                return { ok: false, problem: { rule: 'json' } };
            }
        case 'secret':
            if (input.action === 'clear') {
                return { ok: true, value: null };
            }
            return input.value === '' ? { ok: false, problem: { rule: 'required' } } : { ok: true, value: input.value };
        case 'text':
            break;
    }
    if (def.type !== 'int') {
        return { ok: true, value: input.value };
    }
    const text = input.value.trim();
    if (text === '') {
        return EMPTY_IS_ZERO.has(def.key) ? { ok: true, value: 0 } : { ok: false, problem: { rule: 'required' } };
    }
    if (!/^\d+$/.test(text)) {
        return { ok: false, problem: { rule: 'integer' } };
    }
    const n = Number(text);
    const range = inRange(def, n);
    return range === null ? { ok: true, value: n } : { ok: false, problem: range };
}

/** Reports whether two values of a setting are the same (permissions in any order). */
export function sameValue(def: SettingDefinition, a: unknown, b: unknown): boolean {
    if (def.key === DEFAULT_PERMISSIONS_KEY && Array.isArray(a) && Array.isArray(b)) {
        return JSON.stringify([...a].map(String).sort()) === JSON.stringify([...b].map(String).sort());
    }
    return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}

/** The changes of a form, or the problems that keep it from being sent. */
export interface PatchResult {
    /** The changed settings by key, with their new values. */
    patch: Record<string, unknown>;
    /** The inputs that cannot be sent, by key. */
    problems: Record<string, InputProblem>;
}

/**
 * Returns the changes of draft against values for the settings defs that
 * shown reports as shown: the settings whose value differs, and a secret
 * whose input sets or removes it. Hidden inputs are not sent.
 */
export function buildPatch(
    defs: readonly SettingDefinition[],
    draft: Draft,
    values: Record<string, unknown>,
    shown: (key: string) => boolean = () => true
): PatchResult {
    const patch: Record<string, unknown> = {};
    const problems: Record<string, InputProblem> = {};
    for (const def of defs) {
        const input = draft[def.key];
        if (input === undefined || !shown(def.key)) {
            continue;
        }
        if (input.kind === 'secret' && input.action === 'keep') {
            continue;
        }
        const read = readInput(def, input);
        if (!read.ok) {
            problems[def.key] = read.problem;
            continue;
        }
        if (input.kind === 'secret' || !sameValue(def, read.value, values[def.key])) {
            patch[def.key] = read.value;
        }
    }
    return { patch, problems };
}

/** How a setting is marked: required, optional, or required when another setting has a value. */
export type Requirement = { kind: 'required' } | { kind: 'optional' } | { kind: 'when'; key: string; value: string };

/** Returns how def is marked, from its required and required_when. */
export function requirementOf(def: SettingDefinition): Requirement {
    if (def.required) {
        return { kind: 'required' };
    }
    const when = def.required_when;
    const at = when?.indexOf('=') ?? -1;
    if (when !== undefined && at > 0) {
        return { kind: 'when', key: when.slice(0, at), value: when.slice(at + 1) };
    }
    return { kind: 'optional' };
}

/** The value of a bool or text input of draft, or undefined. */
function inputValue(draft: Draft, key: string): boolean | string | undefined {
    const input = draft[key];
    return input?.kind === 'bool' || input?.kind === 'text' ? input.value : undefined;
}

/**
 * Reports whether the input of key is shown in draft: the sign-in of the
 * mail server only with authentication, and the certificate check only
 * with an encrypted connection.
 */
export function isShown(key: string, draft: Draft): boolean {
    switch (key) {
        case 'smtp.auth_method':
        case 'smtp.username':
        case 'smtp.password':
            return inputValue(draft, 'smtp.auth') === true;
        case 'smtp.tls_verify':
        case 'smtp.ca_file':
            return inputValue(draft, 'smtp.security') !== 'none';
    }
    return true;
}

/** The port that the mail server uses for each encryption method when smtp.port is 0. */
export const SMTP_DEFAULT_PORTS: Record<string, number> = { none: 25, starttls: 587, tls: 465 };

/** Reports whether host is the local host as the mail settings see it: localhost, 127.0.0.1 or ::1. */
export function isLoopbackHost(host: string): boolean {
    const h = host
        .trim()
        .toLowerCase()
        .replace(/^\[(.*)\]$/, '$1');
    return h === 'localhost' || h === '127.0.0.1' || h === '::1';
}

/**
 * Reports whether draft signs in to a mail server on another host over an
 * unencrypted connection, which the server refuses to save.
 */
export function plainAuthToOtherHost(draft: Draft): boolean {
    const host = inputValue(draft, 'smtp.host');
    return (
        inputValue(draft, 'smtp.security') === 'none' &&
        inputValue(draft, 'smtp.auth') === true &&
        typeof host === 'string' &&
        host.trim() !== '' &&
        !isLoopbackHost(host)
    );
}

/** The sentence keys and values that a save asks to confirm. */
export interface SaveNote {
    key: string;
    values?: Record<string, string | number>;
    /** The note is about something that cannot be undone. */
    danger?: boolean;
}

/**
 * Returns what a save of patch asks to confirm, from the impacts of its
 * preview: received files that are deleted at once, uploads that are
 * aborted, links that stop accepting files, settings that wait for a
 * restart (restartLabel names them), the effects of a new public URL, and
 * an IP recording method applied to the stored records.
 */
export function saveNotes(
    impacts: SettingsImpacts['impacts'],
    patch: Record<string, unknown>,
    applyIPMode: boolean,
    restartLabel: (keys: string[]) => string
): SaveNote[] {
    const notes: SaveNote[] = [];
    if (impacts.received_files_to_delete > 0) {
        notes.push({
            key: 'adminSettings.confirm.receivedFiles',
            values: { count: impacts.received_files_to_delete },
            danger: true,
        });
    }
    if (impacts.uploads_to_abort > 0) {
        notes.push({ key: 'adminSettings.confirm.uploadsAborted', values: { count: impacts.uploads_to_abort } });
    }
    if (impacts.requests_stopped > 0) {
        notes.push({ key: 'adminSettings.confirm.requestsStopped', values: { count: impacts.requests_stopped } });
    }
    if (impacts.restart_required.length > 0) {
        notes.push({ key: 'adminSettings.confirm.restart', values: { keys: restartLabel(impacts.restart_required) } });
    }
    if ('server.public_url' in patch) {
        notes.push({ key: 'adminSettings.confirm.publicUrl' });
    }
    if (applyIPMode) {
        notes.push({
            key:
                patch['logs.ip_mode'] === 'truncated'
                    ? 'adminSettings.confirm.ipTruncate'
                    : 'adminSettings.confirm.ipClear',
            danger: true,
        });
    }
    return notes;
}
