import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { invalidate, useQuery } from '../../api/query';
import type { FileItem, FilePage, SystemConfig } from '../../api/types';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { Dialog } from '../../components/Dialog';
import { DropZone } from '../../components/DropZone';
import { useUnlockPrompt } from '../../components/E2EUnlockDialog';
import { EncryptionRow } from '../../components/EncryptionRow';
import { RadioGroup, TextField } from '../../components/Field';
import { FieldRow } from '../../components/FieldRow';
import { InlineAlert } from '../../components/InlineAlert';
import { Skeleton } from '../../components/Loading';
import { Segmented } from '../../components/Segmented';
import { useToast } from '../../components/Toast';
import { e2eCryptoAvailable } from '../../e2e/save';
import { prepareE2EUpload } from '../../e2e/upload';
import { resolveUploadTarget } from '../../e2e/uploadTarget';
import { useMyKey } from '../../e2e/userKeys';
import { formatBytes } from '../../i18n/format';
import { isEnterCommand } from '../../lib/enterKey';
import { errorMessage } from '../../lib/errors';
import { fileEncryption } from '../../lib/fileState';
import { replaceServerEncryption, serverEncryptionFields } from '../../lib/uploadSettings';
import { useMe } from '../../session/session';
import { setQueuePanelOpen, uploadQueue } from '../../uploads/uploadQueue';

/** Where the new content comes from: this device, or a file that is already there. */
type Source = 'new' | 'existing';

/**
 * Replaces the content of a file with a new file from this device, which
 * goes through the upload queue and is encrypted as chosen, or with the
 * content of another file of the user, which stays.
 */
