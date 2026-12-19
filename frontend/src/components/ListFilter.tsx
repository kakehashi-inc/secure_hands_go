import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { SearchField } from './SearchField';
import { CHECK, CONTROL_HEIGHT } from './styles';

/** The filter of an administration list: a keyword and the deleted rows. */
export interface ListFilterValue {
    q: string;
    deleted: boolean;
}

/** The search, the "show deleted" switch and the action of an administration list in one line. */
export function ListFilter({
    value,
    onChange,
    searchLabel,
    action,
}: {
    value: ListFilterValue;
    onChange: (value: ListFilterValue) => void;
    searchLabel: string;
    action: ReactNode;
}) {
    const { t } = useTranslation();
    return (
        <div className='mb-4 flex flex-wrap items-center gap-x-6 gap-y-3'>
            <SearchField value={value.q} onChange={q => onChange({ ...value, q })} label={searchLabel} />
            <label className={`flex ${CONTROL_HEIGHT} items-center gap-2.5 text-base`}>
                <input
                    type='checkbox'
                    className={CHECK}
                    checked={value.deleted}
                    onChange={e => onChange({ ...value, deleted: e.currentTarget.checked })}
                />
                {t('admin.showDeleted')}
            </label>
            <div className='ml-auto'>{action}</div>
        </div>
    );
}
