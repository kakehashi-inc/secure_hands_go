import type { KeyboardEvent } from 'react';

/**
 * Reports whether e is the Enter key as a command, and not the Enter that
 * confirms the text of an input method. Safari reports the latter after the
 * composition, with the key code 229 alone.
 */
export function isEnterCommand(e: KeyboardEvent): boolean {
    return e.key === 'Enter' && !e.nativeEvent.isComposing && e.keyCode !== 229;
}
