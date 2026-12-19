import { useId, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { Navigate, useLocation, useNavigate, useParams } from 'react-router';
import { api, ApiError, isApiError } from '../../api/client';
import { invalidate } from '../../api/query';
import { requestKey, useFileRequest } from '../../api/requests';
import { useSystemConfig } from '../../api/system';
import type { FileRequest, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { CountLimit } from '../../components/CountLimit';
import { Dialog } from '../../components/Dialog';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { EncryptionRow } from '../../components/EncryptionRow';
import { ExpiryLimit } from '../../components/ExpiryLimit';
import { FieldRow } from '../../components/FieldRow';
import { InlineAlert } from '../../components/InlineAlert';
import { OwnerRow } from '../../components/OwnerRow';
import { PasswordLimit } from '../../components/PasswordLimit';
import { INPUT } from '../../components/styles';
import { useToast } from '../../components/Toast';
import { getUnlocked } from '../../e2e/keyState';
import type { ShareResult } from '../../e2e/pendingShares';
import { afterLinkKey, existingRecipients, linkKeyFor, type LinkRecipients } from '../../e2e/requestE2E';
import { e2eCryptoAvailable } from '../../e2e/save';
import { useMyKey } from '../../e2e/userKeys';
import { useNow } from '../../hooks/useNow';
import { formatBytes, formatNumber } from '../../i18n/format';
import { errorMessage, fieldErrors } from '../../lib/errors';
import {
    countInputOf,
    expiryInputAt,
    expiryInputOf,
    readExpiry,
    sameCount,
    sameExpiry,
    wholeNumber,
    type CountInput,
    type ExpiryInput,
} from '../../lib/limitInput';
import { passwordProblem, type PasswordInput } from '../../lib/linkPassword';
import {
    bytesInput,
    MAX_REQUEST_FILES,
    MAX_REQUEST_MEMBERS,
    MAX_REQUEST_NOTE,
    MAX_REQUEST_TITLE,
    readBytes,
    requestCreateBody,
    requestExpiryPolicy,
    requestUpdateBody,
    sameBytes,
    textLength,
    validTitle,
    type BytesInput,
    type RequestFormValues,
} from '../../lib/requestForm';
import { serverEncryptionDefault, serverEncryptionValue, type Destination } from '../../lib/uploadSettings';
import { canCreateRequests } from '../../session/access';
import { hasPermission, isAdmin, useMe } from '../../session/session';
import { useGroupOptions } from '../files/UploadPanel';
import { BytesLimit } from './BytesLimit';
import { MemberList, MemberPicker, type PickedGroup, type PickedUser } from './MemberPicker';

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

/** The form fields that show their own error. */
const SHOWN_FIELDS = ['title', 'note', 'expiry', 'max_files', 'max_file_bytes', 'password', 'members'];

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

/** The limits and the access password of a link as typed. */
interface Limits {
    expiry: ExpiryInput;
    files: CountInput;
    bytes: BytesInput;
    password: PasswordInput;
}

/** Returns the limits of link, or those that the site gives a new link. */
function initialLimits(config: SystemConfig, link: FileRequest | null, timeZone: string): Limits {
    const site = config.requests;
    const policy = requestExpiryPolicy(site.allow_no_expiry);
    if (link === null) {
        return {
            expiry: expiryInputOf(site.default_expiry_days === 0 ? null : site.default_expiry_days, policy),
            files: countInputOf(site.max_files, site.max_files),
            bytes: bytesInput(site.max_file_bytes, site.max_file_bytes),
            password: { on: true, password: '' },
        };
    }
    return {
        expiry: expiryInputAt(link.expires_at, policy, timeZone),
        files: countInputOf(link.max_files, site.max_files),
        bytes: bytesInput(link.max_file_bytes, site.max_file_bytes),
        password: { on: link.has_password, password: '' },
    };
}

/**
 * The creation of a file request link (/requests/new) over the list: the
 * title, the note, the limits with the defaults of the site, the
 * encryption, the owner and the members. Only the title must be typed, and
 * the access password unless it is turned off.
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
    const e2ePolicy = e2eCryptoAvailable() ? config.encryption.e2e : 'unavailable';
    const myKey = useMyKey();
    const unlock = useUnlockPrompt();
    const site = config.requests;
    const { groups } = useGroupOptions(me);
    // The link and its ETag as the form opened: a change made meanwhile by
    // someone else ends in 412 instead of being overwritten.
    const [base] = useState(() => (link === undefined ? null : { link, etag }));
    const editing = base !== null;
    const [title, setTitle] = useState(base?.link.title ?? '');
    const [note, setNote] = useState(base?.link.note ?? '');
    const [start] = useState(() => initialLimits(config, base?.link ?? null, me.timezone));
    const [limits, setLimits] = useState(start);
    const [serverOn, setServerOn] = useState(base?.link.server_encryption ?? serverEncryptionDefault(policy));
    const [e2eChoice, setE2eChoice] = useState(base?.link.e2e ?? false);
    const [destination, setDestination] = useState<Destination>({ kind: 'mine' });
    const [users, setUsers] = useState<PickedUser[]>([]);
    const [memberGroups, setMemberGroups] = useState<PickedGroup[]>([]);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const [touched, setTouched] = useState(false);
    const [submitted, setSubmitted] = useState(false);
    const titleId = useId();
    const noteId = useId();
    const set = (patch: Partial<Limits>) => setLimits(l => ({ ...l, ...patch }));

    const close = () =>
        navigate(base !== null ? { pathname: `/requests/${base.link.id}`, search } : { pathname: '/requests', search });

    // Users other than administrators stay within the limits of the site.
    const maxFiles = admin ? MAX_REQUEST_FILES : site.max_files;
    const maxBytes = admin ? Number.MAX_SAFE_INTEGER : site.max_file_bytes;
    const expiryPolicy = requestExpiryPolicy(site.allow_no_expiry);
    const same = {
        expiry: sameExpiry(limits.expiry, start.expiry),
        files: sameCount(limits.files, start.files),
        bytes: sameBytes(limits.bytes, start.bytes),
    };
    const expiry = same.expiry ? undefined : readExpiry(limits.expiry, expiryPolicy, me.timezone, clock);
    const files = same.files ? undefined : limits.files.on ? wholeNumber(limits.files.count, 1, maxFiles) : null;
    const bytes = same.bytes ? undefined : limits.bytes.on ? readBytes(limits.bytes, maxBytes) : null;
    const password = limits.password;
    const hadPassword = base?.link.has_password ?? false;
    const memberCount = users.length + memberGroups.length;
    const ownerIsMember =
        !editing &&
        ((destination.kind === 'mine' && users.some(u => u.id === me.id)) ||
            (destination.kind === 'group' && memberGroups.some(g => g.id === destination.groupId)));
    const values: RequestFormValues | null =
        validTitle(title) &&
        textLength(note) <= MAX_REQUEST_NOTE &&
        typeof expiry !== 'string' &&
        (files !== null || !limits.files.on) &&
        (bytes !== null || !limits.bytes.on) &&
        passwordProblem(password, hadPassword) === null &&
        !ownerIsMember
            ? {
                  title,
                  note,
                  expiry,
                  maxFiles: files,
                  maxFileBytes: bytes,
                  serverEncryption: policy === 'unavailable' ? undefined : serverEncryptionValue(policy, serverOn),
                  password: !password.on
                      ? hadPassword
                          ? null
                          : undefined
                      : password.password === ''
                        ? undefined
                        : password.password,
              }
            : null;
    const errors = formErrors(t, error, lang);
    const titleError =
        touched && !validTitle(title) ? t('requests.form.titleInvalid', { limit: MAX_REQUEST_TITLE }) : null;
    const noteError = textLength(note) > MAX_REQUEST_NOTE ? t('validation.tooLong', { limit: MAX_REQUEST_NOTE }) : null;
    const generalError = error !== null && !SHOWN_FIELDS.some(f => f in errors) ? errorMessage(t, error) : null;

    // The link uses E2E: chosen, or required by the site; a link that has it keeps it while the site cannot offer it.
    const e2eOn = e2ePolicy === 'unavailable' ? (base?.link.e2e ?? false) : e2ePolicy === 'required' || e2eChoice;

    // The key of a link that becomes end to end, made with the unlocked E2E key; null when the user stops.
    const linkKey = async (recipients: () => Promise<LinkRecipients>) => {
        if (myKey.data === null || myKey.data === undefined) {
            throw new ApiError(409, 'state_conflict', { reason: 'e2e_key_required' });
        }
        const u = getUnlocked() ?? (await unlock.ask(t('requests.form.e2eUnlock')));
        return u === null ? null : linkKeyFor(await recipients(), u);
    };

    const reportShares = (r: ShareResult | null) => {
        if (r !== null && (r.groupKeys > 0 || r.shares > 0)) {
            toast.success(t('e2e.shared', { keys: r.groupKeys, shares: r.shares }));
        }
    };

    const submit = async () => {
        setTouched(true);
        setSubmitted(true);
        if (values === null) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            if (base === null) {
                const body = requestCreateBody(values, destination, {
                    users: users.map(u => u.id),
                    groups: memberGroups.map(g => g.id),
                });
                const key = e2eOn
                    ? await linkKey(async () => ({
                          userId: me.id,
                          selfRecipient: admin || destination.kind !== 'group' || users.some(u => u.id === me.id),
                          groupIds: [
                              ...(destination.kind === 'group' ? [destination.groupId] : []),
                              ...memberGroups.map(g => g.id),
                          ],
                          myGroupIds: me.groups.map(g => g.id),
                          ownerGroupId: destination.kind === 'group' ? destination.groupId : null,
                      }))
                    : undefined;
                if (key === null) {
                    return;
                }
                const created = await api<FileRequest>('/file-requests', {
                    method: 'POST',
                    body: key === undefined ? body : { ...body, e2e: true, e2e_key: key.input },
                });
                invalidate('requests');
                invalidate('me');
                toast.success(t('requests.created', { title: created.title }));
                if (key !== undefined) {
                    reportShares(await afterLinkKey(created, key.pair).catch(() => null));
                }
                navigate({ pathname: `/requests/${created.id}`, search });
                return;
            }
            const body = requestUpdateBody(values, base.link);
            let newKey: Awaited<ReturnType<typeof linkKeyFor>> | undefined;
            if (e2eOn !== base.link.e2e) {
                body.e2e = e2eOn;
                if (e2eOn) {
                    const link = base.link;
                    const key = await linkKey(() =>
                        existingRecipients(link, { id: me.id, groupIds: me.groups.map(g => g.id), admin })
                    );
                    if (key === null) {
                        return;
                    }
                    body.e2e_key = key.input;
                    newKey = key;
                }
            }
            if (Object.keys(body).length > 0) {
                const saved = await api<FileRequest>(`/file-requests/${base.link.id}`, {
                    method: 'PATCH',
                    body,
                    ifMatch: base.etag,
                });
                if (newKey !== undefined) {
                    reportShares(await afterLinkKey(saved, newKey.pair).catch(() => null));
                }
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

    return (
        <>
            <Dialog
                open
                size='xl'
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
                <FieldRow label={t('requests.form.title')} htmlFor={titleId}>
                    <input
                        id={titleId}
                        className={INPUT}
                        data-autofocus
                        value={title}
                        required
                        autoComplete='off'
                        dir='auto'
                        aria-invalid={(titleError ?? errors.title ?? null) !== null || undefined}
                        aria-describedby={`${titleId}-help`}
                        onChange={e => setTitle(e.currentTarget.value)}
                        onBlur={() => setTouched(title !== '')}
                    />
                    <Help id={`${titleId}-help`} error={titleError ?? errors.title}>
                        {t('requests.form.titleHelp')}
                    </Help>
                </FieldRow>
                <FieldRow label={t('requests.form.note')} htmlFor={noteId} optional>
                    <textarea
                        id={noteId}
                        className={INPUT}
                        value={note}
                        rows={2}
                        dir='auto'
                        aria-invalid={(noteError ?? errors.note ?? null) !== null || undefined}
                        aria-describedby={`${noteId}-help`}
                        onChange={e => setNote(e.currentTarget.value)}
                    />
                    <Help id={`${noteId}-help`} error={noteError ?? errors.note}>
                        {t('requests.form.noteHelp', {
                            length: formatNumber(textLength(note), lang),
                            limit: formatNumber(MAX_REQUEST_NOTE, lang),
                        })}
                    </Help>
                </FieldRow>
                <FieldRow label={t('limits.label')}>
                    <div className='flex flex-wrap items-start gap-x-6 gap-y-2'>
                        <ExpiryLimit
                            value={limits.expiry}
                            onChange={expiry => set({ expiry })}
                            policy={expiryPolicy}
                            timeZone={me.timezone}
                            required={!site.allow_no_expiry && start.expiry.on}
                            submitted={submitted}
                            unchanged={same.expiry}
                            serverError={errors.expiry}
                        />
                        <CountLimit
                            label={t('requests.form.maxFiles')}
                            value={limits.files}
                            onChange={files => set({ files })}
                            max={maxFiles}
                            unit={t('requests.form.filesUnit')}
                            required={!admin && start.files.on}
                            submitted={submitted}
                            unchanged={same.files}
                            serverError={errors.max_files}
                        />
                        <BytesLimit
                            label={t('requests.form.maxFileBytes')}
                            value={limits.bytes}
                            onChange={bytes => set({ bytes })}
                            max={maxBytes}
                            tooLarge={t('requests.form.bytesAtMost', { limit: formatBytes(maxBytes, lang) })}
                            required={!admin && start.bytes.on}
                            submitted={submitted}
                            unchanged={same.bytes}
                            serverError={errors.max_file_bytes ?? null}
                        />
                        <PasswordLimit
                            label={t('requests.form.password')}
                            value={password}
                            onChange={password => set({ password })}
                            required={site.require_password && start.password.on}
                            submitted={submitted}
                            kept={hadPassword}
                            serverError={errors.password ?? null}
                        />
                    </div>
                    <p className='mt-1 text-sm text-muted'>
                        {site.require_password && `${t('requests.form.passwordRequiredBySite')} `}
                        {password.on ? (
                            t('requests.form.passwordHelp')
                        ) : (
                            <span className='text-warning'>{t('requests.form.noPasswordWarning')}</span>
                        )}{' '}
                        {!admin && t('requests.form.limitsNote')}
                    </p>
                </FieldRow>
                <EncryptionRow
                    server={policy}
                    serverOn={serverOn}
                    onServer={setServerOn}
                    e2e={e2ePolicy}
                    e2eOn={e2eOn}
                    onE2e={setE2eChoice}
                    note={null}
                    extra={[e2eOn && t('requests.form.e2eNote'), editing && t('requests.form.encryptionLater')]
                        .filter(Boolean)
                        .join(' ')}
                />
                {!editing && (
                    <>
                        <OwnerRow
                            value={destination}
                            onChange={setDestination}
                            groups={groups}
                            canShared={hasPermission(me, 'shared.manage')}
                        />
                        <FieldRow label={t('requests.members.title')} optional>
                            <div className='space-y-3'>
                                {memberCount > 0 && (
                                    <MemberList
                                        users={users}
                                        groups={memberGroups}
                                        onRemoveUser={u => setUsers(list => list.filter(x => x.id !== u.id))}
                                        onRemoveGroup={g => setMemberGroups(list => list.filter(x => x.id !== g.id))}
                                    />
                                )}
                                {memberCount < MAX_REQUEST_MEMBERS ? (
                                    <MemberPicker
                                        onAddUser={u =>
                                            setUsers(list => (list.some(x => x.id === u.id) ? list : [...list, u]))
                                        }
                                        onAddGroup={g =>
                                            setMemberGroups(list =>
                                                list.some(x => x.id === g.id) ? list : [...list, g]
                                            )
                                        }
                                    />
                                ) : (
                                    <p className='text-sm text-muted'>
                                        {t('requests.members.tooMany', { limit: MAX_REQUEST_MEMBERS })}
                                    </p>
                                )}
                                <p className='text-sm text-muted'>{t('requests.members.help')}</p>
                                {(ownerIsMember || errors.members !== undefined) && (
                                    <p className='text-sm font-medium text-danger' role='alert'>
                                        {ownerIsMember ? t('errors.ownerCannotBeMember') : errors.members}
                                    </p>
                                )}
                            </div>
                        </FieldRow>
                    </>
                )}
                {generalError !== null && (
                    <InlineAlert tone='danger' live>
                        {generalError}
                    </InlineAlert>
                )}
            </Dialog>
            {unlock.dialog}
        </>
    );
}

/** What a value means, or why it cannot be used, below its input. */
function Help({ id, error, children }: { id: string; error: string | null | undefined; children: ReactNode }) {
    return (
        <p id={id} className={`mt-1 text-sm ${error ? 'font-medium text-danger' : 'text-muted'}`}>
            {error ?? children}
        </p>
    );
}