export function ReplaceDialog({
    file,
    config,
    onClose,
}: {
    file: FileItem;
    config: SystemConfig;
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const [from, setFrom] = useState<Source>('new');
    const [chosen, setChosen] = useState<File | null>(null);
    const server = config.encryption.server;
    const [serverOn, setServerOn] = useState(() => replaceServerEncryption(server, file.server_encryption));
    const e2ePolicy = e2eCryptoAvailable() ? config.encryption.e2e : 'unavailable';
    const [e2eChoice, setE2eChoice] = useState(file.e2e);
    const e2eOn = e2ePolicy === 'required' || (e2ePolicy === 'optional' && e2eChoice);
    const myKey = useMyKey();
    const unlock = useUnlockPrompt();
    const [onceAsk, setOnceAsk] = useState<((ok: boolean) => void) | null>(null);
    const [q, setQ] = useState('');
    const [term, setTerm] = useState('');
    const [source, setSource] = useState<number | null>(null);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState<unknown>(null);
    const { data } = useQuery<FilePage>(
        from === 'existing' ? `files?scope=mine&q=${encodeURIComponent(term)}&limit=20` : null,
        () => api<FilePage>('/files', { query: { scope: 'mine', q: term.trim(), limit: 20 } })
    );
    const candidates = (data?.items ?? []).filter(f => f.id !== file.id && !f.e2e);

    /** Puts f in the upload queue, encrypted end to end for the owner of the file when chosen; reports whether it did. */
    const upload = async (f: File): Promise<boolean> => {
        const fields = { replace_file_id: file.id, ...serverEncryptionFields(server, serverOn) };
        if (!e2eOn) {
            uploadQueue.add([f], fields);
            return true;
        }
        const target = await resolveUploadTarget({
            me,
            destination: file.owner_group !== null ? { kind: 'group', groupId: file.owner_group.id } : { kind: 'mine' },
            hasUserKey: myKey.data !== null && myKey.data !== undefined,
            askUnlock: () => unlock.ask(t('upload.e2eUnlock')),
            confirmOnce: () => new Promise<boolean>(resolve => setOnceAsk(() => resolve)),
        });
        if (target.kind === 'cancel') {
            return false;
        }
        const owner = target.kind === 'envelope' ? target.target : null;
        uploadQueue.add([f], fields, next => prepareE2EUpload(next, owner));
        return true;
    };

    const submit = async () => {
        setBusy(true);
        setError(null);
        try {
            if (from === 'new') {
                if (chosen === null || !(await upload(chosen))) {
                    return;
                }
                setQueuePanelOpen(true);
                toast.success(t('replace.started', { name: chosen.name }));
            } else {
                await api<FileItem>(`/files/${file.id}/replace`, { method: 'POST', body: { source_file_id: source } });
                invalidate('files');
                invalidate('me');
                toast.success(t('replace.done'));
            }
            onClose();
        } catch (e) {
            setError(e);
        } finally {
            setBusy(false);
        }
    };

    const ready = from === 'new' ? chosen !== null : source !== null;
    return (
        <>
            <Dialog
                open={onceAsk === null}
                size='lg'
                title={t('replace.title')}
                onClose={onClose}
                onSubmit={e => {
                    e.preventDefault();
                    void submit();
                }}
                footer={
                    <>
                        <Button onClick={onClose}>{t('common.cancel')}</Button>
                        <Button variant='primary' type='submit' busy={busy} disabled={!ready}>
                            {t('replace.submit')}
                        </Button>
                    </>
                }
            >
                <FieldRow role='radiogroup' label={t('replace.source')}>
                    <Segmented<Source>
                        value={from}
                        onChange={setFrom}
                        options={[
                            { value: 'new', label: t('replace.fromNew') },
                            { value: 'existing', label: t('replace.fromExisting') },
                        ]}
                    />
                </FieldRow>
                {from === 'new' ? (
                    <>
                        <DropZone
                            multiple={false}
                            testId='replace-input'
                            primary={false}
                            onFiles={files => setChosen(files[0] ?? null)}
                            note={
                                chosen !== null && (
                                    <span className='text-base font-medium wrap-anywhere text-ink' dir='auto'>
                                        {chosen.name} ({formatBytes(chosen.size, i18n.language)})
                                    </span>
                                )
                            }
                        />
                        <EncryptionRow
                            server={server}
                            serverOn={serverOn}
                            onServer={setServerOn}
                            e2e={e2ePolicy}
                            e2eOn={e2eOn}
                            onE2e={setE2eChoice}
                            note={null}
                        />
                    </>
                ) : (
                    <>
                        <div className='flex items-end gap-2'>
                            <TextField
                                label={t('replace.searchMine')}
                                type='search'
                                value={q}
                                onChange={e => setQ(e.currentTarget.value)}
                                onKeyDown={e => {
                                    if (isEnterCommand(e)) {
                                        e.preventDefault();
                                        setTerm(q);
                                    }
                                }}
                                fieldClassName='min-w-0 flex-1'
                            />
                            <Button onClick={() => setTerm(q)}>{t('filters.find')}</Button>
                        </div>
                        {data === undefined ? (
                            <Skeleton lines={3} />
                        ) : candidates.length === 0 ? (
                            <p className='text-sm text-muted'>{t('replace.noCandidates')}</p>
                        ) : (
                            <RadioGroup<string>
                                legend={t('replace.fromExisting')}
                                name='replace-source'
                                value={source === null ? '' : String(source)}
                                onChange={v => setSource(Number(v))}
                                options={candidates.map(f => ({
                                    value: String(f.id),
                                    label: (
                                        <span dir='auto' className='wrap-anywhere'>
                                            {f.name}
                                        </span>
                                    ),
                                    description: t('replace.sourceDescription', {
                                        size: formatBytes(f.size, i18n.language),
                                        encryption: t(`filters.encryptions.${fileEncryption(f)}`),
                                    }),
                                }))}
                            />
                        )}
                    </>
                )}
                {(from === 'new' ? e2eOn || file.e2e : file.e2e) && (
                    <InlineAlert tone='warning'>
                        {from === 'new' && e2eOn ? t('replace.e2eNewKey') : t('replace.e2eToPlain')}
                    </InlineAlert>
                )}
                <p className='text-sm text-muted'>
                    {t('replace.keeps')} {from === 'existing' && t('replace.keepsEncryption')}
                </p>
                {error !== null && (
                    <InlineAlert tone='danger' live>
                        {errorMessage(t, error)}
                    </InlineAlert>
                )}
            </Dialog>
            <ConfirmDialog
                open={onceAsk !== null}
                title={t('upload.e2eNoGroupKeyTitle')}
                confirmLabel={t('replace.submit')}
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
            {unlock.dialog}
        </>
    );
}
