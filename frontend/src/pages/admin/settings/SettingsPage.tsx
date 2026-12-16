import { useTranslation } from 'react-i18next';
import { NavLink, useParams } from 'react-router';
import { api, apiFetch, type ApiResponse } from '../../../api/client';
import { setQueryData, useQuery } from '../../../api/query';
import type { SettingCategory, Settings, SettingsSchema } from '../../../api/types';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader } from '../../../components/PageHeader';
import { FOCUS_RING } from '../../../components/styles';
import { useDocumentTitle } from '../../../hooks/useDocumentTitle';
import { SETTING_SECTIONS, isSettingSection } from '../../../lib/settingsForm';
import { NotFoundPage } from '../../notfound/NotFoundPage';
import { LogoPanel } from './LogoPanel';
import { SettingsForm } from './SettingsForm';
import { StorageSection } from './StorageSection';

/** The query key of the saved settings with their ETag. */
const SETTINGS_KEY = 'settings';

function sectionClass({ isActive }: { isActive: boolean }): string {
    return (
        `block rounded-md px-3 py-2 text-sm font-medium whitespace-nowrap ${FOCUS_RING} ` +
        (isActive ? 'bg-accent-soft text-ink' : 'text-muted hover:bg-subtle hover:text-ink')
    );
}

/** The sections of the settings: a column from the lg width, a row that scrolls below it. */
function SectionNav() {
    const { t } = useTranslation();
    return (
        <nav aria-label={t('adminSettings.sectionsLabel')} className='overflow-x-auto lg:overflow-visible'>
            <ul className='flex gap-1 pb-2 lg:flex-col lg:pb-0'>
                {SETTING_SECTIONS.map(s => (
                    <li key={s}>
                        <NavLink to={`/admin/settings/${s}`} className={sectionClass}>
                            {t(`adminSettings.sections.${s}`)}
                        </NavLink>
                    </li>
                ))}
            </ul>
        </nav>
    );
}

/**
 * A section built from the setting definitions: it reads the definitions
 * and the saved settings and shows their form, which starts again from
 * the saved values after each save.
 */
function DefinedSection({ section }: { section: Exclude<SettingCategory, 'storage'> }) {
    const schema = useQuery<SettingsSchema>('settings/schema', () => api<SettingsSchema>('/settings/schema'));
    const settings = useQuery<ApiResponse<Settings>>(SETTINGS_KEY, () => apiFetch<Settings>('/settings'));
    const error = schema.error ?? settings.error;
    if (schema.data === undefined || settings.data === undefined) {
        return error !== undefined ? (
            <LoadError
                error={error}
                retry={() => {
                    schema.refetch();
                    settings.refetch();
                }}
            />
        ) : (
            <Skeleton lines={6} />
        );
    }
    const defs = schema.data.items.filter(d => d.category === section);
    const saved = settings.data;
    return (
        <div className='space-y-6'>
            {section === 'branding' && <LogoPanel />}
            <SettingsForm
                key={`${section}:${saved.data.revision}`}
                section={section}
                defs={defs}
                allDefs={schema.data.items}
                settings={saved.data}
                etag={saved.etag}
                onSaved={res => setQueryData(SETTINGS_KEY, res)}
                onReload={settings.refetch}
            />
        </div>
    );
}

/**
 * /admin/settings/:section: the settings of the site in ten sections. Every
 * section but storage is built from the setting definitions of the server;
 * storage uses the storage API.
 */
export function SettingsPage() {
    const { t } = useTranslation();
    const { section } = useParams();
    useDocumentTitle(t('page.settings'));
    if (!isSettingSection(section)) {
        return <NotFoundPage />;
    }
    return (
        <>
            <PageHeader title={t('page.settings')} />
            <div className='gap-8 lg:grid lg:grid-cols-[12rem_minmax(0,1fr)]'>
                <div className='mb-4 lg:mb-0'>
                    <SectionNav />
                </div>
                <div className='min-w-0'>
                    {section === 'storage' ? <StorageSection /> : <DefinedSection section={section} />}
                </div>
            </div>
        </>
    );
}
