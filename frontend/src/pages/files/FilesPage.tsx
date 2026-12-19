import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { Outlet, useLocation, useNavigate, useSearchParams } from 'react-router';
import { api, apiURL } from '../../api/client';
import { useQuery } from '../../api/query';
import type { FileItem, FilePage } from '../../api/types';
import type { OpenUploadState } from '../../components/AppShell';
import { Button } from '../../components/Button';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { Dialog } from '../../components/Dialog';
import { EmptyState } from '../../components/EmptyState';
import { Icon } from '../../components/Icon';
import { InlineAlert } from '../../components/InlineAlert';
import { LoadError, Skeleton, useDelayedFlag } from '../../components/Loading';
import type { MenuItem } from '../../components/Menu';
import { PageHeader } from '../../components/PageHeader';
import { Pager, useCursorPages } from '../../components/Pager';
import { E2ESearchResults } from '../../components/E2ESearchResults';
import { ShareDialog } from '../../components/ShareDialog';
import { chipClass, ICON_BUTTON, INPUT, INPUT_INLINE, POPUP, TAB_LIST, tabClass } from '../../components/styles';
import { useToast } from '../../components/Toast';
import { useDocumentTitle } from '../../hooks/useDocumentTitle';
import { formatBytes, formatUtcOffset } from '../../i18n/format';
import {
    activeConditions,
    chipActive,
    chipsOf,
    clearCondition,
    clearConditions,
    defaultOrder,
    effectiveOrder,
    filtersToQuery,
    keywordProblem,
    parseFilters,
    SORT_KEYS,
    toggleChip,
    type ConditionKey,
    type FileFilters,
    type ListScope,
    type SortKey,
    type SortOrder,
} from '../../lib/fileQuery';
import { fileRights } from '../../lib/fileRights';
import { isReceivedView } from '../../lib/receivedQuery';
import { canSeeReceived } from '../../session/access';
import { hasPermission, useMe } from '../../session/session';
import { DuplicateDialog } from './DuplicateDialog';
import { FileList } from './FileList';
import { FilterPanel } from './FilterPanel';
import { MAX_BULK_FILES, useFileActions, useHiddenFiles } from './fileActions';
import { ReceivedFilesView } from './ReceivedFilesView';
import { SavedFiltersDialog } from './SavedFilters';
import { UploadPanel, useGroupOptions } from './UploadPanel';
import { ViewToggle } from './ViewToggle';

/** How many files a page of the list shows. */
const PAGE_SIZE = 50;
/** How long typing in the keyword field waits before the list is read, in milliseconds. */
const SEARCH_DELAY_MS = 300;

/** The text of a condition of the list for its chip. */
function conditionText(
    t: TFunction,
    f: FileFilters,
    key: ConditionKey,
    names: ReadonlyMap<number, string>,
    groupName: (id: number) => string | null,
    lang: string
): string {
    const yesNo = (v: boolean | null, yes: string, no: string) => (v ? yes : no);
    switch (key) {
        case 'q':
            return t('filters.chip.q', { q: f.q.trim() });
        case 'has_expiry':
            return yesNo(f.has_expiry, t('filters.hasExpiry'), t('filters.noExpiry'));
        case 'expires_within_days':
            return t('filters.chip.within', { count: f.expires_within_days ?? 0 });
        case 'has_password':
            return yesNo(f.has_password, t('filters.chip.password'), t('filters.chip.noPassword'));
        case 'has_download_limit':
            return yesNo(f.has_download_limit, t('filters.hasLimit'), t('filters.noLimit'));
        case 'remaining_lte':
            return t('filters.chip.remaining', { count: f.remaining_lte ?? 0 });
        case 'downloaded':
            return yesNo(f.downloaded, t('filters.downloadedYes'), t('filters.downloadedNo'));
        case 'inactive':
            return yesNo(f.inactive, t('filters.inactiveYes'), t('filters.inactiveNo'));
        case 'encryption':
            return `${t('filters.encryption')}: ${f.encryption.map(e => t(`filters.encryptions.${e}`)).join(', ')}`;
        case 'has_hotlink':
            return yesNo(f.has_hotlink, t('filters.chip.hotlink'), t('filters.chip.noHotlink'));
        case 'owner_user_id':
            return `${t('filters.owner')}: ${names.get(f.owner_user_id ?? 0) ?? t('filters.userId', { id: f.owner_user_id })}`;
        case 'owner_group_id':
            return `${t('filters.ownerGroup')}: ${groupName(f.owner_group_id ?? 0) ?? t('filters.groupId', { id: f.owner_group_id })}`;
        case 'uploaded_by_user_id':
            return `${t('filters.uploadedBy')}: ${names.get(f.uploaded_by_user_id ?? 0) ?? t('filters.userId', { id: f.uploaded_by_user_id })}`;
        case 'type':
            return `${t('filters.type')}: ${f.type.map(v => t(`files.types.${v}`)).join(', ')}`;
        case 'size_min':
            return t('filters.chip.sizeMin', { size: formatBytes(f.size_min ?? 0, lang) });
        case 'size_max':
            return t('filters.chip.sizeMax', { size: formatBytes(f.size_max ?? 0, lang) });
        case 'uploaded_from':
            return t('filters.chip.from', { date: f.uploaded_from });
        case 'uploaded_to':
            return t('filters.chip.to', { date: f.uploaded_to });
    }
    return key;
}

