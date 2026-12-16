import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { Navigate, useLocation, useNavigate, useParams } from 'react-router';
import { api, isApiError } from '../../api/client';
import { invalidate } from '../../api/query';
import { requestKey, useFileRequest } from '../../api/requests';
import { useSystemConfig } from '../../api/system';
import type { FileRequest, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { Dialog } from '../../components/Dialog';
import { Checkbox, RadioGroup, TextAreaField, TextField } from '../../components/Field';
import { InlineAlert } from '../../components/InlineAlert';
import { ServerEncryptionField } from '../../components/ServerEncryptionField';
import { useToast } from '../../components/Toast';
import { useNow } from '../../hooks/useNow';
import { formatBytes, formatDetailDateTime, formatNumber } from '../../i18n/format';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeValue } from '../../lib/dateTimeInput';
import { errorMessage, fieldErrors } from '../../lib/errors';
import {
    bytesLimit,
    filesLimit,
    limitInput,
    MAX_ACCESS_PASSWORD,
    MAX_REQUEST_EXPIRY_DAYS,
    MAX_REQUEST_MEMBERS,
    MAX_REQUEST_NOTE,
    MAX_REQUEST_TITLE,
    requestCreateBody,
    requestExpiryPolicy,
    requestExpiryProblem,
    requestUpdateBody,
    textLength,
    validTitle,
    type RequestExpiry,
    type RequestFormValues,
    type RequestLimitInput,
    type RequestPassword,
} from '../../lib/requestForm';
import { serverEncryptionDefault, serverEncryptionValue, type Destination } from '../../lib/uploadSettings';
import { canCreateRequests } from '../../session/access';
import { hasPermission, isAdmin, useMe } from '../../session/session';
import { DestinationField, expiryFromCode, ExpiryField } from '../files/LimitFields';
import { useGroupOptions } from '../files/UploadPanel';
import { MemberList, MemberPicker, type PickedGroup, type PickedUser } from './MemberPicker';
import { RequestLimitField } from './RequestLimitField';

/** The option of the expiry that keeps the site default. */
const DEFAULT = 'default';
/** The option of the expiry that keeps the current value. */
const KEEP = 'keep';

/** The form fields that the API names differently. */
const FIELD_OF: Record<string, string> = {
    expires_at: 'expiry',
    expires_in: 'expiry',
    no_expiry: 'expiry',
    unlimited_files: 'max_files',
    unlimited_file_bytes: 'max_file_bytes',
    member_user_ids: 'members',
    member_group_ids: 'members',
    member_emails: 'members',
};

/** Returns the messages of a validation error by form field, with the limits of the link in words. */
function formErrors(t: TFunction, err: unknown, lang: string): Record<string, string> {
    const out: Record<string, string> = {};
    const plain = fieldErrors(t, err, { password: 'password' });
    for (const [field, message] of Object.entries(plain)) {
        const key = FIELD_OF[field] ?? field;
        if (!(key in out)) {
            out[key] = message;
        }
    }
    if (isApiError(err, 'validation_failed')) {
        for (const e of err.params.errors ?? []) {
            if (e.rule !== 'out_of_range' || e.limit === undefined || e.limit === null || e.limit <= 1) {
                continue;
            }
            if (e.field === 'max_files') {
                out.max_files = t('requests.form.filesAtMost', { limit: formatNumber(e.limit, lang) });
            } else if (e.field === 'max_file_bytes') {
                out.max_file_bytes = t('requests.form.bytesAtMost', { limit: formatBytes(e.limit, lang) });
            } else if (e.field === 'members') {
                out.members = t('requests.members.tooMany', { limit: e.limit });
            }
        }
    }
    return out;
}

/** The values of the form that both the creation and the change hold. */
interface FormState {
    title: string;
    note: string;
    expiry: string;
    custom: DateTimeValue;
    files: RequestLimitInput;
    bytes: RequestLimitInput;
    serverEncryption: boolean;
    passwordMode: RequestPassword['kind'];
    password: string;
}

