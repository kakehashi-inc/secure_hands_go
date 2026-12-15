import { useState, type FormEvent } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate } from '../../api/query';
import type { ApiKey, ApiKeyCreated, ApiKeyUpdate, Scope } from '../../api/types';
import { Button } from '../../components/Button';
import { CopyField } from '../../components/CopyField';
import { Dialog } from '../../components/Dialog';
import { RadioGroup, SelectField, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { ScopeChecks } from '../../components/ScopeChecks';
import {
    formatDuration,
    formatListDateTime,
    formatWallTimeInput,
    parseWallTimeInput,
    utcToZonedTime,
    zonedTimeToUtc,
} from '../../i18n/format';
import { errorMessage, fieldErrors } from '../../lib/errors';
import { useMe } from '../../session/session';
import { ownerScopes, presetScopes, type ScopePreset } from './scopes';

/** The longest name of an API key. */
const MAX_NAME = 100;

/** The lifetimes that the form offers, in days; '' is the site default. */
const LIFETIMES = ['', '7', '30', '90', '180', '365'] as const;

/** Returns the error of a key name, or undefined when it is accepted. */
function nameError(t: TFunction, name: string): string | undefined {
    const n = name.trim().length;
    if (n === 0) {
        return t('validation.required');
    }
    return n > MAX_NAME ? t('validation.tooLong', { limit: MAX_NAME }) : undefined;
}

/** Formats an instant as RFC 3339 in UTC to the second. */
function rfc3339(d: Date): string {
    return d.toISOString().replace(/\.\d{3}Z$/, 'Z');
}

/**
 * Creates an API key of the signed-in user and then shows its full text,
 * which is never shown again.
 */
export function CreateApiKeyDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const [name, setName] = useState('');
    const [preset, setPreset] = useState<ScopePreset>('readOnly');
    const [custom, setCustom] = useState<Scope[]>([]);
    const [lifetime, setLifetime] = useState<(typeof LIFETIMES)[number]>('');
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [created, setCreated] = useState<ApiKeyCreated | null>(null);

    const scopes = preset === 'custom' ? custom : presetScopes(preset, me);

    const close = () => {
        setName('');
        setPreset('readOnly');
        setCustom([]);
        setLifetime('');
        setErrors({});
        setError(null);
        setCreated(null);
        onClose();
    };

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const local = {
            name: nameError(t, name),
            scopes: scopes.length === 0 ? t('validation.selectOne') : undefined,
        };
        setErrors(local);
        if (local.name || local.scopes) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const key = await api<ApiKeyCreated>('/api-keys', {
                method: 'POST',
                body: { name, scopes, ...(lifetime === '' ? {} : { expires_in: Number(lifetime) * 86_400 }) },
            });
            invalidate('api-keys');
            setCreated(key);
        } catch (err) {
            const fields = fieldErrors(t, err, { scopes: 'list' });
            if (Object.keys(fields).length > 0) {
                setErrors({ name: fields.name, scopes: fields.scopes, lifetime: fields.expires_in });
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    if (created !== null) {
        return (
            <Dialog
                open={open}
                title={t('apiKeys.createdTitle')}
                onClose={close}
                footer={
                    <Button variant='primary' onClick={close}>
                        {t('common.close')}
                    </Button>
                }
            >
                <InlineAlert tone='warning'>{t('apiKeys.shownOnce')}</InlineAlert>
                <CopyField label={t('apiKeys.key')} value={created.key} />
                <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm'>
                    <dt className='text-muted'>{t('apiKeys.name')}</dt>
                    <dd className='break-words'>{created.name}</dd>
                    <dt className='text-muted'>{t('apiKeys.expires')}</dt>
                    <dd>{formatListDateTime(created.expires_at, me.timezone)}</dd>
                </dl>
            </Dialog>
        );
    }
    return (
        <Dialog
            open={open}
            title={t('apiKeys.create')}
            onClose={close}
            onSubmit={e => void submit(e)}
            wide
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('apiKeys.createSubmit')}
                    </Button>
                </>
            }
        >
            <TextField
                label={t('apiKeys.name')}
                value={name}
                onChange={e => setName(e.currentTarget.value)}
                error={errors.name}
                description={t('apiKeys.nameHelp')}
                autoComplete='off'
            />
            <RadioGroup<ScopePreset>
                legend={t('apiKeys.scopes')}
                name='preset'
                value={preset}
                onChange={setPreset}
                options={[
                    {
                        value: 'readOnly',
                        label: t('apiKeys.presets.readOnly'),
                        description: t('apiKeys.presets.readOnlyHelp'),
                    },
                    {
                        value: 'upload',
                        label: t('apiKeys.presets.upload'),
                        description: t('apiKeys.presets.uploadHelp'),
                    },
                    { value: 'all', label: t('apiKeys.presets.all'), description: t('apiKeys.presets.allHelp') },
                    { value: 'custom', label: t('apiKeys.presets.custom') },
                ]}
            />
            {preset === 'custom' ? (
                <ScopeChecks
                    legend={t('apiKeys.customScopes')}
                    choices={ownerScopes(me)}
                    value={custom}
                    onChange={setCustom}
                    error={errors.scopes}
                />
            ) : (
                errors.scopes && <p className='text-xs font-medium text-danger'>{errors.scopes}</p>
            )}
            <SelectField
                label={t('apiKeys.lifetime')}
                value={lifetime}
                onChange={e => setLifetime(e.currentTarget.value as (typeof LIFETIMES)[number])}
                error={errors.lifetime}
            >
                {LIFETIMES.map(d => (
                    <option key={d} value={d}>
                        {d === '' ? t('apiKeys.lifetimeDefault') : formatDuration(Number(d) * 86_400, i18n.language)}
                    </option>
                ))}
            </SelectField>
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}

