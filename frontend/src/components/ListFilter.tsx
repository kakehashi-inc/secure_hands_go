import { useEffect, useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Checkbox } from './Field';
import { INPUT } from './styles';

/** How long typing in a search field waits before the list is read, in milliseconds. */
const SEARCH_DELAY_MS = 300;

/** The filter of an administration list: a keyword and the deleted rows. */
export interface ListFilterValue {
    q: string;
    deleted: boolean;
}

/** The search field and the "show deleted" switch above an administration list. */
export function ListFilter({
    value,
    onChange,
    searchLabel,
}: {
    value: ListFilterValue;
    onChange: (value: ListFilterValue) => void;
    searchLabel: string;
}) {
    const { t } = useTranslation();
    const id = useId();
    const [text, setText] = useState(value.q);
    useEffect(() => {
        if (text === value.q) {
            return;
        }
        const id = window.setTimeout(() => onChange({ ...value, q: text }), SEARCH_DELAY_MS);
        return () => window.clearTimeout(id);
    }, [text, value, onChange]);
    return (
        <div className='mb-4 flex flex-wrap items-center gap-x-6 gap-y-3'>
            <div className='w-full max-w-sm'>
                <label className='sr-only' htmlFor={id}>
                    {searchLabel}
                </label>
                <input
                    id={id}
                    type='search'
                    className={INPUT}
                    placeholder={searchLabel}
                    value={text}
                    onChange={e => setText(e.currentTarget.value)}
                    spellCheck={false}
                    autoCapitalize='none'
                />
            </div>
            <Checkbox
                label={t('admin.showDeleted')}
                checked={value.deleted}
                onChange={e => onChange({ ...value, deleted: e.currentTarget.checked })}
            />
        </div>
    );
}
