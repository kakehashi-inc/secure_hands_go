import { useEffect, useRef, useState, type FormEvent, type Ref } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { useQuery } from '../../api/query';
import { useSystemConfig } from '../../api/system';
import type { GroupPage, Me, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { CountLimit } from '../../components/CountLimit';
import { DropZone } from '../../components/DropZone';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { EncryptionRow } from '../../components/EncryptionRow';
import { ExpiryLimit } from '../../components/ExpiryLimit';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { OwnerRow, type GroupOption } from '../../components/OwnerRow';
import { PasswordLimit } from '../../components/PasswordLimit';
import { CARD, ICON_BUTTON } from '../../components/styles';
import { e2eCryptoAvailable } from '../../e2e/save';
import { prepareE2EUpload } from '../../e2e/upload';
import { resolveUploadTarget, type UploadTarget } from '../../e2e/uploadTarget';
import { useMyKey } from '../../e2e/userKeys';
import { useInvalidFocus } from '../../hooks/useInvalidFocus';
import { formatBytes, formatDuration, formatFileStamp, formatNumber } from '../../i18n/format';
import { errorMessage } from '../../lib/errors';
import { countInputOf, expiryInputOf, readExpiry, wholeNumber } from '../../lib/limitInput';
import { passwordProblem } from '../../lib/linkPassword';
import {
    DAY_SECONDS,
    destinationFields,
    initialSettings,
    maxDownloads,
    serverEncryptionFields,
    startDownloads,
    type Adjustment,
    type Destination,
} from '../../lib/uploadSettings';
import { hasPermission, isAdmin, useMe } from '../../session/session';
import { isBrowserImageName, pastedImageExtension, PasteNamer } from '../../uploads/names';
import type { BatchFields } from '../../uploads/queue';
import { setQueuePanelOpen, uploadQueue } from '../../uploads/uploadQueue';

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

/** Reports whether a dialog is open or the focus is in a field that takes pasted text. */
function pasteBelongsElsewhere(): boolean {
    if (document.querySelector('dialog[open]') !== null) {
        return true;
    }
    const el = document.activeElement;
    if (el instanceof HTMLInputElement) {
        return !['checkbox', 'radio', 'file'].includes(el.type);
    }
    return el instanceof HTMLTextAreaElement || (el instanceof HTMLElement && el.isContentEditable);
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

/** A chosen file that is not sent yet. */
interface ChosenFile {
    id: number;
    file: File;
}

/** The chosen files with a button that takes each of them out. */
function ChosenFiles({ files, onRemove }: { files: readonly ChosenFile[]; onRemove: (id: number) => void }) {
    const { t, i18n } = useTranslation();
    return (
        <ul aria-label={t('upload.chosen')} className='flex max-h-36 flex-wrap gap-2 overflow-y-auto'>
            {files.map(({ id, file }) => (
                <li
                    key={id}
                    className='flex max-w-full items-center gap-2 rounded-full border border-transparent bg-subtle pl-4'
                >
                    <span className='truncate text-base' dir='auto'>
                        {file.name}
                    </span>
                    <span className='text-sm whitespace-nowrap text-muted'>
                        {formatBytes(file.size, i18n.language)}
                    </span>
                    <button
                        type='button'
                        className={ICON_BUTTON}
                        aria-label={t('upload.removeChosen', { name: file.name })}
                        onClick={() => onRemove(id)}
                    >
                        <Icon name='close' className='text-xl' />
                    </button>
                </li>
            ))}
        </ul>
    );
}

/**
 * The upload of files: the drop zone, the limits that the user may set
 * and, once files are chosen, their list, the encryption, the place where
 * they are kept and the button that sends them. A drop, a selection and a
 * paste anywhere on the page outside a field add to the list. zone gets
 * the button of the drop zone.
 */
export function UploadPanel({ zone }: { zone: Ref<HTMLButtonElement> }) {
    const config = useSystemConfig();
    return (
        <div className={`p-4 sm:p-5 ${CARD}`}>
            {config.data === undefined ? <Skeleton lines={4} /> : <UploadForm config={config.data} zone={zone} />}
        </div>
    );
}

function UploadForm({ config, zone }: { config: SystemConfig; zone: Ref<HTMLButtonElement> }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const lang = i18n.language;
    const policy = config.limits;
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
    const [chosen, setChosen] = useState<readonly ChosenFile[]>([]);
    const nextId = useRef(1);
    const [expiry, setExpiry] = useState(() => expiryInputOf(initial.expiryDays, policy));
    const [downloads, setDownloads] = useState(() => countInputOf(initial.downloads, startDownloads(policy)));
    const [password, setPassword] = useState({ on: initial.passwordEnabled, password: '' });
    const [destination, setDestination] = useState<Destination>(initial.destination);
    const [serverOn, setServerOn] = useState(initial.serverEncryption);
    const e2ePolicy = e2eCryptoAvailable() ? config.encryption.e2e : 'unavailable';
    const [e2eChoice, setE2eChoice] = useState(me.upload_last_values.e2e === true);
    const e2eOn = e2ePolicy === 'required' || (e2ePolicy === 'optional' && e2eChoice);
    const [submitted, setSubmitted] = useState(false);
    const form = useRef<HTMLFormElement>(null);
    const seekInvalid = useInvalidFocus(form);
    const [message, setMessage] = useState<string | null>(null);
    const myKey = useMyKey();
    const unlockPrompt = useUnlockPrompt();
    const [onceAsk, setOnceAsk] = useState<((ok: boolean) => void) | null>(null);
    const namer = useRef(new PasteNamer());
    if (destination.kind === 'group' && loaded && !groups.some(g => g.id === destination.groupId)) {
        setDestination({ kind: 'mine' });
    }

    /** Returns the settings of the upload for the API, or null while one of them cannot be used. */
    const batchFields = (): BatchFields | null => {
        const limit = readExpiry(expiry, policy, me.timezone, Date.now());
        const count = downloads.on ? wholeNumber(downloads.count, 1, maxDownloads(policy)) : null;
        if (
            typeof limit === 'string' ||
            (downloads.on && count === null) ||
            passwordProblem(password, false) !== null
        ) {
            return null;
        }
        return {
            ...limit,
            ...(count === null ? { unlimited_downloads: true } : { downloads_remaining: count }),
            ...destinationFields(destination),
            ...serverEncryptionFields(serverPolicy, serverOn),
            ...(password.on ? { password: password.password } : {}),
        };
    };

    /** Asks before a group upload whose link only this upload shows; resolves with the answer. */
    const confirmOnce = () => new Promise<boolean>(resolve => setOnceAsk(() => resolve));

    /** Adds the files to the upload queue; resolves with whether it did. */
    const start = async (files: File[], batch: BatchFields): Promise<boolean> => {
        if (!e2eOn) {
            uploadQueue.add(files, batch);
            return true;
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
            return false;
        }
        if (target.kind === 'cancel') {
            return false;
        }
        const owner = target.kind === 'envelope' ? target.target : null;
        uploadQueue.add(files, batch, file => prepareE2EUpload(file, owner));
        return true;
    };

    const submit = async (e: FormEvent) => {
        e.preventDefault();
        if (chosen.length === 0) {
            return;
        }
        const batch = batchFields();
        if (batch === null) {
            setSubmitted(true);
            seekInvalid();
            return;
        }
        setMessage(null);
        const sent = new Set(chosen.map(c => c.id));
        if (
            await start(
                chosen.map(c => c.file),
                batch
            )
        ) {
            setSubmitted(false);
            setPassword(p => ({ ...p, password: '' }));
            setChosen(list => list.filter(c => !sent.has(c.id)));
            setQueuePanelOpen(true);
        }
    };

    const addFiles = (files: File[], folders = 0) => {
        const notes: string[] = [];
        if (folders > 0) {
            notes.push(t('upload.foldersSkipped', { count: folders }));
        }
        const max = config.limits.max_files_per_upload;
        if (chosen.length + files.length > max) {
            notes.push(t('upload.tooMany', { count: max }));
        } else if (files.length > 0) {
            setChosen([...chosen, ...files.map(file => ({ id: nextId.current++, file }))]);
        }
        setMessage(notes.join(' ') || null);
    };

    // The newest addFiles, for the paste listener that is registered once.
    const addRef = useRef(addFiles);
    useEffect(() => {
        addRef.current = addFiles;
    });

    useEffect(() => {
        const onPaste = (e: ClipboardEvent) => {
            if (pasteBelongsElsewhere() || e.clipboardData === null) {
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
                setMessage(t('upload.pasteEmpty'));
                return;
            }
            const name = namer.current.name('pasted-text', stamp, 'txt');
            addRef.current([new File([text], name, { type: 'text/plain' })]);
        };
        document.addEventListener('paste', onPaste);
        return () => document.removeEventListener('paste', onPaste);
    }, [me.timezone, t]);

    const total = chosen.reduce((n, c) => n + c.file.size, 0);
    const quota = me.quota;

    return (
        <>
            <form ref={form} noValidate onSubmit={e => void submit(e)} className='space-y-4'>
                <DropZone
                    ref={zone}
                    primary={chosen.length === 0}
                    onFiles={addFiles}
                    note={
                        <>
                            <span>
                                {t('upload.limitsNote', {
                                    size: formatBytes(config.limits.max_file_bytes, lang),
                                    count: config.limits.max_files_per_upload,
                                })}
                            </span>{' '}
                            <span>{t('upload.pasteHint')}</span>
                        </>
                    }
                />
                <p role='status' className={message === null ? 'sr-only' : 'text-base font-medium text-warning'}>
                    {message ??
                        (chosen.length > 0
                            ? t('upload.chosenCount', { count: chosen.length, size: formatBytes(total, lang) })
                            : '')}
                </p>
                {chosen.length > 0 && (
                    <ChosenFiles files={chosen} onRemove={id => setChosen(chosen.filter(c => c.id !== id))} />
                )}
                {initial.adjustments.length > 0 && (
                    <InlineAlert tone='info'>
                        <ul className='space-y-1'>
                            {initial.adjustments.map(a => (
                                <li key={a.kind}>{adjustmentText(t, a, lang)}</li>
                            ))}
                        </ul>
                    </InlineAlert>
                )}
                <div role='group' aria-label={t('limits.label')} className='flex flex-wrap items-start gap-x-5 gap-y-2'>
                    <ExpiryLimit
                        value={expiry}
                        onChange={setExpiry}
                        policy={policy}
                        timeZone={me.timezone}
                        submitted={submitted}
                    />
                    <CountLimit
                        label={t('limits.downloads')}
                        value={downloads}
                        onChange={setDownloads}
                        max={maxDownloads(policy)}
                        unit={t('limits.unitTimes', { count: Number(downloads.count) })}
                        required={!policy.allow_unlimited_downloads}
                        submitted={submitted}
                    />
                    <PasswordLimit
                        label={t('limits.password')}
                        value={password}
                        onChange={setPassword}
                        submitted={submitted}
                    />
                </div>
                {chosen.length > 0 && (
                    <>
                        <EncryptionRow
                            server={serverPolicy}
                            serverOn={serverOn}
                            onServer={setServerOn}
                            e2e={e2ePolicy}
                            e2eOn={e2eOn}
                            onE2e={setE2eChoice}
                            note={e2eOn && myKey.data === null ? t('upload.e2eNoKey') : null}
                        />
                        <OwnerRow value={destination} onChange={setDestination} groups={groups} canShared={canShared} />
                        <div className='flex flex-wrap items-center justify-end gap-x-4 gap-y-2'>
                            {quota.limit_bytes !== null && (
                                <p className='mr-auto text-sm text-muted'>
                                    {t('preferences.storage')}:{' '}
                                    {t('preferences.storageUsed', {
                                        used: formatBytes(quota.used_bytes, lang),
                                        limit: formatBytes(quota.limit_bytes, lang),
                                    })}
                                </p>
                            )}
                            <p aria-hidden='true' className='text-base'>
                                {t('upload.chosenCount', { count: chosen.length, size: formatBytes(total, lang) })}
                            </p>
                            <Button variant='ghost' onClick={() => setChosen([])}>
                                {t('upload.removeAll')}
                            </Button>
                            <Button variant='primary' type='submit'>
                                {t('upload.button')}
                            </Button>
                        </div>
                    </>
                )}
            </form>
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
        </>
    );
}
