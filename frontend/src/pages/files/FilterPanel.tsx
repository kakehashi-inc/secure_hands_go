import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, isApiError } from '../../api/client';
import type { FileType, UserLookup } from '../../api/types';
import { Button } from '../../components/Button';
import { DateField } from '../../components/DateField';
import { Dialog } from '../../components/Dialog';
import { Checkbox, EMAIL_INPUT, SelectField, TextField } from '../../components/Field';
import { errorMessage } from '../../lib/errors';
import { parseIsoDate } from '../../lib/calendar';
import { clearConditions, ENCRYPTIONS, FILE_TYPES, type Encryption, type FileFilters } from '../../lib/fileQuery';
import { useMe } from '../../session/session';
import type { GroupOption } from './LimitFields';

/** The size fields are in MiB. */
const MIB = 1_048_576;

type Tri = '' | 'true' | 'false';

function triOf(v: boolean | null): Tri {
    return v === null ? '' : v ? 'true' : 'false';
}

function boolOf(v: Tri): boolean | null {
    return v === '' ? null : v === 'true';
}

function TriField({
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
        <SelectField label={label} value={triOf(value)} onChange={e => onChange(boolOf(e.currentTarget.value as Tri))}>
            <option value=''>{t('filters.any')}</option>
            <option value='true'>{yes}</option>
            <option value='false'>{no}</option>
        </SelectField>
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
function PersonField({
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
        <div className='space-y-2'>
            {id !== null ? (
                <div className='flex flex-wrap items-center gap-2 text-sm'>
                    <span className='font-medium'>{label}:</span>
                    <span className='break-all'>{known ?? t('filters.userId', { id })}</span>
                    <Button size='sm' variant='ghost' onClick={() => onChange(null, null)}>
                        {t('filters.clear')}
                    </Button>
                </div>
            ) : (
                <div className='flex items-end gap-2'>
                    <TextField
                        label={label}
                        {...EMAIL_INPUT}
                        value={email}
                        onChange={e => setEmail(e.currentTarget.value)}
                        onKeyDown={e => {
                            if (e.key === 'Enter') {
                                e.preventDefault();
                                void find();
                            }
                        }}
                        error={error}
                        fieldClassName='min-w-0 flex-1'
                        description={t('filters.byEmail')}
                    />
                    <Button className='mb-5' busy={busy} onClick={() => void find()}>
                        {t('filters.find')}
                    </Button>
                </div>
            )}
        </div>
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
    onClose,
}: {
    open: boolean;
    filters: FileFilters;
    groups: readonly GroupOption[];
    /** The names of the users that the page knows, by id. */
    names: ReadonlyMap<number, string>;
    /** Receives the conditions and the names of the users that it found. */
    onApply: (f: FileFilters, names: ReadonlyMap<number, string>) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const me = useMe();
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
            wide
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
            <div className='grid gap-4 sm:grid-cols-2'>
                <div className='space-y-2'>
                    <SelectField
                        label={t('filters.expiry')}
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
                    </SelectField>
                    {expiryMode === 'within' && (
                        <TextField
                            label={t('filters.withinDays')}
                            inputMode='numeric'
                            value={text.within}
                            onChange={e => setText(x => ({ ...x, within: e.currentTarget.value }))}
                            error={errors.within}
                        />
                    )}
                </div>
                <TriField
                    label={t('filters.password')}
                    value={draft.has_password}
                    onChange={v => set({ has_password: v })}
                    yes={t('filters.yes')}
                    no={t('filters.no')}
                />
                <div className='space-y-2'>
                    <SelectField
                        label={t('filters.downloadLimit')}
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
                    </SelectField>
                    {limitMode === 'lte' && (
                        <TextField
                            label={t('filters.remainingCount')}
                            inputMode='numeric'
                            value={text.remaining}
                            onChange={e => setText(x => ({ ...x, remaining: e.currentTarget.value }))}
                            error={errors.remaining}
                        />
                    )}
                </div>
                <TriField
                    label={t('filters.downloaded')}
                    value={draft.downloaded}
                    onChange={v => set({ downloaded: v })}
                    yes={t('filters.downloadedYes')}
                    no={t('filters.downloadedNo')}
                />
                <TriField
                    label={t('filters.inactive')}
                    value={draft.inactive}
                    onChange={v => set({ inactive: v })}
                    yes={t('filters.inactiveYes')}
                    no={t('filters.inactiveNo')}
                />
                <TriField
                    label={t('filters.hotlink')}
                    value={draft.has_hotlink}
                    onChange={v => set({ has_hotlink: v })}
                    yes={t('filters.yes')}
                    no={t('filters.no')}
                />
                <fieldset>
                    <legend className='mb-1 text-sm font-medium'>{t('filters.encryption')}</legend>
                    <div className='flex flex-wrap gap-x-4 gap-y-2'>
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
                </fieldset>
                <fieldset>
                    <legend className='mb-1 text-sm font-medium'>{t('filters.type')}</legend>
                    <div className='flex flex-wrap gap-x-4 gap-y-2'>
                        {FILE_TYPES.map((v: FileType) => (
                            <Checkbox
                                key={v}
                                label={t(`files.types.${v}`)}
                                checked={draft.type.includes(v)}
                                onChange={e => set({ type: toggle(draft.type, v, e.currentTarget.checked) })}
                            />
                        ))}
                    </div>
                </fieldset>
                <TextField
                    label={t('filters.sizeMin')}
                    inputMode='decimal'
                    value={text.sizeMin}
                    onChange={e => setText(x => ({ ...x, sizeMin: e.currentTarget.value }))}
                    error={errors.sizeMin}
                />
                <TextField
                    label={t('filters.sizeMax')}
                    inputMode='decimal'
                    value={text.sizeMax}
                    onChange={e => setText(x => ({ ...x, sizeMax: e.currentTarget.value }))}
                    error={errors.sizeMax}
                />
                <DateField
                    label={t('filters.uploadedFrom')}
                    value={draft.uploaded_from ?? ''}
                    onChange={v => set({ uploaded_from: v.trim() === '' ? null : v.trim() })}
                    timeZone={me.timezone}
                />
                <DateField
                    label={t('filters.uploadedTo')}
                    value={draft.uploaded_to ?? ''}
                    onChange={v => set({ uploaded_to: v.trim() === '' ? null : v.trim() })}
                    timeZone={me.timezone}
                />
                {showOwner && (
                    <PersonField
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
                    <SelectField
                        label={t('filters.ownerGroup')}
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
                    </SelectField>
                )}
                <PersonField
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
            </div>
            <p className='text-xs text-muted'>{t('filters.datesNote', { zone: me.timezone })}</p>
        </Dialog>
    );
}
