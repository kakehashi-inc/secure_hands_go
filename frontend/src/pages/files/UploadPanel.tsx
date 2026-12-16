import { useEffect, useId, useRef, useState, type DragEvent } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { GroupPage, Me, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { E2EField } from '../../components/E2EField';
import { TextField } from '../../components/Field';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { QuotaSummary } from '../../components/QuotaSummary';
import { ServerEncryptionField } from '../../components/ServerEncryptionField';
import { FOCUS_RING } from '../../components/styles';
import { useNow } from '../../hooks/useNow';
import { formatBytes, formatDuration, formatFileStamp, formatNumber } from '../../i18n/format';
import { EMPTY_DATE_TIME, readDateTime, type DateTimeValue } from '../../lib/dateTimeInput';
import {
    DAY_SECONDS,
    destinationFields,
    downloadPresets,
    expiryDateProblem,
    initialSettings,
    limitFields,
    maxExpirySeconds,
    serverEncryptionFields,
    validDownloadCount,
    type Adjustment,
    type Destination,
    type UploadPolicy,
} from '../../lib/uploadSettings';
import { resolveUploadTarget, type UploadTarget } from '../../e2e/uploadTarget';
import { prepareE2EUpload } from '../../e2e/upload';
import { e2eCryptoAvailable } from '../../e2e/save';
import { useMyKey } from '../../e2e/userKeys';
import { errorMessage } from '../../lib/errors';
import { hasPermission, isAdmin, useMe } from '../../session/session';
import { collectDropped } from '../../uploads/drop';
import { isBrowserImageName, PasteNamer, pastedImageExtension } from '../../uploads/names';
import type { BatchFields } from '../../uploads/queue';
import { setQueuePanelOpen, uploadQueue } from '../../uploads/uploadQueue';
import {
    DestinationField,
    DownloadsField,
    downloadsCode,
    downloadsFromCode,
    expiryCode,
    expiryFromCode,
    ExpiryField,
    type GroupOption,
} from './LimitFields';

/** Above this many files of one drop or selection the panel asks first. */
const CONFIRM_FILES = 100;
/** Passwords of files are at most this long. */
const MAX_PASSWORD = 1_024;

/** The upload limits of the site. */
function policyOf(config: SystemConfig): UploadPolicy {
    return config.limits;
}

/**
 * Returns the groups that the user may choose as the owner of new files
 * (admins: every group of the site, once it has been read).
 */
export function useGroupOptions(me: Me): { groups: GroupOption[]; loaded: boolean } {
    const admin = isAdmin(me);
    const { data } = useQuery<GroupPage>(admin ? 'groups?limit=200' : null, () =>
        api<GroupPage>('/groups', { query: { limit: 200 } })
    );
    if (!admin) {
        return { groups: me.groups.map(g => ({ id: g.id, name: g.name })), loaded: true };
    }
    if (data === undefined) {
        return { groups: me.groups.map(g => ({ id: g.id, name: g.name })), loaded: false };
    }
    return {
        groups: data.items.filter(g => g.deleted_at === null).map(g => ({ id: g.id, name: g.name })),
        loaded: true,
    };
}

/** Reports whether the focus is in a field that takes pasted text. */
function focusInField(): boolean {
    const el = document.activeElement;
    if (!(el instanceof HTMLElement)) {
        return false;
    }
    return el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName);
}

/** The text of an adjusted last value. */
function adjustmentText(t: TFunction, a: Adjustment, lang: string): string {
    const duration = (s: number) =>
        s % DAY_SECONDS === 0 ? t('limits.days', { count: s / DAY_SECONDS }) : (formatDuration(s, lang) ?? '');
    switch (a.kind) {
        case 'expiryCapped':
            return t('upload.adjusted.expiry', { from: duration(a.fromSeconds), to: duration(a.toSeconds) });
        case 'downloadsCapped':
            return t('upload.adjusted.downloads', {
                from: formatNumber(a.from, lang),
                to: formatNumber(a.to, lang),
            });
        default:
            return t(`upload.adjusted.${a.kind}`);
    }
}

/** The files waiting for the confirmation of a large drop or selection. */
interface PendingBatch {
    files: File[];
    fields: BatchFields;
}

/**
 * The upload settings (expiry, download limit, password, owner, server-side
 * encryption) and the drop zone with the file selection; pasting a file or
 * text anywhere on the page outside a field uploads it too. Every drop,
 * selection or paste is one batch with the settings of that moment.
 */
