import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { Scope } from '../api/types';
import { scopeKey } from '../lib/labels';
import { Checkbox } from './Field';

/** Check boxes of the scopes in choices; value holds the checked ones. children go above them. */
export function ScopeChecks({
    legend,
    choices,
    value,
    onChange,
    error,
    children,
}: {
    legend: string;
    choices: readonly Scope[];
    value: readonly Scope[];
    onChange: (value: Scope[]) => void;
    error?: string | null;
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const toggle = (scope: Scope, on: boolean) => onChange(choices.filter(s => (s === scope ? on : value.includes(s))));
    return (
        <fieldset aria-invalid={error ? true : undefined}>
            <legend className='mb-2 text-base font-medium'>{legend}</legend>
            {children !== undefined && <div className='mb-4'>{children}</div>}
            <div className='grid gap-x-6 gap-y-3 sm:grid-cols-2 lg:grid-cols-3'>
                {choices.map(s => (
                    <Checkbox
                        key={s}
                        label={t(`scopes.${scopeKey(s)}`)}
                        description={<code className='font-mono'>{s}</code>}
                        beside
                        checked={value.includes(s)}
                        onChange={e => toggle(s, e.currentTarget.checked)}
                    />
                ))}
            </div>
            {error && <p className='mt-1 text-sm font-medium text-danger'>{error}</p>}
        </fieldset>
    );
}
