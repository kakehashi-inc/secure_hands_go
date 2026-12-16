import { Outlet } from 'react-router';
import { Forbidden } from '../components/Forbidden';
import { InsecureSiteBanner } from '../components/InsecureSiteBanner';
import { hasPermission, isAdmin, useMe } from './session';

/**
 * Shows the matched route to administrators, under the warning of a site
 * reached over plain HTTP, and the forbidden page to others.
 */
export function RequireAdmin() {
    const me = useMe();
    return isAdmin(me) ? (
        <>
            <InsecureSiteBanner />
            <Outlet />
        </>
    ) : (
        <Forbidden />
    );
}

/**
 * Shows the matched route to administrators and to users with logs.view,
 * under the warning of a site reached over plain HTTP, and the forbidden
 * page to others.
 */
export function RequireLogsAccess() {
    const me = useMe();
    return hasPermission(me, 'logs.view') ? (
        <>
            <InsecureSiteBanner />
            <Outlet />
        </>
    ) : (
        <Forbidden />
    );
}
