import { useTranslation } from 'react-i18next';
import { NavLink } from 'react-router';
import { api, apiURL } from '../api/client';
import { useQuery } from '../api/query';
import type { SystemInfo } from '../api/types';
import { sitePath } from '../basePath';
import { canSeeRequests, useApiKeysAccess } from '../session/access';
import { hasPermission, isAdmin, useMe } from '../session/session';
import { PAGE_BRANDING } from '../site';
import { Icon } from './Icon';
import { LICENSES_PATH } from './PublicFooter';
import { CHOSEN, CONTROL_HEIGHT, FOCUS_RING } from './styles';

function itemClass({ isActive }: { isActive: boolean }): string {
    return (
        `flex ${CONTROL_HEIGHT} items-center gap-3 rounded-md px-3 py-1.5 text-base font-medium transition-colors ${FOCUS_RING} ` +
        (isActive ? CHOSEN : 'text-muted hover:bg-subtle hover:text-ink')
    );
}

function Item({ to, icon, label, onNavigate }: { to: string; icon: string; label: string; onNavigate?: () => void }) {
    return (
        <li>
            <NavLink to={to} className={itemClass} onClick={onNavigate}>
                <Icon name={icon} className='text-2xl' />
                {label}
            </NavLink>
        </li>
    );
}

const FOOT_LINK = `rounded hover:text-ink hover:underline underline-offset-2 ${FOCUS_RING}`;

/**
 * The menu of the pages after login with the items that the user may open
 * (the administration for administrators, and its logs also for holders of
 * logs.view),
 * and at its bottom the version, the privacy policy of the site, the API
 * description and the licenses.
 * onNavigate runs when an item is chosen.
 */
export function NavMenu({ onNavigate }: { onNavigate?: () => void }) {
    const { t } = useTranslation();
    const me = useMe();
    const apiKeys = useApiKeysAccess(me);
    const { data: info } = useQuery<SystemInfo>('system/info', () => api<SystemInfo>('/system/info'));
    return (
        <div className='flex min-h-0 flex-1 flex-col'>
            <nav aria-label={t('nav.label')} className='flex-1 overflow-y-auto px-3 py-4'>
                <ul className='space-y-1'>
                    <Item to='/files' icon='folder' label={t('nav.files')} onNavigate={onNavigate} />
                    {canSeeRequests(me) && (
                        <Item to='/requests' icon='move_to_inbox' label={t('nav.requests')} onNavigate={onNavigate} />
                    )}
                    {apiKeys === true && (
                        <Item to='/api-keys' icon='vpn_key' label={t('nav.apiKeys')} onNavigate={onNavigate} />
                    )}
                </ul>
                {hasPermission(me, 'logs.view') && (
                    <>
                        <h2 className='mt-6 mb-2 px-3 text-sm font-semibold text-muted'>{t('nav.admin')}</h2>
                        <ul className='space-y-1'>
                            {isAdmin(me) && (
                                <>
                                    <Item
                                        to='/admin/users'
                                        icon='person'
                                        label={t('nav.users')}
                                        onNavigate={onNavigate}
                                    />
                                    <Item
                                        to='/admin/groups'
                                        icon='groups'
                                        label={t('nav.groups')}
                                        onNavigate={onNavigate}
                                    />
                                    <Item
                                        to='/admin/settings'
                                        icon='settings'
                                        label={t('nav.settings')}
                                        onNavigate={onNavigate}
                                    />
                                    <Item
                                        to='/admin/status'
                                        icon='monitor_heart'
                                        label={t('nav.status')}
                                        onNavigate={onNavigate}
                                    />
                                </>
                            )}
                            <Item to='/admin/logs' icon='receipt_long' label={t('nav.logs')} onNavigate={onNavigate} />
                        </ul>
                    </>
                )}
            </nav>
            <div className='space-y-1 border-t border-line px-6 py-4 text-sm text-muted'>
                {info !== undefined && <p>{t('nav.version', { version: info.version })}</p>}
                <ul className='flex flex-wrap gap-x-4 gap-y-1'>
                    {PAGE_BRANDING.privacyPolicyUrl !== null && (
                        <li>
                            <a href={PAGE_BRANDING.privacyPolicyUrl} className={FOOT_LINK}>
                                {t('footer.privacyPolicy')}
                            </a>
                        </li>
                    )}
                    <li>
                        <a href={apiURL('/openapi.json')} className={FOOT_LINK}>
                            {t('nav.apiSpec')}
                        </a>
                    </li>
                    <li>
                        <a href={sitePath(LICENSES_PATH)} className={FOOT_LINK}>
                            {t('footer.licenses')}
                        </a>
                    </li>
                </ul>
            </div>
        </div>
    );
}
