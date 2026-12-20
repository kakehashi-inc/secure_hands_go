import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import type { FileType, UserLookup } from '../../api/types';
import { Button } from '../../components/Button';
import { DateField } from '../../components/DateField';
import { Dialog } from '../../components/Dialog';
import { Checkbox, EMAIL_INPUT } from '../../components/Field';
import { FieldRow } from '../../components/FieldRow';
import { FormRows } from '../../components/FormRows';
import type { GroupOption } from '../../components/OwnerRow';
import { RangeFields } from '../../components/RangeFields';
import { Segmented } from '../../components/Segmented';
import { CONTROL_HEIGHT, INPUT, INPUT_INLINE } from '../../components/styles';
import { isEnterCommand } from '../../lib/enterKey';
import { errorMessage } from '../../lib/errors';
import { parseIsoDate } from '../../lib/calendar';
import { clearConditions, ENCRYPTIONS, FILE_TYPES, type Encryption, type FileFilters } from '../../lib/fileQuery';
import { useMe } from '../../session/session';

/** The size fields are in MiB. */
const MIB = 1_048_576;

type Tri = '' | 'true' | 'false';

function triOf(v: boolean | null): Tri {
    return v === null ? '' : v ? 'true' : 'false';
}

function boolOf(v: Tri): boolean | null {
    return v === '' ? null : v === 'true';
}

/** A row that asks for files with or without something, or either. */
function TriRow({
    label,
    value,
    onChange,
    yes,
    no,
}: {
    label: string;
    value: boolean | null;
    onChange: (v: boolean | null) => void;
    yes: string;
    no: string;
}) {
    const { t } = useTranslation();
    return (
        <FieldRow role='radiogroup' label={label}>
            <Segmented<Tri>
                value={triOf(value)}
                options={[
                    { value: '', label: t('filters.any') },
                    { value: 'true', label: yes },
                    { value: 'false', label: no },
                ]}
                onChange={v => onChange(boolOf(v))}
            />
        </FieldRow>
    );
}

/** The number N of the choice at its left. It looks unused while that choice is not taken. */
function ChoiceNumber({
    label,
    value,
    on,
    onChange,
}: {
    label: string;
    value: string;
    on: boolean;
    onChange: (text: string) => void;
}) {
    return (
        <span data-off={on ? undefined : ''}>
            <input
                className={`${INPUT_INLINE} w-24 text-right`}
                inputMode='numeric'
                autoComplete='off'
                maxLength={7}
                aria-label={label}
                placeholder='N'
                value={value}
                onChange={e => onChange(e.currentTarget.value.replace(/\D/g, ''))}
            />
        </span>
    );
}

/** An error below the controls of a row. */
function RowError({ children }: { children: string | null }) {
    return children === null ? null : (
        <p role='alert' className='mt-1 text-sm font-medium text-danger'>
            {children}
        </p>
    );
}

function toggle<T>(list: readonly T[], v: T, on: boolean): T[] {
    const rest = list.filter(x => x !== v);
    return on ? [...rest, v] : rest;
}

/** Reads a positive integer field, or null when it is empty or not one. */
function intOf(s: string, min: number, max: number): number | null {
    if (!/^\d+$/.test(s.trim())) {
        return null;
    }
    const n = Number(s.trim());
    return n >= min && n <= max ? n : null;
}

/** A user chosen by email address: the address is checked with the server and only the id is kept. */
function PersonRow({
    label,
    id,
    known,
    onChange,
}: {
    label: string;
    id: number | null;
    /** The name of id when the page knows it. */
    known: string | null;
    onChange: (id: number | null, name: string | null) => void;
}) {
    const { t } = useTranslation();
    const fieldId = useId();
    const [email, setEmail] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const find = async () => {
        if (email.trim() === '') {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const u = await api<UserLookup>('/users/lookup', { query: { email: email.trim() } });
            onChange(u.id, `${u.display_name} (${u.email})`);
            setEmail('');
        } catch (e) {
            setError(isApiError(e, 'not_found') ? t('filters.userNotFound') : errorMessage(t, e));
        } finally {
            setBusy(false);
        }
    };
    return (
        <FieldRow label={label} htmlFor={id === null ? fieldId : undefined}>
            {id !== null ? (
                <div className={`flex ${CONTROL_HEIGHT} flex-wrap items-center gap-x-2`}>
                    <span className='wrap-anywhere'>{known ?? t('filters.userId', { id })}</span>
                    <Button size='sm' variant='ghost' onClick={() => onChange(null, null)}>
                        {t('filters.clear')}
                    </Button>
                </div>
            ) : (
                <>
                    <div className='flex gap-2'>
                        <input
                            id={fieldId}
                            {...EMAIL_INPUT}
                            className={`${INPUT} min-w-0 flex-1 sm:max-w-sm`}
                            placeholder={t('security.email')}
                            value={email}
                            aria-invalid={error !== null || undefined}
                            aria-describedby={error !== null ? `${fieldId}-err` : undefined}
                            onChange={e => setEmail(e.currentTarget.value)}
                            onKeyDown={e => {
                                if (isEnterCommand(e)) {
                                    e.preventDefault();
                                    void find();
                                }
                            }}
                        />
                        <Button busy={busy} onClick={() => void find()}>
                            {t('filters.find')}
                        </Button>
                    </div>
                    {error !== null && (
                        <p id={`${fieldId}-err`} className='mt-1 text-sm font-medium text-danger'>
                            {error}
                        </p>
                    )}
                </>
            )}
        </FieldRow>
    );
}