/** The keyword field; the list follows it after a short pause. */
function KeywordField({
    value,
    onChange,
    inputRef,
}: {
    value: string;
    onChange: (q: string) => void;
    inputRef: React.RefObject<HTMLInputElement | null>;
}) {
    const { t } = useTranslation();
    const id = useId();
    const [text, setText] = useState(value);
    const [shown, setShown] = useState(value);
    if (value !== shown) {
        // The keyword changed outside the field (a chip, a saved condition).
        setShown(value);
        setText(value);
    }
    const problem = keywordProblem(text);
    useEffect(() => {
        if (text.trim() === value.trim() || problem !== null) {
            return;
        }
        const timer = window.setTimeout(() => onChange(text), SEARCH_DELAY_MS);
        return () => window.clearTimeout(timer);
    }, [text, value, problem, onChange]);
    return (
        <div className='w-full sm:w-80'>
            <label htmlFor={id} className='sr-only'>
                {t('files.search')}
            </label>
            <div className='relative'>
                <Icon
                    name='search'
                    className='pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-xl text-muted'
                />
                <input
                    ref={inputRef}
                    id={id}
                    type='search'
                    className={`${INPUT} pl-10`}
                    placeholder={t('files.search')}
                    value={text}
                    onChange={e => setText(e.currentTarget.value)}
                    spellCheck={false}
                    autoCapitalize='none'
                    aria-invalid={problem !== null || undefined}
                    aria-describedby={problem !== null ? `${id}-err` : undefined}
                />
            </div>
            {problem !== null && (
                <p id={`${id}-err`} className='mt-1 text-sm font-medium text-danger'>
                    {t(`files.keyword.${problem}`)}
                </p>
            )}
        </div>
    );
}

/** The keyboard shortcuts of the file list. */
function ShortcutsDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
    const { t } = useTranslation();
    const rows: [string, string][] = [
        ['/', t('shortcuts.search')],
        ['?', t('shortcuts.help')],
        ['Esc', t('shortcuts.close')],
    ];
    return (
        <Dialog open={open} title={t('shortcuts.title')} onClose={onClose}>
            <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm'>
                {rows.map(([key, text]) => (
                    <div key={key} className='contents'>
                        <dt>
                            <kbd className='rounded border border-line-strong bg-subtle px-1.5 py-0.5 font-mono text-sm'>
                                {key}
                            </kbd>
                        </dt>
                        <dd>{text}</dd>
                    </div>
                ))}
            </dl>
            <p className='text-sm text-muted'>{t('shortcuts.settingsNote')}</p>
        </Dialog>
    );
}

/**
 * The sent files: the upload panel and the files that the user can see,
 * with the scope tabs, the keyword, the chips of frequent conditions, the
 * detailed and the saved conditions, sorting and the bulk operations. The
 * conditions live in the query of the URL; toggle goes to the right of the
 * heading. A move with the state openUpload scrolls to the upload panel and
 * puts the focus there.
 */
