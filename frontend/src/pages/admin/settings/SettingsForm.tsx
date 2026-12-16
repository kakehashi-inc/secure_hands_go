import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { api, apiFetch, isApiError, type ApiResponse, type Query } from '../../../api/client';
import { invalidate } from '../../../api/query';
import { useSystemConfig } from '../../../api/system';
import type { SettingCategory, SettingDefinition, Settings, SettingsImpacts } from '../../../api/types';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { Checkbox } from '../../../components/Field';
import { InlineAlert } from '../../../components/InlineAlert';
import { Section } from '../../../components/PageHeader';
import { useToast } from '../../../components/Toast';
import { formatBytes, formatNumber } from '../../../i18n/format';
import { errorMessage, fieldErrors, type FieldKinds } from '../../../lib/errors';
import { settingLabel } from '../../../lib/settingLabels';
import {
    SMTP_DEFAULT_PORTS,
    buildPatch,
    draftOf,
    isShown,
    plainAuthToOtherHost,
    saveNotes,
    type Draft,
    type InputProblem,
    type InputValue,
    type SaveNote,
} from '../../../lib/settingsForm';
import { SettingField } from './SettingField';
import { TestMailPanel } from './TestMailPanel';

/**
 * The messages of the rules between settings, by the setting and the rule
 * that the server reports for them.
 */
const CROSS_RULES: Record<string, { rule: string; message: string }> = {
    'logs.ip_retention_days': { rule: 'out_of_range', message: 'adminSettings.errors.ipRetention' },
    'security.session_absolute_hours': { rule: 'out_of_range', message: 'adminSettings.errors.sessionHours' },
    'security.api_key_max_days': { rule: 'out_of_range', message: 'adminSettings.errors.apiKeyDays' },
    'upload.allow_no_expiry': { rule: 'not_allowed', message: 'adminSettings.errors.uploadNoExpiry' },
    'upload.allow_unlimited_downloads': { rule: 'not_allowed', message: 'adminSettings.errors.uploadUnlimited' },
    'requests.default_expiry_days': { rule: 'not_allowed', message: 'adminSettings.errors.requestNoExpiry' },
    'requests.max_file_bytes': { rule: 'out_of_range', message: 'adminSettings.errors.requestFileBytes' },
    'server.tls_cert_file': { rule: 'required', message: 'adminSettings.errors.tlsPair' },
    'server.tls_key_file': { rule: 'required', message: 'adminSettings.errors.tlsPair' },
    'smtp.auth': { rule: 'not_allowed', message: 'adminSettings.errors.plainAuth' },
};

/** The message of a problem that the form found in the input of def. */
function problemMessage(t: TFunction, def: SettingDefinition, p: InputProblem, lang: string): string {
    switch (p.rule) {
        case 'required':
            return t('validation.required');
        case 'integer':
            return t('adminSettings.errors.integer');
        case 'json':
            return t('adminSettings.errors.json');
        case 'range': {
            const amount = (n: number | undefined) =>
                n === undefined ? '' : def.type === 'bytes' ? formatBytes(n, lang) : formatNumber(n, lang);
            return t('adminSettings.errors.range', { min: amount(p.min), max: amount(p.max) });
        }
    }
}

/** The messages of a validation_failed answer by setting key, with the rules between settings named. */
function serverErrors(t: TFunction, err: unknown, defs: readonly SettingDefinition[]): Record<string, string> {
    const kinds: FieldKinds = {};
    for (const def of defs) {
        if (def.type === 'email') {
            kinds[def.key] = 'email';
        }
    }
    const out = fieldErrors(t, err, kinds);
    if (isApiError(err, 'validation_failed')) {
        for (const e of err.params.errors ?? []) {
            const cross = CROSS_RULES[e.field];
            if (cross !== undefined && cross.rule === e.rule) {
                out[e.field] = (t as unknown as (key: string) => string)(cross.message);
            }
        }
    }
    return out;
}

/** What a save waits for the administrator to confirm. */
interface PendingSave {
    patch: Record<string, unknown>;
    query: Query;
    notes: SaveNote[];
}

/**
 * The form of one section of the settings, built from the definitions of
 * its settings (defs, in the order of the definition) with the saved
 * values of settings. A save sends only the changed settings: it first
 * checks them without saving (dry_run), asks to confirm what the change
 * deletes, stops or leaves for a restart, then saves them together with
 * If-Match. The sections add their own parts: the requirement marks, the
 * hidden inputs, the warnings and the test mail of mail, the note on the
 * IP addresses in the log files and the choice to apply the IP recording
 * method to the stored records in logs, the need for SMTP in security and
 * the limit of E2E to HTTPS in encryption.
 */
