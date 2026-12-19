/** Letters and digits without those that look alike (I, l, O, 0, 1). */
const ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';

const LENGTH = 16;

/** The bytes from here on would make the first characters of ALPHABET more likely than the others. */
const BYTE_LIMIT = 256 - (256 % ALPHABET.length);

/** Makes a random password of 16 letters and digits. */
export function generatePassword(): string {
    let out = '';
    while (out.length < LENGTH) {
        for (const byte of crypto.getRandomValues(new Uint8Array(LENGTH - out.length))) {
            if (byte < BYTE_LIMIT) {
                out += ALPHABET[byte % ALPHABET.length];
            }
        }
    }
    return out;
}
