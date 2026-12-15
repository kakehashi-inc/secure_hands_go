// QR codes as SVG paths, built from the module matrix of qrcode-generator.
import qrcode from 'qrcode-generator';

/** The quiet zone around a QR code, in modules. */
export const QR_MARGIN = 4;

/** The module matrix of a QR code. */
export interface QrMatrix {
    /** The number of modules on each side. */
    count: number;
    isDark(row: number, col: number): boolean;
}

/** Encodes text as a QR code with error correction M and the smallest version that fits. */
export function qrMatrix(text: string): QrMatrix {
    const qr = qrcode(0, 'M');
    qr.addData(text);
    qr.make();
    return { count: qr.getModuleCount(), isDark: (r, c) => qr.isDark(r, c) };
}

/**
 * Returns the SVG path data of the dark modules of m with margin modules
 * around them, one unit per module: each run of dark modules in a row is
 * one rectangle.
 */
export function qrPath(m: QrMatrix, margin: number = QR_MARGIN): string {
    const parts: string[] = [];
    for (let r = 0; r < m.count; r++) {
        let c = 0;
        while (c < m.count) {
            if (!m.isDark(r, c)) {
                c++;
                continue;
            }
            const start = c;
            while (c < m.count && m.isDark(r, c)) {
                c++;
            }
            parts.push(`M${start + margin} ${r + margin}h${c - start}v1h-${c - start}z`);
        }
    }
    return parts.join('');
}

/** Returns the number of units on each side of the QR code of m with margin. */
export function qrSize(m: QrMatrix, margin: number = QR_MARGIN): number {
    return m.count + 2 * margin;
}