/**
 * Changes an API key of the signed-in user: a new name, fewer scopes or an
 * earlier expiry.
 */
export function EditApiKeyDialog({ apiKey, onClose }: { apiKey: ApiKey; onClose: () => void }) {
    const { t } = useTranslation();
    const me = useMe();
    const initialExpiry = formatWallTimeInput(utcToZonedTime(apiKey.expires_at, me.timezone));
    const [name, setName] = useState(apiKey.name);
    const [scopes, setScopes] = useState<Scope[]>(apiKey.scopes);
    const [expiry, setExpiry] = useState(initialExpiry);
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const wall = parseWallTimeInput(expiry);
        const local = {
            name: nameError(t, name),
            scopes: scopes.length === 0 ? t('validation.selectOne') : undefined,
            expires_at: wall === null ? t('validation.invalidFormat') : undefined,
        };
        setErrors(local);
        if (local.name || local.scopes || local.expires_at || wall === null) {
            return;
        }
        const patch: ApiKeyUpdate = {};
        if (name !== apiKey.name) {
            patch.name = name;
        }
        if (scopes.length !== apiKey.scopes.length) {
            patch.scopes = scopes;
        }
        if (expiry !== initialExpiry) {
            patch.expires_at = rfc3339(zonedTimeToUtc(wall, me.timezone));
        }
        if (Object.keys(patch).length === 0) {
            onClose();
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await api(`/api-keys/${apiKey.id}`, { method: 'PATCH', body: patch });
            invalidate('api-keys');
            onClose();
        } catch (err) {
            const fields = fieldErrors(t, err, { scopes: 'list' });
            if (Object.keys(fields).length > 0) {
                setErrors(fields);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog
            open
            title={t('apiKeys.edit')}
            onClose={onClose}
            onSubmit={e => void submit(e)}
            wide
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('common.save')}
                    </Button>
                </>
            }
        >
            <TextField
                label={t('apiKeys.name')}
                value={name}
                onChange={e => setName(e.currentTarget.value)}
                error={errors.name}
                autoComplete='off'
            />
            <ScopeChecks
                legend={t('apiKeys.scopesReduce')}
                choices={apiKey.scopes}
                value={scopes}
                onChange={setScopes}
                error={errors.scopes}
            />
            <TextField
                label={t('apiKeys.expires')}
                type='datetime-local'
                value={expiry}
                max={initialExpiry}
                onChange={e => setExpiry(e.currentTarget.value)}
                error={errors.expires_at}
                description={t('apiKeys.expiresShorten', { zone: me.timezone })}
            />
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
