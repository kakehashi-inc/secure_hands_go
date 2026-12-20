import { useState, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../../api/client';
import { invalidate, useQuery } from '../../../api/query';
import type {
    StorageBackend,
    StorageBackends,
    StorageOptions,
    StorageTarget,
    StorageTestResult,
    StorageUpdate,
} from '../../../api/types';
import { Badge } from '../../../components/Badge';
import { Button } from '../../../components/Button';
import { ConfirmDialog } from '../../../components/ConfirmDialog';
import { DataList } from '../../../components/DataList';
import { Dialog } from '../../../components/Dialog';
import { Disclosure } from '../../../components/Disclosure';
import { Checkbox, SelectField, TextField } from '../../../components/Field';
import { Icon } from '../../../components/Icon';
import { InlineAlert } from '../../../components/InlineAlert';
import { LoadError, Skeleton } from '../../../components/Loading';
import { Section } from '../../../components/PageHeader';
import { useToast } from '../../../components/Toast';
import { formatBytes, formatNumber } from '../../../i18n/format';
import { errorMessage, fieldErrors } from '../../../lib/errors';

/** The steps of a connection check. */
type Steps = StorageTestResult['steps'];

/** The steps of a failed check in a storage_unavailable answer, or null. */
function failedSteps(err: unknown): Steps | null {
    if (!isApiError(err, 'storage_unavailable')) {
        return null;
    }
    const steps = (err.params as { steps?: unknown }).steps;
    return Array.isArray(steps) ? (steps as Steps) : null;
}

/** The result of a connection check, step by step. */
function StepList({ steps, ok }: { steps: Steps; ok: boolean }) {
    const { t } = useTranslation();
    return (
        <InlineAlert tone={ok ? 'success' : 'danger'} live>
            <p className='font-medium'>{ok ? t('adminStorage.checkOk') : t('adminStorage.checkFailed')}</p>
            {steps.length > 0 && (
                <ul className='mt-2 space-y-1 text-sm'>
                    {steps.map(s => (
                        <li key={s.step} className='flex items-start gap-1.5'>
                            <Icon
                                name={s.ok ? 'check' : 'close'}
                                className={`text-base ${s.ok ? 'text-success' : 'text-danger'}`}
                            />
                            <span className='min-w-0 wrap-anywhere'>
                                <span className='font-mono'>{s.step}</span>
                                {s.message ? `: ${s.message}` : ''}
                            </span>
                        </li>
                    ))}
                </ul>
            )}
        </InlineAlert>
    );
}

/** What the S3 form holds. */
interface S3Input {
    name: string;
    endpoint: string;
    allowHttp: boolean;
    region: string;
    bucket: string;
    prefix: string;
    pathStyle: 'auto' | 'on' | 'off';
    accessKeyId: string;
    secret: string;
    caFile: string;
    delivery: 'proxy' | 'redirect';
    checksum: 'when_required' | 'when_supported';
}

const EMPTY_S3: S3Input = {
    name: '',
    endpoint: '',
    allowHttp: false,
    region: '',
    bucket: '',
    prefix: '',
    pathStyle: 'auto',
    accessKeyId: '',
    secret: '',
    caFile: '',
    delivery: 'proxy',
    checksum: 'when_required',
};

/** The options of the S3 form (path_style only when chosen). */
function optionsOf(v: S3Input): StorageOptions {
    const options: StorageOptions = {
        region: v.region,
        access_key_id: v.accessKeyId,
        ca_file: v.caFile,
        delivery: v.delivery,
        checksum: v.checksum,
    };
    if (v.pathStyle !== 'auto') {
        options.path_style = v.pathStyle === 'on';
    }
    return options;
}

/** The body of PUT /system/storage and POST /system/storage/test for a new S3 storage. */
function s3Target(v: S3Input): StorageTarget {
    const target: StorageTarget = {
        kind: 's3',
        location: { endpoint: v.endpoint, allow_http: v.allowHttp, bucket: v.bucket, prefix: v.prefix },
        options: optionsOf(v),
    };
    if (v.name.trim() !== '') {
        target.name = v.name;
    }
    if (v.secret !== '') {
        target.secret = v.secret;
    }
    return target;
}

/** A titled part of the S3 form with its inputs in two columns. */
function Part({ title, children }: { title: string; children: ReactNode }) {
    return (
        <fieldset>
            <legend className='mb-2 text-lg font-semibold tracking-tight'>{title}</legend>
            <div className='grid items-start gap-x-6 gap-y-4 sm:grid-cols-2'>{children}</div>
        </fieldset>
    );
}

/** The inputs of an S3 storage: its place, the credentials, and the rarely changed options folded. */
function S3Fields({
    value,
    onChange,
    errors,
    location,
    secretSet,
}: {
    value: S3Input;
    onChange: (v: S3Input) => void;
    errors: Record<string, string>;
    /** Shows the inputs of the place (name, endpoint, bucket, prefix), which only a new storage sets. */
    location: boolean;
    secretSet?: boolean;
}) {
    const { t } = useTranslation();
    const set = (patch: Partial<S3Input>) => onChange({ ...value, ...patch });
    const text = { autoComplete: 'off', spellCheck: false, autoCapitalize: 'none' } as const;
    const region = (
        <TextField
            label={t('adminStorage.region')}
            {...text}
            value={value.region}
            onChange={e => set({ region: e.currentTarget.value })}
            error={errors['options.region']}
        />
    );
    return (
        <div className='space-y-6'>
            <Part title={t('adminStorage.connection')}>
                {location ? (
                    <>
                        <TextField
                            label={t('adminStorage.endpoint')}
                            description={t('adminStorage.endpointHelp')}
                            {...text}
                            inputMode='url'
                            value={value.endpoint}
                            onChange={e => set({ endpoint: e.currentTarget.value })}
                            error={errors['location.endpoint']}
                        />
                        {region}
                        <TextField
                            label={t('adminStorage.bucket')}
                            {...text}
                            value={value.bucket}
                            onChange={e => set({ bucket: e.currentTarget.value })}
                            error={errors['location.bucket']}
                        />
                        <TextField
                            label={t('adminStorage.prefix')}
                            description={t('adminStorage.prefixHelp')}
                            {...text}
                            value={value.prefix}
                            onChange={e => set({ prefix: e.currentTarget.value })}
                            error={errors['location.prefix']}
                        />
                        <TextField
                            label={t('adminStorage.name')}
                            description={t('adminStorage.nameHelp')}
                            {...text}
                            value={value.name}
                            onChange={e => set({ name: e.currentTarget.value })}
                            error={errors.name}
                        />
                    </>
                ) : (
                    region
                )}
            </Part>
            <Part title={t('adminStorage.credentials')}>
                <TextField
                    label={t('adminStorage.accessKeyId')}
                    description={t('adminStorage.credentialsHelp')}
                    {...text}
                    value={value.accessKeyId}
                    onChange={e => set({ accessKeyId: e.currentTarget.value })}
                    error={errors['options.access_key_id']}
                />
                <TextField
                    label={t('adminStorage.secret')}
                    description={secretSet ? t('adminStorage.secretKeep') : undefined}
                    type='password'
                    autoComplete='new-password'
                    value={value.secret}
                    onChange={e => set({ secret: e.currentTarget.value })}
                    error={errors.secret}
                />
            </Part>
            <Disclosure
                key={errors['options.ca_file'] !== undefined ? 'error' : 'plain'}
                defaultOpen={errors['options.ca_file'] !== undefined}
                title={t('common.advanced')}
                note={[
                    t('adminStorage.pathStyle'),
                    t('adminStorage.delivery'),
                    t('adminStorage.checksum'),
                    t('adminStorage.caFile'),
                ].join(', ')}
            >
                <div className='grid items-start gap-x-6 gap-y-4 sm:grid-cols-2'>
                    {location && (
                        <div className='sm:col-span-2'>
                            <Checkbox
                                label={t('adminStorage.allowHttp')}
                                description={t('adminStorage.allowHttpHelp')}
                                checked={value.allowHttp}
                                onChange={e => set({ allowHttp: e.currentTarget.checked })}
                            />
                        </div>
                    )}
                    <SelectField
                        label={t('adminStorage.pathStyle')}
                        value={value.pathStyle}
                        onChange={e => set({ pathStyle: e.currentTarget.value as S3Input['pathStyle'] })}
                    >
                        <option value='auto'>{t('adminStorage.pathStyleAuto')}</option>
                        <option value='on'>{t('adminStorage.pathStyleOn')}</option>
                        <option value='off'>{t('adminStorage.pathStyleOff')}</option>
                    </SelectField>
                    <SelectField
                        label={t('adminStorage.delivery')}
                        description={t('adminStorage.deliveryHelp')}
                        value={value.delivery}
                        onChange={e => set({ delivery: e.currentTarget.value as S3Input['delivery'] })}
                    >
                        <option value='proxy'>{t('adminStorage.deliveryProxy')}</option>
                        <option value='redirect'>{t('adminStorage.deliveryRedirect')}</option>
                    </SelectField>
                    <SelectField
                        label={t('adminStorage.checksum')}
                        description={t('adminStorage.checksumHelp')}
                        value={value.checksum}
                        onChange={e => set({ checksum: e.currentTarget.value as S3Input['checksum'] })}
                    >
                        <option value='when_required'>when_required</option>
                        <option value='when_supported'>when_supported</option>
                    </SelectField>
                    <TextField
                        label={t('adminStorage.caFile')}
                        description={t('adminStorage.caFileHelp')}
                        {...text}
                        value={value.caFile}
                        onChange={e => set({ caFile: e.currentTarget.value })}
                        error={errors['options.ca_file']}
                    />
                </div>
            </Disclosure>
        </div>
    );
}

/**
 * The dialog that adds an S3 storage and makes it the target of new
 * uploads (PUT /system/storage) after its connection check, with a check
 * that saves nothing (POST /system/storage/test).
 */
function AddS3Dialog({ open, onClose }: { open: boolean; onClose: () => void }) {
    const { t } = useTranslation();
    const toast = useToast();
    const [value, setValue] = useState<S3Input>(EMPTY_S3);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [error, setError] = useState<string | null>(null);
    const [check, setCheck] = useState<StorageTestResult | null>(null);
    const [busy, setBusy] = useState<'test' | 'save' | null>(null);
    const close = () => {
        setValue(EMPTY_S3);
        setErrors({});
        setError(null);
        setCheck(null);
        onClose();
    };
    const run = async (mode: 'test' | 'save') => {
        setErrors({});
        setError(null);
        setCheck(null);
        const missing: Record<string, string> = {};
        if (value.region.trim() === '') {
            missing['options.region'] = t('validation.required');
        }
        if (value.bucket.trim() === '') {
            missing['location.bucket'] = t('validation.required');
        }
        if (Object.keys(missing).length > 0) {
            setErrors(missing);
            return;
        }
        setBusy(mode);
        try {
            if (mode === 'test') {
                setCheck(
                    await api<StorageTestResult>('/system/storage/test', { method: 'POST', body: s3Target(value) })
                );
            } else {
                await api<StorageBackend>('/system/storage', { method: 'PUT', body: s3Target(value) });
                invalidate('system/storage');
                toast.success(t('adminStorage.added'));
                close();
            }
        } catch (err) {
            const steps = failedSteps(err);
            const fields = fieldErrors(t, err);
            if (steps !== null) {
                setCheck({ ok: false, steps });
            } else if (Object.keys(fields).length > 0) {
                setErrors(fields);
            } else {
                setError(errorMessage(t, err));
            }
        } finally {
            setBusy(null);
        }
    };
    return (
        <Dialog
            open={open}
            size='lg'
            title={t('adminStorage.addTitle')}
            onClose={close}
            onSubmit={(e: FormEvent) => {
                e.preventDefault();
                void run('save');
            }}
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button busy={busy === 'test'} disabled={busy !== null} onClick={() => void run('test')}>
                        {t('adminStorage.check')}
                    </Button>
                    <Button type='submit' variant='primary' busy={busy === 'save'} disabled={busy !== null}>
                        {t('adminStorage.addSubmit')}
                    </Button>
                </>
            }
        >
            <p className='text-sm text-muted'>{t('adminStorage.addHelp')}</p>
            <S3Fields value={value} onChange={setValue} errors={errors} location />
            {check !== null && <StepList steps={check.steps} ok={check.ok} />}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}

/** The form value of the options of an existing S3 storage. */
function inputOfBackend(b: StorageBackend): S3Input {
    const o = b.options;
    return {
        ...EMPTY_S3,
        region: o.region ?? '',
        pathStyle: o.path_style === undefined ? 'auto' : o.path_style ? 'on' : 'off',
        accessKeyId: o.access_key_id ?? '',
        caFile: o.ca_file ?? '',
        delivery: o.delivery ?? 'proxy',
        checksum: o.checksum ?? 'when_required',
    };
}

/**
 * The dialog that changes the options and the secret access key of an S3
 * storage (PATCH /system/storage/{id}) after its connection check; an empty
 * secret keeps the saved one, and "Remove the access key" returns to the
 * standard credentials.
 */
function EditS3Dialog({ backend, onClose }: { backend: StorageBackend | null; onClose: () => void }) {
    const { t } = useTranslation();
    const toast = useToast();
    const [value, setValue] = useState<S3Input | null>(null);
    const [clearSecret, setClearSecret] = useState(false);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [error, setError] = useState<string | null>(null);
    const [check, setCheck] = useState<StorageTestResult | null>(null);
    const [busy, setBusy] = useState(false);
    const [shownId, setShownId] = useState<number | null>(null);
    if ((backend?.id ?? null) !== shownId) {
        setShownId(backend?.id ?? null);
        setValue(backend === null ? null : inputOfBackend(backend));
        setClearSecret(false);
        setErrors({});
        setError(null);
        setCheck(null);
    }
    const save = async (e: FormEvent) => {
        e.preventDefault();
        if (backend === null || value === null) {
            return;
        }
        setErrors({});
        setError(null);
        setCheck(null);
        const body: StorageUpdate = { options: optionsOf(value) };
        if (clearSecret) {
            body.secret = null;
        } else if (value.secret !== '') {
            body.secret = value.secret;
        }
        setBusy(true);
        try {
            await api<StorageBackend>(`/system/storage/${backend.id}`, { method: 'PATCH', body });
            invalidate('system/storage');
            toast.success(t('common.saved'));
            onClose();
        } catch (err) {
            const steps = failedSteps(err);
            const fields = fieldErrors(t, err);
            if (steps !== null) {
                setCheck({ ok: false, steps });
            } else if (Object.keys(fields).length > 0) {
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
            open={backend !== null && value !== null}
            size='lg'
            title={t('adminStorage.editTitle', { name: backend?.name ?? '' })}
            onClose={onClose}
            onSubmit={e => void save(e)}
            footer={
                <>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type='submit' variant='primary' busy={busy}>
                        {t('common.save')}
                    </Button>
                </>
            }
        >
            <p className='text-sm text-muted'>{t('adminStorage.editHelp')}</p>
            {value !== null && (
                <S3Fields
                    value={value}
                    onChange={setValue}
                    errors={errors}
                    location={false}
                    secretSet={backend?.secret_set}
                />
            )}
            {backend?.secret_set && (
                <Checkbox
                    label={t('adminStorage.clearSecret')}
                    checked={clearSecret}
                    onChange={e => setClearSecret(e.currentTarget.checked)}
                />
            )}
            {check !== null && <StepList steps={check.steps} ok={check.ok} />}
            {error !== null && (
                <InlineAlert tone='danger' live>
                    {error}
                </InlineAlert>
            )}
        </Dialog>
    );
}

/** The place of a storage: its endpoint, bucket and prefix, or "Data directory" for the local one. */
function Location({ backend }: { backend: StorageBackend }) {
    const { t } = useTranslation();
    if (backend.kind === 'local') {
        return <>{t('adminStorage.localPlace')}</>;
    }
    const l = backend.location;
    return (
        <span className='font-mono text-sm break-all'>
            {l.endpoint || t('adminStorage.awsDefault')} / {l.bucket}
            {l.prefix ? ` / ${l.prefix}` : ''}
        </span>
    );
}

/**
 * The storage section of the settings, which uses the storage API instead
 * of the setting definitions: the storages with their files, the switch of
 * the target of new uploads, the change of the options of an S3 storage and
 * the addition of an S3 storage. Moving and encrypting stored files and
 * deleting a storage are operations of the server's host.
 */
export function StorageSection() {
    const { t, i18n } = useTranslation();
    const toast = useToast();
    const { data, error, refetch } = useQuery<StorageBackends>('system/storage', () =>
        api<StorageBackends>('/system/storage')
    );
    const [adding, setAdding] = useState(false);
    const [editing, setEditing] = useState<StorageBackend | null>(null);
    const [switching, setSwitching] = useState<StorageBackend | null>(null);
    const [switchSteps, setSwitchSteps] = useState<Steps | null>(null);
    return (
        <Section
            title={t('adminSettings.sections.storage')}
            description={t('adminSettings.descriptions.storage')}
            actions={
                <Button size='sm' icon='add' onClick={() => setAdding(true)}>
                    {t('adminStorage.add')}
                </Button>
            }
        >
            {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
            {data === undefined && error === undefined && <Skeleton />}
            {data !== undefined && (
                <DataList
                    inset
                    caption={t('adminSettings.sections.storage')}
                    rows={data.items}
                    rowKey={b => b.id}
                    columns={[
                        {
                            key: 'name',
                            header: t('adminStorage.name'),
                            cell: b => (
                                <span className='flex flex-wrap items-center gap-2'>
                                    <span className='wrap-anywhere'>{b.name}</span>
                                    {b.is_upload_target && <Badge tone='accent'>{t('adminStorage.target')}</Badge>}
                                </span>
                            ),
                        },
                        {
                            key: 'kind',
                            header: t('adminStorage.kind'),
                            cell: b => (b.kind === 'local' ? t('adminStorage.local') : 'S3'),
                        },
                        { key: 'place', header: t('adminStorage.place'), cell: b => <Location backend={b} /> },
                        {
                            key: 'blobs',
                            header: t('adminStorage.blobs'),
                            cell: b => formatNumber(b.blob_count, i18n.language),
                        },
                        {
                            key: 'bytes',
                            header: t('adminStorage.stored'),
                            cell: b => formatBytes(b.stored_bytes, i18n.language),
                        },
                    ]}
                    actions={b => (
                        <>
                            {!b.is_upload_target && (
                                <Button size='sm' onClick={() => setSwitching(b)}>
                                    {t('adminStorage.makeTarget')}
                                </Button>
                            )}
                            {b.kind === 's3' && (
                                <Button size='sm' onClick={() => setEditing(b)}>
                                    {t('common.edit')}
                                </Button>
                            )}
                        </>
                    )}
                    actionsHeader={<span className='sr-only'>{t('common.actions')}</span>}
                />
            )}
            <p className='text-sm text-muted'>{t('adminStorage.hostOnly')}</p>
            {switchSteps !== null && <StepList steps={switchSteps} ok={false} />}
            <AddS3Dialog open={adding} onClose={() => setAdding(false)} />
            <EditS3Dialog backend={editing} onClose={() => setEditing(null)} />
            <ConfirmDialog
                open={switching !== null}
                title={t('adminStorage.makeTargetTitle', { name: switching?.name ?? '' })}
                confirmLabel={t('adminStorage.makeTarget')}
                onClose={() => setSwitching(null)}
                onConfirm={async () => {
                    if (switching === null) {
                        return;
                    }
                    setSwitchSteps(null);
                    try {
                        await api<StorageBackend>('/system/storage', {
                            method: 'PUT',
                            body: { backend_id: switching.id },
                        });
                    } catch (err) {
                        const steps = failedSteps(err);
                        if (steps === null) {
                            throw err;
                        }
                        setSwitchSteps(steps);
                        return;
                    }
                    invalidate('system/storage');
                    toast.success(t('adminStorage.switched', { name: switching.name }));
                }}
            >
                {t('adminStorage.makeTargetConfirm')}
            </ConfirmDialog>
        </Section>
    );
}
