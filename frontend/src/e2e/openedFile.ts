// The end-to-end files that the signed-in user opens in a detail: the file
// key of the owner envelope, the metadata and the comment. Everything stays
// in the memory of the tab only.
import { useEffect, useState } from 'react';
import { fromBase64Url, toBase64Url, type Bytes } from '../crypto/bytes';
import { E2EError, openComment, sealComment, sealFileMeta } from '../crypto/envelope';
import { Shc1Error } from '../crypto/shc1';
import { normalizeComment } from '../lib/comment';
import { sanitizeFileName } from '../lib/fileName';
import { openFileKey, type FileKeyProblem } from './fileKeys';
import { useUnlocked } from './keyState';
import { openMeta, rememberMeta, type NamedE2EFile, type OpenedMeta } from './names';

/** A file opened in a detail: a named file that may carry a comment envelope. */
export interface OpenableFile extends NamedE2EFile {
    e2e_comment?: string | null;
}

/** Why an end-to-end file cannot be opened: a missing key, or a damaged file. */
export type OpenProblem = FileKeyProblem | 'damaged';

/** An opened end-to-end file. */
export interface OpenFile {
    status: 'open';
    key: Bytes;
    header: Bytes;
    meta: OpenedMeta;
    /** The comment, normalized; null when the file has no comment envelope. */
    comment: string | null;
}

/** The state of the opening of an end-to-end file. */
export type OpenedFile = { status: 'loading' } | { status: 'problem'; problem: OpenProblem } | OpenFile;

/** Opens the file key, the metadata and the comment of the end-to-end file f. */
export async function openE2EFile(f: OpenableFile): Promise<OpenFile | { status: 'problem'; problem: OpenProblem }> {
    try {
        const r = await openFileKey(f);
        if ('problem' in r) {
            return { status: 'problem', problem: r.problem };
        }
        if (f.e2e_header === null || f.e2e_meta === null) {
            return { status: 'problem', problem: 'damaged' };
        }
        const header = fromBase64Url(f.e2e_header);
        const meta = await openMeta(r.key, f.e2e_header, f.e2e_meta);
        const envelope = f.e2e_comment ?? null;
        const comment =
            envelope === null ? null : normalizeComment(await openComment(r.key, header, fromBase64Url(envelope)));
        rememberMeta(f, meta);
        return { status: 'open', key: r.key, header, meta, comment };
    } catch (e) {
        if (e instanceof E2EError || e instanceof Shc1Error) {
            return { status: 'problem', problem: 'damaged' };
        }
        throw e;
    }
}

/** Returns the metadata envelope of f renamed to name, sanitized like any file name. */
export async function renamedMeta(f: OpenFile, name: string): Promise<string> {
    const meta = { name: sanitizeFileName(name), type: f.meta.type, size: f.meta.size };
    return toBase64Url(await sealFileMeta(f.key, f.header, meta));
}

/** Returns the comment envelope of comment for f, in the stored form of a comment. */
export async function commentEnvelope(f: OpenFile, comment: string): Promise<string> {
    return toBase64Url(await sealComment(f.key, f.header, normalizeComment(comment)));
}

function stateKey(f: OpenableFile, userKeyId: number | null): string {
    return [f.id, f.e2e_meta, f.e2e_comment ?? '', f.e2e_envelope?.wrapped_key ?? '', userKeyId ?? ''].join(':');
}

/**
 * Opens the end-to-end file f, again whenever the file or the unlocked user
 * key changes. f null (a file that is not end-to-end) stays loading.
 */
export function useOpenedFile(f: OpenableFile | null): OpenedFile {
    const unlocked = useUnlocked();
    const key = f === null ? '' : stateKey(f, unlocked?.userKeyId ?? null);
    const [state, setState] = useState<{ key: string; value: OpenedFile }>({ key: '', value: { status: 'loading' } });
    useEffect(() => {
        if (f === null) {
            return;
        }
        let stop = false;
        openE2EFile(f).then(
            value => !stop && setState({ key, value }),
            () => !stop && setState({ key, value: { status: 'problem', problem: 'unavailable' } })
        );
        return () => {
            stop = true;
        };
        // f follows key.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [key]);
    return state.key === key && f !== null ? state.value : { status: 'loading' };
}
