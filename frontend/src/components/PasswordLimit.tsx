import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useCopy } from '../hooks/useCopy';
import { MAX_LINK_PASSWORD, MIN_LINK_PASSWORD, passwordProblem, type PasswordInput } from '../lib/linkPassword';
import { CopyStatus } from './CopyStatus';
import { IconButton } from './IconButton';
import { LimitCheck } from './LimitCheck';
import { PasswordGeneratorDialog } from './PasswordGeneratorDialog';
import { INPUT } from './styles';

/** The most that the input takes: a longer password than allowed stays whole and is answered with an error. */
const MAX_TYPED = 1_024;

/**
 * The attributes that keep password managers away from a password that is
 * not a login: browsers offer to fill and to save every input of the type
 * password, whatever its autocomplete says, so that the input is a text
 * input whose characters CSS hides. The data attributes are those that the
 * extensions 1Password, LastPass, Bitwarden and Dashlane look at.
 */
const NOT_A_LOGIN = {
    type: 'text',
    autoComplete: 'off',
    autoCapitalize: 'none',
    autoCorrect: 'off',
    spellCheck: false,
    'data-1p-ignore': true,
    'data-lpignore': 'true',
    'data-bwignore': 'true',
    'data-form-type': 'other',
} as const;

/**
 * A password that protects a link: a check box and the new password, with
 * the buttons that show or hide it, that generate one in a dialog and that
 * copy it. An empty password is an error only after submitted, and a short
 * one once the input was left.
 */
export function PasswordLimit({
    label,
    value,
    onChange,
    required = false,
    submitted,
    kept = false,
    serverError = null,
}: {
    label: ReactNode;
    value: PasswordInput;
    onChange: (value: PasswordInput) => void;
    required?: boolean;
    submitted: boolean;
    /** The link has a password, which an empty input keeps. */
    kept?: boolean;
    /** Why the server refused the value. */
    serverError?: string | null;
}) {
    const { t } = useTranslation();
    const { state, copy } = useCopy(value.password);
    const [generating, setGenerating] = useState(false);
    const [left, setLeft] = useState(false);
    const [shown, setShown] = useState(false);
    const problem = passwordProblem(value, kept);
    const problemText = (): string | null => {
        switch (problem) {
            case 'empty':
                return submitted ? t('upload.enterPassword') : null;
            case 'tooShort':
                return submitted || left ? t('validation.tooShort', { limit: MIN_LINK_PASSWORD }) : null;
            case 'tooLong':
                return t('validation.tooLong', { limit: MAX_LINK_PASSWORD });
            default:
                return null;
        }
    };
    const error = problemText() ?? serverError;
    return (
        <LimitCheck
            label={label}
            checked={value.on}
            onChecked={on => onChange({ ...value, on })}
            required={required}
            error={error}
            grow
        >
            {({ labelId, errorId }) => (
                <div className='min-w-0 grow'>
                    <div className='flex items-center'>
                        <div className='relative w-40 min-w-0 grow sm:max-w-80'>
                            <input
                                {...NOT_A_LOGIN}
                                maxLength={MAX_TYPED}
                                className={`${INPUT} pr-11 lg:pr-10 ${value.password !== '' && !shown ? 'text-hidden' : ''}`}
                                aria-labelledby={labelId}
                                aria-describedby={errorId}
                                aria-invalid={error !== null || undefined}
                                placeholder={kept && value.on ? t('detail.passwordKept') : undefined}
                                value={value.password}
                                onChange={e => onChange({ on: true, password: e.currentTarget.value })}
                                onBlur={() => setLeft(true)}
                            />
                            <div className='absolute inset-y-0 right-0' onClick={e => e.stopPropagation()}>
                                <IconButton
                                    inInput
                                    icon={shown ? 'visibility_off' : 'visibility'}
                                    label={shown ? t('limits.passwordHide') : t('limits.passwordShow')}
                                    onClick={() => setShown(!shown)}
                                />
                            </div>
                        </div>
                        {/* The buttons and the dialog leave the check box as it is. */}
                        <div className='-mr-2.5 flex shrink-0' onClick={e => e.stopPropagation()}>
                            <IconButton
                                icon='key'
                                label={t('limits.passwordGenerate')}
                                aria-haspopup='dialog'
                                onClick={() => setGenerating(true)}
                            />
                            <IconButton
                                icon={state === 'copied' ? 'check' : 'content_copy'}
                                label={t('limits.passwordCopy')}
                                disabled={value.password === ''}
                                onClick={copy}
                            />
                            {generating && (
                                <PasswordGeneratorDialog
                                    onApply={password => {
                                        onChange({ on: true, password });
                                        setGenerating(false);
                                    }}
                                    onClose={() => setGenerating(false)}
                                />
                            )}
                        </div>
                    </div>
                    <CopyStatus state={state} />
                </div>
            )}
        </LimitCheck>
    );
}
