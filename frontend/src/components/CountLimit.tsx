import { useId, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { wholeNumber, type CountInput } from '../lib/limitInput';
import { LimitCheck } from './LimitCheck';
import { CONTROL_HEIGHT, INPUT_INLINE } from './styles';

/**
 * A limit that is a whole number from 1 to max: a check box, the number and
 * its unit. An empty value is an error only after submitted.
 */
export function CountLimit({
    label,
    value,
    onChange,
    max,
    unit,
    required = false,
    submitted,
    unchanged = false,
    serverError = null,
}: {
    label: ReactNode;
    value: CountInput;
    onChange: (value: CountInput) => void;
    max: number;
    unit: ReactNode;
    required?: boolean;
    submitted: boolean;
    /** The value is the one that is in force, whose problem is not an error of the user. */
    unchanged?: boolean;
    /** Why the server refused the value. */
    serverError?: string | null;
}) {
    const { t } = useTranslation();
    const unitId = useId();
    const wrong = (required || value.on) && wholeNumber(value.count, 1, max) === null;
    const error =
        wrong && !unchanged && (value.count !== '' || submitted)
            ? t('limits.outOfRange', { min: 1, max })
            : serverError;
    return (
        <LimitCheck
            label={label}
            checked={value.on}
            onChecked={on => onChange({ ...value, on })}
            required={required}
            error={error}
        >
            {({ labelId, errorId }) => (
                <>
                    <input
                        inputMode='numeric'
                        autoComplete='off'
                        maxLength={7}
                        className={`${INPUT_INLINE} w-18 text-right`}
                        aria-labelledby={`${labelId} ${unitId}`}
                        aria-describedby={errorId}
                        aria-invalid={error !== null || undefined}
                        value={value.count}
                        onChange={e => onChange({ on: true, count: e.currentTarget.value.replace(/\D/g, '') })}
                    />
                    <span id={unitId} className={`flex ${CONTROL_HEIGHT} items-center`}>
                        {unit}
                    </span>
                </>
            )}
        </LimitCheck>
    );
}
