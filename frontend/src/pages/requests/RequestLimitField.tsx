import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { RadioGroup } from '../../components/Field';
import { INPUT } from '../../components/styles';
import { BYTE_UNITS, type ByteUnit, type RequestLimitInput } from '../../lib/requestForm';

type Mode = RequestLimitInput['mode'];

/**
 * A limit of a link (the number of files, or the size of one file): the
 * first option (the site default or the current value), a value to type
 * and, when allowed, no limit.
 */
export function RequestLimitField({
    kind,
    legend,
    name,
    value,
    onChange,
    first,
    allowUnlimited,
    error,
}: {
    kind: 'files' | 'bytes';
    legend: string;
    name: string;
    value: RequestLimitInput;
    onChange: (v: RequestLimitInput) => void;
    /** The first option: its mode and its label. */
    first: { mode: 'default' | 'keep'; label: string };
    allowUnlimited: boolean;
    error?: string | null;
}) {
    const { t } = useTranslation();
    const errorId = useId();
    const options: { value: Mode; label: string }[] = [
        { value: first.mode, label: first.label },
        { value: 'value', label: kind === 'files' ? t('requests.form.filesValue') : t('requests.form.bytesValue') },
    ];
    if (allowUnlimited || value.mode === 'unlimited') {
        options.push({ value: 'unlimited', label: t('limits.unlimited') });
    }
    return (
        <div>
            <RadioGroup<Mode>
                legend={legend}
                name={name}
                inline
                value={value.mode}
                onChange={mode => onChange({ ...value, mode })}
                options={options}
            />
            {value.mode === 'value' && (
                <div className='mt-2 flex max-w-xs items-center gap-2'>
                    <input
                        aria-label={kind === 'files' ? t('requests.form.filesAmount') : t('requests.form.bytesAmount')}
                        inputMode={kind === 'files' ? 'numeric' : 'decimal'}
                        className={INPUT}
                        value={value.amount}
                        aria-invalid={error ? true : undefined}
                        aria-describedby={error ? errorId : undefined}
                        onChange={e =>
                            onChange({
                                ...value,
                                amount:
                                    kind === 'files'
                                        ? e.currentTarget.value.replace(/\D/g, '')
                                        : e.currentTarget.value.replace(/[^\d.]/g, ''),
                            })
                        }
                    />
                    {kind === 'files' ? (
                        <span className='shrink-0 text-sm text-muted'>{t('requests.form.filesUnit')}</span>
                    ) : (
                        <select
                            aria-label={t('requests.form.bytesUnit')}
                            className={`${INPUT} w-28`}
                            value={value.unit}
                            onChange={e => onChange({ ...value, unit: e.currentTarget.value as ByteUnit })}
                        >
                            {Object.keys(BYTE_UNITS).map(u => (
                                <option key={u} value={u}>
                                    {u}
                                </option>
                            ))}
                        </select>
                    )}
                </div>
            )}
            {error && (
                <p id={errorId} className='mt-1 text-xs font-medium text-danger'>
                    {error}
                </p>
            )}
        </div>
    );
}