export function UploadPanel({ large, onActivity }: { large: boolean; onActivity: () => void }) {
    const config = useSystemConfig();
    if (config.data === undefined) {
        return <Skeleton lines={2} />;
    }
    return <UploadForm config={config.data} large={large} onActivity={onActivity} />;
}

function UploadForm({
    config,
    large,
    onActivity,
}: {
    config: SystemConfig;
    large: boolean;
    /** Shows the panel, which a paste may use while it is hidden. */
    onActivity: () => void;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const lang = i18n.language;
    const now = useNow();
    const policy = policyOf(config);
    const serverPolicy = config.encryption.server;
    const { groups, loaded } = useGroupOptions(me);
    const canShared = hasPermission(me, 'shared.manage');
    const [initial] = useState(() => {
        // An admin may choose any group; the list of the site arrives later.
        const last = me.upload_last_values.owner_group_id;
        const ids = me.groups.map(g => g.id);
        if (isAdmin(me) && typeof last === 'number') {
            ids.push(last);
        }
        return initialSettings(me.upload_last_values, policy, { canShared, groupIds: new Set(ids) }, serverPolicy);
    });
    const lastSeconds = typeof me.upload_last_values.expiry === 'number' ? me.upload_last_values.expiry : undefined;
    const [expiry, setExpiry] = useState(expiryCode(initial.expiry));
    const [custom, setCustom] = useState<DateTimeValue>(EMPTY_DATE_TIME);
    const [downloads, setDownloads] = useState(downloadsCode(initial.downloads, downloadPresets(policy)));
    const [count, setCount] = useState(initial.downloads?.kind === 'count' ? String(initial.downloads.count) : '');
    const [passwordOn, setPasswordOn] = useState(initial.passwordEnabled);
    const [password, setPassword] = useState('');
    const [destination, setDestination] = useState<Destination>(initial.destination);
    const [serverOn, setServerOn] = useState(initial.serverEncryption);
    const e2ePolicy = e2eCryptoAvailable() ? config.encryption.e2e : 'unavailable';
    const [e2eChoice, setE2eChoice] = useState(me.upload_last_values.e2e === true);
    const e2eOn = e2ePolicy === 'required' || (e2ePolicy === 'optional' && e2eChoice);
    const myKey = useMyKey();
    const unlockPrompt = useUnlockPrompt();
    const [onceAsk, setOnceAsk] = useState<((ok: boolean) => void) | null>(null);
    const [message, setMessage] = useState<string | null>(null);
    if (destination.kind === 'group' && loaded && !groups.some(g => g.id === destination.groupId)) {
        setDestination({ kind: 'mine' });
    }
    const [pending, setPending] = useState<PendingBatch | null>(null);
    const [dragging, setDragging] = useState(false);
    const input = useRef<HTMLInputElement>(null);
    const namer = useRef(new PasteNamer());
    const hintId = useId();

    const expiryChoice = expiryFromCode(expiry);
    const downloadsChoice = downloadsFromCode(downloads, count);
    const customAt = expiry === 'custom' ? readDateTime(custom, me.timezone) : null;
    let expiryError: string | null = null;
    if (customAt instanceof Date) {
        const problem = expiryDateProblem(customAt, policy, now);
        if (problem === 'tooSoon') {
            expiryError = t('limits.tooSoon');
        } else if (problem === 'tooLate') {
            expiryError = t('limits.tooLate', { count: Math.floor(maxExpirySeconds(policy) / DAY_SECONDS) });
        }
    }
    const downloadsError =
        downloads === 'custom' && count !== '' && !validDownloadCount(Number(count), policy)
            ? t('limits.countInvalid')
            : null;
    const limitsChosen =
        expiryChoice !== null &&
        (expiry !== 'custom' || (customAt instanceof Date && expiryError === null)) &&
        downloadsChoice !== null &&
        (downloadsChoice.kind === 'unlimited' || validDownloadCount(downloadsChoice.count, policy));
    const passwordReady = !passwordOn || (password !== '' && [...password].length <= MAX_PASSWORD);
    const ready = limitsChosen && passwordReady;
    const hint = !limitsChosen ? t('upload.chooseLimits') : !passwordReady ? t('upload.enterPassword') : null;

    const fields = (): BatchFields | null => {
        if (!ready || expiryChoice === null || downloadsChoice === null) {
            return null;
        }
        return {
            ...limitFields(expiryChoice, customAt instanceof Date ? customAt : null, downloadsChoice),
            ...destinationFields(destination),
            ...serverEncryptionFields(serverPolicy, serverOn),
            ...(passwordOn ? { password } : {}),
        };
    };

    /** Asks before a group upload whose link only this upload shows; resolves with the answer. */
    const confirmOnce = () => new Promise<boolean>(resolve => setOnceAsk(() => resolve));

    const start = async (files: File[], batch: BatchFields) => {
        if (!e2eOn) {
            uploadQueue.add(files, batch);
            setQueuePanelOpen(true);
            return;
        }
        let target: UploadTarget;
        try {
            target = await resolveUploadTarget({
                me,
                destination,
                hasUserKey: myKey.data !== null && myKey.data !== undefined,
                askUnlock: () => unlockPrompt.ask(t('upload.e2eUnlock')),
                confirmOnce,
            });
        } catch (e) {
            setMessage(errorMessage(t, e));
            return;
        }
        if (target.kind === 'cancel') {
            return;
        }
        const owner = target.kind === 'envelope' ? target.target : null;
        uploadQueue.add(files, batch, file => prepareE2EUpload(file, owner));
        setQueuePanelOpen(true);
    };

    const addFiles = (files: File[], folders = 0) => {
        onActivity();
        const notes: string[] = [];
        if (folders > 0) {
            notes.push(t('upload.foldersSkipped', { count: folders }));
        }
        const batch = fields();
        const max = config.limits.max_files_per_upload;
        if (files.length === 0) {
            setMessage(notes.join(' ') || null);
            return;
        }
        if (batch === null) {
            setMessage([...notes, hint ?? ''].join(' '));
            return;
        }
        if (files.length > max) {
            setMessage([...notes, t('upload.tooMany', { count: max })].join(' '));
            return;
        }
        setMessage(notes.join(' ') || null);
        if (files.length > CONFIRM_FILES) {
            setPending({ files, fields: batch });
            return;
        }
        void start(files, batch);
    };

    // The newest addFiles, for the paste listener that is registered once.
    const addRef = useRef(addFiles);
    const activityRef = useRef(onActivity);
    useEffect(() => {
        addRef.current = addFiles;
        activityRef.current = onActivity;
    });

    useEffect(() => {
        const onPaste = (e: ClipboardEvent) => {
            if (focusInField() || e.clipboardData === null) {
                return;
            }
            const stamp = formatFileStamp(Date.now(), me.timezone);
            const files = [...e.clipboardData.files].map(f =>
                f.type.startsWith('image/') && isBrowserImageName(f.name)
                    ? new File([f], namer.current.name('pasted-image', stamp, pastedImageExtension(f.type)), {
                          type: f.type,
                      })
                    : f
            );
            if (files.length > 0) {
                e.preventDefault();
                addRef.current(files);
                return;
            }
            const text = e.clipboardData.getData('text/plain');
            e.preventDefault();
            if (text.trim() === '') {
                activityRef.current();
                setMessage(t('upload.pasteEmpty'));
                return;
            }
            const name = namer.current.name('pasted-text', stamp, 'txt');
            addRef.current([new File([text], name, { type: 'text/plain' })]);
        };
        document.addEventListener('paste', onPaste);
        return () => document.removeEventListener('paste', onPaste);
    }, [me.timezone, t]);

    const onDrop = (e: DragEvent<HTMLDivElement>) => {
        e.preventDefault();
        setDragging(false);
        if (!ready) {
            setMessage(hint);
            return;
        }
        const items = e.dataTransfer.items;
        if (items.length > 0 && typeof items[0].webkitGetAsEntry === 'function') {
            const { files, folders } = collectDropped(items);
            addFiles(files, folders);
        } else {
            addFiles([...e.dataTransfer.files]);
        }
    };

    const total = pending?.files.reduce((n, f) => n + f.size, 0) ?? 0;

    return (
        <div className='space-y-5'>
            {initial.adjustments.length > 0 && (
                <InlineAlert tone='info'>
                    <ul className='space-y-1'>
                        {initial.adjustments.map(a => (
                            <li key={a.kind}>{adjustmentText(t, a, lang)}</li>
                        ))}
                    </ul>
                </InlineAlert>
            )}
            <div className='grid gap-5 md:grid-cols-2'>
                <ExpiryField
                    policy={policy}
                    code={expiry}
                    onCode={setExpiry}
                    custom={custom}
                    onCustom={setCustom}
                    timeZone={me.timezone}
                    extraSeconds={lastSeconds}
                    error={expiryError}
                />
                <DownloadsField
                    policy={policy}
                    code={downloads}
                    onCode={setDownloads}
                    count={count}
                    onCount={setCount}
                    error={downloadsError}
                />
                <div className='space-y-3'>
                    <label className='flex items-center gap-2 text-sm font-medium'>
                        <input
                            type='checkbox'
                            checked={passwordOn}
                            onChange={e => setPasswordOn(e.currentTarget.checked)}
                            className={`size-4 accent-accent ${FOCUS_RING}`}
                        />
                        {t('limits.passwordOn')}
                    </label>
                    {passwordOn && (
                        <TextField
                            label={t('limits.password')}
                            type='password'
                            autoComplete='new-password'
                            value={password}
                            onChange={e => setPassword(e.currentTarget.value)}
                            description={t('limits.passwordPerBatch')}
                        />
                    )}
                </div>
                <DestinationField value={destination} onChange={setDestination} groups={groups} canShared={canShared} />
                <ServerEncryptionField policy={serverPolicy} checked={serverOn} onChange={setServerOn} />
                <E2EField
                    policy={e2ePolicy}
                    checked={e2eOn}
                    onChange={setE2eChoice}
                    note={e2eOn && myKey.data === null ? t('upload.e2eNoKey') : null}
                />
            </div>
            <div
                onDragOver={e => {
                    e.preventDefault();
                    e.dataTransfer.dropEffect = ready ? 'copy' : 'none';
                    setDragging(true);
                }}
                onDragLeave={() => setDragging(false)}
                onDrop={onDrop}
                aria-describedby={hintId}
                className={`flex flex-col items-center justify-center gap-3 rounded-lg border-2 border-dashed px-6 text-center transition-colors ${
                    large ? 'py-16' : 'py-8'
                } ${dragging && ready ? 'border-accent bg-accent-soft' : 'border-line-strong'}`}
            >
                <Icon name='cloud_upload' className={`${large ? 'text-5xl' : 'text-4xl'} text-muted`} />
                <p className={`text-sm ${ready ? '' : 'opacity-70'}`}>{t('upload.dropHere')}</p>
                <Button variant='primary' icon='upload_file' disabled={!ready} onClick={() => input.current?.click()}>
                    {t('upload.choose')}
                </Button>
                <input
                    ref={input}
                    type='file'
                    multiple
                    hidden
                    data-testid='upload-input'
                    onChange={e => {
                        addFiles([...(e.currentTarget.files ?? [])]);
                        e.currentTarget.value = '';
                    }}
                />
                <p id={hintId} className='text-xs text-muted'>
                    {hint ?? t('upload.pasteHint')}
                </p>
                <p className='text-xs text-muted'>
                    {t('upload.limitsNote', {
                        size: formatBytes(config.limits.max_file_bytes, lang),
                        count: config.limits.max_files_per_upload,
                    })}
                </p>
            </div>
            <p role='status' className='min-h-5 text-sm text-warning'>
                {message ?? ''}
            </p>
            <QuotaSummary quota={me.quota} />
            <ConfirmDialog
                open={pending !== null}
                title={t('upload.confirmTitle')}
                confirmLabel={t('upload.confirmStart')}
                onClose={() => setPending(null)}
                onConfirm={async () => {
                    if (pending !== null) {
                        void start(pending.files, pending.fields);
                    }
                }}
            >
                {t('upload.confirmMany', {
                    count: pending?.files.length ?? 0,
                    size: formatBytes(total, lang),
                })}
            </ConfirmDialog>
            <ConfirmDialog
                open={onceAsk !== null}
                title={t('upload.e2eNoGroupKeyTitle')}
                confirmLabel={t('upload.confirmStart')}
                onClose={() => {
                    onceAsk?.(false);
                    setOnceAsk(null);
                }}
                onConfirm={async () => {
                    onceAsk?.(true);
                    setOnceAsk(null);
                }}
            >
                {t('upload.e2eNoGroupKey')}
            </ConfirmDialog>
            {unlockPrompt.dialog}
        </div>
    );
}
