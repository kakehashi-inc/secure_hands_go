import { useTranslation } from 'react-i18next';
import { NavLink, useNavigate, useParams } from 'react-router';
import { api, apiFetch, type ApiResponse } from '../../../api/client';
import { setQueryData, useQuery } from '../../../api/query';
import type { SettingCategory, Settings, SettingsSchema } from '../../../api/types';
import { LoadError, Skeleton } from '../../../components/Loading';
import { PageHeader } from '../../../components/PageHeader';
import { CHOSEN, CONTROL_HEIGHT, FOCUS_RING, INPUT_INLINE } from '../../../components/styles';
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
        `flex ${CONTROL_HEIGHT} items-center rounded-md px-3 text-base font-medium ${FOCUS_RING} ` +
        (isActive ? CHOSEN : 'text-muted hover:bg-subtle hover:text-ink')
    );
}

/** The sections of the settings as a column of links. */
function SectionNav() {
    const { t } = useTranslation();
    return (
        <nav aria-label={t('adminSettings.sectionsLabel')} className='sticky top-24'>
            <ul className='space-y-1'>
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

/** The choice of a section of the settings in one control, which shows the current one. */
function SectionSelect({ section }: { section: SettingCategory }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    return (
        <select
            aria-label={t('adminSettings.sectionsLabel')}
            className={`${INPUT_INLINE} lg:hidden`}
            value={section}
            onChange={e => void navigate(`/admin/settings/${e.currentTarget.value}`)}
        >
            {SETTING_SECTIONS.map(s => (
                <option key={s} value={s}>
                    {t(`adminSettings.sections.${s}`)}
                </option>
            ))}
        </select>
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
 * /admin/settings/:section: the settings of the site in ten sections, chosen
 * at the left from the lg width and beside the heading below it. Every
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
            <PageHeader title={t('page.settings')} actions={<SectionSelect section={section} />} />
            <div className='gap-8 lg:grid lg:grid-cols-[12rem_minmax(0,1fr)]'>
                <div className='hidden lg:block'>
                    <SectionNav />
                </div>
                <div className='min-w-0'>
                    {section === 'storage' ? <StorageSection /> : <DefinedSection section={section} />}
                </div>
            </div>
        </>
    );
}
