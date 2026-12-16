// The end-to-end form of a file to upload: a new file key, the header of
// the end-to-end layer, the metadata envelope with the name, type and size,
// the owner envelope and, through a link, the comment envelope. The chunks
// are encrypted as they are sent; the server only sees ciphertext.
import type { UploadE2E } from '../api/types';
import { toBase64Url, utf8, type Bytes } from '../crypto/bytes';
import { E2E_MAX_TYPE_BYTES, newFileKey, sealComment, sealFileMeta } from '../crypto/envelope';
import { LAYER_E2E, newShc1Header, SHC1_CHUNK_SIZE, Shc1Cipher, shc1StoredSize } from '../crypto/shc1';
import { normalizeComment } from '../lib/comment';
import { sanitizeFileName } from '../lib/fileName';
import { sealEnvelope, type EnvelopeTarget } from './fileKeys';

/** A file prepared for an end-to-end upload. */
export interface PreparedE2E {
    /** The e2e member of the body that creates the upload session. */
    fields: UploadE2E;
    /** The size of the end-to-end ciphertext: the size of the upload. */
    cipherSize: number;
    /** The file key, whose base64url form is the #k= of the link. */
    fileKey: Bytes;
    /** The upload has an owner envelope, so the link can be shown again later. */
    hasEnvelope: boolean;
    /**
     * Returns the ciphertext of plain, the plaintext from offset start (a
     * multiple of the chunk size of the end-to-end layer).
     */
    encryptPart(plain: Bytes, start: number): Promise<ArrayBuffer>;
}

/** The MIME type of the metadata envelope: the type of the file when it fits, else application/octet-stream. */
export function e2eMimeType(type: string): string {
    return type !== '' && utf8(type).length <= E2E_MAX_TYPE_BYTES ? type : 'application/octet-stream';
}

/**
 * Prepares file for an end-to-end upload with the owner envelope of owner
 * (none for null) and, for an upload through a link, the comment envelope
 * of comment. The name is sanitized like the server does with plain names.
 */
export async function prepareE2EUpload(
    file: Blob & { name: string },
    owner: EnvelopeTarget | null,
    comment?: string
): Promise<PreparedE2E> {
    const fileKey = newFileKey();
    const header = await newShc1Header(fileKey, LAYER_E2E, SHC1_CHUNK_SIZE);
    const cipher = await Shc1Cipher.create(header, fileKey);
    const meta = await sealFileMeta(fileKey, header, {
        name: sanitizeFileName(file.name),
        type: e2eMimeType(file.type),
        size: file.size,
    });
    const fields: UploadE2E = { header: toBase64Url(header), meta: toBase64Url(meta) };
    if (owner !== null) {
        Object.assign(fields, await sealEnvelope(fileKey, owner));
    }
    if (comment !== undefined) {
        fields.comment = toBase64Url(await sealComment(fileKey, header, normalizeComment(comment)));
    }
    const plainSize = file.size;
    return {
        fields,
        cipherSize: shc1StoredSize(plainSize, SHC1_CHUNK_SIZE),
        fileKey,
        hasEnvelope: owner !== null,
        async encryptPart(plain, start) {
            const sealed = await cipher.encryptPart(plain, start / SHC1_CHUNK_SIZE, plainSize);
            return sealed.buffer;
        },
    };
}
