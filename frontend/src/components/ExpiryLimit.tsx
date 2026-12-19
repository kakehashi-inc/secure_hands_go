import { useTranslation } from 'react-i18next';
import { useNow } from '../hooks/useNow';
import {
    readExpiry,
    withExpiryUnit,
    type ExpiryInput,
    type ExpiryInputProblem,
    type ExpiryUnit,
} from '../lib/limitInput';
import { maxExpiryDays, type UploadPolicy } from '../lib/uploadSettings';
import { DateTimeField, DateTimeNote } from './DateTimeField';
import { LimitCheck } from './LimitCheck';
import { INPUT_INLINE } from './styles';

/**
 * The expiry: a check box, and the number of days or a date and time, as
 * the unit to the right says. An empty value is an error only after
 * submitted.
 */
export function ExpiryLimit({
    value,
    onChange,
    policy,
    timeZone,
    submitted,
    required = !policy.allow_no_expiry,
    unchanged = false,
    serverError = null,
}: {
    value: ExpiryInput;
    onChange: (value: ExpiryInput) => void;
    policy: UploadPolicy;
    /** The IANA time zone that a date is read in. */
    timeZone: string;
    submitted: boolean;
    /** The expiry cannot be turned off; as the policy says unless given. */
    required?: boolean;
    /** The value is the one that is in force, whose problem is not an error of the user. */
    unchanged?: boolean;
    /** Why the server refused the value. */
    serverError?: string | null;
}) {
    const { t } = useTranslation();
    const now = useNow();
    const read = readExpiry(value, policy, timeZone, now);
    const problemText = (p: ExpiryInputProblem): string | null => {
        switch (p) {
            case 'days':
                return value.days !== '' || submitted
                    ? t('limits.outOfRange', { min: 1, max: maxExpiryDays(policy) })
                    : null;
            case 'empty':
                return submitted ? t('dateInput.dateInvalid') : null;
            case 'tooSoon':
                return t('limits.tooSoon');
            case 'tooLate':
                return t('limits.tooLate', { count: maxExpiryDays(policy) });
            default:
                // The date and time input says it itself.
                return null;
        }
    };
    const error = (typeof read === 'string' && !unchanged ? problemText(read) : null) ?? serverError;
    return (
        <LimitCheck
            label={t('limits.expiry')}
            checked={value.on}
            onChecked={on => onChange({ ...value, on })}
            required={required}
            error={error}
        >
            {({ labelId, errorId }) => (
                <>
                    {value.unit === 'days' ? (
                        <input
                            inputMode='numeric'
                            autoComplete='off'
                            maxLength={5}
                            className={`${INPUT_INLINE} w-16 text-right`}
                            aria-labelledby={labelId}
                            aria-describedby={errorId}
                            aria-invalid={error !== null || undefined}
                            value={value.days}
                            onChange={e =>
                                onChange({ ...value, on: true, days: e.currentTarget.value.replace(/\D/g, '') })
                            }
                        />
                    ) : (
                        <DateTimeField
                            legend={t('limits.expiryDate')}
                            hideLegend
                            hideZone
                            value={value.date}
                            onChange={date => onChange({ ...value, on: true, date })}
                            timeZone={timeZone}
                            describedBy={errorId}
                        />
                    )}
                    <select
                        className={`${INPUT_INLINE} field-sizing-content`}
                        aria-label={t('limits.expiryUnit')}
                        value={value.unit}
                        onChange={e =>
                            onChange({
                                ...withExpiryUnit(value, e.currentTarget.value as ExpiryUnit, policy, timeZone, now),
                                on: true,
                            })
                        }
                    >
                        <option value='days'>{t('limits.unitDays', { count: Number(value.days) })}</option>
                        <option value='date'>{t('limits.customDate')}</option>
                    </select>
                    {value.unit === 'date' && (
                        <p aria-hidden='true' className='w-0 min-w-full text-sm text-muted'>
                            <DateTimeNote timeZone={timeZone} value={value.date} />
                        </p>
                    )}
                </>
            )}
        </LimitCheck>
    );
}
