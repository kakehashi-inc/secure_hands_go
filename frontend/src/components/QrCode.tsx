import { useMemo } from 'react';
import { QR_MARGIN, qrMatrix, qrPath, qrSize, type QrMatrix } from '../lib/qr';

/** The size of the QR code on the screen, in CSS pixels. */
export const QR_DISPLAY_PX = 240;
/** The size of one module in the saved image, in pixels. */
export const QR_IMAGE_MODULE_PX = 8;

/**
 * The QR code of text as an SVG image, black on white in every theme, with
 * a quiet zone of 4 modules.
 */
export function QrCode({ text, label }: { text: string; label: string }) {
    const m = useMemo(() => qrMatrix(text), [text]);
    const size = qrSize(m);
    return (
        <svg
            role='img'
            aria-label={label}
            viewBox={`0 0 ${size} ${size}`}
            width={QR_DISPLAY_PX}
            height={QR_DISPLAY_PX}
            shapeRendering='crispEdges'
            className='h-60 w-60 max-w-full'
        >
            <rect width={size} height={size} fill='#ffffff' />
            <path d={qrPath(m)} fill='#000000' />
        </svg>
    );
}

/** Draws m on a canvas with 8 pixels per module and returns it as a PNG. */
function qrPng(m: QrMatrix): Promise<Blob> {
    const size = qrSize(m) * QR_IMAGE_MODULE_PX;
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (ctx === null) {
        return Promise.reject(new Error('no 2d context'));
    }
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, size, size);
    ctx.fillStyle = '#000000';
    for (let r = 0; r < m.count; r++) {
        for (let c = 0; c < m.count; c++) {
            if (m.isDark(r, c)) {
                const x = (c + QR_MARGIN) * QR_IMAGE_MODULE_PX;
                const y = (r + QR_MARGIN) * QR_IMAGE_MODULE_PX;
                ctx.fillRect(x, y, QR_IMAGE_MODULE_PX, QR_IMAGE_MODULE_PX);
            }
        }
    }
    return new Promise((resolve, reject) =>
        canvas.toBlob(b => (b === null ? reject(new Error('no image')) : resolve(b)), 'image/png')
    );
}

/** Saves the QR code of text as a PNG file named filename. */
export async function saveQrImage(text: string, filename: string): Promise<void> {
    const blob = await qrPng(qrMatrix(text));
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    a.hidden = true;
    document.body.append(a);
    a.click();
    a.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
}
