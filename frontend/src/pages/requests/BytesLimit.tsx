import { useTranslation } from 'react-i18next';
import { LimitCheck } from '../../components/LimitCheck';
import { INPUT_INLINE } from '../../components/styles';
import { BYTE_UNITS, readBytes, type BytesInput, type ByteUnit } from '../../lib/requestForm';

/** The largest size of one file: a check box, the amount and its unit. */
export function BytesLimit({
    label,
    value,
    onChange,
    required,
    submitted,
    unchanged,
    tooLarge,
    max,
    serverError,
}: {
    label: string;
    value: BytesInput;
    onChange: (value: BytesInput) => void;
    required: boolean;
    submitted: boolean;
    /** The value is the one that is in force, whose problem is not an error of the user. */
    unchanged: boolean;
    /** The largest size that may be set, and what a larger one is answered with. */
    max: number;
    tooLarge: string;
    /** Why the server refused the value. */
    serverError: string | null;
}) {
    const { t } = useTranslation();
    const wrong = (required || value.on) && !unchanged && readBytes(value, max) === null;
    const error =
        wrong && (value.amount !== '' || submitted)
            ? readBytes(value) === null
                ? t('requests.form.bytesInvalid')
                : tooLarge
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
                        inputMode='decimal'
                        autoComplete='off'
                        maxLength={9}
                        className={`${INPUT_INLINE} w-18 text-right`}
                        aria-labelledby={labelId}
                        aria-describedby={errorId}
                        aria-invalid={error !== null || undefined}
                        value={value.amount}
                        onChange={e =>
                            onChange({ ...value, on: true, amount: e.currentTarget.value.replace(/[^\d.]/g, '') })
                        }
                    />
                    <select
                        className={INPUT_INLINE}
                        aria-label={t('requests.form.bytesUnit')}
                        value={value.unit}
                        onChange={e => onChange({ ...value, on: true, unit: e.currentTarget.value as ByteUnit })}
                    >
                        {Object.keys(BYTE_UNITS).map(u => (
                            <option key={u} value={u}>
                                {u}
                            </option>
                        ))}
                    </select>
                </>
            )}
        </LimitCheck>
    );
}