function SentFilesView({ toggle }: { toggle: ReactNode }) {
    const { t, i18n } = useTranslation();
    const me = useMe();
    const toast = useToast();
    const navigate = useNavigate();
    const location = useLocation();
    const [params, setParams] = useSearchParams();
    const filters = parseFilters(params);
    const qs = filtersToQuery(filters);
    const pages = useCursorPages(qs);
    const key = `files?${qs}&cursor=${pages.cursor ?? ''}`;
    const { data, error, refetch, loading } = useQuery<FilePage>(key, () =>
        api<FilePage>('/files', {
            query: { ...Object.fromEntries(new URLSearchParams(qs)), cursor: pages.cursor, limit: PAGE_SIZE },
        })
    );
    const slow = useDelayedFlag(loading && data === undefined);
    const hidden = useHiddenFiles();
    const files = (data?.items ?? []).filter(f => !hidden.has(f.id));
    const { groups } = useGroupOptions(me);
    const actions = useFileActions();

    const [filterOpen, setFilterOpen] = useState(false);
    const [savedOpen, setSavedOpen] = useState(false);
    const [shortcutsOpen, setShortcutsOpen] = useState(false);
    const [sharing, setSharing] = useState<FileItem | null>(null);
    const [duplicating, setDuplicating] = useState<FileItem | null>(null);
    const [confirmBulk, setConfirmBulk] = useState(false);
    const [names, setNames] = useState<ReadonlyMap<number, string>>(new Map());
    const [selection, setSelection] = useState<{ qs: string; ids: ReadonlySet<number> }>({ qs, ids: new Set() });
    const [rowErrors, setRowErrors] = useState<ReadonlyMap<number, string>>(new Map());
    const search = useRef<HTMLInputElement>(null);

    const selected = selection.qs === qs ? selection.ids : new Set<number>();
    const selectedFiles = files.filter(f => selected.has(f.id));
    const selectedRights = selectedFiles.map(f => fileRights(me, f));
    const setSelected = (ids: ReadonlySet<number>) => setSelection({ qs, ids });

    const openState = (location.state as OpenUploadState | null)?.openUpload;
    const zone = useRef<HTMLButtonElement | null>(null);
    const [zoneShown, setZoneShown] = useState(false);
    // The button of the drop zone appears once the settings of the site are read.
    const setZone = useCallback((el: HTMLButtonElement | null) => {
        zone.current = el;
        setZoneShown(el !== null);
    }, []);
    useEffect(() => {
        if (openState !== undefined && zoneShown) {
            zone.current?.scrollIntoView({ block: 'center' });
            zone.current?.focus({ preventScroll: true });
        }
    }, [openState, zoneShown]);

    const apply = (next: FileFilters, replace = false) => {
        setParams(new URLSearchParams(filtersToQuery(next)), { replace });
        setRowErrors(new Map());
    };

    // The names of the users in the rows, for the chips of the owner and uploader conditions.
    const knownNames = new Map(names);
    for (const f of files) {
        for (const u of [f.owner_user, f.uploaded_by_user]) {
            if (u !== null && !knownNames.has(u.id)) {
                knownNames.set(u.id, u.email ? `${u.display_name} (${u.email})` : u.display_name);
            }
        }
    }
    const groupName = (id: number) => groups.find(g => g.id === id)?.name ?? null;

    useEffect(() => {
        if (me.list_preferences.shortcuts_enabled === false) {
            return;
        }
        const onKey = (e: KeyboardEvent) => {
            const el = document.activeElement;
            if (
                e.ctrlKey ||
                e.metaKey ||
                e.altKey ||
                (el instanceof HTMLElement &&
                    (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName))) ||
                document.querySelector('dialog[open]') !== null
            ) {
                return;
            }
            if (e.key === '/') {
                e.preventDefault();
                search.current?.focus();
            } else if (e.key === '?') {
                e.preventDefault();
                setShortcutsOpen(true);
            }
        };
        document.addEventListener('keydown', onKey);
        return () => document.removeEventListener('keydown', onKey);
    }, [me.list_preferences.shortcuts_enabled]);

    const scopes: ListScope[] = ['all', 'mine'];
    if (me.groups.length > 0) {
        scopes.push('group');
    }
    if (hasPermission(me, 'shared.view')) {
        scopes.push('shared');
    }
    if (hasPermission(me, 'others.view')) {
        scopes.push('others');
    }
    const conditions = activeConditions(filters);
    const chips = chipsOf(me.list_preferences.chips);
    const order = effectiveOrder(filters);
    const offset = formatUtcOffset(me.timezone, i18n.language);

    const menuOf = (f: FileItem): MenuItem[] => {
        const rights = fileRights(me, f);
        const items: MenuItem[] = [
            {
                label: t('files.details'),
                icon: 'info',
                onSelect: () => navigate({ pathname: `/files/${f.id}`, search: location.search }),
            },
        ];
        if (rights.download) {
            items.push({
                label: t('files.download'),
                icon: 'download',
                // An end-to-end file is decrypted by the detail, which opens its key.
                onSelect: () =>
                    f.e2e
                        ? navigate({ pathname: `/files/${f.id}`, search: location.search })
                        : window.location.assign(apiURL(`/files/${f.id}/content`)),
            });
        }
        if (rights.duplicate) {
            items.push({ label: t('files.duplicate'), icon: 'file_copy', onSelect: () => setDuplicating(f) });
        }
        if (rights.returnToMe) {
            items.push({
                label: t('transfer.returnToMe'),
                icon: 'undo',
                onSelect: () => void actions.returnToMe(f, me.id),
            });
        }
        if (f.owner_user !== null && f.owner_user.id !== me.id) {
            const u = f.owner_user;
            items.push({
                label: t('files.filterByOwner'),
                icon: 'person_search',
                onSelect: () => {
                    setNames(new Map(names).set(u.id, u.email ? `${u.display_name} (${u.email})` : u.display_name));
                    apply({ ...filters, owner_user_id: u.id, owner_group_id: null });
                },
            });
        }
        if (f.uploaded_by_user !== null) {
            const u = f.uploaded_by_user;
            items.push({
                label: t('files.filterByUploader'),
                icon: 'person_search',
                onSelect: () => {
                    setNames(new Map(names).set(u.id, u.email ? `${u.display_name} (${u.email})` : u.display_name));
                    apply({ ...filters, uploaded_by_user_id: u.id });
                },
            });
        }
        if (rights.manage) {
            items.push({
                label: t('common.delete'),
                icon: 'delete',
                danger: true,
                onSelect: () => void actions.remove([f]).catch(() => undefined),
            });
        }
        return items;
    };

    const runBulk = async (op: 'delete' | 'move') => {
        const list = selectedFiles.slice(0, MAX_BULK_FILES);
        const out = op === 'delete' ? await actions.remove(list) : await actions.moveToShared(list);
        setRowErrors(out.failed);
        setSelected(new Set(out.failed.keys()));
    };

    const empty = () => {
        if (filters.q.trim() !== '') {
            return (
                <EmptyState
                    action={
                        <Button size='sm' onClick={() => apply(clearCondition(filters, 'q'))}>
                            {t('files.clearSearch')}
                        </Button>
                    }
                >
                    {t('files.empty.search', { q: filters.q.trim() })}
                </EmptyState>
            );
        }
        if (conditions.length > 0) {
            return (
                <EmptyState
                    action={
                        <Button size='sm' onClick={() => apply(clearConditions(filters))}>
                            {t('filters.clearAll')}
                        </Button>
                    }
                >
                    {t('files.empty.filtered')}
                </EmptyState>
            );
        }
        switch (filters.scope) {
            case 'group':
                return <EmptyState>{t('files.empty.group')}</EmptyState>;
            case 'shared':
                return (
                    <EmptyState>
                        {t('files.empty.shared')} {t('owner.sharedDescription')}
                    </EmptyState>
                );
            case 'others':
                return <EmptyState>{t('files.empty.others')}</EmptyState>;
            default:
                return <EmptyState>{t('files.empty.mine')}</EmptyState>;
        }
    };
    const ignored =
        data?.warnings?.filter(w => w.code === 'filter_param_ignored').flatMap(w => w.params.names ?? []) ?? [];

    return (
        <>
            <PageHeader title={t('page.files')} actions={toggle} />
            <section id='upload-panel' aria-label={t('upload.panel')} className='mb-8'>
                <UploadPanel zone={setZone} />
            </section>

            <div className='space-y-4'>
                <div className='flex flex-wrap items-end gap-x-6 gap-y-3'>
                    <div role='tablist' aria-label={t('files.scopeLabel')} className={`grow ${TAB_LIST}`}>
                        {scopes.map(s => (
                            <button
                                key={s}
                                type='button'
                                role='tab'
                                aria-selected={filters.scope === s}
                                onClick={() =>
                                    apply({
                                        ...filters,
                                        scope: s,
                                        owner_group_id: s === 'group' ? filters.owner_group_id : null,
                                    })
                                }
                                className={tabClass(filters.scope === s)}
                            >
                                {t(`files.scopes.${s}`)}
                            </button>
                        ))}
                    </div>
                    <div className='flex max-w-full flex-wrap items-center gap-2'>
                        <Button onClick={() => setFilterOpen(true)}>
                            {t('filters.open')}
                            {conditions.length > 0 && (
                                <span className='rounded-full bg-accent px-2 text-sm text-accent-contrast'>
                                    {conditions.length}
                                </span>
                            )}
                        </Button>
                        <select
                            aria-label={t('files.sort.label')}
                            className={INPUT_INLINE}
                            value={`${filters.sort}:${order}`}
                            onChange={e => {
                                const [sort, o] = e.currentTarget.value.split(':') as [SortKey, SortOrder];
                                apply({ ...filters, sort, order: o === defaultOrder(sort) ? null : o });
                            }}
                        >
                            {SORT_KEYS.flatMap(s =>
                                (['desc', 'asc'] as const).map(o => (
                                    <option key={`${s}:${o}`} value={`${s}:${o}`}>
                                        {t(`files.sort.${s}.${o}`)}
                                    </option>
                                ))
                            )}
                        </select>
                    </div>
                </div>
                {filters.scope === 'shared' && <p className='text-sm text-muted'>{t('owner.sharedDescription')}</p>}
                {filters.scope === 'group' && me.groups.length >= 2 && (
                    <div className='flex flex-wrap gap-2' role='group' aria-label={t('files.groupChips')}>
                        <button
                            type='button'
                            aria-pressed={filters.owner_group_id === null}
                            className={chipClass(filters.owner_group_id === null)}
                            onClick={() => apply({ ...filters, owner_group_id: null })}
                        >
                            {t('files.allGroups')}
                        </button>
                        {me.groups.map(g => (
                            <button
                                key={g.id}
                                type='button'
                                aria-pressed={filters.owner_group_id === g.id}
                                className={chipClass(filters.owner_group_id === g.id)}
                                onClick={() => apply({ ...filters, owner_group_id: g.id, owner_user_id: null })}
                            >
                                {g.name}
                            </button>
                        ))}
                    </div>
                )}

                <div className='flex flex-wrap items-start gap-x-4 gap-y-3'>
                    <KeywordField value={filters.q} onChange={q => apply({ ...filters, q }, true)} inputRef={search} />
                    {chips.length > 0 && (
                        <div
                            className='flex flex-wrap items-center gap-2'
                            role='group'
                            aria-label={t('files.chipsLabel')}
                        >
                            {chips.map(c => (
                                <button
                                    key={c}
                                    type='button'
                                    aria-pressed={chipActive(filters, c)}
                                    className={chipClass(chipActive(filters, c))}
                                    onClick={() => apply(toggleChip(filters, c))}
                                >
                                    {chipActive(filters, c) && <Icon name='check' className='text-base' />}
                                    {t(`chips.${c}`)}
                                </button>
                            ))}
                        </div>
                    )}
                </div>

                {conditions.length > 0 && (
                    <div className='flex flex-wrap items-center gap-2' aria-label={t('filters.active')} role='group'>
                        <span className='text-sm text-muted'>{t('filters.active')}</span>
                        {conditions.map(c => {
                            const text = conditionText(t, filters, c, knownNames, groupName, i18n.language);
                            return (
                                <span
                                    key={c}
                                    className='inline-flex max-w-full items-center gap-1 rounded-full border border-transparent bg-subtle pl-4 text-sm'
                                >
                                    <span className='truncate' dir='auto'>
                                        {text}
                                    </span>
                                    <button
                                        type='button'
                                        className={ICON_BUTTON}
                                        aria-label={t('filters.remove', { name: text })}
                                        onClick={() => apply(clearCondition(filters, c))}
                                    >
                                        <Icon name='close' className='text-xl' />
                                    </button>
                                </span>
                            );
                        })}
                        <Button size='sm' variant='ghost' onClick={() => apply(clearConditions(filters))}>
                            {t('filters.clearAll')}
                        </Button>
                    </div>
                )}

                {ignored.length > 0 && (
                    <InlineAlert tone='warning'>{t('filters.ignored', { names: ignored.join(', ') })}</InlineAlert>
                )}

                {selectedFiles.length > 0 && (
                    <div
                        className={`sticky top-2 z-20 flex flex-wrap items-center gap-2 px-4 py-2 ${POPUP}`}
                        role='region'
                        aria-label={t('files.bulk.label')}
                    >
                        <span className='text-base font-medium' aria-live='polite'>
                            {t('files.bulk.selected', { count: selectedFiles.length })}
                        </span>
                        <Button size='sm' icon='content_copy' onClick={() => actions.copyLinks(selectedFiles)}>
                            {t('files.bulk.copyLinks')}
                        </Button>
                        {selectedRights.some(r => r.download) && (
                            <Button size='sm' icon='folder_zip' onClick={() => void actions.downloadZip(selectedFiles)}>
                                {t('files.bulk.zip')}
                            </Button>
                        )}
                        {selectedRights.some(r => r.moveToShared) && (
                            <Button size='sm' onClick={() => void runBulk('move').catch(e => toast.error(String(e)))}>
                                {t('files.bulk.moveToShared')}
                            </Button>
                        )}
                        {selectedRights.some(r => r.manage) && (
                            <Button size='sm' variant='danger' icon='delete' onClick={() => setConfirmBulk(true)}>
                                {t('files.bulk.delete')}
                            </Button>
                        )}
                        <Button size='sm' variant='ghost' className='ml-auto' onClick={() => setSelected(new Set())}>
                            {t('files.bulk.clear')}
                        </Button>
                    </div>
                )}

                {error !== undefined && data === undefined && <LoadError error={error} retry={refetch} />}
                {data === undefined && error === undefined && slow && <Skeleton lines={5} />}
                {data !== undefined &&
                    (files.length === 0 ? (
                        empty()
                    ) : (
                        <>
                            <FileList
                                files={files}
                                scope={filters.scope}
                                selected={selected}
                                onSelect={(id, on) => {
                                    const next = new Set(selected);
                                    if (on) {
                                        next.add(id);
                                    } else {
                                        next.delete(id);
                                    }
                                    setSelected(next);
                                }}
                                onSelectAll={on => setSelected(on ? new Set(files.map(f => f.id)) : new Set())}
                                errors={rowErrors}
                                actions={{
                                    // The link of an end-to-end file needs its key, which the detail opens.
                                    copy: f =>
                                        f.e2e
                                            ? navigate({ pathname: `/files/${f.id}`, search: location.search })
                                            : actions.copyLinks([f]),
                                    share: f =>
                                        f.e2e
                                            ? navigate({ pathname: `/files/${f.id}`, search: location.search })
                                            : setSharing(f),
                                    menu: menuOf,
                                }}
                            />
                            <Pager pages={pages} nextCursor={data.next_cursor} />
                            <p className='text-sm text-muted'>
                                {offset === null
                                    ? t('files.timeZone', { zone: me.timezone })
                                    : t('files.timeZoneOffset', { zone: me.timezone, offset })}
                            </p>
                        </>
                    ))}
                <E2ESearchResults path='/files/e2e-index' qs={qs} q={filters.q} detailSearch={location.search} />
            </div>

            {filterOpen && (
                <FilterPanel
                    open
                    filters={filters}
                    groups={groups}
                    names={knownNames}
                    onClose={() => setFilterOpen(false)}
                    onApply={(f, found) => {
                        setNames(found);
                        setFilterOpen(false);
                        apply(f);
                    }}
                    onOpenSaved={() => {
                        setFilterOpen(false);
                        setSavedOpen(true);
                    }}
                />
            )}
            <SavedFiltersDialog
                open={savedOpen}
                query={qs}
                onClose={() => setSavedOpen(false)}
                onApply={query => {
                    setSavedOpen(false);
                    setParams(new URLSearchParams(query));
                }}
            />
            <ShortcutsDialog open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />
            {sharing !== null && <ShareDialog file={sharing} onClose={() => setSharing(null)} />}
            {duplicating !== null && <DuplicateDialog file={duplicating} onClose={() => setDuplicating(null)} />}
            <ConfirmDialog
                open={confirmBulk}
                title={t('files.bulk.deleteTitle', { count: selectedFiles.length })}
                confirmLabel={t('common.delete')}
                danger
                onClose={() => setConfirmBulk(false)}
                onConfirm={() => runBulk('delete')}
            >
                {t('files.bulk.deleteBody', { count: selectedFiles.length })}
            </ConfirmDialog>
        </>
    );
}

/**
 * /files: the sent files, or with view=received the received files for
 * the users who may see them (others are shown the sent files). The switch
 * between the two goes to the right of the heading. /files/:fileId shows
 * the detail over the list.
 */
export function FilesPage() {
    const { t } = useTranslation();
    useDocumentTitle(t('page.files'));
    const me = useMe();
    const [params, setParams] = useSearchParams();
    const allowed = canSeeReceived(me);
    const received = allowed && isReceivedView(params);
    const refused = !allowed && isReceivedView(params);
    useEffect(() => {
        if (refused) {
            setParams(new URLSearchParams(), { replace: true });
        }
    }, [refused, setParams]);
    const toggle = allowed ? <ViewToggle received={received} /> : null;
    return (
        <>
            {received ? <ReceivedFilesView toggle={toggle} /> : <SentFilesView toggle={toggle} />}
            <Outlet />
        </>
    );
}
