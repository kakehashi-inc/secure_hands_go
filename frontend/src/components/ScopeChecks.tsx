import { useTranslation } from 'react-i18next';
import type { Scope } from '../api/types';
import { scopeKey } from '../lib/labels';
import { Checkbox } from './Field';

/** Check boxes of the scopes in choices; value holds the checked ones. */
export function ScopeChecks({
    legend,
    choices,
    value,
    onChange,
    error,
}: {
    legend: string;
    choices: readonly Scope[];
    value: readonly Scope[];
    onChange: (value: Scope[]) => void;
    error?: string | null;
}) {
    const { t } = useTranslation();
    const toggle = (scope: Scope, on: boolean) => onChange(choices.filter(s => (s === scope ? on : value.includes(s))));
    return (
        <fieldset aria-invalid={error ? true : undefined}>
            <legend className='mb-2 text-sm font-medium'>{legend}</legend>
            <div className='grid gap-2 sm:grid-cols-2'>
                {choices.map(s => (
                    <Checkbox
                        key={s}
                        label={t(`scopes.${scopeKey(s)}`)}
                        description={<code className='font-mono'>{s}</code>}
                        checked={value.includes(s)}
                        onChange={e => toggle(s, e.currentTarget.checked)}
                    />
                ))}
            </div>
            {error && <p className='mt-1 text-xs font-medium text-danger'>{error}</p>}
        </fieldset>
    );
}