/**
 * The creation of a file request link (/requests/new) over the list: title,
 * note, expiry, limits, owner, encryption, access password and members.
 */
export function NewRequestDialog() {
    const config = useSystemConfig();
    const me = useMe();
    const { search } = useLocation();
    if (config.data === undefined) {
        return null;
    }
    if (!canCreateRequests(me, config.data)) {
        return <Navigate to={{ pathname: '/requests', search }} replace />;
    }
    return <RequestForm config={config.data} />;
}

/** The change of the settings of a file request link (/requests/:requestId/edit) over its detail. */
export function EditRequestDialog() {
    const { requestId } = useParams();
    const id = Number(requestId);
    const config = useSystemConfig();
    const { data } = useFileRequest(Number.isInteger(id) && id > 0 ? id : null);
    if (config.data === undefined || data === undefined) {
        return null;
    }
    return <RequestForm config={config.data} link={data.data} etag={data.etag} />;
}

function RequestForm({
    config,
    link,
    etag = null,
}: {
    config: SystemConfig;
    /** The link to change, or none for a new one. */
    link?: FileRequest;
    etag?: string | null;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const me = useMe();
    const toast = useToast();
    const navigate = useNavigate();
    const { search } = useLocation();
    const clock = useNow();
    const admin = isAdmin(me);
    const policy = config.encryption.server;
    const site = config.requests;
    const { groups } = useGroupOptions(me);
    // The link and its ETag as the form opened: a change made meanwhile by
    // someone else ends in 412 instead of being overwritten.
    const [base] = useState(() => (link === undefined ? null : { link, etag }));
    const editing = base !== null;
    const [form, setForm] = useState<FormState>(() => ({
        title: base?.link.title ?? '',
        note: base?.link.note ?? '',
        expiry: editing ? KEEP : DEFAULT,
        custom: EMPTY_DATE_TIME,
        files: limitInput(editing ? 'keep' : 'default'),
        bytes: limitInput(editing ? 'keep' : 'default'),
        serverEncryption: base?.link.server_encryption ?? serverEncryptionDefault(policy),
        passwordMode: editing ? 'keep' : 'set',
        password: '',
    }));
    const [destination, setDestination] = useState<Destination>({ kind: 'mine' });
    const [users, setUsers] = useState<PickedUser[]>([]);
    const [memberGroups, setMemberGroups] = useState<PickedGroup[]>([]);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const [touched, setTouched] = useState(false);
    const set = (patch: Partial<FormState>) => setForm(f => ({ ...f, ...patch }));

    const close = () =>
        navigate(base !== null ? { pathname: `/requests/${base.link.id}`, search } : { pathname: '/requests', search });

    const customAt = form.expiry === 'custom' ? readDateTime(form.custom, me.timezone) : null;
    const dateProblem = customAt instanceof Date ? requestExpiryProblem(customAt, clock) : null;
    const expiry = expiryValue(form.expiry, customAt, dateProblem === null);
    const maxFiles = filesLimit(form.files);
    const maxFileBytes = bytesLimit(form.bytes);
    const password: RequestPassword | null =
        form.passwordMode === 'set'
            ? form.password === '' || [...form.password].length > MAX_ACCESS_PASSWORD
                ? null
                : { kind: 'set', value: form.password }
            : { kind: form.passwordMode };
    const memberCount = users.length + memberGroups.length;
    const ownerIsMember =
        !editing &&
        ((destination.kind === 'mine' && users.some(u => u.id === me.id)) ||
            (destination.kind === 'group' && memberGroups.some(g => g.id === destination.groupId)));
    const values: RequestFormValues | null =
        validTitle(form.title) &&
        textLength(form.note) <= MAX_REQUEST_NOTE &&
        expiry !== null &&
        maxFiles !== null &&
        maxFileBytes !== null &&
        password !== null &&
        !ownerIsMember
            ? {
                  title: form.title,
                  note: form.note,
                  expiry,
                  maxFiles,
                  maxFileBytes,
                  serverEncryption:
                      policy === 'unavailable' ? undefined : serverEncryptionValue(policy, form.serverEncryption),
                  password,
              }
            : null;
    const noPassword =
        base !== null
            ? form.passwordMode === 'remove' || (form.passwordMode === 'keep' && !base.link.has_password)
            : form.passwordMode !== 'set';
    const errors = formErrors(t, error, lang);
    const titleError =
        touched && !validTitle(form.title) ? t('requests.form.titleInvalid', { limit: MAX_REQUEST_TITLE }) : null;
    const noteError =
        textLength(form.note) > MAX_REQUEST_NOTE ? t('validation.tooLong', { limit: MAX_REQUEST_NOTE }) : null;
    const generalError = error !== null && Object.keys(errors).length === 0 ? errorMessage(t, error) : null;

    const submit = async () => {
        setTouched(true);
        if (values === null) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            if (base === null) {
                const created = await api<FileRequest>('/file-requests', {
                    method: 'POST',
                    body: requestCreateBody(values, destination, {
                        users: users.map(u => u.id),
                        groups: memberGroups.map(g => g.id),
                    }),
                });
                invalidate('requests');
                invalidate('me');
                toast.success(t('requests.created', { title: created.title }));
                navigate({ pathname: `/requests/${created.id}`, search });
                return;
            }
            const body = requestUpdateBody(values, base.link);
            if (Object.keys(body).length > 0) {
                await api<FileRequest>(`/file-requests/${base.link.id}`, {
                    method: 'PATCH',
                    body,
                    ifMatch: base.etag,
                });
                invalidate('requests');
                invalidate(requestKey(base.link.id));
                toast.success(t('requests.saved'));
            }
            close();
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    const keepExpiryLabel =
        base === null
            ? ''
            : base.link.expires_at === null
              ? t('requests.form.keepNoExpiry')
              : t('requests.form.keepExpiry', { at: formatDetailDateTime(base.link.expires_at, lang, me.timezone) });
    const defaultExpiryLabel = t('requests.form.siteDefault', {
        value:
            site.default_expiry_days === 0
                ? t('limits.noExpiry')
                : t('limits.days', { count: site.default_expiry_days }),
    });
    const limitLabel = (kind: 'files' | 'bytes'): string => {
        if (base === null) {
            return t('requests.form.siteDefault', {
                value:
                    kind === 'files'
                        ? t('requests.files', { count: site.max_files, value: formatNumber(site.max_files, lang) })
                        : formatBytes(site.max_file_bytes, lang),
            });
        }
        const v = kind === 'files' ? base.link.max_files : base.link.max_file_bytes;
        if (v === null) {
            return t('requests.form.keepUnlimited');
        }
        return t('requests.form.keepValue', {
            value:
                kind === 'files'
                    ? t('requests.files', { count: v, value: formatNumber(v, lang) })
                    : formatBytes(v, lang),
        });
    };

    return (
        <Dialog
            open
            wide
            title={editing ? t('requests.form.editTitle') : t('requests.form.newTitle')}
            onClose={close}
            onSubmit={e => {
                e.preventDefault();
                void submit();
            }}
            footer={
                <>
                    <Button onClick={close}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' busy={busy}>
                        {editing ? t('common.save') : t('requests.form.create')}
                    </Button>
                </>
            }
        >
            <TextField
                label={t('requests.form.title')}
                value={form.title}
                required
                autoComplete='off'
                dir='auto'
                onChange={e => set({ title: e.currentTarget.value })}
                onBlur={() => setTouched(true)}
                description={t('requests.form.titleHelp')}
                error={titleError ?? errors.title ?? null}
            />
            <TextAreaField
                label={t('requests.form.note')}
                value={form.note}
                rows={4}
                dir='auto'
                onChange={e => set({ note: e.currentTarget.value })}
                description={t('requests.form.noteHelp', {
                    length: formatNumber(textLength(form.note), lang),
                    limit: formatNumber(MAX_REQUEST_NOTE, lang),
                })}
                error={noteError ?? errors.note ?? null}
            />
            <ExpiryField
                policy={requestExpiryPolicy(site.allow_no_expiry)}
                code={form.expiry}
                onCode={code => set({ expiry: code })}
                custom={form.custom}
                onCustom={custom => set({ custom })}
                timeZone={me.timezone}
                required={false}
                extra={[
                    editing ? { value: KEEP, label: keepExpiryLabel } : { value: DEFAULT, label: defaultExpiryLabel },
                ]}
                error={
                    dateProblem === 'tooSoon'
                        ? t('limits.tooSoon')
                        : dateProblem === 'tooLate'
                          ? t('limits.tooLate', { count: MAX_REQUEST_EXPIRY_DAYS })
                          : (errors.expiry ?? null)
                }
            />
            <RequestLimitField
                kind='files'
                name='max-files'
                legend={t('requests.form.maxFiles')}
                value={form.files}
                onChange={files => set({ files })}
                first={{ mode: editing ? 'keep' : 'default', label: limitLabel('files') }}
                allowUnlimited={admin}
                error={
                    form.files.mode === 'value' && maxFiles === null && form.files.amount !== ''
                        ? t('requests.form.filesInvalid')
                        : (errors.max_files ?? null)
                }
            />
            <RequestLimitField
                kind='bytes'
                name='max-file-bytes'
                legend={t('requests.form.maxFileBytes')}
                value={form.bytes}
                onChange={bytes => set({ bytes })}
                first={{ mode: editing ? 'keep' : 'default', label: limitLabel('bytes') }}
                allowUnlimited={admin}
                error={
                    form.bytes.mode === 'value' && maxFileBytes === null && form.bytes.amount !== ''
                        ? t('requests.form.bytesInvalid')
                        : (errors.max_file_bytes ?? null)
                }
            />
            {!admin && <p className='text-xs text-muted'>{t('requests.form.limitsNote')}</p>}
            {!editing && (
                <DestinationField
                    value={destination}
                    onChange={setDestination}
                    groups={groups}
                    canShared={hasPermission(me, 'shared.manage')}
                />
            )}
            {policy !== 'unavailable' && (
                <fieldset className='space-y-2'>
                    <legend className='mb-1 text-sm font-medium text-ink'>{t('requests.form.encryption')}</legend>
                    <ServerEncryptionField
                        policy={policy}
                        checked={form.serverEncryption}
                        onChange={serverEncryption => set({ serverEncryption })}
                    />
                    {editing && <p className='text-xs text-muted'>{t('requests.form.encryptionLater')}</p>}
                </fieldset>
            )}
            <PasswordFields
                editing={editing}
                required={site.require_password}
                hasPassword={base?.link.has_password ?? false}
                mode={form.passwordMode}
                onMode={passwordMode => set({ passwordMode })}
                value={form.password}
                onValue={password => set({ password })}
                error={
                    touched && form.passwordMode === 'set' && password === null
                        ? form.password === ''
                            ? t('validation.required')
                            : t('validation.tooLong', { limit: MAX_ACCESS_PASSWORD })
                        : (errors.password ?? null)
                }
            />
            {noPassword && <InlineAlert tone='warning'>{t('requests.form.noPasswordWarning')}</InlineAlert>}
            {!editing && (
                <section className='space-y-3' aria-labelledby='request-members'>
                    <h3 id='request-members' className='text-sm font-medium'>
                        {t('requests.members.title')}
                    </h3>
                    <p className='text-xs text-muted'>{t('requests.members.help')}</p>
                    <MemberList
                        users={users}
                        groups={memberGroups}
                        onRemoveUser={u => setUsers(list => list.filter(x => x.id !== u.id))}
                        onRemoveGroup={g => setMemberGroups(list => list.filter(x => x.id !== g.id))}
                    />
                    {memberCount < MAX_REQUEST_MEMBERS ? (
                        <MemberPicker
                            onAddUser={u => setUsers(list => (list.some(x => x.id === u.id) ? list : [...list, u]))}
                            onAddGroup={g =>
                                setMemberGroups(list => (list.some(x => x.id === g.id) ? list : [...list, g]))
                            }
                        />
                    ) : (
                        <p className='text-sm text-muted'>
                            {t('requests.members.tooMany', { limit: MAX_REQUEST_MEMBERS })}
                        </p>
                    )}
                    {ownerIsMember && (
                        <p className='text-xs font-medium text-danger' role='alert'>
                            {t('errors.ownerCannotBeMember')}
                        </p>
                    )}
                    {errors.members !== undefined && (
                        <p className='text-xs font-medium text-danger' role='alert'>
                            {errors.members}
                        </p>
                    )}
                </section>
            )}
            {generalError !== null && (
                <InlineAlert tone='danger' live>
                    {generalError}
                </InlineAlert>
            )}
        </Dialog>
    );
}

/** Returns the expiry of the form from its option, or null when the date entered cannot be used. */
function expiryValue(code: string, customAt: Date | string | null, dateOk: boolean): RequestExpiry | null {
    if (code === DEFAULT || code === KEEP) {
        return { kind: code };
    }
    const choice = expiryFromCode(code);
    if (choice === null) {
        return null;
    }
    if (choice.kind === 'custom') {
        return customAt instanceof Date && dateOk ? { kind: 'at', at: customAt } : null;
    }
    return choice;
}

/**
 * The access password: set one or not for a new link; keep, change or
 * remove it (or keep none and set one) for a link. While the site requires
 * one (required), a new link always gets one and none can be removed.
 */
function PasswordFields({
    editing,
    required,
    hasPassword,
    mode,
    onMode,
    value,
    onValue,
    error,
}: {
    editing: boolean;
    required: boolean;
    hasPassword: boolean;
    mode: RequestPassword['kind'];
    onMode: (m: RequestPassword['kind']) => void;
    value: string;
    onValue: (v: string) => void;
    error: string | null;
}) {
    const { t } = useTranslation();
    const input = (
        <TextField
            label={editing && hasPassword ? t('requests.form.newPassword') : t('requests.form.password')}
            type='password'
            autoComplete='new-password'
            value={value}
            onChange={e => onValue(e.currentTarget.value)}
            description={t('requests.form.passwordHelp')}
            error={error}
        />
    );
    if (!editing) {
        return (
            <div className='space-y-3'>
                <Checkbox
                    label={t('requests.form.passwordOn')}
                    checked={mode === 'set'}
                    disabled={required}
                    description={required ? t('requests.form.passwordRequiredBySite') : undefined}
                    onChange={e => onMode(e.currentTarget.checked ? 'set' : 'keep')}
                />
                {mode === 'set' && input}
            </div>
        );
    }
    return (
        <div className='space-y-3'>
            <RadioGroup<RequestPassword['kind']>
                legend={t('requests.form.password')}
                name='request-password'
                inline
                value={mode}
                onChange={onMode}
                options={[
                    { value: 'keep', label: hasPassword ? t('detail.passwordKeep') : t('detail.passwordNone') },
                    { value: 'set', label: hasPassword ? t('detail.passwordChange') : t('detail.passwordSet') },
                    ...(hasPassword && !required
                        ? [{ value: 'remove' as const, label: t('detail.passwordRemove') }]
                        : []),
                ]}
            />
            {required && <p className='text-xs text-muted'>{t('requests.form.passwordRequiredBySite')}</p>}
            {mode === 'set' && input}
        </div>
    );
}
