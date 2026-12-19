// The order of the settings on the screen of each section: the settings
// that belong together, and the ones that are rarely changed.
import type { SettingCategory, SettingDefinition } from '../api/types';

/** Keys of a section: the groups shown at first, and the folded ones. */
interface SectionKeys {
    groups: readonly (readonly string[])[];
    advanced: readonly string[];
}

const SECTIONS: Record<Exclude<SettingCategory, 'storage'>, SectionKeys> = {
    general: {
        groups: [
            ['server.public_url'],
            ['users.default_permissions', 'site.default_language', 'site.default_timezone'],
        ],
        advanced: [
            'server.listen_address',
            'server.port',
            'server.tls_cert_file',
            'server.tls_key_file',
            'server.trusted_proxies',
            'compat.enabled',
        ],
    },
    branding: {
        groups: [
            ['site.name', 'site.login_notice'],
            ['site.privacy_policy_url', 'site.footer_links'],
        ],
        advanced: [],
    },
    uploads: {
        groups: [
            ['upload.max_file_bytes', 'upload.user_quota_bytes'],
            ['upload.allow_no_expiry', 'upload.max_expiry_days'],
            ['upload.allow_unlimited_downloads', 'upload.max_downloads'],
        ],
        advanced: ['upload.min_free_bytes', 'upload.chunk_bytes', 'upload.parallel'],
    },
    hotlink: { groups: [['hotlink.enabled', 'hotlink.allow_video']], advanced: [] },
    requests: {
        groups: [
            ['requests.enabled', 'requests.require_password'],
            ['requests.allow_no_expiry', 'requests.default_expiry_days'],
            ['requests.max_files', 'requests.max_file_bytes'],
            ['requests.received_retention_days'],
        ],
        advanced: [],
    },
    encryption: {
        groups: [['encryption.server_policy', 'encryption.e2e_policy']],
        advanced: ['e2e.blob_fallback_max_bytes'],
    },
    security: {
        groups: [
            ['security.password_min_length', 'security.password_reset_enabled', 'security.totp_policy'],
            ['security.login_max_failures', 'security.login_window_minutes'],
            ['security.session_idle_hours', 'security.session_absolute_hours'],
            ['security.api_key_default_days', 'security.api_key_max_days'],
        ],
        advanced: [],
    },
    logs: {
        groups: [['logs.ip_mode', 'logs.ip_retention_days'], ['logs.retention_days']],
        advanced: [
            'logs.app_file_days',
            'logs.error_file_days',
            'logs.auth_file_days',
            'logs.access_file_days',
            'logs.audit_file_days',
        ],
    },
    mail: {
        groups: [
            ['smtp.host', 'smtp.port', 'smtp.security', 'smtp.tls_verify'],
            ['smtp.auth', 'smtp.auth_method', 'smtp.username', 'smtp.password'],
            ['smtp.from_address', 'smtp.from_name'],
        ],
        advanced: ['smtp.reply_to', 'smtp.envelope_from', 'smtp.helo_name', 'smtp.ca_file', 'smtp.timeout_seconds'],
    },
};

/** The settings of a section as the screen shows them. */
export interface SectionLayout {
    groups: SettingDefinition[][];
    advanced: SettingDefinition[];
}

/**
 * Returns the settings defs of section in groups, with the rarely changed
 * ones apart. A setting that the layout does not name makes a last group.
 */
export function layoutSection(section: SettingCategory, defs: readonly SettingDefinition[]): SectionLayout {
    const layout: SectionKeys = section === 'storage' ? { groups: [], advanced: [] } : SECTIONS[section];
    const byKey = new Map(defs.map(d => [d.key, d]));
    const take = (keys: readonly string[]) =>
        keys.flatMap(key => {
            const def = byKey.get(key);
            byKey.delete(key);
            return def === undefined ? [] : [def];
        });
    const groups = layout.groups.map(take);
    const advanced = take(layout.advanced);
    return { groups: [...groups, [...byKey.values()]].filter(g => g.length > 0), advanced };
}
