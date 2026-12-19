import { useState, type FormEvent } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate } from '../../api/query';
import type { ApiKey, ApiKeyCreated, ApiKeyUpdate, Scope } from '../../api/types';
import { Button } from '../../components/Button';
import { CopyField } from '../../components/CopyField';
import { DateTimeField } from '../../components/DateTimeField';
import { Dialog } from '../../components/Dialog';
import { SelectField, TextField } from '../../components/Field';
import { Info, InfoList } from '../../components/InfoList';
import { InlineAlert } from '../../components/InlineAlert';
import { ScopeChecks } from '../../components/ScopeChecks';
import { Segmented } from '../../components/Segmented';
import { useNow } from '../../hooks/useNow';
import { formatDuration, formatListDateTime, utcToZonedTime } from '../../i18n/format';
import { dateTimeValueOf, sameDateTime, type DateTimeValue } from '../../lib/dateTimeInput';
import { errorMessage, fieldErrors } from '../../lib/errors';
import { utcTime } from '../../lib/uploadSettings';
import { useMe } from '../../session/session';
import { shortenedExpiry, type ExpiryProblem } from './expiry';
import { ownerScopes, presetScopes, type ScopePreset } from './scopes';

/** The longest name of an API key. */
const MAX_NAME = 100;

/** The lifetimes that the form offers, in days; '' is the site default. */
const LIFETIMES = ['', '7', '30', '90', '180', '365'] as const;

/** The ready-made sets in the order of the form. */
const PRESETS: readonly ScopePreset[] = ['readOnly', 'upload', 'all', 'custom'];

/** Returns the error of a key name, or undefined when it is accepted. */
function nameError(t: TFunction, name: string): string | undefined {
    const n = name.trim().length;
    if (n === 0) {
        return t('validation.required');
    }
    return n > MAX_NAME ? t('validation.tooLong', { limit: MAX_NAME }) : undefined;
}

/** Returns the message of a problem of an entered expiry. */
function expiryMessage(t: TFunction, problem: ExpiryProblem): string {
    switch (problem) {
        case 'empty':
            return t('validation.required');
        case 'tooLate':
            return t('apiKeys.expiresTooLate');
        case 'tooSoon':
            return t('apiKeys.expiresTooSoon');
    }
    return t('validation.invalidFormat');
}

/**
 * Creates an API key of the signed-in user and then shows its full text,
 * which is never shown again. A ready-made set fills in the check boxes of
 * the scopes, which stay in view and can be changed.
 */
export function CreateApiKeyDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const [name, setName] = useState('');
    const [preset, setPreset] = useState<ScopePreset>('readOnly');
    const [scopes, setScopes] = useState<Scope[]>(() => presetScopes('readOnly', me));
    const [lifetime, setLifetime] = useState<(typeof LIFETIMES)[number]>('');
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [created, setCreated] = useState<ApiKeyCreated | null>(null);

    const close = () => {
        setName('');
        setPreset('readOnly');
        setScopes(presetScopes('readOnly', me));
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
                <InfoList>
                    <Info label={t('apiKeys.name')}>{created.name}</Info>
                    <Info label={t('apiKeys.expires')}>{formatListDateTime(created.expires_at, me.timezone)}</Info>
                </InfoList>
            </Dialog>
        );
    }
    return (
        <Dialog
            open={open}
            title={t('apiKeys.create')}
            onClose={close}
            onSubmit={e => void submit(e)}
            size='lg'
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('apiKeys.createSubmit')}
                    </Button>
                </>
            }
        >
            <div className='grid gap-x-6 gap-y-4 sm:grid-cols-3'>
                <TextField
                    label={t('apiKeys.name')}
                    value={name}
                    onChange={e => setName(e.currentTarget.value)}
                    error={errors.name}
                    description={t('apiKeys.nameHelp')}
                    autoComplete='off'
                    data-autofocus
                    fieldClassName='sm:col-span-2'
                />
                <SelectField
                    label={t('apiKeys.lifetime')}
                    value={lifetime}
                    onChange={e => setLifetime(e.currentTarget.value as (typeof LIFETIMES)[number])}
                    error={errors.lifetime}
                >
                    {LIFETIMES.map(d => (
                        <option key={d} value={d}>
                            {d === ''
                                ? t('apiKeys.lifetimeDefault')
                                : formatDuration(Number(d) * 86_400, i18n.language)}
                        </option>
                    ))}
                </SelectField>
            </div>
            <ScopeChecks
                legend={t('apiKeys.scopes')}
                choices={ownerScopes(me)}
                value={scopes}
                onChange={next => {
                    setScopes(next);
                    setPreset('custom');
                }}
                error={errors.scopes}
            >
                <Segmented<ScopePreset>
                    value={preset}
                    onChange={next => {
                        setPreset(next);
                        if (next !== 'custom') {
                            setScopes(presetScopes(next, me));
                        }
                    }}
                    options={PRESETS.map(p => ({ value: p, label: t(`apiKeys.presets.${p}`) }))}
                />
            </ScopeChecks>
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
    const now = useNow();
    const [initialExpiry] = useState(() => dateTimeValueOf(apiKey.expires_at, me.timezone));
    const [name, setName] = useState(apiKey.name);
    const [scopes, setScopes] = useState<Scope[]>(apiKey.scopes);
    const [expiry, setExpiry] = useState<DateTimeValue>(initialExpiry);
    const [errors, setErrors] = useState<Record<string, string | undefined>>({});
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        const expiryChanged = !sameDateTime(expiry, initialExpiry);
        const at = expiryChanged ? shortenedExpiry(expiry, me.timezone, apiKey.expires_at, Date.now()) : null;
        const local = {
            name: nameError(t, name),
            scopes: scopes.length === 0 ? t('validation.selectOne') : undefined,
            expires_at: at === null || at instanceof Date ? undefined : expiryMessage(t, at),
        };
        setErrors(local);
        if (local.name || local.scopes || local.expires_at) {
            return;
        }
        const patch: ApiKeyUpdate = {};
        if (name !== apiKey.name) {
            patch.name = name;
        }
        if (scopes.length !== apiKey.scopes.length) {
            patch.scopes = scopes;
        }
        if (at instanceof Date) {
            patch.expires_at = utcTime(at);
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
            size='lg'
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('common.save')}
                    </Button>
                </>
            }
        >
            <div className='grid gap-x-6 gap-y-4 sm:grid-cols-2'>
                <TextField
                    label={t('apiKeys.name')}
                    value={name}
                    onChange={e => setName(e.currentTarget.value)}
                    error={errors.name}
                    autoComplete='off'
                />
                <div className='space-y-1'>
                    <DateTimeField
                        legend={t('apiKeys.expires')}
                        value={expiry}
                        onChange={setExpiry}
                        timeZone={me.timezone}
                        error={errors.expires_at}
                        min={utcToZonedTime(now, me.timezone)}
                        max={utcToZonedTime(apiKey.expires_at, me.timezone)}
                    />
                    <p className='text-sm text-muted'>{t('apiKeys.expiresEarlierOnly')}</p>
                </div>
            </div>
            <ScopeChecks
                legend={t('apiKeys.scopesReduce')}
                choices={apiKey.scopes}
                value={scopes}
                onChange={setScopes}
                error={errors.scopes}
            />
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}