export function SettingsForm({
    section,
    defs,
    allDefs,
    settings,
    etag,
    onSaved,
    onReload,
}: {
    section: SettingCategory;
    defs: readonly SettingDefinition[];
    /** Every definition, to name the settings of errors of other sections. */
    allDefs: readonly SettingDefinition[];
    settings: Settings;
    etag: string | null;
    onSaved: (res: ApiResponse<Settings>) => void;
    onReload: () => void;
}) {
    const { t, i18n } = useTranslation();
    const toast = useToast();
    const { data: config } = useSystemConfig();
    const values = settings.values as Record<string, unknown>;
    const [draft, setDraft] = useState<Draft>(() => draftOf(defs, values));
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [formError, setFormError] = useState<string | null>(null);
    const [conflict, setConflict] = useState(false);
    const [applyIPMode, setApplyIPMode] = useState(false);
    const [pending, setPending] = useState<PendingSave | null>(null);
    const [busy, setBusy] = useState(false);

    const shown = (key: string) => isShown(key, draft);
    const { patch: changes } = buildPatch(defs, draft, values, shown);
    const dirty = Object.keys(changes).length > 0;
    const insecure = config !== undefined && !config.features.service_worker_downloads && !window.isSecureContext;
    const draftText = (key: string) => {
        const input = draft[key];
        return input?.kind === 'text' ? input.value : '';
    };
    const ipModeChosen = draftText('logs.ip_mode');

    const setInput = (key: string, input: InputValue) => {
        setDraft(d => ({ ...d, [key]: input }));
        setErrors(e => ({ ...e, [key]: '' }));
    };

    /** Shows the errors of a failed save on their inputs and the rest above the button. */
    const showError = (err: unknown) => {
        if (isApiError(err, 'precondition_failed')) {
            setConflict(true);
            return;
        }
        const fields = serverErrors(t, err, allDefs);
        const keys = Object.keys(fields);
        if (keys.length === 0) {
            setFormError(errorMessage(t, err));
            return;
        }
        const inForm = keys.filter(k => defs.some(d => d.key === k) && shown(k));
        const elsewhere = keys.filter(k => !inForm.includes(k));
        setErrors(Object.fromEntries(inForm.map(k => [k, fields[k]])));
        setFormError(
            elsewhere.length > 0
                ? elsewhere.map(k => `${settingLabel(t, k)}: ${fields[k]}`).join(' ')
                : t('errors.validation')
        );
    };

    const commit = async (patch: Record<string, unknown>, query: Query) => {
        try {
            const res = await apiFetch<Settings>('/settings', { method: 'PATCH', body: patch, query, ifMatch: etag });
            invalidate('system/config');
            toast.success(t('common.saved'));
            onSaved(res);
        } catch (err) {
            showError(err);
        }
    };

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        setFormError(null);
        const { patch, problems } = buildPatch(defs, draft, values, shown);
        const local: Record<string, string> = {};
        for (const def of defs) {
            const p = problems[def.key];
            if (p !== undefined) {
                local[def.key] = problemMessage(t, def, p, i18n.language);
            }
        }
        if (section === 'mail' && plainAuthToOtherHost(draft)) {
            local['smtp.auth'] = t('adminSettings.errors.plainAuth');
        }
        setErrors(local);
        if (Object.keys(local).length > 0) {
            setFormError(t('errors.validation'));
            return;
        }
        const apply = section === 'logs' && applyIPMode && ipModeChosen !== 'full';
        if (apply) {
            patch['logs.ip_mode'] = ipModeChosen;
        }
        if (Object.keys(patch).length === 0) {
            toast.success(t('common.noChanges'));
            return;
        }
        const query: Query = apply ? { apply_ip_mode_to_existing: true } : {};
        setBusy(true);
        try {
            const preview = await api<SettingsImpacts>('/settings', {
                method: 'PATCH',
                body: patch,
                query: { ...query, dry_run: true },
                ifMatch: etag,
            });
            const notes = saveNotes(preview.impacts, patch, apply, keys =>
                keys.map(k => settingLabel(t, k)).join(', ')
            );
            if (notes.length > 0) {
                setPending({ patch, query, notes });
            } else {
                await commit(patch, query);
            }
        } catch (err) {
            showError(err);
        } finally {
            setBusy(false);
        }
    };

    const noteFor = (def: SettingDefinition) => {
        if (def.key === 'security.password_reset_enabled' && values['smtp.host'] === '') {
            return t('adminSettings.notes.passwordResetNeedsSmtp');
        }
        if (def.key === 'encryption.e2e_policy' && insecure) {
            return t('adminSettings.notes.e2eNeedsHttps');
        }
        return undefined;
    };

    return (
        <>
            <Section
                title={t(`adminSettings.sections.${section}`)}
                description={t(`adminSettings.descriptions.${section}`)}
            >
                {section === 'logs' && <InlineAlert>{t('adminSettings.notes.logFileIps')}</InlineAlert>}
                <form noValidate onSubmit={e => void submit(e)} className='space-y-5'>
                    {defs.map(def => {
                        if (!shown(def.key)) {
                            return null;
                        }
                        const input = draft[def.key];
                        if (input === undefined) {
                            return null;
                        }
                        const e2eLocked = def.key === 'encryption.e2e_policy' && insecure;
                        const saved = typeof values[def.key] === 'string' ? String(values[def.key]) : '';
                        return (
                            <div key={def.key} className='space-y-3'>
                                <SettingField
                                    def={def}
                                    input={input}
                                    onChange={next => setInput(def.key, next)}
                                    error={errors[def.key] || null}
                                    showRequirement={section === 'mail'}
                                    note={noteFor(def)}
                                    choices={e2eLocked ? [...new Set([saved, 'disabled'])] : undefined}
                                    placeholder={
                                        def.key === 'smtp.port'
                                            ? String(SMTP_DEFAULT_PORTS[draftText('smtp.security')] ?? '')
                                            : undefined
                                    }
                                />
                                {def.key === 'logs.ip_mode' && ipModeChosen !== 'full' && (
                                    <Checkbox
                                        label={t('adminSettings.applyIpMode')}
                                        description={t('adminSettings.applyIpModeHelp')}
                                        checked={applyIPMode}
                                        onChange={ev => setApplyIPMode(ev.currentTarget.checked)}
                                    />
                                )}
                                {def.key === 'smtp.security' && draftText('smtp.security') === 'none' && (
                                    <InlineAlert tone='warning'>{t('adminSettings.notes.smtpPlain')}</InlineAlert>
                                )}
                                {def.key === 'smtp.tls_verify' && input.kind === 'bool' && !input.value && (
                                    <InlineAlert tone='warning'>{t('adminSettings.notes.smtpNoVerify')}</InlineAlert>
                                )}
                            </div>
                        );
                    })}
                    {conflict && (
                        <InlineAlert tone='danger' live>
                            <p>{t('adminSettings.conflict')}</p>
                            <Button size='sm' className='mt-2' icon='refresh' onClick={onReload}>
                                {t('adminSettings.reload')}
                            </Button>
                        </InlineAlert>
                    )}
                    {formError !== null && (
                        <InlineAlert tone='danger' live>
                            {formError}
                        </InlineAlert>
                    )}
                    <div className='flex flex-wrap gap-2 border-t border-line pt-4'>
                        <Button type='submit' variant='primary' busy={busy}>
                            {t('common.save')}
                        </Button>
                        <Button
                            disabled={!dirty}
                            onClick={() => {
                                setDraft(draftOf(defs, values));
                                setErrors({});
                                setFormError(null);
                                setApplyIPMode(false);
                            }}
                        >
                            {t('adminSettings.discard')}
                        </Button>
                    </div>
                </form>
            </Section>
            {section === 'mail' && <TestMailPanel configured={values['smtp.host'] !== ''} unsaved={dirty} />}
            <ConfirmDialog
                open={pending !== null}
                title={t('adminSettings.confirm.title')}
                confirmLabel={t('common.save')}
                danger={pending?.notes.some(n => n.danger) ?? false}
                onClose={() => setPending(null)}
                onConfirm={async () => {
                    if (pending !== null) {
                        await commit(pending.patch, pending.query);
                    }
                }}
            >
                <ul className='list-disc space-y-2 pl-5'>
                    {pending?.notes.map(n => (
                        <li key={n.key} className={n.danger ? 'font-medium text-danger' : undefined}>
                            {(t as unknown as (key: string, values?: object) => string)(n.key, n.values)}
                        </li>
                    ))}
                </ul>
            </ConfirmDialog>
        </>
    );
}