/**
 * The detailed conditions of the file list in a dialog (a full-screen
 * sheet on narrow screens). The conditions apply when "Apply" is pressed.
 */
export function FilterPanel({
    open,
    filters,
    groups,
    names,
    onApply,
    onOpenSaved,
    onClose,
}: {
    open: boolean;
    filters: FileFilters;
    groups: readonly GroupOption[];
    /** The names of the users that the page knows, by id. */
    names: ReadonlyMap<number, string>;
    /** Receives the conditions and the names of the users that it found. */
    onApply: (f: FileFilters, names: ReadonlyMap<number, string>) => void;
    /** Opens the saved conditions instead. */
    onOpenSaved: () => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
    const groupFieldId = useId();
    const [draft, setDraft] = useState(filters);
    const [known, setKnown] = useState(names);
    const [text, setText] = useState(() => ({
        within: filters.expires_within_days === null ? '' : String(filters.expires_within_days),
        remaining: filters.remaining_lte === null ? '' : String(filters.remaining_lte),
        sizeMin: filters.size_min === null ? '' : String(Math.round((filters.size_min / MIB) * 100) / 100),
        sizeMax: filters.size_max === null ? '' : String(Math.round((filters.size_max / MIB) * 100) / 100),
    }));
    const set = (patch: Partial<FileFilters>) => setDraft(d => ({ ...d, ...patch }));

    const expiryMode = draft.expires_within_days !== null || text.within !== '' ? 'within' : triOf(draft.has_expiry);
    const limitMode = draft.remaining_lte !== null || text.remaining !== '' ? 'lte' : triOf(draft.has_download_limit);
    const sizeOf = (s: string) => {
        const v = Number(s.trim());
        return s.trim() === '' || !Number.isFinite(v) || v < 0 ? null : Math.round(v * MIB);
    };
    const errors = {
        within: expiryMode === 'within' && intOf(text.within, 1, 365) === null ? t('filters.withinRange') : null,
        remaining:
            limitMode === 'lte' && intOf(text.remaining, 1, 1_000_000) === null ? t('filters.remainingRange') : null,
        sizeMin: text.sizeMin.trim() !== '' && sizeOf(text.sizeMin) === null ? t('filters.sizeInvalid') : null,
        sizeMax: text.sizeMax.trim() !== '' && sizeOf(text.sizeMax) === null ? t('filters.sizeInvalid') : null,
        dates:
            (draft.uploaded_from !== null && parseIsoDate(draft.uploaded_from) === null) ||
            (draft.uploaded_to !== null && parseIsoDate(draft.uploaded_to) === null),
    };
    const valid = !errors.within && !errors.remaining && !errors.sizeMin && !errors.sizeMax && !errors.dates;

    const apply = () => {
        onApply(
            {
                ...draft,
                expires_within_days: expiryMode === 'within' ? intOf(text.within, 1, 365) : null,
                remaining_lte: limitMode === 'lte' ? intOf(text.remaining, 1, 1_000_000) : null,
                size_min: sizeOf(text.sizeMin),
                size_max: sizeOf(text.sizeMax),
            },
            known
        );
    };

    const showOwner = draft.scope === 'all' || draft.scope === 'group' || draft.scope === 'others';
    return (
        <Dialog
            open={open}
            size='lg'
            title={t('filters.title')}
            onClose={onClose}
            onSubmit={e => {
                e.preventDefault();
                if (valid) {
                    apply();
                }
            }}
            footer={
                <>
                    <Button
                        variant='ghost'
                        className='mr-auto'
                        onClick={() => {
                            setDraft(clearConditions(draft));
                            setText({ within: '', remaining: '', sizeMin: '', sizeMax: '' });
                        }}
                    >
                        {t('filters.clearAll')}
                    </Button>
                    <Button onClick={onClose}>{t('common.cancel')}</Button>
                    <Button variant='primary' type='submit' disabled={!valid}>
                        {t('filters.apply')}
                    </Button>
                </>
            }
        >
            <Button icon='bookmarks' onClick={onOpenSaved}>
                {t('savedFilters.open')}
            </Button>
            <FormRows>
                <FieldRow label={t('files.columns.uploaded')}>
                    <RangeFields
                        kind='date'
                        from={
                            <DateField
                                label={t('filters.uploadedFrom')}
                                hideLabel
                                value={draft.uploaded_from ?? ''}
                                onChange={v => set({ uploaded_from: v.trim() === '' ? null : v.trim() })}
                                timeZone={me.timezone}
                            />
                        }
                        to={
                            <DateField
                                label={t('filters.uploadedTo')}
                                hideLabel
                                value={draft.uploaded_to ?? ''}
                                onChange={v => set({ uploaded_to: v.trim() === '' ? null : v.trim() })}
                                timeZone={me.timezone}
                            />
                        }
                    />
                    <p className='mt-1 text-sm text-muted'>{t('filters.datesNote', { zone: me.timezone })}</p>
                </FieldRow>
                <FieldRow label={t('filters.type')}>
                    <div className='flex flex-wrap gap-x-5 gap-y-2 sm:pt-2.5'>
                        {FILE_TYPES.map((v: FileType) => (
                            <Checkbox
                                key={v}
                                label={t(`files.types.${v}`)}
                                checked={draft.type.includes(v)}
                                onChange={e => set({ type: toggle(draft.type, v, e.currentTarget.checked) })}
                            />
                        ))}
                    </div>
                </FieldRow>
                <FieldRow label={t('filters.expiry')}>
                    <div className='flex flex-wrap items-center gap-2'>
                        <select
                            className={INPUT_INLINE}
                            aria-label={t('filters.expiry')}
                            value={expiryMode}
                            onChange={e => {
                                const v = e.currentTarget.value;
                                setText(x => ({ ...x, within: v === 'within' ? x.within || '7' : '' }));
                                set({
                                    has_expiry: v === 'true' ? true : v === 'false' ? false : null,
                                    expires_within_days: v === 'within' ? (intOf(text.within, 1, 365) ?? 7) : null,
                                });
                            }}
                        >
                            <option value=''>{t('filters.any')}</option>
                            <option value='true'>{t('filters.hasExpiry')}</option>
                            <option value='false'>{t('filters.noExpiry')}</option>
                            <option value='within'>{t('filters.expiresWithin')}</option>
                        </select>
                        <ChoiceNumber
                            label={t('filters.withinDays')}
                            value={text.within}
                            on={expiryMode === 'within'}
                            onChange={within => {
                                setText(x => ({ ...x, within }));
                                set({ has_expiry: null, expires_within_days: intOf(within, 1, 365) });
                            }}
                        />
                    </div>
                    <RowError>{errors.within}</RowError>
                </FieldRow>
                <FieldRow label={t('filters.downloadLimit')}>
                    <div className='flex flex-wrap items-center gap-2'>
                        <select
                            className={INPUT_INLINE}
                            aria-label={t('filters.downloadLimit')}
                            value={limitMode}
                            onChange={e => {
                                const v = e.currentTarget.value;
                                setText(x => ({ ...x, remaining: v === 'lte' ? x.remaining || '1' : '' }));
                                set({
                                    has_download_limit: v === 'true' ? true : v === 'false' ? false : null,
                                    remaining_lte: v === 'lte' ? (intOf(text.remaining, 1, 1_000_000) ?? 1) : null,
                                });
                            }}
                        >
                            <option value=''>{t('filters.any')}</option>
                            <option value='true'>{t('filters.hasLimit')}</option>
                            <option value='false'>{t('filters.noLimit')}</option>
                            <option value='lte'>{t('filters.remainingLte')}</option>
                        </select>
                        <ChoiceNumber
                            label={t('filters.remainingCount')}
                            value={text.remaining}
                            on={limitMode === 'lte'}
                            onChange={remaining => {
                                setText(x => ({ ...x, remaining }));
                                set({ has_download_limit: null, remaining_lte: intOf(remaining, 1, 1_000_000) });
                            }}
                        />
                    </div>
                    <RowError>{errors.remaining}</RowError>
                </FieldRow>
                <FieldRow label={t('files.columns.size')}>
                    <div className='flex flex-wrap items-center gap-2'>
                        <input
                            className={`${INPUT_INLINE} w-24 text-right`}
                            inputMode='decimal'
                            autoComplete='off'
                            aria-label={t('filters.sizeMin')}
                            aria-invalid={errors.sizeMin !== null || undefined}
                            value={text.sizeMin}
                            onChange={e => setText(x => ({ ...x, sizeMin: e.currentTarget.value }))}
                        />
                        <span aria-hidden='true'>-</span>
                        <input
                            className={`${INPUT_INLINE} w-24 text-right`}
                            inputMode='decimal'
                            autoComplete='off'
                            aria-label={t('filters.sizeMax')}
                            aria-invalid={errors.sizeMax !== null || undefined}
                            value={text.sizeMax}
                            onChange={e => setText(x => ({ ...x, sizeMax: e.currentTarget.value }))}
                        />
                        <span>MiB</span>
                    </div>
                    <RowError>{errors.sizeMin ?? errors.sizeMax}</RowError>
                </FieldRow>
                <TriRow
                    label={t('filters.downloaded')}
                    value={draft.downloaded}
                    onChange={v => set({ downloaded: v })}
                    yes={t('filters.downloadedYes')}
                    no={t('filters.downloadedNo')}
                />
                <TriRow
                    label={t('filters.password')}
                    value={draft.has_password}
                    onChange={v => set({ has_password: v })}
                    yes={t('filters.yes')}
                    no={t('filters.no')}
                />
                <TriRow
                    label={t('filters.hotlink')}
                    value={draft.has_hotlink}
                    onChange={v => set({ has_hotlink: v })}
                    yes={t('filters.yes')}
                    no={t('filters.no')}
                />
                <TriRow
                    label={t('filters.inactive')}
                    value={draft.inactive}
                    onChange={v => set({ inactive: v })}
                    yes={t('filters.inactiveYes')}
                    no={t('filters.inactiveNo')}
                />
                <FieldRow label={t('filters.encryption')}>
                    <div className='flex flex-wrap gap-x-5 gap-y-2 sm:pt-2.5'>
                        {ENCRYPTIONS.map((v: Encryption) => (
                            <Checkbox
                                key={v}
                                label={t(`filters.encryptions.${v}`)}
                                checked={draft.encryption.includes(v)}
                                onChange={e =>
                                    set({ encryption: toggle(draft.encryption, v, e.currentTarget.checked) })
                                }
                            />
                        ))}
                    </div>
                </FieldRow>
                {showOwner && (
                    <PersonRow
                        label={t('filters.owner')}
                        id={draft.owner_user_id}
                        known={draft.owner_user_id === null ? null : (known.get(draft.owner_user_id) ?? null)}
                        onChange={(id, name) => {
                            set({ owner_user_id: id, owner_group_id: id === null ? draft.owner_group_id : null });
                            if (id !== null && name !== null) {
                                setKnown(new Map(known).set(id, name));
                            }
                        }}
                    />
                )}
                {showOwner && groups.length > 0 && (
                    <FieldRow label={t('filters.ownerGroup')} htmlFor={groupFieldId}>
                        <select
                            id={groupFieldId}
                            className={INPUT_INLINE}
                            value={draft.owner_group_id === null ? '' : String(draft.owner_group_id)}
                            onChange={e => {
                                const v = e.currentTarget.value;
                                set({
                                    owner_group_id: v === '' ? null : Number(v),
                                    owner_user_id: v === '' ? draft.owner_user_id : null,
                                });
                            }}
                        >
                            <option value=''>{t('filters.any')}</option>
                            {groups.map(g => (
                                <option key={g.id} value={g.id}>
                                    {g.name}
                                </option>
                            ))}
                        </select>
                    </FieldRow>
                )}
                <PersonRow
                    label={t('filters.uploadedBy')}
                    id={draft.uploaded_by_user_id}
                    known={draft.uploaded_by_user_id === null ? null : (known.get(draft.uploaded_by_user_id) ?? null)}
                    onChange={(id, name) => {
                        set({ uploaded_by_user_id: id });
                        if (id !== null && name !== null) {
                            setKnown(new Map(known).set(id, name));
                        }
                    }}
                />
            </FormRows>
        </Dialog>
    );
}
