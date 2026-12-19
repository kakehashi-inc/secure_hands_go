import type { KeyboardEvent } from 'react';
import { expect, test } from 'vitest';
import { isEnterCommand } from './enterKey';

const press = (key: string, isComposing = false, keyCode = 13) =>
    ({ key, keyCode, nativeEvent: { isComposing } }) as unknown as KeyboardEvent;

test('Enter is a command unless it confirms the text of an input method', () => {
    expect(isEnterCommand(press('Enter'))).toBe(true);
    expect(isEnterCommand(press('a'))).toBe(false);
    expect(isEnterCommand(press('Enter', true))).toBe(false);
    expect(isEnterCommand(press('Enter', false, 229))).toBe(false);
});
